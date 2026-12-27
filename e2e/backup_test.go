package e2e_test

import (
	"crypto/sha256"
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
	"github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/takeout"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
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

// requireBackedUp checks that the disk of the backup server has these contents of the core and nothing else, each one with its content ID as name.
func requireBackedUp(t *testing.T, coreSetup, backupSetup setupResult, contents ...string) {
	t.Helper()

	restoreDir := file.RestoreDirPath.Child(coreSetup.ctx.GetTowerID(), true)
	stored := []string{}

	require.NoError(t, filepath.WalkDir(backupSetup.cnf.DataPath, func(path string, entry fs.DirEntry, err error) error {
		// The core runs in the same process, so its deleted files are in the root of the restore tree
		if err != nil || entry.IsDir() || filepath.Dir(path)+"/" == file.RestoreDirPath.ToAbsolute() {
			return err
		}

		content, err := os.ReadFile(path)
		stored = append(stored, string(content))

		hash := sha256.New()
		hash.Write(content)
		assert.Equal(t, restoreDir.Child(file.HashToContentID(hash), false).ToAbsolute(), path)

		return err
	}))
	require.ElementsMatch(t, contents, stored)
}

func TestBackupFiles(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	coreFiles := coreSetup.ctx.FileService

	homeDir, err := coreFiles.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	create := func(name, content string) (*file.WeblensFileImpl, string) {
		f, err := coreFiles.CreateFile(coreSetup.ctx, homeDir, name, []byte(content))
		require.NoError(t, err)

		return f, f.GetPortablePath().ToAbsolute()
	}

	first, _ := create("first", "first content")
	create("copy-of-first", "first content")
	create("empty", "")

	// The core only has the content of this file, before it has a backup
	deleted, _ := create("deleted", "deleted content")
	require.NoError(t, coreFiles.DeleteFiles(coreSetup.ctx, deleted))

	// The core cannot read this file
	second, secondPath := create("second", "second content")
	require.NoError(t, os.Remove(secondPath))
	require.NoError(t, os.Symlink(secondPath, secondPath))

	require.Error(t, launchBackup(t, backupSetup).ReadError())
	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content")

	// The next backup copies only what is missing
	require.NoError(t, os.Remove(secondPath))
	require.NoError(t, os.WriteFile(secondPath, []byte("second content"), 0o600))
	assert.Len(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks(), 1)
	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content", "second content")

	remotes, _, err := signIn(t, backupSetup.cnf, "admin", "adminadmin1").TowersAPI.GetRemotes(t.Context()).Execute()
	require.NoError(t, err)
	require.Len(t, remotes, 1)
	assert.EqualValues(t, len("first content")+len("deleted content")+len("second content"), remotes[0].BackupSize)

	// Files with a new name or folder have the same content
	folder, err := coreFiles.CreateFolder(coreSetup.ctx, homeDir, "folder")
	require.NoError(t, err)
	require.NoError(t, coreFiles.RenameFile(coreSetup.ctx, first, "renamed"))
	require.NoError(t, coreFiles.MoveFiles(coreSetup.ctx, []*file.WeblensFileImpl{second}, folder))
	assert.Empty(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks())

	// Content that is lost or incomplete on the backup server is copied again, also of a deleted file
	require.NoError(t, coreFiles.DeleteFiles(coreSetup.ctx, second))
	require.NoError(t, os.Remove(file.RestoreDirPath.Children(coreSetup.ctx.GetTowerID(), first.GetContentID()).AsFile().ToAbsolute()))
	require.NoError(t, os.Truncate(file.RestoreDirPath.Children(coreSetup.ctx.GetTowerID(), second.GetContentID()).AsFile().ToAbsolute(), 1))
	launchBackupAndWait(t, backupSetup)
	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content", "second content")

	// These files changed on the disk of the core, so it no longer has what is in its history
	edited, editedPath := create("edited", "old version")
	create("copy-of-edited", "old version")
	require.NoError(t, os.WriteFile(editedPath, []byte("new version"), 0o600))
	require.NoError(t, coreFiles.DeleteFiles(coreSetup.ctx, edited))

	_, lostCopyPath := create("lost-copy", "third content")
	create("third", "third content")
	require.NoError(t, os.Remove(lostCopyPath))

	// The core was a backup server before, and has the history of a file of another core
	require.NoError(t, history.SaveAction(coreSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate,
		Filepath:   homeDir.GetPortablePath().Child("foreign", false),
		FileID:     "foreign-file",
		ContentID:  "foreign-content",
		Timestamp:  time.Now(),
		TowerID:    "other-core",
	}))

	// The core starts this backup, and knows when it is complete
	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI
	started := time.Now().UnixMilli()

	_, err = client.LaunchBackup(t.Context(), backupSetup.ctx.GetTowerID()).Execute()
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		core, _, coreErr := client.GetServerInfo(t.Context()).Execute()
		remotes, _, remotesErr := client.GetRemotes(t.Context()).Execute()

		return coreErr == nil && remotesErr == nil && core.LastBackup >= started && remotes[0].LastBackup >= started
	}, 5*time.Second, 10*time.Millisecond)

	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content", "second content", "old version", "third content")

	requireSameDocuments[history.FileAction](t, coreSetup, backupSetup, history.FileHistoryCollectionKey)

	// The backup server does not log the password hash of a core user or the API key for the core
	coreOwner, err := usermodel.GetUserByUsername(coreSetup.ctx, "admin")
	require.NoError(t, err)

	logs, err := os.ReadFile(backupSetup.cnf.LogPath)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(logs), coreOwner.Password))
	assert.False(t, strings.Contains(string(logs), coreSetup.token))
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

	backupCol, err := db.GetCollection[db.BackupRow[*T]](backupSetup.ctx, db.BackupCollectionKey(collection))
	require.NoError(t, err)

	cursor, err = backupCol.Find(backupSetup.ctx, bson.M{}, options.Find().SetSort(bson.M{"id": 1}))
	require.NoError(t, err)

	rows := []db.BackupRow[*T]{}
	require.NoError(t, cursor.All(backupSetup.ctx, &rows))
	require.Equal(t, documents, wlslices.Map(rows, func(r db.BackupRow[*T]) *T { return r.Row }))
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

	deletedKey, err := auth.GenerateNewToken(coreSetup.ctx, "deleted", user.Username)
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

	// Another version of the backup server asks for all documents, and finds out what the core deleted
	require.NoError(t, auth.DeleteToken(coreSetup.ctx, deletedKey.ID))
	t.Setenv("WEBLENS_BUILD_VERSION", "next version")
	backupAndCompare()

	require.NoError(t, user.UpdatePassword(coreSetup.ctx, "SecondPass2"))
	require.NoError(t, deletedUser.Delete(coreSetup.ctx))
	require.NoError(t, folderShare.SetPublic(coreSetup.ctx, false))
	require.NoError(t, tag.AddFilesToTag(coreSetup.ctx, folderTag.TagID, []string{"folder"}))
	require.NoError(t, cover.DeleteCoverByFolderID(coreSetup.ctx, "folder"))
	require.NoError(t, featureflags.SaveFlags(coreSetup.ctx, featureflags.Bundle{AllowRegistrations: true}))

	key, err := auth.GenerateNewToken(coreSetup.ctx, "key", user.Username)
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

	// The core knows itself and the backup server
	servers, err := db.GetBackupIDs(backupSetup.ctx, tower.TowerCollectionKey, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)
	assert.Len(t, servers, 2)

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

	_, resp, err = admin.GetBackupContent(t.Context(), "content").Execute()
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

	_, _, err = core.GetBackupChanges(t.Context()).Collections(collections).Execute()
	require.NoError(t, err, "one of %v is not in a backup", collections)

	_, resp, err = core.GetBackupChanges(t.Context()).Collections(append(collections, session.CollectionKey)).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// So the setup of a backup refuses the key of anybody else
	require.Error(t, tower_service.AttachToCore(backupSetup.ctx, tower.Instance{Address: coreSetup.address, OutgoingKey: keyString}))
}

func TestInitializeBackupAfterReset(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	// A restarted server finds its role in the database, not in the config
	cnf := backupSetup.cnf
	cnf.InitRole, cnf.CoreToken = "", ""

	restarted, err := startTestServer(t.Context(), t.Name(), cnf)
	require.NoError(t, err)

	require.NoError(t, tower_service.ResetTower(restarted.ctx))

	// The core has a new API key
	require.NoError(t, auth.DeleteAllTokens(coreSetup.ctx))
	key, err := auth.GenerateNewToken(coreSetup.ctx, "new", "admin")
	require.NoError(t, err)

	coreKey := base64.StdEncoding.EncodeToString(key.Token[:])

	_, _, err = getAPIClientFromConfig(restarted.cnf, "").TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
		Name:     "backup",
		Role:     string(tower.RoleBackup),
		Username: "newowner",
		Password: "adminadmin1",
		CoreKey:  &coreKey,
	}).Execute()
	require.NoError(t, err)

	users, err := usermodel.GetAllUsers(restarted.ctx)
	require.NoError(t, err)

	owners := wlslices.Filter(users, (*usermodel.User).IsOwner)
	require.Len(t, owners, 1)
	assert.Equal(t, "newowner", owners[0].Username)

	launchBackupAndWait(t, restarted)

	// The core can be added again
	role := string(tower.RoleCore)
	_, _, err = signIn(t, restarted.cnf, "newowner", "adminadmin1").TowersAPI.CreateRemote(t.Context()).Request(openapi.NewServerParams{Role: &role, CoreAddress: &coreSetup.address, UsingKey: &coreKey}).Execute()
	require.NoError(t, err)

	for _, server := range []setupResult{coreSetup, restarted} {
		remotes, err := tower.GetRemotes(server.ctx)
		require.NoError(t, err)

		ids := wlslices.Map(remotes, func(r tower.Instance) string { return r.TowerID })
		assert.Len(t, set.New(ids...), len(ids), "no server is there twice")
	}
}
