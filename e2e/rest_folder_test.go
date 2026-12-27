package e2e_test

import (
	"encoding/base64"
	"net/http"
	"os"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	file_model "github.com/ethanrous/weblens/models/file"
	history_model "github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	file_service "github.com/ethanrous/weblens/services/file"
	media_service "github.com/ethanrous/weblens/services/media"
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

	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "copies",
	}).Execute()
	require.NoError(t, err)

	// Two files with the same content share one media
	fileID, contentID := uploadTestImage(t, coreSetup, client, homeID)
	copyID, _ := uploadTestImage(t, coreSetup, client, folder.GetId())

	require.Eventually(t, func() bool {
		media, err := media_model.GetMediaByContentID(coreSetup.ctx, contentID)

		return err == nil && len(media.FileIDs) == 2
	}, 10*time.Second, 50*time.Millisecond, "uploads should be indexed")

	media, err := media_model.GetMediaByContentID(coreSetup.ctx, contentID)
	require.NoError(t, err)

	media.Location = [2]float64{52.52, 13.405}
	media.FileIDs = append(media.FileIDs, "unloaded.jpg", "gone.jpg")
	require.NoError(t, media_model.SaveMedia(coreSetup.ctx, media))

	// The server has not loaded either of these files, but only "gone.jpg" is missing on disk
	homePath := file_model.UsersRootPath.Child("admin", true)
	require.NoError(t, os.WriteFile(homePath.Child("unloaded.jpg", false).ToAbsolute(), nil, 0644))

	for _, name := range []string{"unloaded.jpg", "gone.jpg"} {
		require.NoError(t, history_model.SaveAction(coreSetup.ctx, &history_model.FileAction{
			ActionType: history_model.FileCreate,
			FileID:     name,
			Filepath:   homePath.Child(name, false),
			Timestamp:  time.Now(),
			TowerID:    coreSetup.ctx.GetTowerID(),
		}))
	}

	tests := []struct {
		name        string
		scanID      string
		force       bool
		wantFileIDs []string
	}{
		{name: "home folder", scanID: homeID, wantFileIDs: []string{fileID, copyID, "unloaded.jpg", "gone.jpg"}},
		{name: "file", scanID: copyID, wantFileIDs: []string{fileID, copyID, "unloaded.jpg", "gone.jpg"}},
		{name: "forced folder", scanID: folder.GetId(), force: true, wantFileIDs: []string{fileID, copyID, "unloaded.jpg"}},
		{name: "forced file", scanID: copyID, force: true, wantFileIDs: []string{fileID, copyID, "unloaded.jpg"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, file_service.RemoveCacheFilesWithFilter(coreSetup.ctx, []string{contentID}))

			taskInfo, resp, err := client.FolderAPI.ScanFolder(t.Context(), tt.scanID).ForceReindex(tt.force).Execute()
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, resp.StatusCode)

			scanTask := coreSetup.ctx.TaskService.GetTask(taskInfo.GetTaskID())
			scanTask.Wait()
			require.NoError(t, scanTask.ReadError())

			media, err := media_model.GetMediaByContentID(coreSetup.ctx, contentID)
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.wantFileIDs, media.FileIDs)
			assert.True(t, media_service.IsCached(coreSetup.ctx, media), "the scan should make missing thumbnails")
		})
	}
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

	actions, _, err := client.TowersAPI.GetPagedHistoryActions(t.Context()).Execute()
	require.NoError(t, err)

	doers := map[string]string{}
	for _, action := range actions {
		doers[action.GetFileID()] = action.GetDoer()
	}

	for _, id := range []string{fileIDs[0], folder.GetId()} {
		assert.Equal(t, "admin", doers[id])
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

	attackerToken, err := auth.GenerateNewToken(coreSetup.ctx, "coverthief-token", "coverthief")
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
