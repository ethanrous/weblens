package e2e_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateFileShare(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get user's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "shared-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a share for the folder
	shareInfo, resp, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
		Public: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.NotEmpty(t, shareInfo.GetShareID())
	assert.Equal(t, folder.GetId(), shareInfo.GetFileID())
	assert.False(t, shareInfo.GetPublic())
}

func TestGetFileShare(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get user's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "get-share-folder",
	}).Execute()
	require.NoError(t, err)

	for _, username := range []string{"accessor", "stranger"} {
		_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
			Username: username, Password: "TestPass123", FullName: username, AutoActivate: openapi.PtrBool(true),
		}).Execute()
		require.NoError(t, err)
	}

	// Create a share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
		Public: openapi.PtrBool(true),
		Users:  []string{"accessor"},
	}).Execute()
	require.NoError(t, err)

	// Get the share
	shareInfo, resp, err := client.ShareAPI.GetFileShare(t.Context(), createdShare.GetShareID()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, createdShare.GetShareID(), shareInfo.GetShareID())
	assert.Equal(t, folder.GetId(), shareInfo.GetFileID())
	assert.True(t, shareInfo.GetPublic())

	// Test getting non-existent share
	_, resp, err = client.ShareAPI.GetFileShare(t.Context(), "non-existent-share").Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Only the owner sees who else has the share. Others see the permissions that they have themselves
	assert.Equal(t, userInfo.GetUsername(), shareInfo.GetOwner())
	assert.Len(t, shareInfo.GetAccessors(), 1)
	assert.Len(t, shareInfo.GetPermissions(), 2)

	for _, viewer := range []struct {
		client      *openapi.APIClient
		permissions string
	}{
		{getAPIClientFromConfig(coreSetup.cnf, ""), user_model.PublicUserName},
		{signIn(t, coreSetup.cnf, "stranger", "TestPass123"), user_model.PublicUserName},
		{signIn(t, coreSetup.cnf, "accessor", "TestPass123"), "accessor"},
	} {
		view, _, err := viewer.client.ShareAPI.GetFileShare(t.Context(), createdShare.GetShareID()).Execute()
		require.NoError(t, err)
		assert.Empty(t, view.GetOwner())
		assert.Empty(t, view.GetAccessors())
		assert.Equal(t, map[string]openapi.PermissionsInfo{viewer.permissions: shareInfo.GetPermissions()[viewer.permissions]}, view.GetPermissions())
	}
}

func TestSetSharePublic(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get user's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "public-toggle-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a non-public share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
		Public: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)
	assert.False(t, createdShare.GetPublic())

	// Set share to public
	updatedShare, resp, err := client.ShareAPI.UpdateFileShare(t.Context(), createdShare.GetShareID()).Request(openapi.FileShareParams{
		Public: openapi.PtrBool(true),
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, updatedShare.GetPublic())

	// Set share back to private
	updatedShare, resp, err = client.ShareAPI.UpdateFileShare(t.Context(), createdShare.GetShareID()).Request(openapi.FileShareParams{
		Public: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.False(t, updatedShare.GetPublic())
}

func TestAddUserToShare(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create another user to add to the share
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "shareuser",
		Password:     "TestPass123",
		FullName:     "Share User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Get admin's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "add-user-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
	}).Execute()
	require.NoError(t, err)

	// Add user to share
	shareInfo, resp, err := client.ShareAPI.AddUserToShare(t.Context(), createdShare.GetShareID()).Request(openapi.AddUserParams{
		Username:    "shareuser",
		CanView:     openapi.PtrBool(true),
		CanEdit:     openapi.PtrBool(false),
		CanDownload: openapi.PtrBool(true),
		CanDelete:   openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify user was added
	found := false

	for _, accessor := range shareInfo.GetAccessors() {
		if accessor.GetUsername() == "shareuser" {
			found = true

			break
		}
	}

	assert.True(t, found, "shareuser should be in accessors list")
}

func TestRemoveUserFromShare(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create another user to add then remove from the share
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "removableuser",
		Password:     "TestPass123",
		FullName:     "Removable User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Get admin's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "remove-user-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
	}).Execute()
	require.NoError(t, err)

	// Add user to share
	_, _, err = client.ShareAPI.AddUserToShare(t.Context(), createdShare.GetShareID()).Request(openapi.AddUserParams{
		Username: "removableuser",
		CanView:  openapi.PtrBool(true),
	}).Execute()
	require.NoError(t, err)

	// Remove user from share
	shareInfo, resp, err := client.ShareAPI.RemoveUserFromShare(t.Context(), createdShare.GetShareID(), "removableuser").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify user was removed
	found := false

	for _, accessor := range shareInfo.GetAccessors() {
		if accessor.GetUsername() == "removableuser" {
			found = true

			break
		}
	}

	assert.False(t, found, "removableuser should not be in accessors list")
}

func TestUpdateSharePermissions(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create another user to add to the share
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "permuser",
		Password:     "TestPass123",
		FullName:     "Permissions User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Get admin's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "permissions-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
	}).Execute()
	require.NoError(t, err)

	// Add user to share with view-only permissions
	_, _, err = client.ShareAPI.AddUserToShare(t.Context(), createdShare.GetShareID()).Request(openapi.AddUserParams{
		Username:    "permuser",
		CanView:     openapi.PtrBool(true),
		CanEdit:     openapi.PtrBool(false),
		CanDownload: openapi.PtrBool(false),
		CanDelete:   openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)

	// Update permissions to allow editing and downloading
	shareInfo, resp, err := client.ShareAPI.UpdateShareAccessorPermissions(t.Context(), createdShare.GetShareID(), "permuser").Request(openapi.PermissionsParams{
		CanView:     openapi.PtrBool(true),
		CanEdit:     openapi.PtrBool(true),
		CanDownload: openapi.PtrBool(true),
		CanDelete:   openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify permissions were updated
	permissions := shareInfo.GetPermissions()
	if perms, ok := permissions["permuser"]; ok {
		assert.True(t, perms.GetCanView())
		assert.True(t, perms.GetCanEdit())
		assert.True(t, perms.GetCanDownload())
		assert.False(t, perms.GetCanDelete())
	} else {
		t.Error("permuser permissions not found in share info")
	}
}

func TestGetPrivateShareAsAccessor(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a second user who will be an accessor on the share
	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "accessor",
		Password:     "TestPass123",
		FullName:     "Accessor User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	accessorToken, err := auth.GenerateNewToken(coreSetup.ctx, "accessor-token", "accessor")
	require.NoError(t, err)

	accessorClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(accessorToken.Token[:]))

	// Admin creates a folder and a private share with the accessor user
	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	folder, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(),
		NewFolderName:  "private-shared-folder",
	}).Execute()
	require.NoError(t, err)

	createdShare, _, err := adminClient.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
		Public: openapi.PtrBool(false),
		Users:  []string{"accessor"},
	}).Execute()
	require.NoError(t, err)

	shareID := createdShare.GetShareID()
	require.NotEmpty(t, shareID)

	// A share does not give access to the history
	_, resp, err := accessorClient.FolderAPI.GetFolderHistory(t.Context(), folder.GetId()).ShareID(shareID).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// A tag shows neither files that the user cannot view, nor files in the trash
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "accessor").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)

	nested, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: folder.GetId(),
		NewFolderName:  "nested",
	}).Execute()
	require.NoError(t, err)

	accessorUser, _, err := accessorClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	trashed, _, err := accessorClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: accessorUser.GetTrashID(),
		NewFolderName:  "trashed",
	}).Execute()
	require.NoError(t, err)

	tag, _, err := accessorClient.TagsAPI.CreateTag(t.Context()).Request(openapi.FileCreateTagParams{
		Name: openapi.PtrString("tag"), Color: openapi.PtrString("#ff0000"),
	}).Execute()
	require.NoError(t, err)

	_, err = accessorClient.TagsAPI.AddFilesToTag(t.Context(), tag.GetId()).Request(openapi.FileFileIDsParams{
		FileIDs: []string{nested.GetId(), trashed.GetId()},
	}).Execute()
	require.NoError(t, err)

	taggedFiles, _, err := accessorClient.TagsAPI.GetFilesByTag(t.Context(), tag.GetId()).ShareID(shareID).Execute()
	require.NoError(t, err)
	assert.Empty(t, taggedFiles.GetFiles())

	// Admin (owner) should be able to get the share
	shareInfo, resp, err := adminClient.ShareAPI.GetFileShare(t.Context(), shareID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, shareID, shareInfo.GetShareID())

	// Accessor should also be able to get the private share they have access to
	shareInfo, resp, err = accessorClient.ShareAPI.GetFileShare(t.Context(), shareID).Execute()
	require.NoError(t, err, "accessor user should be able to view a private share they are listed on")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, shareID, shareInfo.GetShareID())
	assert.Equal(t, folder.GetId(), shareInfo.GetFileID())

	// An accessor without view permission cannot list the files by searching
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "accessor").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)

	_, resp, err = accessorClient.FilesAPI.SearchFiles(t.Context()).Search("a").BaseFolderID(folder.GetId()).ShareID(shareID).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	_, resp, err = accessorClient.FilesAPI.AutocompletePath(t.Context()).SearchPath(folder.GetPortablePath()).ShareID(shareID).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestDeleteFileShare(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get user's home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to share
	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "delete-share-folder",
	}).Execute()
	require.NoError(t, err)

	// Create a share
	createdShare, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
	}).Execute()
	require.NoError(t, err)

	shareID := createdShare.GetShareID()

	// Verify share exists
	_, _, err = client.ShareAPI.GetFileShare(t.Context(), shareID).Execute()
	require.NoError(t, err)

	// Delete the share
	resp, err := client.ShareAPI.DeleteFileShare(t.Context(), shareID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify share no longer exists
	_, resp, err = client.ShareAPI.GetFileShare(t.Context(), shareID).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func uploadTextFile(t *testing.T, setup setupResult, client *openapi.APIClient, parentFolderID, name, content string) string {
	t.Helper()

	contentBytes := []byte(content)

	uploadInfo, _, err := client.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
		RootFolderID: openapi.PtrString(parentFolderID),
		ChunkSize:    openapi.PtrInt64(int64(len(contentBytes))),
	}).Execute()
	require.NoError(t, err)

	uploadID := uploadInfo.GetUploadID()

	filesInfo, _, err := client.FilesAPI.AddFilesToUpload(t.Context(), uploadID).Request(openapi.NewFilesParams{
		NewFiles: []openapi.NewFileParams{{
			NewFileName:    openapi.PtrString(name),
			ParentFolderID: openapi.PtrString(parentFolderID),
			FileSize:       openapi.PtrInt64(int64(len(contentBytes))),
			IsDir:          openapi.PtrBool(false),
		}},
	}).Execute()
	require.NoError(t, err)

	uploadedFileIDs := filesInfo.GetFileIDs()
	require.Len(t, uploadedFileIDs, 1)
	uploadedFileID := uploadedFileIDs[0]

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("chunk", name)
	require.NoError(t, err)
	_, err = io.Copy(part, bytes.NewReader(contentBytes))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	chunkURL := fmt.Sprintf("%s/api/v1/upload/%s/file/%s", setup.address, uploadID, uploadedFileID)
	chunkReq, err := http.NewRequestWithContext(t.Context(), http.MethodPut, chunkURL, &body)
	require.NoError(t, err)
	chunkReq.Header.Set("Authorization", "Bearer "+setup.token)
	chunkReq.Header.Set("Content-Type", writer.FormDataContentType())
	chunkReq.Header.Set("Content-Range", fmt.Sprintf("bytes=0-%d/%d", len(contentBytes)-1, len(contentBytes)))

	chunkResp, err := http.DefaultClient.Do(chunkReq)
	require.NoError(t, err)

	defer func() { _ = chunkResp.Body.Close() }()

	require.Equal(t, http.StatusOK, chunkResp.StatusCode)

	_, err = client.FilesAPI.GetUploadResult(t.Context(), uploadID).Execute()
	require.NoError(t, err)

	return uploadedFileID
}

func TestDownloadFile_ShareDownloadPermission(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err)

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username: "downloader", Password: "TestPass123", FullName: "Downloader", AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	downloaderToken, err := auth.GenerateNewToken(coreSetup.ctx, "downloader-token", "downloader")
	require.NoError(t, err)

	downloaderClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(downloaderToken.Token[:]))

	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)
	folder, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(), NewFolderName: "download-perm-folder",
	}).Execute()
	require.NoError(t, err)

	uploadedFileID := uploadTextFile(t, coreSetup, adminClient, folder.GetId(), "downloadable.txt", "hello from share")

	createdShare, _, err := adminClient.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(folder.GetId()),
		Public: openapi.PtrBool(false),
		Users:  []string{"downloader"},
	}).Execute()
	require.NoError(t, err)

	shareID := createdShare.GetShareID()

	t.Run("accessor cannot restore past files of the owner", func(t *testing.T) {
		_, resp, err := downloaderClient.FilesAPI.RestoreFiles(t.Context()).Request(openapi.RestoreFilesBody{
			FileIDs: []string{uploadedFileID}, Timestamp: openapi.PtrInt64(time.Now().UnixMilli()),
		}).Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})

	t.Run("view-only accessor is forbidden", func(t *testing.T) {
		_, _, err := adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "downloader").Request(openapi.PermissionsParams{
			CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(false),
		}).Execute()
		require.NoError(t, err)

		_, resp, err := downloaderClient.FilesAPI.DownloadFile(t.Context(), uploadedFileID).ShareID(shareID).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})

	t.Run("accessor without edit cannot rename, scan or restore", func(t *testing.T) {
		resp, err := downloaderClient.FilesAPI.UpdateFile(t.Context(), uploadedFileID).ShareID(shareID).Request(openapi.UpdateFileParams{
			NewName: openapi.PtrString("renamed.txt"),
		}).Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)

		_, resp, err = downloaderClient.FolderAPI.ScanFolder(t.Context(), folder.GetId()).ShareID(shareID).Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)

		downloaderUser, _, err := downloaderClient.UsersAPI.GetUser(t.Context()).Execute()
		require.NoError(t, err)

		ownFolder, _, err := downloaderClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
			ParentFolderID: downloaderUser.GetHomeID(), NewFolderName: "own-folder",
		}).Execute()
		require.NoError(t, err)

		_, resp, err = downloaderClient.FilesAPI.RestoreFiles(t.Context()).ShareID(shareID).Request(openapi.RestoreFilesBody{
			FileIDs: []string{ownFolder.GetId()}, NewParentID: folder.Id, Timestamp: openapi.PtrInt64(time.Now().UnixMilli()),
		}).Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})

	t.Run("download-permitted accessor succeeds", func(t *testing.T) {
		_, _, err := adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "downloader").Request(openapi.PermissionsParams{
			CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(true),
		}).Execute()
		require.NoError(t, err)

		body, resp, err := downloaderClient.FilesAPI.DownloadFile(t.Context(), uploadedFileID).ShareID(shareID).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		require.NotNil(t, body)
	})

	t.Run("only an accessor with edit can scan over the websocket", func(t *testing.T) {
		header := http.Header{"Authorization": {"Bearer " + base64.StdEncoding.EncodeToString(downloaderToken.Token[:])}}

		for _, canEdit := range []bool{true, false} {
			_, _, err := adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), shareID, "downloader").Request(openapi.PermissionsParams{
				CanView: openapi.PtrBool(true), CanEdit: &canEdit,
			}).Execute()
			require.NoError(t, err)

			conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", header)
			require.NoError(t, err)

			defer conn.Close() //nolint:errcheck

			require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
				Action: websocket_mod.ScanDirectory, Content: websocket_mod.WsData{"folderID": folder.GetId(), "shareID": shareID},
			}))
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

			var res websocket_mod.WsResponseInfo
			require.NoError(t, conn.ReadJSON(&res))
			assert.Equal(t, canEdit, res.Error == "", res.Error)
		}
	})
}

func TestGetSharedFiles_ReturnsPerFilePermissions(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err)

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username: "viewer", Password: "TestPass123", FullName: "Viewer", AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	viewerToken, err := auth.GenerateNewToken(coreSetup.ctx, "viewer-token", "viewer")
	require.NoError(t, err)

	viewerClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(viewerToken.Token[:]))

	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	// Two folders, two shares, two distinct permission sets for the same accessor.
	downloadable, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(), NewFolderName: "perms-downloadable",
	}).Execute()
	require.NoError(t, err)
	viewOnly, _, err := adminClient.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: adminUser.GetHomeID(), NewFolderName: "perms-view-only",
	}).Execute()
	require.NoError(t, err)

	dlShare, _, err := adminClient.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(downloadable.GetId()), Users: []string{"viewer"},
	}).Execute()
	require.NoError(t, err)
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), dlShare.GetShareID(), "viewer").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(true),
	}).Execute()
	require.NoError(t, err)

	voShare, _, err := adminClient.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{
		FileID: openapi.PtrString(viewOnly.GetId()), Users: []string{"viewer"},
	}).Execute()
	require.NoError(t, err)
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), voShare.GetShareID(), "viewer").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(true), CanDownload: openapi.PtrBool(false),
	}).Execute()
	require.NoError(t, err)

	resp, _, err := viewerClient.FilesAPI.GetSharedFiles(t.Context()).Execute()
	require.NoError(t, err)

	children := resp.GetChildren()

	dlID := downloadable.GetId()
	voID := viewOnly.GetId()

	var dlFile, voFile *openapi.FileInfo

	for i := range children {
		switch children[i].GetId() {
		case dlID:
			dlFile = &children[i]
		case voID:
			voFile = &children[i]
		}
	}

	require.NotNil(t, dlFile, "perms-downloadable should appear in shared files response")
	require.NotNil(t, voFile, "perms-view-only should appear in shared files response")

	dlPerms := dlFile.GetPermissions()
	assert.True(t, dlPerms.GetCanView(), "downloadable share should have CanView=true in response")
	assert.True(t, dlPerms.GetCanDownload(), "downloadable share should have CanDownload=true in response")

	voPerms := voFile.GetPermissions()
	assert.True(t, voPerms.GetCanView(), "view-only share should have CanView=true in response")
	assert.False(t, voPerms.GetCanDownload(), "view-only share should have CanDownload=false in response")

	// A shared folder that the accessor moves to their trash leaves the list
	_, _, err = adminClient.ShareAPI.UpdateShareAccessorPermissions(t.Context(), voShare.GetShareID(), "viewer").Request(openapi.PermissionsParams{
		CanView: openapi.PtrBool(true), CanEdit: openapi.PtrBool(true), CanDelete: openapi.PtrBool(true),
	}).Execute()
	require.NoError(t, err)

	viewerUser, _, err := viewerClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	_, err = viewerClient.FilesAPI.MoveFiles(t.Context()).ShareID(voShare.GetShareID()).Request(openapi.MoveFilesParams{
		FileIDs: []string{voID}, NewParentID: openapi.PtrString(viewerUser.GetTrashID()),
	}).Execute()
	require.NoError(t, err)

	resp, _, err = viewerClient.FilesAPI.GetSharedFiles(t.Context()).Execute()
	require.NoError(t, err)
	require.Len(t, resp.GetChildren(), 1)
	assert.Equal(t, dlID, resp.GetChildren()[0].GetId())
}
