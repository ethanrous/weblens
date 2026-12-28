package e2e_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	backup_model "github.com/ethanrous/weblens/models/backup"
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
	"github.com/ethanrous/weblens/modules/netwrk"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/services/jobs"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/gorilla/websocket"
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
	backupSetup, err := setupTestServer(t.Context(), t.Name()+"-backup", config.Provider{InitRole: string(tower.RoleCore)})
	require.NoError(t, err, "Failed to start backup test server")

	_, err = addCore(t, backupSetup, coreSetup.address, coreSetup.token)
	require.NoError(t, err)

	useFilesOf(t, coreSetup)
	awaitConnection(t, coreSetup)

	return coreSetup, backupSetup
}

// useFilesOf makes the files of the users those of the given server, because the servers of a test share one root folder.
func useFilesOf(t *testing.T, server setupResult) {
	t.Helper()
	require.NoError(t, wlfs.RegisterAbsolutePrefix(file.UsersTreeKey, filepath.Join(server.cnf.DataPath, "users")))
}

// awaitConnection waits until a core has a connection from a backup server.
func awaitConnection(t *testing.T, coreSetup setupResult) {
	t.Helper()
	require.Eventually(t, func() bool { return len(coreSetup.ctx.ClientService.GetAllClients()) != 0 }, 5*time.Second, 10*time.Millisecond)
}

// newOwnerKey returns an API key of the owner that the config of a test server creates.
func newOwnerKey(t *testing.T, server setupResult) string {
	t.Helper()

	key, _, err := signIn(t, server.cnf, "admin", "adminadmin1").APIKeysAPI.CreateAPIKey(t.Context()).Params(openapi.APIKeyParams{Name: "backup"}).Execute()
	require.NoError(t, err)

	return key.GetToken()
}

// addCore makes a server back up another one, and waits for the first backup.
func addCore(t *testing.T, backupSetup setupResult, address, key string) (*http.Response, error) {
	t.Helper()

	role := string(tower.RoleCore)
	owner := signIn(t, backupSetup.cnf, "admin", "adminadmin1")

	core, resp, err := owner.TowersAPI.CreateRemote(t.Context()).Request(openapi.NewServerParams{Role: &role, CoreAddress: &address, UsingKey: &key}).Execute()
	if err != nil {
		return resp, err
	}

	require.Eventually(t, func() bool {
		return slices.ContainsFunc(getRemotes(t, backupSetup), func(r openapi.TowerInfo) bool {
			return r.Id == core.Id && r.Role == role && r.LastBackup != 0
		})
	}, 5*time.Second, 10*time.Millisecond, "adding a core starts a backup")

	return resp, nil
}

// getRemotes returns the servers that the settings of a server show.
func getRemotes(t *testing.T, server setupResult) []openapi.TowerInfo {
	t.Helper()

	remotes, _, err := signIn(t, server.cnf, "admin", "adminadmin1").TowersAPI.GetRemotes(t.Context()).Execute()
	require.NoError(t, err)

	return remotes
}

func launchBackup(t *testing.T, backupSetup setupResult) *task.Task {
	t.Helper()

	remotes, err := tower.GetRemotes(backupSetup.ctx)
	require.NoError(t, err)

	core := slices.IndexFunc(remotes, func(r tower.Instance) bool { return r.IsCore() })
	require.NotEqual(t, -1, core)

	tsk, err := jobs.BackupOne(backupSetup.ctx, remotes[core])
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

	awaitEvent := func(conn *websocket.Conn, event websocket_mod.WsEvent) (msg websocket_mod.WsResponseInfo) {
		t.Helper()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

		for msg.EventTag != event {
			require.NoError(t, conn.ReadJSON(&msg))
			require.False(t, event == websocket_mod.ServerGoingDownEvent && strings.HasPrefix(string(msg.EventTag), "backup"))
		}

		return msg
	}

	// The owner of the core follows the backup too. An admin can neither follow it nor act as a backup server
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, &usermodel.User{Username: "coreadmin", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}))
	adminKey, _, err := signIn(t, coreSetup.cnf, "coreadmin", "TestPass123").APIKeysAPI.CreateAPIKey(t.Context()).Params(openapi.APIKeyParams{Name: "key"}).Execute()
	require.NoError(t, err)

	coreConn := openSocket(t, "localhost:"+coreSetup.cnf.Port, signIn(t, coreSetup.cnf, "admin", "adminadmin1"))
	adminClient := getAPIClientFromConfig(coreSetup.cnf, adminKey.GetToken())
	adminClient.GetConfig().AddDefaultHeader(tower_service.TowerIDHeader, backupSetup.ctx.GetTowerID())
	adminConn := openSocket(t, "localhost:"+coreSetup.cnf.Port, adminClient)
	require.NoError(t, adminConn.WriteJSON(websocket_mod.WsResponseInfo{EventTag: websocket_mod.BackupFailedEvent}))

	require.Error(t, launchBackup(t, backupSetup).ReadError())
	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content")

	assert.NotEmpty(t, awaitEvent(coreConn, websocket_mod.BackupFailedEvent).Content["error"])

	// The owner sees how the last backup ended, and follows the next ones without a subscription
	conn := openSocket(t, "localhost:"+backupSetup.cnf.Port, signIn(t, backupSetup.cnf, "admin", "adminadmin1"))
	awaitEvent(conn, websocket_mod.BackupFailedEvent)

	// The next backup copies only what is missing
	require.NoError(t, os.Remove(secondPath))
	require.NoError(t, os.WriteFile(secondPath, []byte("second content"), 0o600))
	assert.Len(t, launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks(), 1)
	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content", "second content")
	awaitEvent(conn, websocket_mod.BackupProgressEvent)
	awaitEvent(conn, websocket_mod.BackupCompleteEvent)

	assert.Equal(t, backupSetup.ctx.GetTowerID(), awaitEvent(coreConn, websocket_mod.BackupProgressEvent).Content["backupServerID"])

	complete := awaitEvent(coreConn, websocket_mod.BackupCompleteEvent)
	assert.EqualValues(t, len("second content"), complete.Content["totalBytesCopied"])
	assert.NotContains(t, complete.Content, "coreID")

	coreSetup.ctx.Notify(coreSetup.ctx, notify.NewSystemNotification(websocket_mod.ServerGoingDownEvent, nil))
	awaitEvent(adminConn, websocket_mod.ServerGoingDownEvent)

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

	// This file got its content on the disk, so only its last action has the content ID
	moved, _ := create("written-later", "fourth content")
	require.NoError(t, coreFiles.RenameFile(coreSetup.ctx, moved, "written-later-renamed"))
	_, err = coreSetup.ctx.DB.Collection(history.FileHistoryCollectionKey).UpdateOne(t.Context(), bson.M{"fileID": moved.ID(), "actionType": history.FileCreate}, bson.M{"$set": bson.M{"contentID": ""}})
	require.NoError(t, err)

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

	requireBackedUp(t, coreSetup, backupSetup, "first content", "deleted content", "second content", "old version", "third content", "fourth content")

	requireSameDocuments[history.FileAction](t, coreSetup, backupSetup, history.FileHistoryCollectionKey)

	// The state of a backup arrives every second until it ends, also while the core does not answer
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(stalled.Close)

	stalledCore := tower.Instance{TowerID: "stalled-core", Name: "stalled", Role: tower.RoleCore, Address: stalled.URL, OutgoingKey: coreSetup.token}
	require.NoError(t, tower.SaveTower(backupSetup.ctx, &stalledCore))
	conn = openSocket(t, "localhost:"+backupSetup.cnf.Port, signIn(t, backupSetup.cnf, "admin", "adminadmin1"))
	tsk, err := jobs.BackupOne(backupSetup.ctx, stalledCore)
	require.NoError(t, err)

	for range 2 {
		assert.Equal(t, stalledCore.TowerID, awaitEvent(conn, websocket_mod.BackupProgressEvent).Content["coreID"])
	}

	tsk.Cancel()
	assert.Equal(t, stalledCore.TowerID, awaitEvent(conn, websocket_mod.BackupFailedEvent).Content["coreID"])

	// The backup server does not log the password hash of a core user or the API key for the core
	coreOwner, err := usermodel.GetUserByUsername(coreSetup.ctx, "admin")
	require.NoError(t, err)

	logs, err := os.ReadFile(backupSetup.cnf.LogPath)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(logs), coreOwner.Password))
	assert.False(t, strings.Contains(string(logs), coreSetup.token))
}

func TestSaveContent(t *testing.T) {
	server, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore)})
	require.NoError(t, err)

	contentHash := sha256.New()
	_, _ = io.WriteString(contentHash, "first half, second half")
	contentID := file.HashToContentID(contentHash)

	errInterrupted := wlerrors.New("interrupted")

	// The contents of a core have a folder, and those of the server itself are next to it
	for _, coreID := range []string{"core", ""} {
		// These downloads run at the same time. One of them ends early, and one has other content.
		var started, done sync.WaitGroup

		for i, wantErr := range []error{nil, errInterrupted, file.ErrFileNotFound, nil, nil} {
			started.Add(1)
			done.Go(func() {
				err := tower_service.SaveContent(server.ctx, coreID, contentID, func(dest io.Writer) error {
					_, err := io.WriteString(dest, "first half, ")
					assert.NoError(t, err)

					started.Done()
					started.Wait()

					if errors.Is(wantErr, errInterrupted) {
						return wantErr
					} else if wantErr != nil {
						return nil
					}

					_, err = io.WriteString(dest, "second half")

					return err
				})
				assert.ErrorIs(t, err, wantErr, "download %d", i)
			})
		}

		done.Wait()

		folder := file.RestoreDirPath
		if coreID != "" {
			folder = folder.Child(coreID, true)
		}

		content, err := os.ReadFile(folder.Child(contentID, false).ToAbsolute())
		require.NoError(t, err)
		assert.Equal(t, "first half, second half", string(content))

		entries, err := os.ReadDir(folder.ToAbsolute())
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{contentID}, wlslices.Filter(wlslices.Map(entries, fs.DirEntry.Name), func(name string) bool { return name != "core" }))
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

	backupCol, err := db.GetCollection[backup_model.Row[*T]](backupSetup.ctx, backup_model.CollectionKey(collection))
	require.NoError(t, err)

	cursor, err = backupCol.Find(backupSetup.ctx, bson.M{}, options.Find().SetSort(bson.M{"id": 1}))
	require.NoError(t, err)

	rows := []backup_model.Row[*T]{}
	require.NoError(t, cursor.All(backupSetup.ctx, &rows))
	require.Equal(t, documents, wlslices.Map(rows, func(r backup_model.Row[*T]) *T { return r.Row }))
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
	backupUsers, err := db.GetCollection[backup_model.Row[usermodel.User]](backupSetup.ctx, backup_model.CollectionKey(usermodel.UserCollectionKey))
	require.NoError(t, err)
	_, err = backupUsers.InsertOne(backupSetup.ctx, backup_model.Row[usermodel.User]{TowerID: coreSetup.ctx.LocalTowerID, ID: user.ID.Hex()})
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

	// A backup that cannot store the new key is interrupted after the old ones are gone, and the next one completes it
	oldKeys := bson.A{}
	for _, oldKey := range manyKeys[:1000] {
		oldKeys = append(oldKeys, oldKey.(auth.Token).ID)
	}

	_, err = coreKeys.DeleteMany(coreSetup.ctx, bson.M{"_id": bson.M{"$in": oldKeys}})
	require.NoError(t, err)

	keyCollection := backup_model.CollectionKey(auth.TokenCollectionKey)
	setValidator(t, backupSetup, keyCollection, bson.M{"row.nickname": bson.M{"$ne": "key"}})
	require.Error(t, launchBackup(t, backupSetup).ReadError())

	keysLeft, err := backup_model.GetIDs(backupSetup.ctx, auth.TokenCollectionKey, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)
	assert.NotContains(t, keysLeft, manyKeys[0].(auth.Token).ID.Hex())
	assert.NotContains(t, keysLeft, manyKeys[999].(auth.Token).ID.Hex())
	assert.Contains(t, keysLeft, manyKeys[1000].(auth.Token).ID.Hex())

	setValidator(t, backupSetup, keyCollection, bson.M{})
	backupAndCompare()

	// The core knows itself and the backup server
	servers, err := backup_model.GetIDs(backupSetup.ctx, tower.TowerCollectionKey, coreSetup.ctx.LocalTowerID)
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

	_, resp, err = getAPIClientFromConfig(backupSetup.cnf, keyString).UsersAPI.GetUser(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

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
		return slices.Contains(leftOut, name) || strings.HasPrefix(name, backup_model.CollectionKey(""))
	})
	core := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token).TowersAPI

	_, _, err = core.GetBackupChanges(t.Context()).Collections(collections).Execute()
	require.NoError(t, err, "one of %v is not in a backup", collections)

	_, resp, err = core.GetBackupChanges(t.Context()).Collections(append(collections, session.CollectionKey)).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// requireOwnHistory checks that the history of a server has no actions of a core.
func requireOwnHistory(t *testing.T, server setupResult) {
	t.Helper()

	actions, err := history.GetActionsPage(server.ctx, 100, 0)
	require.NoError(t, err)
	require.NotEmpty(t, actions)

	for _, action := range actions {
		require.Equal(t, server.ctx.LocalTowerID, action.TowerID)
	}
}

func TestServersBackUpEachOther(t *testing.T) {
	first, second := newCoreAndBackup(t)

	_, err := addCore(t, first, second.address, newOwnerKey(t, second))
	require.NoError(t, err)
	awaitConnection(t, second)

	users := map[string]setupResult{"alice": first, "bob": second}
	contents := map[string][]string{}
	autoActivate := true

	for username, server := range users {
		useFilesOf(t, server)

		_, err := signIn(t, server.cnf, "admin", "adminadmin1").UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
			Username: username, Password: "TestPass123", FullName: username, AutoActivate: &autoActivate,
		}).Execute()
		require.NoError(t, err)
	}

	for round := range 2 {
		for username, server := range users {
			useFilesOf(t, server)

			home, err := server.ctx.FileService.GetFileByFilepath(server.ctx, file.UsersRootPath.Child(username, true))
			require.NoError(t, err)

			created, err := server.ctx.FileService.CreateFile(server.ctx, home, fmt.Sprintf("%s-%d", username, round), fmt.Appendf(nil, "%s %d", username, round))
			require.NoError(t, err)

			contents[username] = append(contents[username], created.GetContentID())
		}

		for username, core := range users {
			backup := first
			if username == "alice" {
				backup = second
			}

			useFilesOf(t, core)
			launchBackupAndWait(t, backup)

			stored, err := os.ReadDir(file.RestoreDirPath.Child(core.ctx.LocalTowerID, true).ToAbsolute())
			require.NoError(t, err)
			assert.ElementsMatch(t, contents[username], wlslices.Map(stored, fs.DirEntry.Name))

			requireSameDocuments[usermodel.User](t, core, backup, usermodel.UserCollectionKey)
			requireSameDocuments[history.FileAction](t, core, backup, history.FileHistoryCollectionKey)
		}
	}

	for username, server := range users {
		// A backup in one direction is not one in the other
		remotes := getRemotes(t, server)
		require.Len(t, remotes, 2)
		assert.NotEqual(t, remotes[0].Role, remotes[1].Role)
		assert.NotZero(t, remotes[0].LastBackup)
		assert.NotZero(t, remotes[1].LastBackup)
		assert.NotEqual(t, remotes[0].LastBackup, remotes[1].LastBackup)
		assert.True(t, remotes[0].Online && remotes[1].Online)

		accounts, err := usermodel.GetAllUsers(server.ctx)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"admin", username}, wlslices.Map(accounts, func(u *usermodel.User) string { return u.Username }))

		requireOwnHistory(t, server)

		found, _, err := signIn(t, server.cnf, "admin", "adminadmin1").FilesAPI.SearchFiles(t.Context()).Search("-0").BaseFolderID(file.UsersTreeKey).Recursive(true).Execute()
		require.NoError(t, err)
		assert.Len(t, found, 1)
	}

	// Each server can ask the other one for a backup, and not only back it up
	useFilesOf(t, first)

	asked := time.Now().UnixMilli()
	_, err = signIn(t, first.cnf, "admin", "adminadmin1").TowersAPI.LaunchBackup(t.Context(), second.ctx.LocalTowerID).Role(string(tower.RoleBackup)).Execute()
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(getRemotes(t, first), func(r openapi.TowerInfo) bool { return r.Role == string(tower.RoleBackup) && r.LastBackup >= asked })
	}, 5*time.Second, 10*time.Millisecond)

	// The end of the backups in one direction does not end the others
	_, err = signIn(t, first.cnf, "admin", "adminadmin1").TowersAPI.DeleteRemote(t.Context(), second.ctx.LocalTowerID).Role(string(tower.RoleCore)).Execute()
	require.NoError(t, err)
	useFilesOf(t, first)
	launchBackupAndWait(t, second)
	assert.Len(t, getRemotes(t, first), 1)
}

// An older version has a role of its own for a backup server, no home folder for its owner, and data of the core in its own collections.
func TestUpdateOldBackupServer(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	homePath := file.UsersRootPath.Child("admin", true)

	home, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, homePath)
	require.NoError(t, err)
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, home, "file", []byte("content"))
	require.NoError(t, err)
	launchBackupAndWait(t, backupSetup)

	setField := func(collection string, filter, fields bson.M) {
		_, err := backupSetup.ctx.DB.Collection(collection).UpdateMany(t.Context(), filter, bson.M{"$set": fields})
		require.NoError(t, err)
	}
	setField(tower.TowerCollectionKey, bson.M{"isThisTower": true}, bson.M{"towerRole": tower.RoleBackup})
	setField(usermodel.UserCollectionKey, bson.M{}, bson.M{"homeID": "", "trashID": ""})
	require.NoError(t, backupSetup.ctx.DB.Collection(history.FileHistoryCollectionKey).Drop(t.Context()))
	require.NoError(t, os.RemoveAll(filepath.Join(backupSetup.cnf.DataPath, "users")))

	require.NoError(t, tower.SaveTower(backupSetup.ctx, &tower.Instance{TowerID: backupSetup.ctx.LocalTowerID, Name: "copy from the core", Role: tower.RoleBackup}))
	require.NoError(t, history.SaveAction(backupSetup.ctx, &history.FileAction{
		ActionType: history.FileCreate, Filepath: homePath, FileID: home.ID(), Timestamp: time.Now(), TowerID: coreSetup.ctx.LocalTowerID,
	}))

	cnf := backupSetup.cnf
	cnf.InitRole = ""

	requireOwnHome := func() (setupResult, string) {
		t.Helper()

		updated, err := startTestServer(t.Context(), t.Name(), cnf)
		require.NoError(t, err)

		owner := signIn(t, updated.cnf, "admin", "adminadmin1")

		info, _, err := owner.TowersAPI.GetServerInfo(t.Context()).Execute()
		require.NoError(t, err)
		assert.Equal(t, string(tower.RoleCore), info.Role)

		user, _, err := owner.UsersAPI.GetUser(t.Context()).Execute()
		require.NoError(t, err)
		assert.NotEqual(t, home.ID(), user.GetHomeID())

		_, _, err = owner.FolderAPI.GetFolder(t.Context(), user.GetHomeID()).Execute()
		require.NoError(t, err)

		return updated, user.GetHomeID()
	}

	updated, homeID := requireOwnHome()
	requireOwnHistory(t, updated)

	remotes := getRemotes(t, updated)
	require.Len(t, remotes, 1)
	assert.Equal(t, coreSetup.ctx.LocalTowerID, remotes[0].Id)

	useFilesOf(t, coreSetup)
	assert.Empty(t, launchBackupAndWait(t, updated).GetChildTaskPool().GetTasks())

	// The history of a removed core still belongs to it
	_, err = signIn(t, updated.cnf, "admin", "adminadmin1").TowersAPI.DeleteRemote(t.Context(), remotes[0].Id).Execute()
	require.NoError(t, err)

	restarted, sameHomeID := requireOwnHome()
	assert.Equal(t, homeID, sameHomeID)
	requireOwnHistory(t, restarted)
	assert.Empty(t, getRemotes(t, restarted))
}

// newSlowProxy returns the address of a proxy to a server, which holds back new websockets while gate is locked, and the number of its open websockets.
func newSlowProxy(t *testing.T, server setupResult, gate *sync.RWMutex) (address string, open *atomic.Int32) {
	t.Helper()

	target, err := url.Parse(server.address)
	require.NoError(t, err)

	open = &atomic.Int32{}
	forward := httputil.NewSingleHostReverseProxy(target)

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/ws" {
			gate.RLock()
			gate.RUnlock() //nolint:staticcheck

			open.Add(1)
			defer open.Add(-1)
		}

		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	return proxy.URL, open
}

func TestAddAndRemoveCore(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	coreID := coreSetup.ctx.LocalTowerID

	uninitialized, err := setupTestServer(t.Context(), t.Name())
	require.NoError(t, err)
	useFilesOf(t, coreSetup)

	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, &usermodel.User{Username: "coreadmin", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}))
	adminKey, _, err := signIn(t, coreSetup.cnf, "coreadmin", "TestPass123").APIKeysAPI.CreateAPIKey(t.Context()).Params(openapi.APIKeyParams{Name: "admin"}).Execute()
	require.NoError(t, err)

	for name, core := range map[string]struct{ address, key, reason string }{
		"no address":           {"", coreSetup.token, "not an address"},
		"no protocol":          {strings.TrimPrefix(coreSetup.address, "http://"), coreSetup.token, "not an address"},
		"no server":            {"http://localhost:1", coreSetup.token, "no Weblens server"},
		"malformed key":        {coreSetup.address, "wrong", "API key"},
		"unknown key":          {coreSetup.address, newOwnerKey(t, backupSetup), "API key"},
		"key of another admin": {coreSetup.address, adminKey.GetToken(), "API key"},
		"itself":               {backupSetup.address, newOwnerKey(t, backupSetup), "itself"},
		"not set up":           {uninitialized.address, coreSetup.token, "not set up"},
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := addCore(t, backupSetup, core.address, core.key)
			require.Error(t, err)
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
			assert.ErrorContains(t, netwrk.ReadError(backupSetup.ctx, resp, err), core.reason)
			assert.Len(t, getRemotes(t, backupSetup), 1)
		})
	}

	gate := sync.RWMutex{}
	slowAddress, open := newSlowProxy(t, coreSetup, &gate)

	// The core gets a new key while the backup server runs, and again while it still connects. One connection is left
	gate.Lock()

	newKey := newOwnerKey(t, coreSetup)
	for _, key := range []string{coreSetup.token, newKey, newKey} {
		_, err = addCore(t, backupSetup, slowAddress, key)
		require.NoError(t, err)
	}

	gate.Unlock()
	time.Sleep(1500 * time.Millisecond)
	assert.EqualValues(t, 1, open.Load())

	keys, err := auth.GetTokensByUser(coreSetup.ctx, "admin")
	require.NoError(t, err)

	isNewKey := func(k *auth.Token) bool { return base64.StdEncoding.EncodeToString(k.Token[:]) == newKey }
	newKeyID := keys[slices.IndexFunc(keys, isNewKey)].ID.Hex()

	require.Eventually(t, func() bool {
		clients := coreSetup.ctx.ClientService.GetAllClients()

		return len(clients) == 1 && clients[0].Login.CredentialID == newKeyID
	}, 5*time.Second, 10*time.Millisecond)

	core := getAPIClientFromConfig(coreSetup.cnf, newKey).TowersAPI
	_, err = core.LaunchBackup(t.Context(), backupSetup.ctx.LocalTowerID).Execute()
	require.NoError(t, err)
	require.Eventually(t, func() bool { return getRemotes(t, coreSetup)[0].LastBackup != 0 }, 5*time.Second, 50*time.Millisecond)

	// Only the owner starts backups and removes a server
	require.NoError(t, usermodel.SaveUser(backupSetup.ctx, &usermodel.User{Username: "otheradmin", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}))
	otherAdmin := signIn(t, backupSetup.cnf, "otheradmin", "TestPass123").TowersAPI

	resp, err := otherAdmin.LaunchBackup(t.Context(), coreID).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp, err = otherAdmin.DeleteRemote(t.Context(), coreID).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// The core is removed while the backup server connects. An older version saved it twice when it was added again
	duplicate, err := tower.GetRemote(backupSetup.ctx, coreID, tower.RoleCore)
	require.NoError(t, err)

	duplicate.DbID = primitive.NewObjectID()
	_, err = backupSetup.ctx.DB.Collection(tower.TowerCollectionKey).InsertOne(t.Context(), duplicate)
	require.NoError(t, err)

	gate.Lock()

	_, err = addCore(t, backupSetup, slowAddress, newKey)
	require.NoError(t, err)

	owner := signIn(t, backupSetup.cnf, "admin", "adminadmin1").TowersAPI
	_, err = owner.DeleteRemote(t.Context(), coreID).Execute()
	require.NoError(t, err)
	assert.Empty(t, getRemotes(t, backupSetup))

	gate.Unlock()

	// The backup server does not connect again, and keeps its copy
	time.Sleep(1500 * time.Millisecond)
	assert.Zero(t, open.Load())
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())

	resp, err = owner.LaunchBackup(t.Context(), coreID).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	users, err := backup_model.GetIDs(backupSetup.ctx, usermodel.UserCollectionKey, coreID)
	require.NoError(t, err)
	assert.Len(t, users, 2)
}

func TestBackupAfterReset(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	require.NoError(t, tower_service.ResetTower(backupSetup.ctx))

	_, _, err := getAPIClientFromConfig(backupSetup.cnf, "").TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
		Name:     "backup",
		Username: "newowner",
		Password: "adminadmin1",
	}).Execute()
	require.NoError(t, err)

	owner := signIn(t, backupSetup.cnf, "newowner", "adminadmin1").TowersAPI

	remotes, _, err := owner.GetRemotes(t.Context()).Execute()
	require.NoError(t, err)
	assert.Empty(t, remotes)

	role := string(tower.RoleCore)
	_, _, err = owner.CreateRemote(t.Context()).Request(openapi.NewServerParams{Role: &role, CoreAddress: &coreSetup.address, UsingKey: &coreSetup.token}).Execute()
	require.NoError(t, err)

	launchBackupAndWait(t, backupSetup)

	// It is still the same server for the core
	assert.Len(t, getRemotes(t, coreSetup), 1)
}
