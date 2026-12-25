package e2e_test

import (
	"os"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/services/jobs"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	// A file that cannot be downloaded fails the backup and leaves no restore file
	missingFile := createCoreFile("missing-file")
	missingPath := missingFile.GetPortablePath().ToAbsolute()
	require.NoError(t, os.Remove(missingPath))

	require.Error(t, launchBackup(t, backupSetup).ReadError())

	restoreDir := file.RestoreDirPath.Child(coreSetup.ctx.GetTowerID(), true)
	restoreFiles, err := os.ReadDir(restoreDir.ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, restoreFiles)

	// The content is available again, but the restore file is incomplete and must be replaced
	require.NoError(t, os.WriteFile(missingPath, fileContent, 0o644))

	restorePath := restoreDir.Child(missingFile.GetContentID(), false).ToAbsolute()
	require.NoError(t, os.WriteFile(restorePath, fileContent[:len(fileContent)/2], 0o644))

	createCoreFile("test-file")
	launchBackupAndWait(t, backupSetup)

	// An intact restore file is reused, so the content is not needed from the core
	require.NoError(t, os.Remove(createCoreFile("same-content").GetPortablePath().ToAbsolute()))

	copyTasks := launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks()
	require.Len(t, copyTasks, 1)
	assert.EqualValues(t, len(fileContent), copyTasks[0].GetResult()["bytesCopied"])

	// Verify that the files were copied to the backup server
	for _, filename := range []string{"test-file", "same-content"} {
		createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", filename).AsFile())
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

	// Cached zips are not user files, so clearing them must not reach the backup
	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)
	clearZips := func() []os.DirEntry {
		_, err := client.FilesAPI.ClearZipCache(t.Context()).Execute()
		require.NoError(t, err)

		zips, err := os.ReadDir(file.ZipsDirPath.ToAbsolute())
		require.NoError(t, err)

		return zips
	}

	// A zip from before a restart is on disk, but not in the file tree
	require.NoError(t, os.WriteFile(file.ZipsDirPath.Child("old.zip", false).ToAbsolute(), []byte("zip"), 0o600))
	assert.Empty(t, clearZips())

	// A zip without a takeout record is still being written, so it is kept
	_, err = coreSetup.ctx.FileService.NewZip(coreSetup.ctx, "running.zip", nil)
	require.NoError(t, err)

	takeout, _, err := client.FilesAPI.CreateTakeout(t.Context()).Request(openapi.FilesListParams{FileIDs: []string{folder.ID()}}).Execute()
	require.NoError(t, err)
	coreSetup.ctx.TaskService.GetTask(takeout.GetTaskID()).Wait()

	zips := clearZips()
	require.Len(t, zips, 1)
	assert.Equal(t, "running.zip", zips[0].Name())

	// Launch the backup task on the backup server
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

	// Move the file to a new location on the core server
	newFolder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "new-folder")
	require.NoError(t, err)

	// Get the original file
	originalFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "test-folder", "test-file").AsFile())
	require.NoError(t, err)

	// Move the file to the new folder
	err = coreSetup.ctx.FileService.MoveFiles(coreSetup.ctx, []*file.WeblensFileImpl{originalFile}, newFolder)
	require.NoError(t, err)

	// Launch the backup task again on the backup server
	launchBackupAndWait(t, backupSetup)

	// Verify that the file was copied to the backup server
	createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "new-folder", "test-file").AsFile())
	if assert.NoError(t, err) {
		assert.True(t, createdFile.Exists())

		copiedFileContent, err := createdFile.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, string(fileContent), string(copiedFileContent))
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

	err = coreSetup.ctx.FileService.DeleteFiles(coreSetup.ctx, originalFile)
	require.NoError(t, err)

	// Launch the next backup from the core server
	_, err = getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI.LaunchBackup(t.Context(), backupSetup.ctx.GetTowerID()).Execute()
	require.NoError(t, err)

	// Verify that the file is no longer present on the backup server
	assert.Eventually(t, func() bool { return !createdFile.Exists() }, 5*time.Second, 10*time.Millisecond)

	backupSetup.ctx.TaskService.GetTasksByJobName(job.BackupTask)[0].Wait()

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "test-file").AsFile())
	assert.ErrorIs(t, err, file.ErrFileNotFound)
	assert.False(t, createdFile.Exists())
}

func TestInitializeBackupAfterReset(t *testing.T) {
	_, backupSetup := newCoreAndBackup(t)
	launchBackupAndWait(t, backupSetup)

	// A restarted server finds its role in the database, not in the config
	cnf := backupSetup.cnf
	cnf.InitRole = ""

	restarted, err := startTestServer(t.Context(), t.Name(), cnf)
	require.NoError(t, err)

	require.NoError(t, tower_service.ResetTower(restarted.ctx))

	_, _, err = getAPIClientFromConfig(restarted.cnf, "").TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
		Name:     "backup",
		Role:     string(tower.RoleBackup),
		Username: "admin",
		Password: "adminadmin1",
	}).Execute()
	require.NoError(t, err)
}
