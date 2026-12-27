package e2e_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/cover"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/embedding"
	"github.com/ethanrous/weblens/models/featureflags"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/takeout"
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

	// An action that is already stored changes
	changedAction, err := history.GetActionAtFilepath(coreSetup.ctx, unreadableFile.GetPortablePath())
	require.NoError(t, err)

	changedAction.Doer = "somebody"
	require.NoError(t, history.UpdateAction(coreSetup.ctx, changedAction))

	// This file gets its last name in the same event that creates it
	renamedFile := createCoreFile("first-name", []byte("This is a renamed file."))
	require.NoError(t, coreSetup.ctx.FileService.RenameFile(eventCtx, renamedFile, "second-name"))
	require.NoError(t, coreSetup.ctx.FileService.RenameFile(eventCtx, renamedFile, "last-name"))

	contents["last-name"] = contents["first-name"]
	delete(contents, "first-name")

	launchBackupAndWait(t, backupSetup)

	// An intact restore file is reused, so the content is not needed from the core
	require.NoError(t, os.Remove(createCoreFile("same-content", fileContent).GetPortablePath().ToAbsolute()))

	assert.Empty(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks())

	// The history of the core is not part of the own history of the backup server
	ownActions, err := history.GetActionsPage(backupSetup.ctx, 100, 0, "")
	require.NoError(t, err)
	assert.Empty(t, ownActions)

	requireSameDocuments[history.FileAction](t, coreSetup, backupSetup, history.FileHistoryCollectionKey)

	// Verify that the files were copied to the backup server
	for filename, content := range contents {
		createdFile, err := backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, backupHomeDir.Child(filename, false))
		if assert.NoError(t, err) {
			assert.True(t, createdFile.Exists())

			copiedFileContent, err := createdFile.ReadAll()
			assert.NoError(t, err)
			assert.Equal(t, string(content), string(copiedFileContent))
		}
	}
}

// requireSameDocuments compares the documents of the core with those that the backup server has of it.
func requireSameDocuments[T any](t *testing.T, coreSetup, backupSetup setupResult, collection string) {
	t.Helper()

	col, err := db.GetCollection[*T](coreSetup.ctx, collection)
	require.NoError(t, err)

	cursor, err := col.Find(coreSetup.ctx, bson.M{}, options.Find().SetSort(bson.M{"_id": 1}))
	require.NoError(t, err)

	documents := []*T{}
	require.NoError(t, cursor.All(coreSetup.ctx, &documents))

	backup, err := db.GetBackup[T](backupSetup.ctx, collection, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)
	require.Equal(t, documents, backup)
}

func TestBackupDocuments(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	backupAndCompare := func() {
		t.Helper()

		launchBackupAndWait(t, backupSetup)
		requireSameDocuments[usermodel.User](t, coreSetup, backupSetup, usermodel.UserCollectionKey)
		requireSameDocuments[auth.Token](t, coreSetup, backupSetup, auth.TokenCollectionKey)
		requireSameDocuments[share.FileShare](t, coreSetup, backupSetup, share.ShareCollectionKey)
		requireSameDocuments[tag.Tag](t, coreSetup, backupSetup, tag.TagCollectionKey)
		requireSameDocuments[cover.Photo](t, coreSetup, backupSetup, cover.CoverPhotoCollectionKey)
		requireSameDocuments[media.Media](t, coreSetup, backupSetup, media.MediaCollectionKey)
		requireSameDocuments[featureflags.Bundle](t, coreSetup, backupSetup, featureflags.FeatureFlagCollectionKey)
	}

	user := &usermodel.User{Username: "coreadmin", Password: "FirstPass1", DisplayName: "Core Admin", Activated: true, UserPerms: usermodel.UserPermissionAdmin}
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, user))

	deletedUser := &usermodel.User{Username: "deleteduser", Password: "FirstPass1"}
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, deletedUser))

	deletedKey, err := auth.GenerateNewToken(coreSetup.ctx, "deleted", user.Username, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)

	// This account of the backup server has the same name as the user of the core
	account := &usermodel.User{Username: user.Username, Password: "LocalPass3", Activated: true, UserPerms: usermodel.UserPermissionBasic}
	require.NoError(t, usermodel.SaveUser(backupSetup.ctx, account))

	accounts, err := usermodel.GetAllUsers(backupSetup.ctx)
	require.NoError(t, err)

	// These do not fit into one request
	manyKeys := make([]any, 1500)
	for i := range manyKeys {
		manyKeys[i] = auth.Token{ID: primitive.NewObjectID(), Owner: user.Username, CreatedTime: time.UnixMilli(1), LastUsed: time.UnixMilli(1)}
	}

	coreKeys, err := db.GetCollection[auth.Token](coreSetup.ctx, auth.TokenCollectionKey)
	require.NoError(t, err)
	_, err = coreKeys.InsertMany(coreSetup.ctx, manyKeys)
	require.NoError(t, err)

	folderShare, err := share.NewFileShare(coreSetup.ctx, "folder", user, []*usermodel.User{deletedUser}, true, false, false)
	require.NoError(t, err)
	require.NoError(t, share.SaveFileShare(coreSetup.ctx, folderShare))

	folderTag, err := tag.CreateTag(coreSetup.ctx, "tag", "red", user.Username)
	require.NoError(t, err)

	_, err = cover.SetCoverPhoto(coreSetup.ctx, "folder", "liked")
	require.NoError(t, err)

	require.NoError(t, media.SaveMedia(coreSetup.ctx, &media.Media{ContentID: "liked", CreateDate: time.Now(), LikedBy: []string{user.Username}}))
	// Plain JSON has no dates after the year 9999
	require.NoError(t, media.SaveMedia(coreSetup.ctx, &media.Media{ContentID: "not-liked", CreateDate: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), LikedBy: []string{}}))
	require.NoError(t, featureflags.SaveFlags(coreSetup.ctx, featureflags.Bundle{EnableEmbed: true}))

	backupAndCompare()

	// The index refuses a second row for the same document of a core
	backupUsers, err := db.GetCollection[db.BackupRow[usermodel.User]](backupSetup.ctx, db.BackupCollectionKey(usermodel.UserCollectionKey))
	require.NoError(t, err)
	_, err = backupUsers.InsertOne(backupSetup.ctx, db.BackupRow[usermodel.User]{TowerID: coreSetup.ctx.LocalTowerID, ID: user.ID.Hex()})
	require.ErrorContains(t, err, "duplicate key")

	// A backup asks only for changed documents, so these rows do not come back
	_, err = backupUsers.DeleteMany(backupSetup.ctx, bson.M{})
	require.NoError(t, err)

	launchBackupAndWait(t, backupSetup)

	count, err := backupUsers.CountDocuments(backupSetup.ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)

	// Without a position it asks for all documents, and finds out what the core deleted
	require.NoError(t, auth.DeleteToken(coreSetup.ctx, deletedKey.ID))
	require.NoError(t, tower.SetBackupPosition(backupSetup.ctx, coreSetup.ctx.LocalTowerID, ""))
	backupAndCompare()

	require.NoError(t, user.UpdatePassword(coreSetup.ctx, "SecondPass2"))
	require.NoError(t, deletedUser.Delete(coreSetup.ctx))
	require.NoError(t, folderShare.SetPublic(coreSetup.ctx, false))
	require.NoError(t, tag.AddFilesToTag(coreSetup.ctx, folderTag.TagID, []string{"folder"}))
	require.NoError(t, cover.DeleteCoverByFolderID(coreSetup.ctx, "folder"))
	require.NoError(t, featureflags.SaveFlags(coreSetup.ctx, featureflags.Bundle{AllowRegistrations: true}))

	key, err := auth.GenerateNewToken(coreSetup.ctx, "key", user.Username, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)

	// A backup that cannot store the keys is interrupted, and the next one completes it
	setKeyValidator := func(validator bson.M) {
		command := bson.D{{Key: "collMod", Value: db.BackupCollectionKey(auth.TokenCollectionKey)}, {Key: "validator", Value: validator}}
		require.NoError(t, backupSetup.ctx.DB.RunCommand(backupSetup.ctx, command).Err())
	}

	setKeyValidator(bson.M{"row": nil})
	require.Error(t, launchBackup(t, backupSetup).ReadError())
	setKeyValidator(bson.M{})
	backupAndCompare()

	// The servers that the core knows are not among the ones of the backup server
	servers, err := db.GetBackup[tower.Instance](backupSetup.ctx, tower.TowerCollectionKey, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{coreSetup.ctx.LocalTowerID, backupSetup.ctx.LocalTowerID}, wlslices.Map(servers, func(s *tower.Instance) string { return s.TowerID }))

	remotes, err := tower.GetRemotes(backupSetup.ctx)
	require.NoError(t, err)
	assert.Len(t, remotes, 1)

	// The users of the core have no accounts on the backup server
	accountsAfter, err := usermodel.GetAllUsers(backupSetup.ctx)
	require.NoError(t, err)
	assert.Equal(t, accounts, accountsAfter)

	signIn(t, backupSetup.cnf, account.Username, "LocalPass3")

	_, resp, err := getAPIClientFromConfig(backupSetup.cnf, "").UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{Username: user.Username, Password: "SecondPass2"}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	keyString := base64.StdEncoding.EncodeToString(key.Token[:])

	_, _, err = getAPIClientFromConfig(backupSetup.cnf, keyString).UsersAPI.GetUser(t.Context()).Execute()
	require.Error(t, err)

	// The core gives its data only to its owner
	admin := getAPIClientFromConfig(coreSetup.cnf, keyString).TowersAPI

	_, resp, err = admin.GetBackupChanges(t.Context()).Collections([]string{usermodel.UserCollectionKey}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	_, resp, err = admin.GetBackupDocuments(t.Context()).Request(openapi.BackupDocumentsParams{Collection: usermodel.UserCollectionKey, Ids: []string{user.ID.Hex()}}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// It backs up all of its collections except these, and those for the documents of other cores
	leftOut := []string{session.CollectionKey, takeout.TakeoutCollectionKey, embedding.CollectionKey}

	collections, err := coreSetup.ctx.DB.ListCollectionNames(t.Context(), bson.M{})
	require.NoError(t, err)

	collections = slices.DeleteFunc(collections, func(name string) bool {
		return slices.Contains(leftOut, name) || strings.HasPrefix(name, db.BackupCollectionKey(""))
	})
	core := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI

	changes, _, err := core.GetBackupChanges(t.Context()).Collections(collections).Execute()
	require.NoError(t, err, "one of %v is not in a backup", collections)

	// It refuses other collections, also with a position from before the backup server knew them
	_, resp, err = core.GetBackupChanges(t.Context()).Position(changes.GetPosition()).Collections(append(collections, session.CollectionKey)).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// So the setup of a backup refuses the key of anybody else
	require.Error(t, tower_service.AttachToCore(backupSetup.ctx, tower.Instance{Address: coreSetup.address, OutgoingKey: keyString}))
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
	_, err = coreSetup.ctx.FileService.NewZip(coreSetup.ctx, "running.zip")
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

	// A backup looks only at files that changed, so a file that is lost on the backup server stays lost until the first backup after a start
	require.NoError(t, os.RemoveAll(backupFolder.ToAbsolute()))
	launchBackupAndWait(t, backupSetup)
	assert.NoFileExists(t, backupFolder.Child("test-file", false).ToAbsolute())

	backupSetup, err = startTestServer(t.Context(), t.Name(), backupSetup.cnf)
	require.NoError(t, err)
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

	beforeMove := time.Now()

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

	// Launch the backup task again on the backup server
	launchBackupAndWait(t, backupSetup)

	// The owner of the backup server sees the files that the core has, but not the ones from the past
	owner := signIn(t, backupSetup.cnf, "admin", "adminadmin1")
	_, _, err = owner.FilesAPI.GetFile(t.Context(), folder.ID()).Execute()
	require.NoError(t, err)

	requireNoPastView := func() {
		_, resp, err := owner.FolderAPI.GetFolder(t.Context(), folder.ID()).Timestamp(beforeMove.UnixMilli()).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	}

	requireNoPastView()

	// Verify that the backup server has the same files as the core server
	backupHomeDir := file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin")

	movedFiles, err := os.ReadDir(backupHomeDir.Child("test-folder", true).ToAbsolute())
	require.NoError(t, err)
	assert.Empty(t, movedFiles)

	checkFiles := func(server setupResult) {
		for filename, content := range map[string]string{
			"test-file":     "This is a new file with the same name.",
			"test-file (1)": string(fileContent),
			"unseen-file":   "This is an unseen file.",
		} {
			coreFile, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, newFolder.GetPortablePath().Child(filename, false))
			require.NoError(t, err)

			backupFile, err := server.ctx.FileService.GetFileByFilepath(server.ctx, backupHomeDir.Children("new-folder", filename).AsFile())
			if assert.NoError(t, err) {
				assert.Equal(t, coreFile.ID(), backupFile.ID())

				backupContent, err := backupFile.ReadAll()
				assert.NoError(t, err)
				assert.Equal(t, content, string(backupContent))
			}
		}
	}

	restart := func() setupResult {
		restarted, err := startTestServer(t.Context(), t.Name(), backupSetup.cnf)
		require.NoError(t, err)

		return restarted
	}

	checkFiles(backupSetup)
	checkFiles(restart())

	// A backup server of an older version has the history and the servers of the core in its own collections, and no position
	actions, err := history.GetActionsPage(coreSetup.ctx, 100, 0, "")
	require.NoError(t, err)
	require.NoError(t, history.SaveActions(backupSetup.ctx, actions))
	require.NoError(t, tower.SaveTower(backupSetup.ctx, &tower.Instance{TowerID: backupSetup.ctx.LocalTowerID, Name: "backup", Role: tower.RoleBackup}))
	require.NoError(t, tower.SetBackupPosition(backupSetup.ctx, coreSetup.ctx.LocalTowerID, ""))

	for _, collection := range []string{history.FileHistoryCollectionKey, tower.TowerCollectionKey} {
		require.NoError(t, backupSetup.ctx.DB.Collection(db.BackupCollectionKey(collection)).Drop(t.Context()))
	}

	requireNoPastView()

	filesOnDisk := func() map[string]time.Time {
		modified := map[string]time.Time{}

		require.NoError(t, filepath.WalkDir(backupSetup.cnf.DataPath, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}

			info, err := entry.Info()
			modified[path] = info.ModTime()

			return err
		}))

		return modified
	}

	before := filesOnDisk()

	// A look into the folders before the first backup changes neither its result nor the own history
	updated := restart()
	coreFolder, err := updated.ctx.FileService.GetFileByID(updated.ctx, coreSetup.ctx.GetTowerID())
	require.NoError(t, err)
	require.NoError(t, updated.ctx.FileService.RecursiveEnsureChildrenLoaded(updated.ctx, coreFolder))

	ownActions, err := history.GetActionsPage(updated.ctx, 100, 0, "")
	require.NoError(t, err)
	assert.Empty(t, ownActions)

	// This backup needs the history again, but none of the files
	assert.Empty(t, launchBackupAndWait(t, updated).GetChildTaskPool().GetTasks())
	assert.Equal(t, before, filesOnDisk())
	checkFiles(updated)
	checkFiles(restart())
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

	// It is not forgotten when nothing else changes
	assert.Error(t, launchBackup(t, backupSetup).ReadError())

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "renamed-file").AsFile())
	assert.ErrorIs(t, err, file.ErrFileNotFound)
	assert.False(t, renamedFile.Exists())

	_, err = backupSetup.ctx.FileService.GetFileByFilepath(backupSetup.ctx, file.BackupRootPath.Children(coreSetup.ctx.GetTowerID(), "admin", "new-file").AsFile())
	assert.NoError(t, err)
}

// getFileStates returns the content on disk, the ID and the content ID of everything below a folder, by its path in the folder.
func getFileStates(t *testing.T, folder *file.WeblensFileImpl) map[string][3]string {
	t.Helper()

	states := map[string][3]string{}
	root := filepath.Clean(folder.GetPortablePath().ToAbsolute())

	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		content := []byte("a folder")
		if err == nil && !entry.IsDir() {
			content, err = os.ReadFile(path)
		}

		states[strings.TrimPrefix(path, root)] = [3]string{string(content)}

		return err
	}))

	require.NoError(t, folder.RecursiveMap(func(f *file.WeblensFileImpl) error {
		path := strings.TrimPrefix(filepath.Clean(f.GetPortablePath().ToAbsolute()), root)
		states[path] = [3]string{states[path][0], f.ID(), f.GetContentID()}

		return nil
	}))

	// The folder itself has another ID on each server
	delete(states, "")

	return states
}

func TestBackupChangedFiles(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	ctx, files, coreID := coreSetup.ctx, coreSetup.ctx.FileService, coreSetup.ctx.LocalTowerID

	home, err := files.GetFileByFilepath(ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	backupFolder, err := backupSetup.ctx.FileService.GetFileByID(backupSetup.ctx, coreID)
	require.NoError(t, err)

	// All files have the same size
	create := func(parent *file.WeblensFileImpl, name string) *file.WeblensFileImpl {
		f, err := files.CreateFile(ctx, parent, name, []byte(primitive.NewObjectID().Hex()))
		require.NoError(t, err)

		return f
	}

	createFolder := func(name string) *file.WeblensFileImpl {
		folder, err := files.CreateFolder(ctx, home, name)
		require.NoError(t, err)

		return folder
	}

	rename := func(f *file.WeblensFileImpl, name string) { require.NoError(t, files.RenameFile(ctx, f, name)) }

	// After a backup of the changes, a backup that looks at all files has nothing to do
	backupAndCompare := func() map[string][3]string {
		t.Helper()
		launchBackupAndWait(t, backupSetup)

		states := getFileStates(t, backupFolder)

		require.NoError(t, tower.SetBackupPosition(backupSetup.ctx, coreID, ""))
		assert.Empty(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks())
		require.Equal(t, getFileStates(t, backupFolder), states)

		return states
	}

	backupAndCompareWithCore := func() {
		t.Helper()
		require.Equal(t, getFileStates(t, home.GetParent()), backupAndCompare())
	}

	one, two, moved, deleted, changed := create(home, "one"), create(home, "two"), create(home, "moved"), create(home, "deleted"), create(home, "changed")
	folder, deletedFolder, target := createFolder("folder"), createFolder("deleted-folder"), createFolder("target")
	create(folder, "in-folder")
	create(deletedFolder, "in-deleted-folder")
	backupAndCompareWithCore()

	beforeDelete := time.Now()

	// Two files swap their names
	rename(one, "swap")
	rename(two, "one")
	rename(one, "two")

	// New files take the paths of a deleted file and of a folder that moves
	rename(moved, "moved-once")
	require.NoError(t, files.DeleteFiles(ctx, deleted, deletedFolder))
	create(home, "deleted")
	require.NoError(t, files.MoveFiles(ctx, []*file.WeblensFileImpl{folder}, target))
	create(createFolder("folder"), "in-new-folder")

	_, err = changed.Write([]byte(primitive.NewObjectID().Hex()))
	require.NoError(t, err)
	changed.SetContentID("")
	_, err = file.GenerateContentID(ctx, changed)
	require.NoError(t, err)

	action := history.NewCreateAction(ctx, changed)
	require.NoError(t, history.SaveAction(ctx, &action))
	backupAndCompareWithCore()

	// A new file takes a path that is free since the last backup, and the deleted folder comes back
	create(home, "moved")
	require.NoError(t, files.RestoreFiles(ctx, []string{deletedFolder.ID()}, home, beforeDelete))
	backupAndCompareWithCore()

	// The next change of the moved file leaves the new file at its old path alone
	rename(moved, "moved-twice")
	require.NoError(t, files.DeleteFiles(ctx, folder))
	backupAndCompareWithCore()

	// A backup that stops before its files are done is repeated
	servers, err := db.GetCollection[bson.M](backupSetup.ctx, db.BackupCollectionKey(tower.TowerCollectionKey))
	require.NoError(t, err)
	_, err = servers.InsertOne(ctx, bson.M{"towerID": coreID, "id": "unreadable", "row": "not a server"})
	require.NoError(t, err)
	create(home, "created")
	require.Error(t, launchBackup(t, backupSetup).ReadError())

	_, err = servers.DeleteOne(ctx, bson.M{"id": "unreadable"})
	require.NoError(t, err)
	backupAndCompareWithCore()

	// Also if it stops as soon as it has the documents
	create(home, "created-too")

	_, err = tower_service.BackUpDocuments(backupSetup.ctx, coreID)
	require.NoError(t, err)
	backupAndCompareWithCore()

	// The core loses the content of a new file, which is at the path of a deleted one. The next backup copies it when it is back, or frees its path when it is deleted.
	for i, old := range []*file.WeblensFileImpl{one, two} {
		require.NoError(t, files.DeleteFiles(ctx, old))
		lost := create(home, old.Name())
		lostPath := lost.GetPortablePath().ToAbsolute()
		require.NoError(t, os.Rename(lostPath, lostPath+"-elsewhere"))
		launchBackupAndWait(t, backupSetup)
		require.NoError(t, os.Rename(lostPath+"-elsewhere", lostPath))

		if i == 1 {
			require.NoError(t, files.DeleteFiles(ctx, lost))
		}

		backupAndCompareWithCore()
	}

	// The history can have gaps: a folder moves without the file in it, and a new file is at the path of another one
	leftBehind := create(target, "left-behind")

	backupAndCompareWithCore()

	move := history.NewMoveAction(ctx, target.GetPortablePath(), home.GetPortablePath().Child("new-target", true), target)
	require.NoError(t, history.SaveAction(ctx, &move))
	assert.Equal(t, target.ID(), backupAndCompare()["/admin/new-target"][1])

	leftBehind.SetID("new-id")

	action = history.NewCreateAction(ctx, leftBehind)
	require.NoError(t, history.SaveAction(ctx, &action))
	assert.Equal(t, "new-id", backupAndCompare()["/admin/target/left-behind"][1])

	// A disk that ignores the case of names has one place for both files. The one that stays keeps it.
	for _, newAction := range []func(context.Context, *file.WeblensFileImpl) history.FileAction{history.NewCreateAction, history.NewDeleteAction} {
		action = newAction(ctx, leftBehind)
		action.FileID, action.Filepath = "similar", target.GetPortablePath().Child("LEFT-BEHIND", false)
		require.NoError(t, history.SaveAction(ctx, &action))
		launchBackupAndWait(t, backupSetup)
	}

	assert.NotEmpty(t, backupAndCompare()["/admin/target/left-behind"][0])
}

func TestInitializeBackupAfterReset(t *testing.T) {
	_, backupSetup := newCoreAndBackup(t)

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

	users, err := usermodel.GetAllUsers(restarted.ctx)
	require.NoError(t, err)

	owners := wlslices.Filter(users, (*usermodel.User).IsOwner)
	require.Len(t, owners, 1)
	assert.Equal(t, "newowner", owners[0].Username)
}
