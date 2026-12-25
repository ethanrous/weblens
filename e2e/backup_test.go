package e2e_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/services/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func newCoreAndBackup(t *testing.T) (setupResult, setupResult) {
	// Setup a core server for the backup to connect to
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start core test server")

	// Setup a backup server
	backupSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleBackup), CoreAddress: coreSetup.address, CoreToken: coreSetup.token})
	require.NoError(t, err, "Failed to start backup test server")

	return coreSetup, backupSetup
}

func launchBackup(t *testing.T, backupSetup setupResult) *task.Task {
	for len(backupSetup.ctx.ClientService.GetAllClients()) == 0 {
		wlog.GlobalLogger().Debug().Msg("Test is waiting for backup to connect to core...")
		time.Sleep(10 * time.Millisecond)
	}

	coreInstance := backupSetup.ctx.ClientService.GetAllClients()[0].GetInstance()
	tsk, err := jobs.BackupOne(backupSetup.ctx, *coreInstance)
	require.NoError(t, err)

	tsk.Wait()

	return tsk
}

func launchBackupAndWait(t *testing.T, backupSetup setupResult) *task.Task {
	tsk := launchBackup(t, backupSetup)
	require.NoError(t, tsk.ReadError())

	complete, result := tsk.Status()
	require.True(t, complete)
	require.Equal(t, task.TaskSuccess, result)

	return tsk
}

func TestBackupFiles(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Add a file to the core server
	adminHomeDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	fileContent := []byte("This is a test file.")

	createCoreFile := func(filename string) *file.WeblensFileImpl {
		coreFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, adminHomeDir, filename, fileContent)
		require.NoError(t, err)

		return coreFile
	}

	// A file that the core cannot read fails the backup and leaves no restore file
	unreadableFile := createCoreFile("unreadable-file")
	unreadablePath := unreadableFile.GetPortablePath().ToAbsolute()
	require.NoError(t, os.Remove(unreadablePath))
	require.NoError(t, os.Symlink(unreadablePath, unreadablePath))

	require.Error(t, launchBackup(t, backupSetup).ReadError())

	restoreDir := file.RestoreDirPath.Child(coreSetup.ctx.GetTowerID(), true)
	restoreFiles, err := os.ReadDir(restoreDir.ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, restoreFiles)

	// The content is available again, but the restore file is incomplete and must be replaced, together with the file linked to it
	require.NoError(t, os.Remove(unreadablePath))
	require.NoError(t, os.WriteFile(unreadablePath, fileContent, 0o644))

	restorePath := restoreDir.Child(unreadableFile.GetContentID(), false).ToAbsolute()
	require.NoError(t, os.WriteFile(restorePath, fileContent[:len(fileContent)/2], 0o644))

	backupHomeDir := file.BackupRootPath.Child(coreSetup.ctx.GetTowerID(), true).Child("admin", true)
	require.NoError(t, os.Link(restorePath, backupHomeDir.Child("unreadable-file", false).ToAbsolute()))

	// A file with other content is in the place of a new file
	createCoreFile("test-file")
	require.NoError(t, os.WriteFile(backupHomeDir.Child("test-file", false).ToAbsolute(), []byte("This is a stale file"), 0o644))

	launchBackupAndWait(t, backupSetup)

	// An intact restore file is reused, so the content is not needed from the core
	require.NoError(t, os.Remove(createCoreFile("same-content").GetPortablePath().ToAbsolute()))

	copyTasks := launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks()
	require.Len(t, copyTasks, 1)
	assert.EqualValues(t, len(fileContent), copyTasks[0].GetResult()["bytesCopied"])

	// Verify that the files were copied to the backup server
	for _, filename := range []string{"unreadable-file", "test-file", "same-content"} {
		createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupHomeDir.Child(filename, false))
		if assert.NoError(t, err) {
			assert.True(t, createdFile.Exists())

			copiedFileContent, err := createdFile.ReadAll()
			assert.NoError(t, err)
			assert.Equal(t, string(fileContent), string(copiedFileContent))
		}
	}
}

func TestBackupFilesInDirectories(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Add a file to the core server
	adminHomeDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	folder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "test-folder")
	require.NoError(t, err)

	fileContent := []byte("This is a test file in a folder.")
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "test-file", fileContent)
	require.NoError(t, err)

	// A file that is only in the history of the core, in a folder that is not, is skipped
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate,
		Filepath:   adminHomeDir.GetPortablePath().Children("old-folder", "old-file").AsFile(),
		FileID:     "old-file",
		ContentID:  "old-content",
		Timestamp:  time.Now(),
		TowerID:    coreSetup.ctx.GetTowerID(),
	}))

	// Launch the backup task on the backup server
	launchBackupAndWait(t, backupSetup)

	// A folder that is lost on the backup server is restored by the next backup
	require.NoError(t, os.RemoveAll(file.BackupRootPath.Child(coreSetup.ctx.GetTowerID(), true).Child("admin", true).Child("test-folder", true).ToAbsolute()))
	launchBackupAndWait(t, backupSetup)

	// Verify that the file was copied to the backup server
	createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "test-folder", "test-file").AsFile())
	if assert.NoError(t, err) {
		assert.True(t, createdFile.Exists())

		copiedFileContent, err := createdFile.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, string(fileContent), string(copiedFileContent))
	}

	// Verify that the core server knows when it was last backed up
	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	assert.Eventually(t, func() bool {
		core, _, coreErr := client.TowersAPI.GetServerInfo(t.Context()).Execute()
		remotes, _, remotesErr := client.TowersAPI.GetRemotes(t.Context()).Execute()

		return coreErr == nil && remotesErr == nil && core.LastBackup != 0 && remotes[0].LastBackup != 0
	}, 5*time.Second, 10*time.Millisecond)
}

func TestBackupFilesMoved(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Add a file to the core server
	adminHomeDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	folder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "test-folder")
	require.NoError(t, err)

	fileContent := []byte("This is a test file in a folder.")
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "test-file", fileContent)
	require.NoError(t, err)

	// Launch the backup task on the backup server
	launchBackupAndWait(t, backupSetup)

	// Move the file to a new location on the core server, where a new file already has its name
	newFolder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "new-folder")
	require.NoError(t, err)

	newFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, newFolder, "test-file", []byte("This is a new file with the same name."))
	require.NoError(t, err)

	// Get the original file
	originalFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "test-folder", "test-file").AsFile())
	require.NoError(t, err)

	// A file that was never backed up at its first location
	unseenFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "unseen-file", []byte("This is a new file."))
	require.NoError(t, err)

	// Move the files to the new folder
	err = coreSetup.ctx.FileService.MoveFiles(coreSetup.ctx, []*file.WeblensFileImpl{unseenFile, originalFile}, newFolder)
	require.NoError(t, err)

	// A backup that is interrupted while it stores the history is completed by the next one
	setHistoryValidator := func(validator bson.M) {
		require.NoError(t, backupSetup.ctx.DB.RunCommand(t.Context(), bson.D{{Key: "collMod", Value: history.FileHistoryCollectionKey}, {Key: "validator", Value: validator}}).Err())
	}

	setHistoryValidator(bson.M{"fileID": bson.M{"$ne": newFile.ID()}})
	require.Error(t, launchBackup(t, backupSetup).ReadError())
	setHistoryValidator(bson.M{})

	// Launch the backup task again on the backup server
	launchBackupAndWait(t, backupSetup)

	// Verify that the backup server has the same files as the core server
	backupPath := file.BackupRootPath.Child(coreSetup.ctx.GetTowerID(), true).Child("admin", true)

	movedFiles, err := os.ReadDir(backupPath.Child("test-folder", true).ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, movedFiles)

	for filename, content := range map[string]string{
		"test-file":     "This is a new file with the same name.",
		"test-file (1)": string(fileContent),
		"unseen-file":   "This is a new file.",
	} {
		backupFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupPath.Children("new-folder", filename).AsFile())
		if assert.NoError(t, err) {
			backupContent, err := backupFile.ReadAll()
			assert.NoError(t, err)
			assert.Equal(t, content, string(backupContent))
		}
	}
}

func TestBackupFilesDeleted(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Add a file to the core server
	adminHomeDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	fileContent := []byte("This is a test file, soon to be deleted.")
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, adminHomeDir, "test-file", fileContent)
	require.NoError(t, err)

	// Launch the backup task on the backup server
	launchBackupAndWait(t, backupSetup)

	// Verify that the file was copied to the backup server
	createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "test-file").AsFile())
	require.NoError(t, err)
	require.True(t, createdFile.Exists())

	// Delete the file from the core server
	originalFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "test-file").AsFile())
	require.NoError(t, err)

	// A folder that the backup server cannot create does not stop the delete, or the copy of another file
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate,
		Filepath:   adminHomeDir.GetPortablePath().Child(strings.Repeat("a", 300), true),
		FileID:     "long-folder",
		Timestamp:  time.Now(),
		TowerID:    coreSetup.ctx.GetTowerID(),
	}))

	err = coreSetup.ctx.FileService.DeleteFiles(coreSetup.ctx, originalFile)
	require.NoError(t, err)

	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, adminHomeDir, "new-file", fileContent)
	require.NoError(t, err)

	// Launch the next backup from the core server
	_, err = getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI.LaunchBackup(t.Context(), backupSetup.ctx.GetTowerID()).Execute()
	require.NoError(t, err)

	// Verify that the file is no longer present on the backup server
	assert.Eventually(t, func() bool { return !createdFile.Exists() }, 5*time.Second, 10*time.Millisecond)

	backupTask := backupSetup.ctx.TaskService.GetTasksByJobName(job.BackupTask)[0]
	backupTask.Wait()
	assert.Error(t, backupTask.ReadError())

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "test-file").AsFile())
	assert.ErrorIs(t, err, file.ErrFileNotFound)
	assert.False(t, createdFile.Exists())

	newFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "new-file").AsFile())
	if assert.NoError(t, err) {
		assert.True(t, newFile.Exists())
	}
}
