package e2e_test

import (
	"archive/zip"
	"encoding/base64"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestZipDownload_CascadesSourceFilePermissions verifies that downloading a
// cached zip re-validates the requester's access to every underlying source
// file. Revoking a share's download permission must invalidate previously
// generated zips.
func TestZipDownload_CascadesSourceFilePermissions(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err)

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username: "zipper", Password: "TestPass123", FullName: "Zipper", AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	zipperToken, err := auth.GenerateNewToken(coreSetup.ctx, "zipper-token", "zipper")
	require.NoError(t, err)

	zipperClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(zipperToken.Token[:]))

	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)
	folder, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(), NewFolderName: "zip-cascade-folder",
	}).Execute()
	require.NoError(t, err)

	sourceID := uploadTextFile(t, coreSetup, adminClient, folder.GetId(), "a.txt", "alpha")

	subfolder, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: folder.GetId(), NewFolderName: "unloaded",
	}).Execute()
	require.NoError(t, err)

	unloaded, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, subfolder.GetId())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(unloaded.GetPortablePath().Child("c.txt", false).ToAbsolute(), []byte("gamma"), 0o600))

	share, _, err := adminClient.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()), Users: []string{"zipper"},
	}).Execute()
	require.NoError(t, err)

	shareID := share.GetShareID()

	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "zipper").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(true),
	}).Execute()
	require.NoError(t, err)

	takeoutParams := openapi.FilesListParams{FileIDs: []string{folder.GetId()}}
	createTakeout := zipperClient.FilesAPI.CreateTakeout(t.Context()).ShareID(shareID).Request(takeoutParams)

	zipsDir, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file_model.ZipsDirPath)
	require.NoError(t, err)

	// runTakeout requests the takeout, waits for its zip task to end with the wanted status, and returns the task ID.
	runTakeout := func(want task.ExitStatus) string {
		info, _, err := createTakeout.Execute()
		require.NoError(t, err)

		tsk := coreSetup.ctx.TaskService.GetTask(info.GetTaskID())
		tsk.Wait()

		_, status := tsk.Status()
		require.Equal(t, want, status)

		if want == task.TaskError {
			// The task deletes its incomplete zip after Wait returns.
			require.Eventually(t, func() bool {
				return len(zipsDir.GetChildren()) == 0
			}, 5*time.Second, 10*time.Millisecond, "a zip that failed must not stay available")
		}

		return tsk.ID()
	}

	// The generated client has no websocket support
	conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", http.Header{
		"Authorization": {"Bearer " + base64.StdEncoding.EncodeToString(zipperToken.Token[:])},
	})
	require.NoError(t, err)

	defer conn.Close() //nolint:errcheck

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))

	awaitEvent := func(want websocket_mod.WsEvent) {
		for event := websocket_mod.WsEvent(""); event != want; {
			var msg websocket_mod.WsResponseInfo
			require.NoError(t, conn.ReadJSON(&msg), "no %s event", want)

			event = msg.EventTag
		}
	}

	source, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, sourceID)
	require.NoError(t, err)

	sourcePath := source.GetPortablePath().ToAbsolute()
	require.NoError(t, os.Chmod(sourcePath, 0))

	taskID := runTakeout(task.TaskError)
	subscribe := websocket_mod.WsResponseInfo{Action: websocket_mod.ActionSubscribe, BroadcastType: websocket_mod.TaskSubscribe, SubscribeKey: taskID}

	// The next zip has the same task ID, but it can belong to other users. So a subscription ends with its task.
	awaitEnd := func(want websocket_mod.WsEvent) {
		awaitEvent(want)
		require.Eventually(t, func() bool {
			return len(coreSetup.ctx.ClientService.GetSubscribers(coreSetup.ctx, websocket_mod.TaskSubscribe, taskID)) == 0
		}, 5*time.Second, 10*time.Millisecond)
	}

	require.NoError(t, conn.WriteJSON(subscribe))
	awaitEnd(websocket_mod.TaskFailedEvent)

	client := coreSetup.ctx.ClientService.GetClientByUsername("zipper")
	require.NoError(t, coreSetup.ctx.ClientService.SubscribeToTask(coreSetup.ctx, client, coreSetup.ctx.TaskService.GetTask(taskID)))
	assert.Equal(t, taskID, runTakeout(task.TaskError))
	awaitEnd(websocket_mod.TaskFailedEvent)

	require.NoError(t, os.Chmod(sourcePath, 0o600))

	// A zip that cannot be created fails with the reason
	zipsPath := file_model.ZipsDirPath.ToAbsolute()
	require.NoError(t, os.Chmod(zipsPath, 0o500))

	zipTask := coreSetup.ctx.TaskService.GetTask(runTakeout(task.TaskError))
	assert.ErrorIs(t, zipTask.ReadError(), fs.ErrPermission)

	require.NoError(t, os.Chmod(zipsPath, 0o700))
	runTakeout(task.TaskSuccess)
	require.NoError(t, conn.WriteJSON(subscribe))
	awaitEnd(websocket_mod.TaskCompleteEvent)

	// A zip from before a restart is on disk, but not in the file tree.
	require.NoError(t, os.WriteFile(zipsDir.GetChildren()[0].GetPortablePath().ToAbsolute()+".old", nil, 0o600))

	_ = uploadTextFile(t, coreSetup, adminClient, folder.GetId(), "b.txt", "beta")

	// Users who request the same files share one task
	adminInfo, _, err := adminClient.FilesAPI.CreateTakeout(t.Context()).Request(takeoutParams).Execute()
	require.NoError(t, err)
	assert.Equal(t, adminInfo.GetTaskID(), runTakeout(task.TaskSuccess))

	zips, err := os.ReadDir(file_model.ZipsDirPath.ToAbsolute())
	require.NoError(t, err)
	assert.Len(t, zips, 1, "a new zip must replace the older zips of the same folder")

	info, resp, err := createTakeout.Execute()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "a finished zip must be returned right away")

	takeoutID := info.GetTakeoutID()

	// Zipper can download the cached zip while download permission is granted.
	content, resp, err := zipperClient.FilesAPI.DownloadFile(t.Context(), takeoutID).ShareID(shareID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	zipReader, err := zip.NewReader(strings.NewReader(content), int64(len(content)))
	require.NoError(t, err, "the downloaded zip must be complete")

	_, err = zipReader.Open("zip-cascade-folder/b.txt")
	assert.NoError(t, err, "the zip must contain files added after the last download")

	_, err = zipReader.Open("zip-cascade-folder/unloaded/c.txt")
	assert.NoError(t, err, "the zip must contain files that were not loaded before the request")

	// A zip with a file that is gone is refused, and a new request gets a new zip
	require.NoError(t, coreSetup.ctx.FileService.DeleteFiles(coreSetup.ctx, source))

	_, resp, err = zipperClient.FilesAPI.DownloadFile(t.Context(), takeoutID).ShareID(shareID).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	takeoutID, _ = coreSetup.ctx.TaskService.GetTask(runTakeout(task.TaskSuccess)).GetResults()["takeoutID"].(string)
	_, _, err = zipperClient.FilesAPI.DownloadFile(t.Context(), takeoutID).ShareID(shareID).Execute()
	require.NoError(t, err)

	// Revoke download permission; view remains so the user can still see the share.
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "zipper").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)

	// The cascade re-validates source file permissions and must reject the cached zip.
	_, resp, err = zipperClient.FilesAPI.DownloadFile(t.Context(), takeoutID).ShareID(shareID).Execute()
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"after download perm is revoked, cached zip download must be rejected by source-file cascade")

	// Nobody gets the zip of a folder that is gone
	zippedFolder, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, folder.GetId())
	require.NoError(t, err)
	require.NoError(t, coreSetup.ctx.FileService.DeleteFiles(coreSetup.ctx, zippedFolder))

	for _, client := range []*openapi.APIClient{getAPIClientFromConfig(coreSetup.cnf, ""), zipperClient, adminClient} {
		_, resp, err = client.FilesAPI.DownloadFile(t.Context(), takeoutID).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	}

	// Clearing the cache removes these zips and the ones from before a restart, but not one that is still being written
	require.NoError(t, os.WriteFile(file_model.ZipsDirPath.Child("old.zip", false).ToAbsolute(), nil, 0o600))

	_, err = coreSetup.ctx.FileService.NewZip(coreSetup.ctx, "running.zip")
	require.NoError(t, err)

	_, err = adminClient.FilesAPI.ClearZipCache(t.Context()).Execute()
	require.NoError(t, err)

	zips, err = os.ReadDir(file_model.ZipsDirPath.ToAbsolute())
	require.NoError(t, err)
	require.Len(t, zips, 1)
	assert.Equal(t, "running.zip", zips[0].Name())
}
