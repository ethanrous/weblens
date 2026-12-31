package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/cover"
	"github.com/ethanrous/weblens/models/featureflags"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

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
	inner, err := files.CreateFolder(coreSetup.ctx, folder, `inner (1) \ é`)
	require.NoError(t, err)
	_, err = files.CreateFolder(coreSetup.ctx, inner, "empty")
	require.NoError(t, err)

	photo := create(inner, "photo.txt", "photo")
	create(home, `copy\of photo.txt`, "photo")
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

	// A file on the disk has replaced a folder
	require.NoError(t, os.WriteFile(home.GetPortablePath().Child("replaced", false).ToAbsolute(), []byte("photo"), 0o600))

	// An upload that did not end, a path that leads out of the folder, and a file of a core that an older version of this tower backed up
	for name, action := range map[string]history.FileAction{
		"unfinished":     {TowerID: coreSetup.ctx.LocalTowerID, Size: 1},
		"../../outside":  {TowerID: coreSetup.ctx.LocalTowerID, ContentID: photo.GetContentID()},
		"foreign":        {TowerID: "othercore", ContentID: photo.GetContentID()},
		"replaced":       {TowerID: coreSetup.ctx.LocalTowerID, ContentID: photo.GetContentID()},
		"replaced/":      {TowerID: coreSetup.ctx.LocalTowerID},
		"replaced/child": {TowerID: coreSetup.ctx.LocalTowerID, ContentID: "replaced-content"},
	} {
		path := home.GetPortablePath().Child(strings.TrimSuffix(name, "/"), strings.HasSuffix(name, "/"))
		action.ActionType, action.FileID, action.Filepath, action.Timestamp = history.FileCreate, name, path, time.Now()
		require.NoError(t, history.SaveAction(coreSetup.ctx, &action))
	}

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

	// The lost tower backed up this one, which gets the ID of the first tower that connects, and of the first one that makes a backup
	requesterIDs := map[string]chan string{"/api/v1/ws": make(chan string, 1), "/api/v1/tower/backup/changes": make(chan string, 1)}

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requesterIDs[r.URL.Path] <- r.Header.Get(tower_service.TowerIDHeader):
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

	blank := newBlankTower(t, coreSetup, backupSetup)
	blankID := blank.ctx.LocalTowerID
	code := startRestore(t, blank)

	setupPage := openSetupPage(t, blank)
	conn := openSocket(t, "localhost:"+backupSetup.cnf.Port, signIn(t, backupSetup.cnf, "admin", "adminadmin1"))
	require.NoError(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError())

	// The backups go on after the restore
	for _, event := range []websocket_mod.WsEvent{websocket_mod.RestoreProgressEvent, websocket_mod.RestoreCompleteEvent, websocket_mod.BackupCompleteEvent} {
		msg := awaitEvent(t, conn, event)
		assert.Equal(t, coreSetup.ctx.LocalTowerID, msg.Content["coreID"])

		if event == websocket_mod.RestoreCompleteEvent {
			assert.ElementsMatch(t, []string{"USERS:alice/lost", "USERS:alice/damaged", "USERS:alice/unfinished", "USERS:alice/replaced/child", file.UsersRootPath.Child("alice", true).Child("../../outside", false).String()}, msg.Content["missingFiles"])
		}
	}

	// The setup page follows the restore too, until its connection ends
	awaitEvent(t, setupPage, websocket_mod.RestoreProgressEvent)
	requireClosed(t, setupPage)

	// It is the lost tower now, and does not copy anything of the other core before a full comparison
	for _, document := range wantDocuments[tower.TowerCollectionKey] {
		if document["towerID"] == otherCore.TowerID {
			document["backupPosition"] = ""
		}
	}

	info, _, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.GetServerInfo(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, coreSetup.ctx.LocalTowerID, info.Id)
	assert.NotEqual(t, blankID, info.Id)
	assert.Equal(t, wantDocuments, getDocuments(t, blank))
	assert.Equal(t, wantFiles, getFiles(t, blank))

	for path, ids := range requesterIDs {
		assert.Equal(t, coreSetup.ctx.LocalTowerID, <-ids, path)
	}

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

	// The backup tower goes on with the restored one, and only asks for the content that both do not have
	awaitConnection(t, blank)

	copies := launchBackupAndWait(t, backupSetup).GetChildTaskPool().GetTasks()
	contentIDs := wlslices.Map(copies, func(c *task.Task) string { return c.GetMeta().(job.BackupCoreFileMeta).Content.ID })
	assert.ElementsMatch(t, []string{lost.GetContentID(), damaged.GetContentID(), "replaced-content"}, contentIDs)
	requireSameDocuments[history.FileAction](t, blank, backupSetup, history.FileHistoryCollectionKey)

	for _, setup := range []setupResult{blank, backupSetup} {
		logs, err := os.ReadFile(setup.cnf.LogPath)
		require.NoError(t, err)
		assert.False(t, strings.Contains(string(logs), code))
	}
}

// bodyTransport is a transport that sends this body.
type bodyTransport struct{ io.Reader }

func (b bodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Body, req.ContentLength = io.NopCloser(b), -1

	return http.DefaultTransport.RoundTrip(req)
}

func TestRestoreInterrupted(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)

	home, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, home, "file", []byte("content"))
	require.NoError(t, err)
	require.NoError(t, tower.SaveTower(coreSetup.ctx, &tower.Instance{TowerID: "othercore", Name: "other", Role: tower.RoleCore, Address: "http://localhost:1", OutgoingKey: "key"}))
	launchBackupAndWait(t, backupSetup)

	wantFiles := getFiles(t, coreSetup)
	blank := newBlankTower(t, coreSetup, backupSetup)

	requireRole := func(role tower.Role) {
		t.Helper()

		info, _, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.GetServerInfo(t.Context()).Execute()
		require.NoError(t, err)
		require.Equal(t, string(role), info.Role)
	}

	restart := func() {
		t.Helper()

		blank, err = startTestServer(t.Context(), t.Name(), blank.cnf)
		require.NoError(t, err)
	}

	// A tower with files is not blank
	newFile := filepath.Join(blank.cnf.DataPath, "users", "file")
	require.NoError(t, os.WriteFile(newFile, []byte("new"), 0o600))

	_, resp, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	require.NoError(t, os.Remove(newFile))

	// A restart without any documents ends the code, and the tower can be set up or restored
	code := startRestore(t, blank)

	restart()
	requireRole(tower.RoleUninitialized)
	require.Error(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError())

	newCode := startRestore(t, blank)
	require.Error(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError())

	// The sender stops after documents of an older backup, while another one waits
	documents := []byte{}

	for collection, document := range map[string]any{
		usermodel.UserCollectionKey: usermodel.User{Username: "stale", UserPerms: usermodel.UserPermissionOwner, Activated: true},
		tower.TowerCollectionKey:    tower.Instance{TowerID: "stale", Name: "stale", Role: tower.RoleCore, IsThisTower: true},
	} {
		chunk, err := bson.MarshalExtJSON(bson.M{"collection": collection, "documents": bson.M{"000000000000000000000000": document}}, true, false)
		require.NoError(t, err)

		documents = append(documents, chunk...)
	}

	body, sender := io.Pipe()

	var requests sync.WaitGroup

	requests.Go(func() {
		_, err := sendDocuments(t, blank, newCode, body)
		assert.ErrorContains(t, err, "interrupted")
	})

	_, err = sender.Write(documents)
	require.NoError(t, err)

	getUsers := func() []string {
		users, err := usermodel.GetAllUsers(blank.ctx)
		require.NoError(t, err)

		return wlslices.Map(users, func(u *usermodel.User) string { return u.Username })
	}

	require.Eventually(t, func() bool { return slices.Equal(getUsers(), []string{"stale"}) }, 5*time.Second, 10*time.Millisecond)

	requests.Go(func() {
		resp, err := sendDocuments(t, blank, newCode, strings.NewReader(""))
		assert.Error(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	assert.Never(t, func() bool { return len(getUsers()) == 0 }, 100*time.Millisecond, 10*time.Millisecond)

	require.NoError(t, sender.CloseWithError(wlerrors.New("interrupted")))
	requests.Wait()
	requireRole(tower.RoleRestore)
	assert.Empty(t, getUsers())

	// The last write fails, and the documents and files that are there stay unused after a restart
	setValidator(t, blank, tower.TowerCollectionKey, bson.M{"$nor": bson.A{bson.M{"isThisTower": true, "towerRole": tower.RoleCore}}})

	setupPage := openSetupPage(t, blank)
	require.Error(t, restoreCore(t, coreSetup, backupSetup, blank, newCode).ReadError())
	assert.NotEmpty(t, awaitEvent(t, setupPage, websocket_mod.RestoreFailedEvent).Content["error"])
	assert.Equal(t, false, awaitEvent(t, setupPage, websocket_mod.RemoteConnectionChangedEvent).Content["online"])
	setValidator(t, blank, tower.TowerCollectionKey, bson.M{})
	restart()
	requireRole(tower.RoleRestore)
	assert.Equal(t, []string{"admin"}, getUsers())
	assert.Empty(t, blank.ctx.TaskService.GetTasksByJobName(job.BackupTask))

	_, resp, err = signIn(t, blank.cnf, "admin", "adminadmin1").UsersAPI.GetUser(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// The code is still valid, and the contents are there. Another request that waited changes nothing
	body, sender = io.Pipe()

	requests.Go(func() { _, _ = sendDocuments(t, blank, newCode, body) })

	_, err = sender.Write(documents)
	require.NoError(t, err)

	requests.Go(func() {
		time.Sleep(200 * time.Millisecond)

		waiting, stopWaiting := io.Pipe()

		requests.Go(func() { _, _ = sendDocuments(t, blank, newCode, waiting) })
		time.Sleep(50 * time.Millisecond)
		assert.NoError(t, sender.CloseWithError(wlerrors.New("interrupted")))
		assert.NoError(t, stopWaiting.Close())
	})

	restore := restoreCore(t, coreSetup, backupSetup, blank, newCode)

	requests.Wait()
	require.NoError(t, restore.ReadError())
	assert.Equal(t, []string{}, restore.GetResults()["missingFiles"])
	assert.Empty(t, restore.GetChildTaskPool().GetTasks())
	requireRole(tower.RoleCore)
	assert.Equal(t, []string{"admin"}, getUsers())
	assert.Equal(t, wantFiles, getFiles(t, blank))

	// If the answer was lost, the backup tower only adds the core again
	restore = restoreCore(t, coreSetup, backupSetup, blank, newCode)
	require.NoError(t, restore.ReadError())
	assert.Nil(t, restore.GetChildTaskPool())
	assert.Nil(t, restore.GetResults()["missingFiles"])
	awaitConnection(t, blank)
}

func TestRestoreIsRefused(t *testing.T) {
	coreSetup, backupSetup := newCoreAndBackup(t)
	blank := newBlankTower(t, coreSetup, backupSetup)

	outside := getAPIClientFromConfig(blank.cnf, "")
	outside.GetConfig().AddDefaultHeader("X-Forwarded-For", "203.0.113.7")

	_, resp, err := outside.TowersAPI.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	callAll := func(setup setupResult, code string, status int) {
		t.Helper()

		towers := getAPIClientFromConfig(setup.cnf, code).TowersAPI
		_, contents, _ := towers.GetRestoreContents(t.Context()).Execute()
		content, _ := towers.SaveRestoreContent(t.Context(), "content").Execute()
		_, documents, _ := towers.SaveRestoreDocuments(t.Context()).Execute()

		for _, resp := range []*http.Response{contents, content, documents} {
			assert.Equal(t, status, resp.StatusCode, resp.Request.URL.Path)
		}
	}

	// Without a login, a websocket only connects to a tower that waits for a restore
	dialAll := func(setup setupResult, code string, isWaiting bool) {
		t.Helper()

		for _, call := range []struct {
			token, address string
			status         int
		}{
			{"", "127.0.0.1", http.StatusSwitchingProtocols},
			{"", "203.0.113.7", http.StatusForbidden},
			{"Bearer " + code, "127.0.0.1", http.StatusSwitchingProtocols},
			{"Bearer " + code, "203.0.113.7", http.StatusSwitchingProtocols},
			{"Bearer wrong", "127.0.0.1", http.StatusUnauthorized},
		} {
			header := http.Header{"X-Forwarded-For": {call.address}}
			if call.token != "" {
				header.Set("Authorization", call.token)
			}

			if !isWaiting {
				call.status = http.StatusUnauthorized
			}

			_, resp, _ := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+setup.cnf.Port+"/api/v1/ws", header)
			assert.Equal(t, call.status, resp.StatusCode, "%s from %s", call.token, call.address)
		}
	}

	callAll(blank, "", http.StatusUnauthorized)
	dialAll(blank, "code", false)

	code := startRestore(t, blank)
	dialAll(blank, code, true)
	dialAll(coreSetup, code, false)
	towers := getAPIClientFromConfig(blank.cnf, code).TowersAPI

	callAll(blank, "", http.StatusUnauthorized)
	callAll(blank, coreSetup.token, http.StatusUnauthorized)
	callAll(coreSetup, coreSetup.token, http.StatusUnauthorized)

	// Nobody gets another code, or sets up the tower
	_, resp, err = towers.StartRestore(t.Context()).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	_, resp, err = towers.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{Name: "tower", Username: "admin", Password: "adminadmin1"}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	otherVersion := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(wlstructs.TowerInfo{Role: string(tower.RoleRestore), BuildVersion: "other"}))
	}))
	defer otherVersion.Close()

	for _, target := range []setupResult{backupSetup, {address: otherVersion.URL}} {
		require.Error(t, restoreCore(t, coreSetup, backupSetup, target, code).ReadError())
	}

	basic := &usermodel.User{Username: "basic", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}
	require.NoError(t, usermodel.SaveUser(backupSetup.ctx, basic))
	resp, err = signIn(t, backupSetup.cnf, "basic", "TestPass123").TowersAPI.RestoreCore(t.Context(), coreSetup.ctx.LocalTowerID).Request(openapi.RestoreCoreParams{Address: blank.address, Code: code}).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// The backup tower can only send collections of a backup, and needs the tower itself
	for _, body := range []string{`{"collection": "sessions", "documents": {"session": {}}}`, `{"collection": "users"`, `{"collection": "towers", "documents": {}}`} {
		resp, err = sendDocuments(t, blank, code, strings.NewReader(body))
		require.Error(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	}

	require.ErrorIs(t, blank.ctx.DB.Collection(session.CollectionKey).FindOne(t.Context(), bson.M{"_id": "session"}).Err(), mongo.ErrNoDocuments)

	// It can only send a content under its own ID
	resp, err = towers.SaveRestoreContent(t.Context(), "content").Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	require.NoError(t, restoreCore(t, coreSetup, backupSetup, blank, code).ReadError())
	dialAll(blank, code, false)
}

// newBlankTower starts a tower that is not set up. The towers of a test share the restore tree, so it gets a link to the backup of the core.
func newBlankTower(t *testing.T, coreSetup, backupSetup setupResult) setupResult {
	t.Helper()

	blank, err := setupTestServer(t.Context(), t.Name()+"-new", config.Provider{DoAutomaticBackup: true, BackupInterval: 50 * time.Millisecond})
	require.NoError(t, err)
	require.NoError(t, os.Symlink(
		filepath.Join(backupSetup.cnf.DataPath, ".restore", coreSetup.ctx.LocalTowerID),
		filepath.Join(blank.cnf.DataPath, ".restore", coreSetup.ctx.LocalTowerID),
	))

	return blank
}

// startRestore returns the code that a blank tower shows.
func startRestore(t *testing.T, blank setupResult) string {
	t.Helper()

	code, _, err := getAPIClientFromConfig(blank.cnf, "").TowersAPI.StartRestore(t.Context()).Execute()
	require.NoError(t, err)

	return code
}

// openSetupPage opens the websocket of the setup page of a tower.
func openSetupPage(t *testing.T, setup setupResult) *websocket.Conn {
	t.Helper()

	return openSocket(t, "localhost:"+setup.cnf.Port, getAPIClientFromConfig(setup.cnf, ""))
}

// requireClosed reads the events that are left, until the tower closes the connection.
func requireClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	var err error
	for err == nil {
		_, _, err = conn.ReadMessage()
	}

	require.False(t, os.IsTimeout(err), "the connection is still open")
}

// restoreCore makes a backup tower restore a core, and returns the finished task.
func restoreCore(t *testing.T, coreSetup, backupSetup, target setupResult, code string) *task.Task {
	t.Helper()

	_, err := signIn(t, backupSetup.cnf, "admin", "adminadmin1").TowersAPI.RestoreCore(t.Context(), coreSetup.ctx.LocalTowerID).
		Request(openapi.RestoreCoreParams{Address: target.address, Code: code}).Execute()
	require.NoError(t, err)

	tasks := wlslices.Filter(backupSetup.ctx.TaskService.GetTasksByJobName(job.RestoreCoreTask), func(tsk *task.Task) bool {
		return tsk.GetMeta().(job.RestoreCoreMeta).Target.Address == target.address
	})
	require.Len(t, tasks, 1)
	tasks[0].Wait()

	return tasks[0]
}

// getDocuments returns all documents of a tower that are in a backup, by collection.
func getDocuments(t *testing.T, setup setupResult) map[string][]bson.M {
	t.Helper()

	documents := map[string][]bson.M{}

	for _, collection := range []string{
		usermodel.UserCollectionKey, auth.TokenCollectionKey, history.FileHistoryCollectionKey, share.ShareCollectionKey, tag.TagCollectionKey,
		cover.CoverPhotoCollectionKey, media.MediaCollectionKey, featureflags.FeatureFlagCollectionKey, tower.TowerCollectionKey,
	} {
		cursor, err := setup.ctx.DB.Collection(collection).Find(t.Context(), bson.M{}, options.Find().SetSort(bson.M{"_id": 1}))
		require.NoError(t, err)

		found := []bson.M{}
		require.NoError(t, cursor.All(t.Context(), &found))
		require.NotEmpty(t, found, collection)

		documents[collection] = found
	}

	// These say when a backup was made, which the backup does not know yet
	for _, document := range documents[tower.TowerCollectionKey] {
		delete(document, "lastBackup")
		delete(document, "lastBackupSizeBytes")
	}

	return documents
}

// getFiles returns the ID, content ID and content of each file and folder of the users, by path.
func getFiles(t *testing.T, setup setupResult) map[string][3]string {
	t.Helper()

	files := map[string][3]string{}
	users := filepath.Join(setup.cnf.DataPath, "users")

	require.NoError(t, filepath.WalkDir(users, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == users {
			return err
		}

		relative, err := filepath.Rel(users, path)
		require.NoError(t, err)

		f, err := setup.ctx.FileService.GetFileByFilepath(setup.ctx, file.UsersRootPath.Child(relative, entry.IsDir()))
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

// setValidator makes the database of a tower refuse documents that do not match, until it is empty.
func setValidator(t *testing.T, setup setupResult, collection string, validator bson.M) {
	t.Helper()

	command := bson.D{{Key: "collMod", Value: collection}, {Key: "validator", Value: validator}}
	require.NoError(t, setup.ctx.DB.RunCommand(t.Context(), command).Err())
}

// sendDocuments sends the body of the last request of a restore.
func sendDocuments(t *testing.T, setup setupResult, code string, body io.Reader) (*http.Response, error) {
	t.Helper()

	client := getAPIClientFromConfig(setup.cnf, code)
	client.GetConfig().HTTPClient = &http.Client{Transport: bodyTransport{body}}
	_, resp, err := client.TowersAPI.SaveRestoreDocuments(t.Context()).Execute()

	return resp, err
}
