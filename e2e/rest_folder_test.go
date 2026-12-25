package e2e_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScanFolder(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()
	require.NotEmpty(t, homeID)

	// Scan the home folder
	taskInfo, resp, err := client.FolderAPI.ScanFolder(t.Context(), homeID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotEmpty(t, taskInfo.GetTaskID())

	coreSetup.ctx.TaskService.GetTask(taskInfo.GetTaskID()).Wait()

	// A client hears nothing about the files of a scan after its cancel
	home, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, homeID)
	require.NoError(t, err)

	folder, err := coreSetup.ctx.FileService.CreateFolder(coreSetup.ctx, home, "canceled-scan")
	require.NoError(t, err)

	photo, err := coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, folder, "photo.jpg", []byte("photo"))
	require.NoError(t, err)
	photo.SetContentID("photo")

	started, reported := make(chan struct{}), make(chan struct{})

	coreSetup.ctx.TaskService.RegisterJob(job.IndexFileTask, func(tsk *task.Task) {
		tsk.SetCleanup(func(*task.Task) { close(reported) })
		close(started)

		<-tsk.Ctx.Done()
		tsk.Fail(tsk.Ctx.Err())
	})

	conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", http.Header{
		"Authorization": {"Bearer " + coreSetup.token},
	})
	require.NoError(t, err)

	defer conn.Close() //nolint:errcheck

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))

	var events []websocket_mod.WsEvent

	awaitEvent := func(want websocket_mod.WsEvent) (msg websocket_mod.WsResponseInfo) {
		for msg.EventTag != want {
			require.NoError(t, conn.ReadJSON(&msg), "no %s event", want)

			events = append(events, msg.EventTag)
		}

		return msg
	}

	require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
		Action: websocket_mod.ScanDirectory, Content: websocket_mod.WsData{"folderID": folder.ID()},
	}))

	scanID := awaitEvent(websocket_mod.TaskCreatedEvent).SubscribeKey

	<-started
	require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
		Action: websocket_mod.CancelTask, Content: websocket_mod.WsData{"taskID": scanID},
	}))
	awaitEvent(websocket_mod.TaskCanceledEvent)

	<-reported
	coreSetup.ctx.Notify(coreSetup.ctx, notify.NewSystemNotification(websocket_mod.ServerGoingDownEvent, nil))
	awaitEvent(websocket_mod.ServerGoingDownEvent)

	assert.NotContains(t, fmt.Sprint(events), "fileScan")
}

func TestGetFolderHistory(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()
	require.NotEmpty(t, homeID)

	// Get folder history - returns action history for the folder
	history, resp, err := client.FolderAPI.GetFolderHistory(t.Context(), homeID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	// History array should be non-nil (may have entries from folder creation)
	assert.NotNil(t, history)

	// Two files with the same content share one media
	fileIDs := []string{
		uploadTextFile(t, coreSetup, client, homeID, "original.txt", "shared content"),
		uploadTextFile(t, coreSetup, client, homeID, "copy.txt", "shared content"),
	}

	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "folder",
	}).Execute()
	require.NoError(t, err)

	for _, id := range []string{fileIDs[0], folder.GetId()} {
		createAction, err := history_model.GetLastActionByFileIDBefore(coreSetup.ctx, id, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "admin", createAction.Doer)
	}

	file, _, err := client.FilesAPI.GetFile(t.Context(), fileIDs[0]).Execute()
	require.NoError(t, err)

	err = media_model.SaveMedia(coreSetup.ctx, &media_model.Media{
		ContentID:  file.GetContentID(),
		Owner:      "admin",
		MimeType:   "image/jpeg",
		FileIDs:    fileIDs,
		CreateDate: time.Unix(1000, 0),
	})
	require.NoError(t, err)

	beforeDelete := time.Now().UnixMilli()

	_, err = client.FilesAPI.MoveFiles(t.Context()).Request(openapi.MoveFilesParams{
		FileIDs:     fileIDs,
		NewParentID: openapi.PtrString(userInfo.GetTrashID()),
	}).Execute()
	require.NoError(t, err)

	_, err = client.FilesAPI.DeleteFiles(t.Context()).Request(openapi.FilesListParams{FileIDs: fileIDs}).Execute()
	require.NoError(t, err)

	// A past view has the media of files deleted since, once per media
	pastHome, _, err := client.FolderAPI.GetFolder(t.Context(), homeID).Timestamp(beforeDelete).Execute()
	require.NoError(t, err)
	require.Len(t, pastHome.GetMedias(), 1)
	assert.Equal(t, file.GetContentID(), pastHome.GetMedias()[0].GetContentID())
}

// TestSetFolderCover_RejectsForeignMedia verifies that a user with edit
// permission on their own folder cannot set its cover to a contentID whose
// only backing files belong to another user. Previously this leaked the
// media's owner, FileIDs, and Location through the response notification.
func TestSetFolderCover_RejectsForeignMedia(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	adminFolder, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(),
		NewFolderName:  "admin-private",
	}).Execute()
	require.NoError(t, err)

	fileID, victimContentID := uploadTestImage(t, coreSetup, adminClient, adminFolder.GetId())

	syntheticMedia := &media_model.Media{
		ContentID:  media_model.ContentID(victimContentID),
		Owner:      "admin",
		MimeType:   "image/jpeg",
		FileIDs:    []string{fileID},
		Width:      1920,
		Height:     1080,
		PageCount:  1,
		CreateDate: time.Unix(1000, 0),
		Enabled:    true,
	}
	err = media_model.SaveMedia(coreSetup.ctx, syntheticMedia)
	require.NoError(t, err)

	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "coverthief",
		Password:     "TestPass123",
		FullName:     "Cover Thief",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	attackerToken, err := auth.GenerateNewToken(coreSetup.ctx, "coverthief-token", "coverthief", coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)

	attackerClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(attackerToken.Token[:]))

	attackerUser, _, err := attackerClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	attackerFolder, _, err := attackerClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: attackerUser.GetHomeID(),
		NewFolderName:  "attacker-folder",
	}).Execute()
	require.NoError(t, err)

	resp, err := attackerClient.FolderAPI.SetFolderCover(t.Context(), attackerFolder.GetId()).
		ContentID(victimContentID).
		Execute()
	assert.Error(t, err, "attacker must not be allowed to set cover to a media they cannot view")
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}
