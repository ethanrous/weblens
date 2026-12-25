package e2e_test

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/services/jobs"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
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
	contents := map[string][]byte{}

	// These files belong to one event that is still running during the backups, like an upload
	eventCtx := coreSetup.ctx.WithContext(history.WithFileEvent(coreSetup.ctx))

	createCoreFile := func(filename string, content []byte) *file.WeblensFileImpl {
		coreFile, err := coreSetup.ctx.FileService.CreateFile(eventCtx, adminHomeDir, filename, content)
		require.NoError(t, err)

		contents[filename] = content

		return coreFile
	}

	// A file that the core cannot read fails the backup and leaves no restore file
	unreadableFile := createCoreFile("unreadable-file", fileContent)
	unreadablePath := unreadableFile.GetPortablePath().ToAbsolute()
	require.NoError(t, os.Remove(unreadablePath))
	require.NoError(t, os.Symlink(unreadablePath, unreadablePath))

	// The newest action does not belong to that event
	_, err = coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "newer-folder")
	require.NoError(t, err)

	require.Error(t, launchBackup(t, backupSetup).ReadError())

	restoreDir := file.RestoreDirPath.Child(coreSetup.ctx.GetTowerID(), true)
	restoreFiles, err := os.ReadDir(restoreDir.ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, restoreFiles)

	// The content is available again, but the restore file is incomplete and must be replaced, also where a file is linked to it
	require.NoError(t, os.Remove(unreadablePath))
	require.NoError(t, os.WriteFile(unreadablePath, fileContent, 0o644))

	restorePath := restoreDir.Child(unreadableFile.GetContentID(), false).ToAbsolute()
	require.NoError(t, os.WriteFile(restorePath, fileContent[:len(fileContent)/2], 0o644))

	backupHomeDir := file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin")
	require.NoError(t, os.Link(restorePath, backupHomeDir.Child("unreadable-file", false).ToAbsolute()))

	// Another file is at the place of a new file
	createCoreFile("test-file", fileContent)
	require.NoError(t, os.WriteFile(backupHomeDir.Child("test-file", false).ToAbsolute(), []byte("This is an old file."), 0o644))

	// A restore file has the right size, but other content
	otherContent := []byte("This is another file.")
	restorePath = restoreDir.Child(createCoreFile("other-content", otherContent).GetContentID(), false).ToAbsolute()
	require.NoError(t, os.WriteFile(restorePath, bytes.Repeat([]byte("x"), len(otherContent)), 0o644))

	launchBackupAndWait(t, backupSetup)

	// The backup misses an action after this, but has more of them than the core
	for _, fileID := range []string{"only-on-backup-1", "only-on-backup-2"} {
		require.NoError(t, history.SaveAction(backupSetup.ctx, &history.FileAction{
			ActionType: history.FileDelete,
			Filepath:   adminHomeDir.GetPortablePath().Child(fileID, false),
			FileID:     fileID,
			TowerID:    coreSetup.ctx.LocalTowerID,
		}))
	}

	// An intact restore file is reused, so the content is not needed from the core
	require.NoError(t, os.Remove(createCoreFile("same-content", fileContent).GetPortablePath().ToAbsolute()))

	assert.Empty(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks())

	// Verify that the files were copied to the backup server
	for filename, content := range contents {
		createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupHomeDir.Child(filename, false))
		if assert.NoError(t, err) {
			assert.True(t, createdFile.Exists())

			copiedFileContent, err := createdFile.ReadAll()
			assert.NoError(t, err)
			assert.Equal(t, string(content), string(copiedFileContent))

			coreAction, err := history.GetLastActionByFileIDBefore(coreSetup.ctx, createdFile.ID(), time.Now())
			require.NoError(t, err)

			backupAction, err := history.GetLastActionByFileIDBefore(backupSetup.ctx, createdFile.ID(), time.Now())
			require.NoError(t, err)
			assert.Equal(t, coreAction.Doer, backupAction.Doer)
		}
	}
}

func TestBackupUsers(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Both servers have an owner with this name
	coreOwner, err := usermodel.GetUserByUsername(coreSetup.ctx, "admin")
	require.NoError(t, err)

	user := &usermodel.User{Username: "coreuser", Password: "InitialPass0", DisplayName: "Core User", Activated: true, UserPerms: usermodel.UserPermissionBasic}
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, user))

	// An older version saved the users of a core as accounts, and somebody can use one of them
	account := &usermodel.User{Username: user.Username, Password: "LocalPass3", Activated: true, UserPerms: usermodel.UserPermissionBasic, CreatedBy: coreSetup.ctx.LocalTowerID}
	require.NoError(t, usermodel.SaveUser(backupSetup.ctx, account))

	users, err := db.GetCollection[any](backupSetup.ctx, usermodel.UserCollectionKey)
	require.NoError(t, err)

	storedIDs := map[string]primitive.ObjectID{}

	// The backup has the current users of the core, also after they change
	for _, password := range []string{"FirstPass1", "SecondPass2"} {
		for _, u := range []*usermodel.User{coreOwner, user} {
			require.NoError(t, u.UpdatePassword(coreSetup.ctx, password))
		}

		launchBackupAndWait(t, backupSetup)

		cursor, err := users.Find(backupSetup.ctx, bson.M{"towerID": coreSetup.ctx.LocalTowerID}, options.Find().SetSort(bson.M{"username": 1}))
		require.NoError(t, err)

		var stored []*usermodel.User
		require.NoError(t, cursor.All(backupSetup.ctx, &stored))
		require.Len(t, stored, 2)

		for i, u := range []*usermodel.User{coreOwner, user} {
			assert.Equal(t, u.Username, stored[i].Username)
			assert.Equal(t, u.DisplayName, stored[i].DisplayName)
			assert.Equal(t, min(u.UserPerms, usermodel.UserPermissionAdmin), stored[i].UserPerms)
			assert.True(t, stored[i].CheckLogin(password))

			if id, ok := storedIDs[u.Username]; ok {
				assert.Equal(t, id, stored[i].ID)
			}

			storedIDs[u.Username] = stored[i].ID
		}
	}

	// They have no account on the backup server, which can have accounts with the same names
	signIn(t, backupSetup.cnf, "admin", "adminadmin1")
	signIn(t, backupSetup.cnf, account.Username, "LocalPass3")

	for _, username := range []string{coreOwner.Username, user.Username} {
		_, _, err = getAPIClientFromConfig(backupSetup.cnf, "").UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{Username: username, Password: "SecondPass2"}).Execute()
		require.Error(t, err)
	}

	require.NoError(t, account.Delete(backupSetup.ctx))

	accounts, err := usermodel.GetAllUsers(backupSetup.ctx)
	require.NoError(t, err)
	require.Len(t, accounts, 1)

	count, err := users.CountDocuments(backupSetup.ctx, bson.M{"towerID": coreSetup.ctx.LocalTowerID})
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

func TestBackupFilesInDirectories(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// Add a file to the core server
	adminHomeDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	folder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, adminHomeDir, "test-folder")
	require.NoError(t, err)

	fileContent := []byte("This is a test file in a folder.")
	coreFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "test-file", fileContent)
	require.NoError(t, err)

	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "empty-file")
	require.NoError(t, err)

	// The history of another tower is not part of the backup
	require.NoError(t, tower.SaveTower(coreSetup.ctx, &tower.Instance{TowerID: "other-tower", Name: "other", Role: tower.RoleBackup}))
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate,
		Filepath:   folder.GetPortablePath().Child("test-file", false),
		FileID:     "other-file",
		ContentID:  "other-content",
		Timestamp:  time.Now(),
		TowerID:    "other-tower",
	}))

	// A file that is only in the history of the core, in a folder that is not, is skipped
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate,
		Filepath:   adminHomeDir.GetPortablePath().Children("old-folder", "old-file").AsFile(),
		FileID:     "old-file",
		ContentID:  "old-content",
		Timestamp:  time.Now(),
		TowerID:    coreSetup.ctx.GetTowerID(),
	}))

	// A file that was edited on the disk of the core does not change another file with the same content ID
	editedFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "edited-file", []byte("This is the first version."))
	require.NoError(t, err)
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "intact-file", []byte("This is the first version."))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(editedFile.GetPortablePath().ToAbsolute(), []byte("This is the second version, which is longer."), 0o600))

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

	backupFolder := file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "test-folder")

	for filename, content := range map[string]string{
		"empty-file":  "",
		"edited-file": "This is the second version, which is longer.",
		"intact-file": "This is the first version.",
	} {
		backupContent, err := os.ReadFile(backupFolder.Child(filename, false).ToAbsolute())
		if assert.NoError(t, err) {
			assert.Equal(t, content, string(backupContent))
		}
	}

	// A folder that is lost on the backup server is restored by the next backup
	require.NoError(t, os.RemoveAll(backupFolder.ToAbsolute()))
	launchBackupAndWait(t, backupSetup)

	// Verify that the file was copied to the backup server
	createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupFolder.Child("test-file", false))
	if assert.NoError(t, err) {
		assert.True(t, createdFile.Exists())
		assert.Equal(t, coreFile.ID(), createdFile.ID())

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

	// Verify that the backup server did not log the password hash of a core user or the API key for the core server
	coreOwner, err := usermodel.GetUserByUsername(coreSetup.ctx, "admin")
	require.NoError(t, err)

	logs, err := os.ReadFile(backupSetup.cnf.LogPath)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(logs), coreOwner.Password))
	assert.False(t, strings.Contains(string(logs), coreSetup.token))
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

	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, newFolder, "test-file", []byte("This is a new file with the same name."))
	require.NoError(t, err)

	// Get the original file
	originalFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "test-folder", "test-file").AsFile())
	require.NoError(t, err)

	// A file that was never backed up at its first location
	unseenFile, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "unseen-file", []byte("This is an unseen file."))
	require.NoError(t, err)

	// Move the files to the new folder
	err = coreSetup.ctx.FileService.MoveFiles(coreSetup.ctx, []*file.WeblensFileImpl{unseenFile, originalFile}, newFolder)
	require.NoError(t, err)

	// An earlier backup was interrupted when it had stored all actions except the last one, which has the same time as the one before
	actions, err := history.GetActionsPage(coreSetup.ctx, 100, 0, "")
	require.NoError(t, err)
	require.Equal(t, actions[0].Timestamp, actions[1].Timestamp)
	require.NoError(t, history.SaveActions(backupSetup.ctx, actions[1:]))

	// Launch the backup task again on the backup server
	launchBackupAndWait(t, backupSetup)

	// Verify that the backup server has the same files as the core server
	backupHomeDir := file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin")

	movedFiles, err := os.ReadDir(backupHomeDir.Child("test-folder", true).ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, movedFiles)

	for filename, content := range map[string]string{
		"test-file":     "This is a new file with the same name.",
		"test-file (1)": string(fileContent),
		"unseen-file":   "This is an unseen file.",
	} {
		backupFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupHomeDir.Children("new-folder", filename).AsFile())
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

	// Rename the file on the core server
	originalFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "test-file").AsFile())
	require.NoError(t, err)

	err = coreSetup.ctx.FileService.RenameFile(coreSetup.ctx, originalFile, "renamed-file")
	require.NoError(t, err)

	launchBackupAndWait(t, backupSetup)

	// Verify that the file has its new name on the backup server
	renamedFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "renamed-file").AsFile())
	require.NoError(t, err)
	require.True(t, renamedFile.Exists())

	// Delete the file from the core server
	err = coreSetup.ctx.FileService.DeleteFiles(coreSetup.ctx, originalFile)
	require.NoError(t, err)

	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, adminHomeDir, "new-file", fileContent)
	require.NoError(t, err)

	// A path that leads out of the folder of the core is refused, and does not stop the rest
	outsideFile := file.BackupRootPath.Child("outside-file", false).ToAbsolute()
	require.NoError(t, os.WriteFile(outsideFile, fileContent, 0o600))
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileDelete,
		Filepath:   wlfs.Filepath{RootAlias: file.UsersTreeKey, RelPath: "../outside-file"},
		FileID:     "outside-file",
		Timestamp:  time.Now(),
		TowerID:    coreSetup.ctx.GetTowerID(),
	}))

	// Launch the next backup from the core server
	_, err = getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI.LaunchBackup(t.Context(), backupSetup.ctx.GetTowerID()).Execute()
	require.NoError(t, err)

	// Verify that the file is no longer present on the backup server
	assert.Eventually(t, func() bool { return !renamedFile.Exists() }, 5*time.Second, 10*time.Millisecond)

	backupTask := backupSetup.ctx.TaskService.GetTasksByJobName(job.BackupTask)[0]
	backupTask.Wait()
	assert.Error(t, backupTask.ReadError())
	assert.FileExists(t, outsideFile)

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "renamed-file").AsFile())
	assert.ErrorIs(t, err, file.ErrFileNotFound)
	assert.False(t, renamedFile.Exists())

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "new-file").AsFile())
	assert.NoError(t, err)
}

func TestInitializeBackupAfterReset(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	requireOneOwner := func(username string) {
		users, err := usermodel.GetAllUsers(backupSetup.ctx)
		require.NoError(t, err)

		owners := wlslices.Filter(users, (*usermodel.User).IsOwner)
		require.Len(t, owners, 1)
		assert.Equal(t, username, owners[0].Username)
	}

	// The owner of the core is not an owner of the backup
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, &usermodel.User{
		Username: "coreowner", Password: "TestPass123", DisplayName: "Core Owner", UserPerms: usermodel.UserPermissionOwner,
	}))
	launchBackupAndWait(t, backupSetup)
	requireOneOwner("admin")

	// A restarted server finds its role in the database, not in the config
	cnf := backupSetup.cnf
	cnf.InitRole = ""

	restarted, err := startTestServer(t.Context(), t.Name(), cnf)
	require.NoError(t, err)

	require.NoError(t, tower_service.ResetTower(restarted.ctx))

	_, _, err = getAPIClientFromConfig(restarted.cnf, "").TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
		Name:     "backup",
		Role:     string(tower.RoleBackup),
		Username: "newowner",
		Password: "adminadmin1",
	}).Execute()
	require.NoError(t, err)
	requireOneOwner("newowner")
}
