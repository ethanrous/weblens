package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	backup_model "github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/cover"
	"github.com/ethanrous/weblens/models/featureflags"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// newBlankServer starts a server that is not set up. The servers of a test share the restore tree, so it gets a link to the backup of the core.
func newBlankServer(t *testing.T, coreSetup, backupSetup setupResult) setupResult {
	t.Helper()

	blank, err := setupTestServer(t.Context(), t.Name()+"-new", config.Provider{})
	require.NoError(t, err)
	require.NoError(t, os.Symlink(
		filepath.Join(backupSetup.cnf.DataPath, ".restore", coreSetup.ctx.LocalTowerID),
		filepath.Join(blank.cnf.DataPath, ".restore", coreSetup.ctx.LocalTowerID),
	))

	return blank
}

// startRestore returns the code that a blank server shows.
func startRestore(t *testing.T, blank setupResult) string {
	t.Helper()

	code, _, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.StartRestore(t.Context()).Execute()
	require.NoError(t, err)

	return code
}

// restoreCore makes a backup server restore a core, and returns the finished task.
func restoreCore(t *testing.T, coreSetup, backupSetup, target setupResult, code string) *task.Task {
	t.Helper()

	_, err := signIn(t, backupSetup.cnf, "admin", "adminadmin1").TowersAPI.RestoreCore(t.Context(), coreSetup.ctx.LocalTowerID).
		Request(openapi.RestoreCoreParams{Address: target.address, Code: code}).Execute()
	require.NoError(t, err)

	tasks := wlslices.Filter(backupSetup.ctx.TaskService.GetTasksByJobName(job.RestoreCoreTask), func(tsk *task.Task) bool {
		return tsk.GetMeta().(job.BackupMeta).RestoreTo.Address == target.address
	})
	require.Len(t, tasks, 1)
	tasks[0].Wait()

	return tasks[0]
}

// getDocuments returns all documents of a server that are in a backup, by collection.
func getDocuments(t *testing.T, server setupResult) map[string][]bson.M {
	t.Helper()

	documents := map[string][]bson.M{}

	for _, collection := range []string{
		usermodel.UserCollectionKey, auth.TokenCollectionKey, history.FileHistoryCollectionKey, share.ShareCollectionKey, tag.TagCollectionKey,
		cover.CoverPhotoCollectionKey, media.MediaCollectionKey, featureflags.FeatureFlagCollectionKey, tower.TowerCollectionKey,
	} {
		cursor, err := server.ctx.DB.Collection(collection).Find(t.Context(), bson.M{}, options.Find().SetSort(bson.M{"_id": 1}))
		require.NoError(t, err)

		found := []bson.M{}
		require.NoError(t, cursor.All(t.Context(), &found))
		require.NotEmpty(t, found, collection)

		documents[collection] = found
	}

	// These say when a backup was made, which the backup does not know yet
	for _, server := range documents[tower.TowerCollectionKey] {
		delete(server, "lastBackup")
		delete(server, "lastBackupSizeBytes")
	}

	return documents
}

// getFiles returns the ID, content ID and content of each file and folder of the users, by path.
func getFiles(t *testing.T, server setupResult) map[string][3]string {
	t.Helper()

	files := map[string][3]string{}
	users := filepath.Join(server.cnf.DataPath, "users")

	require.NoError(t, filepath.WalkDir(users, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == users {
			return err
		}

		relative, err := filepath.Rel(users, path)
		require.NoError(t, err)

		f, err := server.ctx.FileService.GetFileByFilepath(server.ctx, file.UsersRootPath.Child(relative, entry.IsDir()))
		require.NoError(t, err)

		content := []byte{}
		if !entry.IsDir() {
			content, err = os.ReadFile(path)
		}

		files[relative] = [3]string{f.ID(), f.GetContentID(), string(content)}

		return err
	}))

	return files
}

func TestRestoreCore(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	files := coreSetup.ctx.FileService

	alice := &usermodel.User{Username: "alice", Password: "AlicePass1", DisplayName: "Alice", Activated: true, UserPerms: usermodel.UserPermissionBasic}
	require.NoError(t, files.CreateUserHome(coreSetup.ctx, alice))
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, alice))

	home, err := files.GetFileByID(coreSetup.ctx, alice.HomeID)
	require.NoError(t, err)
	trash, err := files.GetFileByID(coreSetup.ctx, alice.TrashID)
	require.NoError(t, err)

	create := func(parent *file.WeblensFileImpl, name, content string) *file.WeblensFileImpl {
		f, err := files.CreateFile(coreSetup.ctx, parent, name, []byte(content))
		require.NoError(t, err)

		return f
	}

	folder, err := files.CreateFolder(coreSetup.ctx, home, "folder")
	require.NoError(t, err)
	inner, err := files.CreateFolder(coreSetup.ctx, folder, "inner (1) é")
	require.NoError(t, err)
	_, err = files.CreateFolder(coreSetup.ctx, inner, "empty")
	require.NoError(t, err)

	photo := create(inner, "photo.txt", "photo")
	create(home, "copy of photo.txt", "photo")
	create(home, "nothing", "")
	require.NoError(t, files.RenameFile(coreSetup.ctx, folder, "renamed folder"))
	require.NoError(t, files.MoveFiles(coreSetup.ctx, []*file.WeblensFileImpl{create(home, "trashed", "trashed")}, trash))

	deleted := create(home, "report", "first report")
	beforeDelete := time.Now()

	time.Sleep(2 * time.Millisecond)
	require.NoError(t, files.DeleteFiles(coreSetup.ctx, deleted))
	create(home, "report", "second report")

	lost := create(home, "lost", "lost content")
	damaged := create(home, "damaged", "damaged content")

	publicShare, err := share.NewFileShare(coreSetup.ctx, folder.ID(), alice, []*usermodel.User{}, true, false, false)
	require.NoError(t, err)
	require.NoError(t, share.SaveFileShare(coreSetup.ctx, publicShare))

	photoTag, err := tag.CreateTag(coreSetup.ctx, "tag", "red", alice.Username)
	require.NoError(t, err)
	require.NoError(t, tag.AddFilesToTag(coreSetup.ctx, photoTag.TagID, []string{photo.ID()}))

	_, err = cover.SetCoverPhoto(coreSetup.ctx, folder.ID(), photo.GetContentID())
	require.NoError(t, err)
	require.NoError(t, media.SaveMedia(coreSetup.ctx, &media.Media{ContentID: photo.GetContentID(), FileIDs: []string{photo.ID()}, Owner: alice.Username, LikedBy: []string{alice.Username}}))
	require.NoError(t, featureflags.SaveFlags(coreSetup.ctx, featureflags.Bundle{AllowRegistrations: false}))

	key, err := auth.GenerateNewToken(coreSetup.ctx, "key", alice.Username)
	require.NoError(t, err)

	// The lost server backed up this one, which gets the ID of each server that connects
	connectedIDs := make(chan string, 1)

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case connectedIDs <- r.Header.Get(tower_service.TowerIDHeader):
		default:
		}

		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()

	otherCore := tower.Instance{TowerID: "othercore", Name: "other", Role: tower.RoleCore, Address: other.URL, OutgoingKey: "key", BackupPosition: "position", LastBackup: 1}
	require.NoError(t, tower.SaveTower(coreSetup.ctx, &otherCore))

	launchBackupAndWait(t, backupSetup)
	require.NoError(t, os.Remove(file.RestoreDirPath.Children(coreSetup.ctx.LocalTowerID, lost.GetContentID()).AsFile().ToAbsolute()))
	require.NoError(t, os.WriteFile(file.RestoreDirPath.Children(coreSetup.ctx.LocalTowerID, damaged.GetContentID()).AsFile().ToAbsolute(), []byte("other"), 0o600))

	wantFiles, wantDocuments := getFiles(t, coreSetup), getDocuments(t, coreSetup)
	delete(wantFiles, "alice/lost")
	delete(wantFiles, "alice/damaged")

	blank := newBlankServer(t, coreSetup, backupSetup)
	blankID := blank.ctx.LocalTowerID
	code := startRestore(t, blank)

	restore := restoreCore(t, coreSetup, backupSetup, blank, code)
	require.NoError(t, restore.ReadError())
	assert.ElementsMatch(t, []string{"USERS:alice/lost", "USERS:alice/damaged"}, restore.GetResults()["missingFiles"])

	// It is the lost server now, and does not copy anything of the other core before a full comparison
	for _, server := range wantDocuments[tower.TowerCollectionKey] {
		if server["towerID"] == otherCore.TowerID {
			server["backupPosition"] = ""
		}
	}

	info, _, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.GetServerInfo(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, coreSetup.ctx.LocalTowerID, info.Id)
	assert.NotEqual(t, blankID, info.Id)
	assert.Equal(t, wantDocuments, getDocuments(t, blank))
	assert.Equal(t, wantFiles, getFiles(t, blank))

	assert.Equal(t, coreSetup.ctx.LocalTowerID, <-connectedIDs)

	backupRows, err := blank.ctx.DB.Collection(backup_model.CollectionKey(usermodel.UserCollectionKey)).CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	assert.Zero(t, backupRows)

	// Passwords, API keys, shares and past files work
	signIn(t, blank.cnf, alice.Username, "AlicePass1")
	client := getAPIClientFromConfig(blank.cnf, base64.StdEncoding.EncodeToString(key.Token[:]))

	_, _, err = client.FilesAPI.RestoreFiles(t.Context()).Request(openapi.RestoreFilesBody{
		FileIDs: []string{deleted.ID()}, NewParentID: &alice.HomeID, Timestamp: openapi.PtrInt64(beforeDelete.UnixMilli()),
	}).Execute()
	require.NoError(t, err)

	newest, err := history.GetActionsPage(blank.ctx, 1, 0)
	require.NoError(t, err)
	require.Len(t, newest, 1)
	assert.Equal(t, coreSetup.ctx.LocalTowerID, newest[0].TowerID)

	pastContent, err := os.ReadFile(filepath.Join(blank.cnf.DataPath, "users", "alice", "report (1)"))
	require.NoError(t, err)
	assert.Equal(t, "first report", string(pastContent))

	sharedFolder, _, err := getAPIClientFromConfig(blank.cnf, "").FolderAPI.GetFolder(t.Context(), folder.ID()).ShareID(publicShare.ID().Hex()).Execute()
	require.NoError(t, err)
	assert.Len(t, sharedFolder.Children, 1)

	// The backup server goes on with the restored one, and only asks for the content that both do not have
	awaitConnection(t, blank)

	launchBackupAndWait(t, backupSetup)

	copies := launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks()
	contentIDs := wlslices.Map(copies, func(c *task.Task) string { return c.GetMeta().(job.BackupCoreFileMeta).Content.ID })
	assert.ElementsMatch(t, []string{lost.GetContentID(), damaged.GetContentID()}, contentIDs)
	requireSameDocuments[history.FileAction](t, blank, backupSetup, history.FileHistoryCollectionKey)

	for _, server := range []setupResult{blank, backupSetup} {
		logs, err := os.ReadFile(server.cnf.LogPath)
		require.NoError(t, err)
		assert.False(t, strings.Contains(string(logs), code))
	}
}

// setValidator makes the database of a server refuse documents that do not match, until it is empty.
func setValidator(t *testing.T, server setupResult, collection string, validator bson.M) {
	t.Helper()

	command := bson.D{{Key: "collMod", Value: collection}, {Key: "validator", Value: validator}}
	require.NoError(t, server.ctx.DB.RunCommand(t.Context(), command).Err())
}

func TestRestoreInterrupted(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	home, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, home, "file", []byte("content"))
	require.NoError(t, err)
	launchBackupAndWait(t, backupSetup)

	wantFiles := getFiles(t, coreSetup)
	blank := newBlankServer(t, coreSetup, backupSetup)

	requireRole := func(server setupResult, role tower.Role) {
		t.Helper()

		info, _, err := getAPIClientFromConfig(server.cnf, "").TowersAPI.GetServerInfo(t.Context()).Execute()
		require.NoError(t, err)
		require.Equal(t, string(role), info.Role)
	}

	restart := func() {
		t.Helper()

		blank, err = startTestServer(t.Context(), t.Name(), blank.cnf)
		require.NoError(t, err)
	}

	getSent := func(restore *task.Task) int { return len(restore.GetChildTaskPool().GetTasks()) }

	// A server with files is not blank, neither at the start nor at the end
	newFile := filepath.Join(blank.cnf.DataPath, "users", "file")
	require.NoError(t, os.WriteFile(newFile, []byte("new"), 0o600))

	_, resp, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	require.NoError(t, os.Remove(newFile))

	code := startRestore(t, blank)

	require.NoError(t, os.WriteFile(newFile, []byte("new"), 0o600))

	restore := restoreCore(t, coreSetup, backupSetup, blank, code)
	require.ErrorContains(t, restore.ReadError(), "empty data folder")
	assert.Equal(t, 1, getSent(restore))
	requireRole(blank, tower.RoleRestore)
	require.NoError(t, os.Remove(newFile))

	// A restart ends the code, and the server can be set up or restored
	restart()
	requireRole(blank, tower.RoleUninitialized)
	require.ErrorContains(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError(), "does not wait for a restore")

	newCode := startRestore(t, blank)
	require.ErrorContains(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError(), "not the code of a restore")

	// The documents of an earlier restore stayed, but not all of them
	require.NoError(t, backup_model.Save(blank.ctx, usermodel.UserCollectionKey, "restore-earlier", []string{}, map[string]*usermodel.User{"earlier": {Username: "earlier"}}))
	require.NoError(t, backup_model.Save(blank.ctx, tower.TowerCollectionKey, "restore-earlier", []string{}, map[string]*tower.Instance{"earlier": {TowerID: "earlier", Name: "earlier", Role: tower.RoleFinishRestore, IsThisTower: true}}))

	// The last step does not end, so a restart completes it
	setValidator(t, blank, history.FileHistoryCollectionKey, bson.M{"never": true})
	restore = restoreCore(t, coreSetup, backupSetup, blank, newCode)
	require.ErrorContains(t, restore.ReadError(), "Restart it")
	assert.Zero(t, getSent(restore), "the contents are there from the first attempt")
	requireRole(blank, tower.RoleFinishRestore)
	require.ErrorContains(t, restoreCore(t, coreSetup, backupSetup, blank, newCode).ReadError(), "does not wait for a restore")

	_, resp, err = getAPIClientFromConfig(blank.cnf, "").UsersAPI.GetUser(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	setValidator(t, blank, history.FileHistoryCollectionKey, bson.M{})
	restart()
	requireRole(blank, tower.RoleCore)
	assert.Equal(t, wantFiles, getFiles(t, blank))

	users, err := usermodel.GetAllUsers(blank.ctx)
	require.NoError(t, err)
	assert.Len(t, users, 1)

	restore = restoreCore(t, coreSetup, backupSetup, blank, newCode)
	require.NoError(t, restore.ReadError())
	assert.Zero(t, getSent(restore))
	awaitConnection(t, blank)
}

func TestRestoreIsRefused(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	blank := newBlankServer(t, coreSetup, backupSetup)

	outside := getAPIClientFromConfig(blank.cnf, "")
	outside.GetConfig().AddDefaultHeader("X-Forwarded-For", "203.0.113.7")

	_, resp, err := outside.TowersAPI.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	callAll := func(server setupResult, code string, status int) {
		t.Helper()

		towers := getAPIClientFromConfig(server.cnf, code).TowersAPI
		_, contents, _ := towers.GetRestoreContents(t.Context()).Execute()
		documents, _ := towers.SaveRestoreDocuments(t.Context(), "attempt", usermodel.UserCollectionKey).Execute()
		content, _ := towers.SaveRestoreContent(t.Context(), "content").Execute()
		_, finish, _ := towers.FinishRestore(t.Context(), "attempt").Execute()

		for _, resp := range []*http.Response{contents, documents, content, finish} {
			assert.Equal(t, status, resp.StatusCode, resp.Request.URL.Path)
		}
	}

	callAll(blank, "", http.StatusUnauthorized)

	code := startRestore(t, blank)
	towers := getAPIClientFromConfig(blank.cnf, code).TowersAPI

	callAll(blank, "", http.StatusUnauthorized)
	callAll(blank, coreSetup.token, http.StatusUnauthorized)
	callAll(coreSetup, coreSetup.token, http.StatusUnauthorized)

	// Nobody gets another code, or sets up the server
	_, resp, err = towers.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	_, resp, err = towers.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{Name: "server", Username: "admin", Password: "adminadmin1"}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	otherVersion := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(wlstructs.TowerInfo{Role: string(tower.RoleRestore), BuildVersion: "other"}))
	}))
	defer otherVersion.Close()

	for reason, target := range map[string]setupResult{
		"no Weblens server": {address: "http://localhost:1"},
		"not an address":    {address: "localhost"},
		"does not wait":     backupSetup,
		"has the version":   {address: otherVersion.URL},
	} {
		require.ErrorContains(t, restoreCore(t, coreSetup, backupSetup, target, code).ReadError(), reason)
	}

	basic := &usermodel.User{Username: "basic", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}
	require.NoError(t, usermodel.SaveUser(backupSetup.ctx, basic))
	resp, err = signIn(t, backupSetup.cnf, "basic", "TestPass123").TowersAPI.RestoreCore(t.Context(), coreSetup.ctx.LocalTowerID).Request(openapi.RestoreCoreParams{Address: blank.address, Code: code}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// The data of the backup server stays in the collections of a backup and in the folders of the server
	resp, err = towers.SaveRestoreDocuments(t.Context(), "attempt", "sessions").Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// It cannot finish without all documents
	_, resp, err = towers.FinishRestore(t.Context(), "attempt").Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	users, err := usermodel.GetAllUsers(blank.ctx)
	require.NoError(t, err)
	assert.Empty(t, users)

	// The code is not valid in the last step
	require.NoError(t, tower.ChangeRole(blank.ctx, tower.RoleRestore, tower.RoleFinishRestore))
	callAll(blank, code, http.StatusUnauthorized)
	require.NoError(t, tower.ChangeRole(blank.ctx, tower.RoleFinishRestore, tower.RoleRestore))

	require.NoError(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError())
}
