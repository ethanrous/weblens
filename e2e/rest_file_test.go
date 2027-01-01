package e2e_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/share"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/netwrk"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/services/journal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestGetFolder(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()
	require.NotEmpty(t, homeID)

	// Get the home folder
	folderInfo, resp, err := client.FolderAPI.GetFolder(t.Context(), homeID).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	self := folderInfo.GetSelf()
	assert.Equal(t, homeID, self.GetId())
	assert.True(t, self.GetIsDir())

	t.Run("a folder that cannot be read is an error", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}

		folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
			ParentFolderID: homeID,
			NewFolderName:  "locked",
		}).Execute()
		require.NoError(t, err)

		folderPath := filepath.Join(coreSetup.cnf.DataPath, "users", "admin", "locked")
		require.NoError(t, os.Chmod(folderPath, 0o000))
		t.Cleanup(func() { _ = os.Chmod(folderPath, 0o755) })

		_, resp, err := client.FolderAPI.GetFolder(t.Context(), folder.GetId()).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)

		var apiErr *openapi.GenericOpenAPIError
		require.ErrorAs(t, err, &apiErr)
		assert.NotContains(t, string(apiErr.Body()), coreSetup.cnf.DataPath)

		// The folder above it still opens
		_, _, err = client.FolderAPI.GetFolder(t.Context(), homeID).Execute()
		require.NoError(t, err)
	})
}

func TestCreateFolder(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a new folder
	fileInfo, resp, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "test-folder",
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	path, err := wlfs.ParsePortable(fileInfo.GetPortablePath())
	require.NoError(t, err)

	assert.Equal(t, "test-folder", path.Filename())
	assert.True(t, fileInfo.GetIsDir())

	// Verify folder exists by getting it
	folderInfo, _, err := client.FolderAPI.GetFolder(t.Context(), fileInfo.GetId()).Execute()
	require.NoError(t, err)

	selfInfo := folderInfo.GetSelf()
	assert.Equal(t, fileInfo.GetId(), selfInfo.GetId())

	// Errors do not contain the location of the folder on the server
	failToCreate := func(parentID string, status int) {
		_, resp, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
			ParentFolderID: parentID,
			NewFolderName:  "test-folder",
		}).Execute()
		assert.Error(t, err)
		assert.Equal(t, status, resp.StatusCode)

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.NotContains(t, string(body), coreSetup.cnf.DataPath)
	}

	failToCreate(homeID, http.StatusConflict)

	require.NoError(t, os.Remove(path.ToAbsolute()))
	failToCreate(fileInfo.GetId(), http.StatusInternalServerError)
}

func TestGetFile(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to test GetFile on
	createdFolder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "getfile-test",
	}).Execute()
	require.NoError(t, err)

	// Get the file info
	fileInfo, resp, err := client.FilesAPI.GetFile(t.Context(), createdFolder.GetId()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, createdFolder.GetId(), fileInfo.GetId())

	path, err := wlfs.ParsePortable(fileInfo.GetPortablePath())
	require.NoError(t, err)

	assert.Equal(t, "getfile-test", path.Filename())

	// Test getting non-existent file
	_, resp, err = client.FilesAPI.GetFile(t.Context(), "non-existent-id").Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Only .txt files can be read as text
	for filename, wantStatus := range map[string]int{"notes.txt": http.StatusOK, "Makefile": http.StatusBadRequest} {
		fileID := uploadTextFile(t, coreSetup, client, homeID, filename, "some text")

		_, resp, _ = client.FilesAPI.GetFileText(t.Context(), fileID).Execute()
		require.NotNil(t, resp)
		assert.Equal(t, wantStatus, resp.StatusCode, filename)
	}
}

func TestSearchFiles(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create folders with different names
	folder1, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "searchable-folder1",
	}).Execute()
	require.NoError(t, err)

	folder2, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "searchable-folder2",
	}).Execute()
	require.NoError(t, err)

	_, _, err = client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "other-folder",
	}).Execute()
	require.NoError(t, err)

	// Create subfolder for recursive search testing
	_, _, err = client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: folder1.GetId(),
		NewFolderName:  "searchable-nested",
	}).Execute()
	require.NoError(t, err)

	// --- Basic search tests (before tags exist) ---

	t.Run("search by name finds matching files", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 2, len(results))
	})

	t.Run("empty search returns 400", func(t *testing.T) {
		_, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("").Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	t.Run("search with no results", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("nonexistent-xyz-999").Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 0, len(results))
	})

	t.Run("search with regex", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable-folder[12]").Regex(true).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 2, len(results))
	})

	t.Run("search with invalid regex returns 400", func(t *testing.T) {
		_, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("[invalid").Regex(true).Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	t.Run("search with recursive", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Recursive(true).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		// Should find searchable-folder1, searchable-folder2, and searchable-nested
		assert.GreaterOrEqual(t, len(results), 3)
	})

	t.Run("search with baseFolderID", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").BaseFolderID(folder1.GetId()).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		// Only searchable-nested is a direct child of folder1
		assert.Equal(t, 1, len(results))
	})

	t.Run("search with sort desc", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").SortProp("name").SortOrder("desc").Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 2, len(results))
	})

	t.Run("autocomplete finds matching children", func(t *testing.T) {
		folderInfo, _, err := client.FilesAPI.AutocompletePath(t.Context()).SearchPath("USERS:admin/searchable").Execute()
		require.NoError(t, err)
		assert.Len(t, folderInfo.GetChildren(), 2)
	})

	t.Run("autocomplete without a slash returns 400", func(t *testing.T) {
		_, resp, err := client.FilesAPI.AutocompletePath(t.Context()).SearchPath("USERS:admin").Execute()
		assert.Error(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	// --- Create tags and assign files ---

	tag1, _, err := client.TagsAPI.CreateTag(t.Context()).Request(openapi.FileCreateTagParams{
		Name:  openapi.PtrString("tag-alpha"),
		Color: openapi.PtrString("#ff0000"),
	}).Execute()
	require.NoError(t, err)

	tag2, _, err := client.TagsAPI.CreateTag(t.Context()).Request(openapi.FileCreateTagParams{
		Name:  openapi.PtrString("tag-beta"),
		Color: openapi.PtrString("#00ff00"),
	}).Execute()
	require.NoError(t, err)

	// Tag folder1 with tag1 only
	_, err = client.TagsAPI.AddFilesToTag(t.Context(), tag1.GetId()).Request(openapi.FileFileIDsParams{
		FileIDs: []string{folder1.GetId()},
	}).Execute()
	require.NoError(t, err)

	// Tag folder2 with both tag1 and tag2
	_, err = client.TagsAPI.AddFilesToTag(t.Context(), tag1.GetId()).Request(openapi.FileFileIDsParams{
		FileIDs: []string{folder2.GetId()},
	}).Execute()
	require.NoError(t, err)

	_, err = client.TagsAPI.AddFilesToTag(t.Context(), tag2.GetId()).Request(openapi.FileFileIDsParams{
		FileIDs: []string{folder2.GetId()},
	}).Execute()
	require.NoError(t, err)

	t.Run("search without tags when user has tags", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 2, len(results))
	})

	// --- Tag filtering tests ---

	t.Run("search with single tag filter", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Tags(tag2.GetId()).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		// Only folder2 has tag2 and matches "searchable"
		assert.Equal(t, 1, len(results))
	})

	t.Run("search with tag matching all tagged files", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Tags(tag1.GetId()).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		// Both folder1 and folder2 have tag1
		assert.Equal(t, 2, len(results))
	})

	t.Run("search with tag no name match", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("nonexistent-xyz-999").Tags(tag1.GetId()).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 0, len(results))
	})

	t.Run("search with tag that has no files", func(t *testing.T) {
		emptyTag, _, err := client.TagsAPI.CreateTag(t.Context()).Request(openapi.FileCreateTagParams{
			Name:  openapi.PtrString("tag-empty"),
			Color: openapi.PtrString("#0000ff"),
		}).Execute()
		require.NoError(t, err)

		results, _, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable").Tags(emptyTag.GetId()).Execute()
		require.NoError(t, err)
		assert.Empty(t, results)
	})

	t.Run("tags-only search returns tagged files as neutral browse results", func(t *testing.T) {
		results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("").Tags(tag1.GetId()).Execute()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 2, len(results))

		// No filename query: results are tag-browse only, not filename/content matches.
		for _, r := range results {
			assert.Empty(t, r.GetMatchKind())
		}
	})

	// --- Raw HTTP tests for multi-tag and edge cases ---

	rawSearchTests := []struct {
		name           string
		query          string
		expectedStatus int
		expectedCount  int
	}{
		{
			name:           "multiple tags OR logic",
			query:          fmt.Sprintf("search=searchable&tags=%s,%s&tagJoinLogic=or", tag1.GetId(), tag2.GetId()),
			expectedStatus: http.StatusOK,
			expectedCount:  2, // tag1 has folder1+folder2, tag2 has folder2 → union = both
		},
		{
			name:           "multiple tags AND logic",
			query:          fmt.Sprintf("search=searchable&tags=%s,%s&tagJoinLogic=and", tag1.GetId(), tag2.GetId()),
			expectedStatus: http.StatusOK,
			expectedCount:  1, // only folder2 has both tags
		},
		{
			name:           "invalid tagJoinLogic returns 400",
			query:          fmt.Sprintf("search=test&tags=%s&tagJoinLogic=xor", tag1.GetId()),
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "non-existent tag returns 400",
			query:          "search=test&tags=000000000000000000000000",
			expectedStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range rawSearchTests {
		t.Run(tt.name, func(t *testing.T) {
			reqURL := fmt.Sprintf("%s/api/v1/files/search?%s", coreSetup.address, tt.query)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, reqURL, nil)
			require.NoError(t, err)

			req.Header.Set("Authorization", "Bearer "+coreSetup.token)

			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)

			defer func() { _ = resp.Body.Close() }()

			assert.Equal(t, tt.expectedStatus, resp.StatusCode)

			if tt.expectedCount > 0 {
				var results []openapi.SearchResult

				err = json.NewDecoder(resp.Body).Decode(&results)
				require.NoError(t, err)
				assert.Equal(t, tt.expectedCount, len(results))
			}
		})
	}
}

func TestSearchFiles_ReturnsPerFilePermissions(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err)

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: userInfo.GetHomeID(), NewFolderName: "searchable-perms",
	}).Execute()
	require.NoError(t, err)

	results, resp, err := client.FilesAPI.SearchFiles(t.Context()).Search("searchable-perms").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var result *openapi.SearchResult

	for i := range results {
		fi := results[i].GetFile()
		if fi.GetId() == folder.GetId() {
			result = &results[i]
		}
	}

	require.NotNil(t, result, "the created folder should appear in search results")

	// An owned file's result must carry the owner's permissions, not the zero value.
	file := result.GetFile()
	perms := file.GetPermissions()
	assert.True(t, perms.GetCanView(), "owned search result should report CanView=true")
	assert.True(t, perms.GetCanEdit(), "owned search result should report CanEdit=true")
}

func TestUpdateFile(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create a folder to rename
	createdFolder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "original-name",
	}).Execute()
	require.NoError(t, err)

	// Rename the folder
	newName := "renamed-folder"
	resp, err := client.FilesAPI.UpdateFile(t.Context(), createdFolder.GetId()).Request(openapi.UpdateFileParams{
		NewName: &newName,
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify the name changed
	fileInfo, _, err := client.FilesAPI.GetFile(t.Context(), createdFolder.GetId()).Execute()
	require.NoError(t, err)

	path, err := wlfs.ParsePortable(fileInfo.GetPortablePath())
	require.NoError(t, err)

	assert.Equal(t, "renamed-folder", path.Filename())

	// The name is taken now
	resp, err = client.FilesAPI.UpdateFile(t.Context(), createdFolder.GetId()).Request(openapi.UpdateFileParams{
		NewName: &newName,
	}).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestMoveFiles(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()

	// Create two folders - one will be moved into the other
	targetFolder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "target-folder",
	}).Execute()
	require.NoError(t, err)

	folderToMove, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "folder-to-move",
	}).Execute()
	require.NoError(t, err)

	// Move folder into target folder
	targetID := targetFolder.GetId()
	resp, err := client.FilesAPI.MoveFiles(t.Context()).Request(openapi.MoveFilesParams{
		FileIDs:     []string{folderToMove.GetId()},
		NewParentID: &targetID,
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify folder was moved by checking target folder's children
	targetFolderInfo, _, err := client.FolderAPI.GetFolder(t.Context(), targetFolder.GetId()).Execute()
	require.NoError(t, err)
	assert.Equal(t, 1, len(targetFolderInfo.GetChildren()))

	path, err := wlfs.ParsePortable(targetFolderInfo.GetChildren()[0].GetPortablePath())
	require.NoError(t, err)

	assert.Equal(t, "folder-to-move", path.Filename())
}

func TestDeleteFiles(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID and trash ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()
	trashID := userInfo.GetTrashID()

	// Create a folder to delete
	createdFolder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{
		ParentFolderID: homeID,
		NewFolderName:  "folder-to-delete",
	}).Execute()
	require.NoError(t, err)

	// First move to trash
	resp, err := client.FilesAPI.MoveFiles(t.Context()).Request(openapi.MoveFilesParams{
		FileIDs:     []string{createdFolder.GetId()},
		NewParentID: &trashID,
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Then delete permanently
	resp, err = client.FilesAPI.DeleteFiles(t.Context()).Request(openapi.FilesListParams{
		FileIDs: []string{createdFolder.GetId()},
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify folder no longer exists
	_, resp, err = client.FilesAPI.GetFile(t.Context(), createdFolder.GetId()).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestRestoreFiles(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)
	ctx, files := coreSetup.ctx, coreSetup.ctx.FileService

	home, err := files.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("admin", true))
	require.NoError(t, err)

	create := func(parent *file_model.WeblensFileImpl, name string, content ...[]byte) *file_model.WeblensFileImpl {
		f, err := files.CreateFile(ctx, parent, name, content...)
		require.NoError(t, err)

		return f
	}

	restore := func(at time.Time, file, parent *file_model.WeblensFileImpl) error {
		_, resp, err := client.FilesAPI.RestoreFiles(t.Context()).Request(openapi.RestoreFilesBody{
			FileIDs: []string{file.ID()}, NewParentID: openapi.PtrString(parent.ID()), Timestamp: openapi.PtrInt64(at.UnixMilli()),
		}).Execute()
		if err != nil {
			return netwrk.ReadError(ctx, resp, err)
		}

		return nil
	}

	// The time of a restore has milliseconds
	now := func() time.Time {
		time.Sleep(2 * time.Millisecond)
		defer time.Sleep(2 * time.Millisecond)

		return time.Now()
	}

	t.Run("folder with a lost file", func(t *testing.T) {
		folder, err := files.CreateFolder(ctx, home, "folder")
		require.NoError(t, err)
		inner, err := files.CreateFolder(ctx, folder, "inner")
		require.NoError(t, err)

		child, empty, lost := create(folder, "child", []byte("child")), create(inner, "empty"), create(folder, "lost", []byte("lost"))
		require.NoError(t, files.RenameFile(ctx, child, "renamed"))
		require.NoError(t, files.DeleteFiles(ctx, create(folder, "deleted before", []byte("deleted"))))

		before := now()

		require.NoError(t, files.DeleteFiles(ctx, folder))
		require.NoError(t, os.Remove(file_model.RestoreDirPath.Child(lost.GetContentID(), false).ToAbsolute()))

		// A file has the name
		create(home, "folder")

		conn := openSocket(t, "localhost:"+coreSetup.cnf.Port, client)
		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{Action: websocket_mod.ActionSubscribe, BroadcastType: websocket_mod.FolderSubscribe, SubscribeKey: home.ID()}))
		require.Eventually(t, func() bool {
			return len(ctx.ClientService.GetSubscribers(ctx, websocket_mod.FolderSubscribe, home.ID())) == 1
		}, 5*time.Second, time.Millisecond)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

		require.ErrorContains(t, restore(before, folder, home), "USERS:admin/folder/lost")

		// The clients get the restored folder with the size of its files
		restored := map[string]any{}
		for restored["portablePath"] != "USERS:admin/folder (1)/" || restored["size"] != float64(len("child")) {
			msg := websocket_mod.WsResponseInfo{}
			require.NoError(t, conn.ReadJSON(&msg))

			restored, _ = msg.Content["fileInfo"].(map[string]any)
		}

		// Each file has a new ID, and one event has all of them
		actions, err := history.GetActionsAtPathAfter(ctx, home.GetPortablePath().Child("folder (1)", true), before, history.GetActionsOptions{IncludeChildren: true})
		require.NoError(t, err)

		inInner, err := history.GetActionsAtPathAfter(ctx, home.GetPortablePath().Child("folder (1)", true).Child("inner", true), before, history.GetActionsOptions{IncludeChildren: true})
		require.NoError(t, err)

		originals := map[wlfs.Filepath]string{}

		for _, action := range append(actions, inInner...) {
			assert.Equal(t, history.FileRestore, action.ActionType)
			assert.Equal(t, actions[0].EventID, action.EventID)
			assert.Equal(t, "admin", action.Doer)
			assert.NotEqual(t, action.OldFileID, action.FileID)

			originals[action.Filepath] = action.OldFileID
		}

		path := home.GetPortablePath().Child("folder (1)", true)
		assert.Equal(t, map[wlfs.Filepath]string{
			path: folder.ID(), path.Child("renamed", false): child.ID(), path.Child("inner", true): inner.ID(), path.Child("inner", true).Child("empty", false): empty.ID(),
		}, originals)
	})

	t.Run("files with a taken name", func(t *testing.T) {
		trash, err := home.GetChild(file_model.UserTrashDirName)
		require.NoError(t, err)

		for name, test := range map[string]struct {
			past       [][]byte
			deleted    bool
			trashed    bool
			shareOwner string
			keepsShare bool
			want       string
		}{
			"deleted.txt":       {past: [][]byte{[]byte("original")}, deleted: true, shareOwner: "admin", want: "original"},
			"trashed.txt":       {past: [][]byte{[]byte("original")}, trashed: true, shareOwner: "admin", want: "original"},
			"foreign-share.txt": {past: [][]byte{[]byte("original")}, deleted: true, shareOwner: "other", keepsShare: true, want: "original"},
			"deleted-empty.txt": {deleted: true, shareOwner: "admin", want: ""},
			"filled-empty.txt":  {shareOwner: "admin", keepsShare: true, want: "new content of " + "filled-empty.txt"},
		} {
			file := create(home, name, test.past...)

			fileShare, err := share.NewFileShare(ctx, file.ID(), &user_model.User{Username: test.shareOwner}, nil, false, false, false)
			require.NoError(t, err)
			require.NoError(t, share.SaveFileShare(ctx, fileShare))

			// The history can have the size from before a file had content
			action, err := history.GetLastActionByFileIDBefore(ctx, file.ID(), time.Now())
			require.NoError(t, err)

			action.Size = 0
			require.NoError(t, history.UpdateAction(ctx, &action))

			before := now()

			if test.deleted {
				require.NoError(t, files.DeleteFiles(ctx, file))
			} else if test.trashed {
				require.NoError(t, files.MoveFiles(ctx, []*file_model.WeblensFileImpl{file}, trash))
			}

			// Either a new file takes the name of the past one, or the file is changed outside of Weblens
			if test.deleted || test.trashed {
				create(home, name, []byte("new content of "+name))
			} else {
				require.NoError(t, os.WriteFile(file.GetPortablePath().ToAbsolute(), []byte("new content of "+name), 0o600))
			}

			require.NoError(t, restore(before, file, home))

			restored, err := home.GetChild(name + " (1)")
			require.NoError(t, err)
			content, err := os.ReadFile(restored.GetPortablePath().ToAbsolute())
			require.NoError(t, err)
			assert.Equal(t, test.want, string(content))

			sharedFile := restored
			if test.keepsShare {
				sharedFile = file
			}

			fileShare, err = share.GetShareByID(ctx, fileShare.ShareID)
			require.NoError(t, err)
			assert.Equal(t, sharedFile.ID(), fileShare.FileID)
		}

		// The history shows a restored empty file, which can be restored again
		past, err := journal.GetPastFileByID(ctx, home.ID(), time.Now())
		require.NoError(t, err)

		pastEmpty, err := past.GetChild("deleted-empty.txt (1)")
		require.NoError(t, err)
		require.NoError(t, restore(now(), pastEmpty, home))

		_, err = home.GetChild("deleted-empty.txt (1) (1)")
		require.NoError(t, err)

		// There is no free name for this one
		long := create(home, strings.Repeat("x", 255))
		require.ErrorContains(t, restore(now(), long, home), file_model.ErrInvalidFilename.Error())
	})

	t.Run("folder into itself, at a time in the future", func(t *testing.T) {
		folder, err := files.CreateFolder(ctx, home, "outer")
		require.NoError(t, err)
		inner, err := files.CreateFolder(ctx, folder, "inner")
		require.NoError(t, err)
		require.NoError(t, restore(now().Add(time.Hour), folder, inner))

		restored, err := inner.GetChild("outer")
		require.NoError(t, err)
		restored, err = restored.GetChild("inner")
		require.NoError(t, err)
		assert.Empty(t, restored.GetChildren())
	})
}

// declaredLength is a transport that declares a body of this length. It only sends the body if the server asks for it.
type declaredLength int64

func (l declaredLength) RoundTrip(req *http.Request) (*http.Response, error) {
	req.ContentLength = int64(l)
	req.Header.Set("Expect", "100-continue")

	return (&http.Transport{ExpectContinueTimeout: time.Minute}).RoundTrip(req)
}

func TestDownloadFile(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user to find their home folder ID
	userInfo, _, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	homeID := userInfo.GetHomeID()
	require.NotEmpty(t, homeID)

	// Uploads that wait for their client do not keep other tasks from running.
	for range coreSetup.cnf.WorkerCount + 1 {
		idleUpload, _, err := client.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
			RootFolderID: openapi.PtrString(homeID),
			ChunkSize:    openapi.PtrInt64(1),
		}).Execute()
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			return coreSetup.ctx.TaskService.GetTask(idleUpload.GetUploadID()).QueueState() == task.Executing
		}, 5*time.Second, 10*time.Millisecond)
	}

	// Upload a real JPEG image
	cwd, err := os.Getwd()
	require.NoError(t, err)

	repoRoot := filepath.Dir(cwd)
	imgPath := filepath.Join(repoRoot, "images", "testMedia", "IMG_3973.JPG")

	imgStat, err := os.Stat(imgPath)
	require.NoError(t, err)

	uploadInfo, _, err := client.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
		RootFolderID: openapi.PtrString(homeID),
		ChunkSize:    openapi.PtrInt64(imgStat.Size()),
	}).Execute()
	require.NoError(t, err)

	uploadID := uploadInfo.GetUploadID()
	require.NotEmpty(t, uploadID)

	folderInfo, _, err := client.FilesAPI.AddFilesToUpload(t.Context(), uploadID).Request(openapi.NewFilesParams{
		NewFiles: []openapi.NewFileParams{
			{
				NewFileName:    openapi.PtrString("album"),
				ParentFolderID: openapi.PtrString(homeID),
				IsDir:          openapi.PtrBool(true),
			},
		},
	}).Execute()
	require.NoError(t, err)
	require.Len(t, folderInfo.GetFileIDs(), 1)

	folderID := folderInfo.GetFileIDs()[0]

	filesInfo, _, err := client.FilesAPI.AddFilesToUpload(t.Context(), uploadID).Request(openapi.NewFilesParams{
		NewFiles: []openapi.NewFileParams{
			{
				NewFileName:    openapi.PtrString("IMG_3973.JPG"),
				ParentFolderID: openapi.PtrString(folderID),
				FileSize:       openapi.PtrInt64(imgStat.Size()),
				IsDir:          openapi.PtrBool(false),
			},
		},
	}).Execute()
	require.NoError(t, err)

	fileIDs := filesInfo.GetFileIDs()
	require.Len(t, fileIDs, 1)

	uploadedFileID := fileIDs[0]

	// The folder gets a new name while the file is uploading
	_, err = client.FilesAPI.UpdateFile(t.Context(), folderID).Request(openapi.UpdateFileParams{NewName: openapi.PtrString("renamed")}).Execute()
	require.NoError(t, err)

	// The history does not have the unfinished file
	_, err = journal.GetPastFileByID(coreSetup.ctx, uploadedFileID, time.Now())
	assert.ErrorIs(t, err, file_model.ErrFileNotFound)

	pastFolder, err := journal.GetPastFileByID(coreSetup.ctx, folderID, time.Now())
	require.NoError(t, err)
	assert.Empty(t, pastFolder.GetChildren())

	imgBytes, err := os.ReadFile(imgPath)
	require.NoError(t, err)

	hugeChunk, err := os.Open(imgPath)
	require.NoError(t, err)

	hugeClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)
	hugeClient.GetConfig().HTTPClient = &http.Client{Transport: declaredLength(math.MaxInt64)}

	resp, _ := hugeClient.FilesAPI.UploadFileChunk(t.Context(), uploadID, uploadedFileID).
		Chunk(hugeChunk).
		ContentRange(fmt.Sprintf("bytes=0-%d/%d", len(imgBytes)-1, len(imgBytes))).
		Execute()
	require.NotNil(t, resp)
	require.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)

	// A chunk that is out of bounds, empty or not as long as its range is rejected and does not affect the upload.
	// A client that gets no response sends the same bytes again in smaller chunks, so chunks can repeat or overlap.
	size, half, quarter := len(imgBytes), len(imgBytes)/2, len(imgBytes)/4
	for _, c := range []struct{ start, end, sendUntil, wantStatus int }{
		{0, size, size, http.StatusRequestedRangeNotSatisfiable},
		{0, half - 1, 0, http.StatusBadRequest},
		{0, half - 1, size, http.StatusBadRequest},
		{half, size - 1, size, http.StatusRequestedRangeNotSatisfiable},
		{0, half - 1, half, http.StatusOK},
		{0, quarter - 1, quarter, http.StatusOK},
		{quarter, half + quarter - 1, half + quarter, http.StatusOK},
		{half + quarter, size - 1, size, http.StatusOK},
	} {
		chunkPath := filepath.Join(t.TempDir(), "chunk")
		require.NoError(t, os.WriteFile(chunkPath, imgBytes[c.start:c.sendUntil], 0o600))

		// The generated client closes the chunk file.
		chunk, err := os.Open(chunkPath)
		require.NoError(t, err)

		resp, _ := client.FilesAPI.UploadFileChunk(t.Context(), uploadID, uploadedFileID).
			Chunk(chunk).
			ContentRange(fmt.Sprintf("bytes=%d-%d/%d", c.start, c.end, size)).
			Execute()
		require.NotNil(t, resp)
		require.Equal(t, c.wantStatus, resp.StatusCode)
	}

	_, err = client.FilesAPI.GetUploadResult(t.Context(), uploadID).Execute()
	require.NoError(t, err)

	// The upload starts a scan of the new folder, which ends after its photo is indexed.
	require.Eventually(t, func() bool {
		scans := coreSetup.ctx.TaskService.GetTasksByJobName(job.ScanDirectoryTask)
		if len(scans) != 1 {
			return false
		}

		_, exitStatus := scans[0].Status()

		return exitStatus == task.TaskSuccess
	}, 10*time.Second, 10*time.Millisecond)

	uploadedFile, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, uploadedFileID)
	require.NoError(t, err)

	written, err := os.ReadFile(uploadedFile.GetPortablePath().ToAbsolute())
	require.NoError(t, err)
	assert.True(t, bytes.Equal(written, imgBytes), "the stored file should equal the uploaded file")

	contentID, err := file_model.GenerateContentID(t.Context(), file_model.NewWeblensFile(file_model.NewFileOptions{Path: uploadedFile.GetPortablePath()}))
	require.NoError(t, err)
	assert.Equal(t, contentID, uploadedFile.GetContentID())

	// The history has the complete file, by its own ID and as a child of the folder
	pastFile, err := journal.GetPastFileByID(coreSetup.ctx, uploadedFileID, time.Now())
	require.NoError(t, err)

	pastFolder, err = journal.GetPastFileByID(coreSetup.ctx, folderID, time.Now())
	require.NoError(t, err)
	require.Len(t, pastFolder.GetChildren(), 1)

	for _, f := range []*file_model.WeblensFileImpl{pastFile, pastFolder.GetChildren()[0]} {
		assert.Equal(t, uploadedFile.GetPortablePath(), f.GetPortablePath())
		assert.Equal(t, contentID, f.GetContentID())
		assert.EqualValues(t, size, f.Size())
	}

	home, err := coreSetup.ctx.FileService.GetFileByID(coreSetup.ctx, homeID)
	require.NoError(t, err)

	const text = "0123456789"

	startUpload := func(t *testing.T) string {
		t.Helper()

		uploadInfo, _, err := client.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
			RootFolderID: openapi.PtrString(homeID),
			ChunkSize:    openapi.PtrInt64(1024),
		}).Execute()
		require.NoError(t, err)

		return uploadInfo.GetUploadID()
	}

	addTextFiles := func(t *testing.T, uploadID string, names ...string) (*http.Response, []string) {
		t.Helper()

		newFiles := make([]openapi.NewFileParams, 0, len(names))
		for _, name := range names {
			newFiles = append(newFiles, openapi.NewFileParams{
				NewFileName:    openapi.PtrString(name),
				ParentFolderID: openapi.PtrString(homeID),
				FileSize:       openapi.PtrInt64(int64(len(text))),
			})
		}

		filesInfo, resp, _ := client.FilesAPI.AddFilesToUpload(t.Context(), uploadID).
			Request(openapi.NewFilesParams{NewFiles: newFiles}).
			Execute()

		return resp, filesInfo.GetFileIDs()
	}

	sendText := func(t *testing.T, uploadID, fileID string) *http.Response {
		t.Helper()

		chunkPath := filepath.Join(t.TempDir(), "chunk")
		require.NoError(t, os.WriteFile(chunkPath, []byte(text), 0o600))

		chunk, err := os.Open(chunkPath)
		require.NoError(t, err)

		resp, _ := client.FilesAPI.UploadFileChunk(t.Context(), uploadID, fileID).
			Chunk(chunk).
			ContentRange(fmt.Sprintf("bytes=0-%d/%d", len(text)-1, len(text))).
			Execute()
		require.NotNil(t, resp)

		return resp
	}

	t.Run("chunks for a canceled upload are rejected", func(t *testing.T) {
		uploadID := startUpload(t)
		_, fileIDs := addTextFiles(t, uploadID, "canceled.txt")
		require.Len(t, fileIDs, 1)

		coreSetup.ctx.TaskService.GetTask(uploadID).Cancel()

		assert.Equal(t, http.StatusNotFound, sendText(t, uploadID, fileIDs[0]).StatusCode)

		// The incomplete file is removed
		require.Eventually(t, func() bool {
			_, err := os.Stat(home.GetPortablePath().Child("canceled.txt", false).ToAbsolute())

			return os.IsNotExist(err)
		}, 5*time.Second, 10*time.Millisecond)
	})

	t.Run("a failed upload only removes its incomplete files", func(t *testing.T) {
		fs := coreSetup.ctx.FileService

		uploadID := startUpload(t)

		_, fileIDs := addTextFiles(t, uploadID, "incomplete.txt", "replaced.txt", "trashed.txt", "complete.txt")
		require.Len(t, fileIDs, 4)

		files := make([]*file_model.WeblensFileImpl, len(fileIDs))
		for i, id := range fileIDs {
			files[i], err = fs.GetFileByID(coreSetup.ctx, id)
			require.NoError(t, err)
		}

		incomplete, replaced, trashed, complete := files[0], files[1], files[2], files[3]

		require.NoError(t, fs.DeleteFiles(coreSetup.ctx, replaced))

		replacement, err := fs.CreateFile(coreSetup.ctx, home, "replaced.txt", []byte("replacement"))
		require.NoError(t, err)

		sendText(t, uploadID, replaced.ID())

		trash, err := home.GetChild(file_model.UserTrashDirName)
		require.NoError(t, err)
		require.NoError(t, fs.MoveFiles(coreSetup.ctx, []*file_model.WeblensFileImpl{trashed}, trash))

		// Make the upload fail, because MongoDB refuses the history entry of the complete file
		setHistoryValidator := func(validator bson.M) {
			err := coreSetup.ctx.DB.RunCommand(t.Context(), bson.D{{Key: "collMod", Value: history.FileHistoryCollectionKey}, {Key: "validator", Value: validator}}).Err()
			require.NoError(t, err)
		}

		setHistoryValidator(bson.M{"fileID": bson.M{"$ne": complete.ID()}})
		sendText(t, uploadID, complete.ID())

		// The cleanup removes the trashed file from the disk as its last step
		require.Eventually(t, func() bool {
			_, err := os.Stat(trashed.GetPortablePath().ToAbsolute())

			return os.IsNotExist(err)
		}, 5*time.Second, 10*time.Millisecond)

		// The delete of the trashed file ends its entry in the history. The other incomplete file never had one.
		action, err := history.GetLastActionByFileIDBefore(coreSetup.ctx, trashed.ID(), time.Now())
		require.NoError(t, err)
		assert.Equal(t, history.FileDelete, action.ActionType)

		_, err = history.GetActionAtFilepath(coreSetup.ctx, incomplete.GetPortablePath())
		assert.True(t, db.IsNotFound(err))

		assert.NoFileExists(t, incomplete.GetPortablePath().ToAbsolute())
		assert.FileExists(t, complete.GetPortablePath().ToAbsolute())
		setHistoryValidator(bson.M{})

		content, err := os.ReadFile(replacement.GetPortablePath().ToAbsolute())
		require.NoError(t, err)
		assert.Equal(t, "replacement", string(content))
	})

	t.Run("a file added while the upload ends is stored or refused", func(t *testing.T) {
		for i := range 50 {
			uploadID := startUpload(t)
			_, firstIDs := addTextFiles(t, uploadID, fmt.Sprintf("first-%d.txt", i))
			require.Len(t, firstIDs, 1)

			sent := make(chan struct{})

			go func() {
				defer close(sent)

				sendText(t, uploadID, firstIDs[0])
			}()

			// The growing delay makes the second file arrive before, while and after the upload ends.
			time.Sleep(time.Duration(i) * 100 * time.Microsecond)

			secondPath := home.GetPortablePath().Child(fmt.Sprintf("second-%d.txt", i), false)
			resp, secondIDs := addTextFiles(t, uploadID, secondPath.Filename())

			<-sent

			if len(secondIDs) == 0 {
				assert.Equal(t, http.StatusNotFound, resp.StatusCode)
				assert.NoFileExists(t, secondPath.ToAbsolute())

				_, err := history.GetActionAtFilepath(coreSetup.ctx, secondPath)
				assert.True(t, db.IsNotFound(err))

				continue
			}

			assert.Equal(t, http.StatusOK, sendText(t, uploadID, secondIDs[0]).StatusCode)

			_, err := client.FilesAPI.GetUploadResult(t.Context(), uploadID).Execute()
			require.NoError(t, err)

			stored, err := os.ReadFile(secondPath.ToAbsolute())
			require.NoError(t, err)
			assert.Equal(t, text, string(stored))
		}
	})

	// Table-driven subtests for the generated client
	tests := []struct {
		name           string
		fileID         string
		format         *string
		quality        *int32
		isTakeout      *bool
		expectError    bool
		expectedStatus int
	}{
		{
			name:           "basic download",
			fileID:         uploadedFileID,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "non-existent file",
			fileID:         "non-existent-id",
			expectError:    true,
			expectedStatus: http.StatusNotFound,
		},
		{
			name:           "invalid format",
			fileID:         uploadedFileID,
			format:         openapi.PtrString("not/real"),
			expectError:    true,
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "format image/webp",
			fileID:         uploadedFileID,
			format:         openapi.PtrString("image/webp"),
			expectedStatus: http.StatusOK,
		},
		{
			name:           "isTakeout true",
			fileID:         uploadedFileID,
			isTakeout:      openapi.PtrBool(true),
			expectedStatus: http.StatusOK,
		},
		{
			name:           "isTakeout false",
			fileID:         uploadedFileID,
			isTakeout:      openapi.PtrBool(false),
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := client.FilesAPI.DownloadFile(t.Context(), tt.fileID)
			if tt.format != nil {
				req = req.Format(*tt.format)
			}

			if tt.quality != nil {
				req = req.Quality(*tt.quality)
			}

			if tt.isTakeout != nil {
				req = req.IsTakeout(*tt.isTakeout)
			}

			_, resp, err := req.Execute()
			if tt.expectError {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tt.expectedStatus, resp.StatusCode)
		})
	}

	t.Run("an upload does not time out while its bytes arrive", func(t *testing.T) {
		const idleTimeout = time.Second

		user, err := user_model.GetUserByUsername(coreSetup.ctx, userInfo.GetUsername())
		require.NoError(t, err)

		upload, err := coreSetup.ctx.TaskService.DispatchJob(coreSetup.ctx, job.UploadFilesTask, job.UploadFilesMeta{
			ChunkStream:   make(chan job.FileChunk),
			Activity:      make(chan struct{}, 1),
			IdleTimeout:   idleTimeout,
			BytesReceived: map[string]int64{},
			User:          user,
			RootFolderID:  homeID,
			ChunkSize:     1,
		}, nil)
		require.NoError(t, err)

		filesInfo, _, err := client.FilesAPI.AddFilesToUpload(t.Context(), upload.ID()).Request(openapi.NewFilesParams{
			NewFiles: []openapi.NewFileParams{{
				NewFileName:    openapi.PtrString("slow.bin"),
				ParentFolderID: openapi.PtrString(homeID),
				FileSize:       openapi.PtrInt64(int64(size)),
			}},
		}).Execute()
		require.NoError(t, err)

		chunk, err := os.Open(imgPath)
		require.NoError(t, err)

		slowClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)
		slowClient.GetConfig().HTTPClient = &http.Client{Transport: slowTransport{perByte: idleTimeout * 5 / 4 / time.Duration(size)}}

		_, err = slowClient.FilesAPI.UploadFileChunk(t.Context(), upload.ID(), filesInfo.GetFileIDs()[0]).
			Chunk(chunk).
			ContentRange(fmt.Sprintf("bytes=0-%d/%d", size-1, size)).
			Execute()
		require.NoError(t, err)

		_, err = client.FilesAPI.GetUploadResult(t.Context(), upload.ID()).Execute()
		require.NoError(t, err)
	})

	// Raw HTTP request for invalid quality (client can't send non-numeric quality)
	t.Run("invalid quality string", func(t *testing.T) {
		url := fmt.Sprintf("%s/api/v1/files/%s/download?format=image/jpeg&quality=abc", coreSetup.address, uploadedFileID)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		require.NoError(t, err)

		req.Header.Set("Authorization", "Bearer "+coreSetup.token)

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)

		defer func() { _ = resp.Body.Close() }()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
}

// slowTransport takes a fixed time for each byte of a request body.
type slowTransport struct{ perByte time.Duration }

type slowBody struct {
	io.ReadCloser
	slowTransport
}

func (s slowTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Body = slowBody{req.Body, s}

	return http.DefaultTransport.RoundTrip(req)
}

func (b slowBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	time.Sleep(time.Duration(n) * b.perByte)

	return n, err
}

// TestNewFileUpload_RejectsForeignParentFolder verifies that a user cannot
// write files into another user's folder by supplying a foreign ParentFolderID
// in AddFilesToUpload. The upload task may belong to the attacker, but each
// file's parent must be re-validated against the requester's permissions.
func TestNewFileUpload_RejectsForeignParentFolder(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	adminClient := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	adminUser, _, err := adminClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	adminHomeID := adminUser.GetHomeID()
	require.NotEmpty(t, adminHomeID)

	autoActivate := true
	_, err = adminClient.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "attacker",
		Password:     "TestPass123",
		FullName:     "Attacker User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	attackerToken, err := auth.GenerateNewToken(coreSetup.ctx, "attacker-token", "attacker")
	require.NoError(t, err)

	attackerClient := getAPIClientFromConfig(coreSetup.cnf, base64.StdEncoding.EncodeToString(attackerToken.Token[:]))

	attackerUser, _, err := attackerClient.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)

	attackerHomeID := attackerUser.GetHomeID()
	require.NotEmpty(t, attackerHomeID)

	uploadInfo, _, err := attackerClient.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
		RootFolderID: openapi.PtrString(attackerHomeID),
		ChunkSize:    openapi.PtrInt64(1024),
	}).Execute()
	require.NoError(t, err, "attacker should be allowed to start an upload on their own folder")

	uploadID := uploadInfo.GetUploadID()
	require.NotEmpty(t, uploadID)

	_, resp, err := attackerClient.FilesAPI.AddFilesToUpload(t.Context(), uploadID).Request(openapi.NewFilesParams{
		NewFiles: []openapi.NewFileParams{
			{
				NewFileName:    openapi.PtrString("evil.txt"),
				ParentFolderID: openapi.PtrString(adminHomeID),
				FileSize:       openapi.PtrInt64(10),
				IsDir:          openapi.PtrBool(false),
			},
		},
	}).Execute()
	assert.Error(t, err, "attacker must not be able to write into admin's folder")
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// The attacker can write to their own home, but it is outside the root of this upload.
	uploadInfo, _, err = attackerClient.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
		RootFolderID: openapi.PtrString(attackerUser.GetTrashID()),
		ChunkSize:    openapi.PtrInt64(1024),
	}).Execute()
	require.NoError(t, err)

	_, resp, _ = attackerClient.FilesAPI.AddFilesToUpload(t.Context(), uploadInfo.GetUploadID()).Request(openapi.NewFilesParams{
		NewFiles: []openapi.NewFileParams{{
			NewFileName:    openapi.PtrString("outside.txt"),
			ParentFolderID: openapi.PtrString(attackerHomeID),
			FileSize:       openapi.PtrInt64(10),
		}},
	}).Execute()
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	folderInfo, _, err := adminClient.FolderAPI.GetFolder(t.Context(), adminHomeID).Execute()
	require.NoError(t, err)

	childNames := make([]string, 0, len(folderInfo.GetChildren()))

	for _, child := range folderInfo.GetChildren() {
		path, err := wlfs.ParsePortable(child.GetPortablePath())
		require.NoError(t, err)

		childNames = append(childNames, path.Filename())
	}

	assert.NotContains(t, childNames, "evil.txt", "no file should have been created in admin home")

	t.Run("another user, or chunks for foreign or finished files, do not affect the upload", func(t *testing.T) {
		newFile := func(name string) openapi.NewFileParams {
			return openapi.NewFileParams{
				NewFileName:    openapi.PtrString(name),
				ParentFolderID: openapi.PtrString(attackerHomeID),
				FileSize:       openapi.PtrInt64(10),
			}
		}

		_, resp, _ := adminClient.FilesAPI.AddFilesToUpload(t.Context(), uploadID).
			Request(openapi.NewFilesParams{NewFiles: []openapi.NewFileParams{newFile("other.txt")}}).
			Execute()
		require.NotNil(t, resp)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		filesInfo, _, err := attackerClient.FilesAPI.AddFilesToUpload(t.Context(), uploadID).
			Request(openapi.NewFilesParams{NewFiles: []openapi.NewFileParams{newFile("first.txt"), newFile("second.txt")}}).
			Execute()
		require.NoError(t, err)

		fileIDs := filesInfo.GetFileIDs()
		require.Len(t, fileIDs, 2)

		chunkPath := filepath.Join(t.TempDir(), "chunk")
		require.NoError(t, os.WriteFile(chunkPath, []byte("0123456789"), 0o600))

		for _, c := range []struct {
			client     *openapi.APIClient
			fileID     string
			wantStatus int
		}{
			{attackerClient, adminHomeID, http.StatusNotFound},
			{adminClient, fileIDs[0], http.StatusNotFound},
			{attackerClient, fileIDs[0], http.StatusOK},
			{attackerClient, fileIDs[0], http.StatusOK},
			{attackerClient, fileIDs[1], http.StatusOK},
		} {
			// The generated client closes the chunk file.
			chunk, err := os.Open(chunkPath)
			require.NoError(t, err)

			resp, _ := c.client.FilesAPI.UploadFileChunk(t.Context(), uploadID, c.fileID).
				Chunk(chunk).
				ContentRange("bytes=0-9/10").
				Execute()
			require.NotNil(t, resp)
			assert.Equal(t, c.wantStatus, resp.StatusCode)
		}

		_, err = attackerClient.FilesAPI.GetUploadResult(t.Context(), uploadID).Execute()
		require.NoError(t, err)

		resp, _ = adminClient.FilesAPI.GetUploadResult(t.Context(), uploadID).Execute()
		require.NotNil(t, resp)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		_, exitStatus := coreSetup.ctx.TaskService.GetTask(uploadID).Status()
		assert.Equal(t, task.TaskSuccess, exitStatus)
	})

	t.Run("the result of an upload that did not succeed is an error", func(t *testing.T) {
		uploadInfo, _, err := attackerClient.FilesAPI.StartUpload(t.Context()).Request(openapi.NewUploadParams{
			RootFolderID: openapi.PtrString(attackerHomeID),
			ChunkSize:    openapi.PtrInt64(1024),
		}).Execute()
		require.NoError(t, err)

		coreSetup.ctx.TaskService.GetTask(uploadInfo.GetUploadID()).Cancel()

		resp, _ := attackerClient.FilesAPI.GetUploadResult(t.Context(), uploadInfo.GetUploadID()).Execute()
		require.NotNil(t, resp)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
}
