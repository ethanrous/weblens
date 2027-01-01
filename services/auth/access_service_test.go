package auth_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	session_model "github.com/ethanrous/weblens/models/session"
	share_model "github.com/ethanrous/weblens/models/share"
	task_model "github.com/ethanrous/weblens/models/task"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/services/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestCanUserAccessFile_OwnerAccess(t *testing.T) {
	ctx := context.Background()

	// Create a test user
	testUser := &user_model.User{
		Username:  "testuser",
		UserPerms: user_model.UserPermissionBasic,
	}

	// Create a file owned by testuser
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:    filepath,
		MemOnly: true,
	})

	// Owner should have full access without a share
	perms, err := auth.CanUserAccessFile(ctx, testUser, file, nil)
	require.NoError(t, err)
	assert.True(t, perms.CanView)
	assert.True(t, perms.CanDownload)
	assert.True(t, perms.CanEdit)
	assert.True(t, perms.CanDelete)
}

func TestCanUserAccessFile_NilUser(t *testing.T) {
	ctx := context.Background()

	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	// Nil user should return ErrMustAuthenticate, not panic
	_, err := auth.CanUserAccessFile(ctx, nil, file, nil)
	assert.Error(t, err)
	assert.ErrorIs(t, err, auth.ErrMustAuthenticate)
}

func TestCanUserAccessFile_NonOwnerNoShare(t *testing.T) {
	ctx := context.Background()

	// Create users
	fileOwner := &user_model.User{Username: "fileowner", UserPerms: user_model.UserPermissionBasic}
	otherUser := &user_model.User{Username: "otheruser", UserPerms: user_model.UserPermissionBasic}

	// Create a file owned by fileowner
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "fileowner/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:    filepath,
		MemOnly: true,
	})
	_ = fileOwner // Used to indicate ownership via path

	// Other user without share should not have access
	_, err := auth.CanUserAccessFile(ctx, otherUser, file, nil)
	assert.Error(t, err)
}

func TestCanUserAccessFile_PublicUser_PublicShare(t *testing.T) {
	ctx := context.Background()

	// Create a public user
	publicUser := &user_model.User{Username: user_model.PublicUserName}

	// Create a file
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	// Create a public share for this file. Mirror the Permissions map that
	// production SetPublic writes so the access path returns real perms,
	// not nil. See models/share/file_share.go:214.
	share := &share_model.FileShare{
		ShareID: primitive.NewObjectID(),
		FileID:  file.ID(),
		Public:  true,
		Enabled: true,
		Permissions: map[string]*share_model.Permissions{
			user_model.PublicUserName: share_model.NewPermissions(),
		},
	}

	// Public user should be able to access public share
	perms, err := auth.CanUserAccessFile(ctx, publicUser, file, share)
	require.NoError(t, err)
	assert.True(t, perms.CanView)
	assert.True(t, perms.CanDownload)

	// A signed-in user who is not an accessor gets the public permissions only
	otherUser := &user_model.User{Username: "otheruser", UserPerms: user_model.UserPermissionBasic}
	_, err = auth.CanUserAccessFile(ctx, otherUser, file, share, share_model.SharePermissionEdit)
	assert.ErrorIs(t, err, auth.ErrFileAccessNotPermitted)
}

func TestCanUserAccessFile_PublicUser_PrivateShare(t *testing.T) {
	ctx := context.Background()

	// Create a public user
	publicUser := &user_model.User{Username: user_model.PublicUserName}

	// Create a file
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	// Permissions of the public user only count while the share is public
	share := &share_model.FileShare{
		ShareID:     primitive.NewObjectID(),
		FileID:      file.ID(),
		Public:      false,
		Enabled:     true,
		Permissions: map[string]*share_model.Permissions{user_model.PublicUserName: share_model.NewPermissions()},
	}

	// Public user should not be able to access private share
	_, err := auth.CanUserAccessFile(ctx, publicUser, file, share)
	assert.Error(t, err)
}

func TestCanUserAccessFile_PublicUser_CacheFile(t *testing.T) {
	cacheFile := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       file_model.ThumbsDirPath.Child("content-thumbnail.webp", false),
		MemOnly:    true,
		GenerateID: true,
	})

	_, err := auth.CanUserAccessFile(context.Background(), user_model.GetPublicUser(), cacheFile, nil)
	assert.ErrorIs(t, err, auth.ErrFileAccessNotPermitted)
}

func TestCanUserAccessFile_PublicShare_NoPublicPerms(t *testing.T) {
	ctx := context.Background()

	// A regular signed-in user who is not the owner and not in the share's accessors.
	otherUser := &user_model.User{Username: "otheruser", UserPerms: user_model.UserPermissionBasic}

	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "fileowner/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	share := &share_model.FileShare{
		ShareID: primitive.NewObjectID(),
		FileID:  file.ID(),
		Public:  true,
		Enabled: true,
	}

	perms, err := auth.CanUserAccessFile(ctx, otherUser, file, share)
	require.NoError(t, err)
	assert.True(t, perms.CanView)
}

func TestCanUserAccessFile_SystemUser(t *testing.T) {
	ctx := context.Background()

	// Create the WEBLENS system user
	systemUser := &user_model.User{
		Username:  "WEBLENS",
		UserPerms: user_model.UserPermissionSystem,
	}

	// Create a file
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "anyuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	// Create any share (doesn't matter)
	share := &share_model.FileShare{
		ShareID: primitive.NewObjectID(),
		FileID:  file.ID(),
		Public:  true,
		Enabled: true,
	}

	// System user should have full access
	perms, err := auth.CanUserAccessFile(ctx, systemUser, file, share)
	require.NoError(t, err)
	assert.True(t, perms.CanView)
	assert.True(t, perms.CanDownload)
	assert.True(t, perms.CanEdit)
	assert.True(t, perms.CanDelete)
}

func TestCanUserAccessTask_NoSignedInRequester(t *testing.T) {
	ctx, cancel := task_model.NewTestContextWithCancel()
	defer cancel()

	pool := task_model.NewTestWorkerPool(1)
	pool.Run(ctx)

	for _, username := range []string{"", user_model.PublicUserName, user_model.UnknownUserName} {
		jobName := "job-" + username
		pool.RegisterJob(jobName, func(*task_model.Task) {})

		tsk, err := pool.DispatchJob(context.WithValue(ctx, context_mod.RequestDoerKey, username), jobName, task_model.NewTestMetadata(jobName), nil)
		require.NoError(t, err)
		assert.False(t, auth.CanUserAccessTask(ctx, &user_model.User{Username: username}, tsk, nil), "requester %q", username)
	}
}

func TestCanUserAccessTask_SharedTask(t *testing.T) {
	ctx, cancel := task_model.NewTestContextWithCancel()
	defer cancel()

	pool := task_model.NewTestWorkerPool(1)
	pool.Run(ctx)
	pool.RegisterJob("job", func(tsk *task_model.Task) { <-tsk.Ctx.Done() })

	var tsk *task_model.Task

	for _, username := range []string{"alice", "bob"} {
		var err error

		tsk, err = pool.DispatchJob(context.WithValue(ctx, context_mod.RequestDoerKey, username), "job", task_model.NewTestMetadata("job"), nil)
		require.NoError(t, err)
	}

	for username, want := range map[string]bool{"alice": true, "bob": true, "carol": false} {
		assert.Equal(t, want, auth.CanUserAccessTask(ctx, &user_model.User{Username: username}, tsk, nil), username)
	}
}

func TestCanUserModifyShare(t *testing.T) {
	t.Run("owner can modify share", func(t *testing.T) {
		user := &user_model.User{Username: "shareowner"}
		share := share_model.FileShare{
			Owner: "shareowner",
		}

		assert.True(t, auth.CanUserModifyShare(user, share))
	})

	t.Run("non-owner cannot modify share", func(t *testing.T) {
		user := &user_model.User{Username: "otheruser"}
		share := share_model.FileShare{
			Owner: "shareowner",
		}

		assert.False(t, auth.CanUserModifyShare(user, share))
	})

	t.Run("admin cannot modify share they do not own", func(t *testing.T) {
		admin := &user_model.User{Username: "admin", UserPerms: user_model.UserPermissionAdmin}
		share := share_model.FileShare{
			Owner: "shareowner",
		}

		assert.False(t, auth.CanUserModifyShare(admin, share))
	})
}

func TestGenerateJWTCookie(t *testing.T) {
	t.Run("generates valid cookie string with security flags", func(t *testing.T) {
		session := &session_model.Session{ID: "session-id", Expires: time.Now().Add(time.Hour)}

		cookie, err := auth.GenerateJWTCookie(session, true)
		require.NoError(t, err)
		assert.Contains(t, cookie, "weblens-session-token=")
		assert.Contains(t, cookie, "Path=/")
		assert.Contains(t, cookie, "Expires=")
		assert.Contains(t, cookie, "HttpOnly")
		assert.Contains(t, cookie, "Secure")
		assert.Contains(t, cookie, "SameSite=Lax")
	})
}

func TestGenerateUserCookie(t *testing.T) {
	t.Run("generates user cookie with security flags", func(t *testing.T) {
		user := &user_model.User{Username: "testuser"}

		cookie := auth.GenerateUserCookie(user, true)
		assert.Contains(t, cookie, "weblens-user-name=testuser")
		assert.Contains(t, cookie, "Path=/")
		assert.Contains(t, cookie, "Expires=")
		assert.Contains(t, cookie, "Secure")
		assert.Contains(t, cookie, "SameSite=Lax")
	})
}

func TestGetUserFromAuthHeader_InvalidFormat(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name   string
		header string
		status int
	}{
		{"empty header", "", http.StatusBadRequest},
		{"no bearer prefix", "sometoken", http.StatusBadRequest},
		{"short header", "Bear", http.StatusBadRequest},
		{"wrong prefix", "Basic sometoken", http.StatusBadRequest},
		{"no key", "Bearer ", http.StatusUnauthorized},
		{"key that is not base64", "Bearer wrong", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := auth.GetUserFromAuthHeader(ctx, tt.header)
			assert.Error(t, err)

			status, _ := wlerrors.AsStatus(err, 0)
			assert.Equal(t, tt.status, status)
		})
	}
}

func TestCanUserAccessFile_DisabledShare(t *testing.T) {
	ctx := context.Background()

	// Create users
	otherUser := &user_model.User{Username: "otheruser", UserPerms: user_model.UserPermissionBasic}

	// Create a file
	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	// Create a disabled share
	share := &share_model.FileShare{
		ShareID: primitive.NewObjectID(),
		FileID:  file.ID(),
		Public:  true,
		Enabled: false, // Disabled
	}

	// User should not be able to access disabled share
	_, err := auth.CanUserAccessFile(ctx, otherUser, file, share)
	assert.Error(t, err)
}

func TestCanUserAccessFile_WrongFileForShare(t *testing.T) {
	ctx := context.Background()

	otherUser := &user_model.User{Username: "otheruser", UserPerms: user_model.UserPermissionBasic}

	// Create file A
	filepathA := file_system.BuildFilePath(file_model.UsersTreeKey, "testuser/photos/imageA.jpg")
	fileA := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepathA,
		MemOnly:    true,
		GenerateID: true,
	})

	// Create a share for a different file (B)
	share := &share_model.FileShare{
		ShareID: primitive.NewObjectID(),
		FileID:  "different-file-id",
		Public:  true,
		Enabled: true,
	}

	// User should not be able to access file A with share for file B
	_, err := auth.CanUserAccessFile(ctx, otherUser, fileA, share)
	assert.Error(t, err)
}

func TestCanUserAccessFile_SharedUser_DownloadPermission(t *testing.T) {
	ctx := context.Background()

	fileOwner := &user_model.User{Username: "fileowner"}
	sharedUser := &user_model.User{Username: "shareduser", UserPerms: user_model.UserPermissionBasic}
	_ = fileOwner

	filepath := file_system.BuildFilePath(file_model.UsersTreeKey, "fileowner/photos/image.jpg")
	file := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:       filepath,
		MemOnly:    true,
		GenerateID: true,
	})

	t.Run("download denied when CanDownload is false", func(t *testing.T) {
		share := &share_model.FileShare{
			ShareID:   primitive.NewObjectID(),
			FileID:    file.ID(),
			Public:    false,
			Enabled:   true,
			Accessors: []string{"shareduser"},
			Permissions: map[string]*share_model.Permissions{
				"shareduser": {CanView: true, CanDownload: false, CanEdit: false, CanDelete: false},
			},
		}

		_, err := auth.CanUserAccessFile(ctx, sharedUser, file, share, share_model.SharePermissionDownload)
		assert.Error(t, err)
		assert.ErrorIs(t, err, auth.ErrFileAccessNotPermitted)
	})

	t.Run("download allowed when CanDownload is true", func(t *testing.T) {
		share := &share_model.FileShare{
			ShareID:   primitive.NewObjectID(),
			FileID:    file.ID(),
			Public:    false,
			Enabled:   true,
			Accessors: []string{"shareduser"},
			Permissions: map[string]*share_model.Permissions{
				"shareduser": {CanView: true, CanDownload: true, CanEdit: false, CanDelete: false},
			},
		}

		perms, err := auth.CanUserAccessFile(ctx, sharedUser, file, share, share_model.SharePermissionDownload)
		require.NoError(t, err)
		assert.True(t, perms.CanView)
		assert.True(t, perms.CanDownload)
	})

	t.Run("view allowed but download denied when only view permission", func(t *testing.T) {
		share := &share_model.FileShare{
			ShareID:   primitive.NewObjectID(),
			FileID:    file.ID(),
			Public:    false,
			Enabled:   true,
			Accessors: []string{"shareduser"},
			Permissions: map[string]*share_model.Permissions{
				"shareduser": {CanView: true, CanDownload: false, CanEdit: false, CanDelete: false},
			},
		}

		// View-only should succeed
		perms, err := auth.CanUserAccessFile(ctx, sharedUser, file, share, share_model.SharePermissionView)
		require.NoError(t, err)
		assert.True(t, perms.CanView)

		// View + Download should fail
		_, err = auth.CanUserAccessFile(ctx, sharedUser, file, share, share_model.SharePermissionView, share_model.SharePermissionDownload)
		assert.Error(t, err)
		assert.ErrorIs(t, err, auth.ErrFileAccessNotPermitted)
	})
}

func TestCookieExpiration(t *testing.T) {
	t.Run("user cookie expires in the future", func(t *testing.T) {
		user := &user_model.User{Username: "testuser"}
		cookie := auth.GenerateUserCookie(user, true)

		// Parse the Expires value from the cookie
		assert.Contains(t, cookie, "Expires=")

		parts := strings.Split(cookie, "Expires=")
		require.Len(t, parts, 2, "cookie should contain Expires=")

		expStr := strings.Split(parts[1], ";")[0]
		expTime, err := time.Parse(time.RFC1123, expStr)
		require.NoError(t, err, "cookie Expires value should parse as RFC1123")
		assert.True(t, expTime.After(time.Now().Add(time.Hour*24*6)), "cookie should expire at least 6 days from now")
	})
}
