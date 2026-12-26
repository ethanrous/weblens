package share_test

import (
	"testing"

	"github.com/ethanrous/weblens/models/share"
	"github.com/stretchr/testify/assert"
)

func TestNewPermissions(t *testing.T) {
	t.Run("creates default permissions", func(t *testing.T) {
		perms := share.NewPermissions()
		assert.True(t, perms.CanView)
		assert.True(t, perms.CanDownload)
		assert.False(t, perms.CanEdit)
		assert.False(t, perms.CanDelete)
	})
}

func TestNewFullPermissions(t *testing.T) {
	t.Run("creates full permissions", func(t *testing.T) {
		perms := share.NewFullPermissions()
		assert.True(t, perms.CanView)
		assert.True(t, perms.CanDownload)
		assert.True(t, perms.CanEdit)
		assert.True(t, perms.CanDelete)
	})
}

func TestPermissionsHasPermission(t *testing.T) {
	tests := []struct {
		name       string
		perms      *share.Permissions
		permission share.Permission
		expected   bool
	}{
		{"default has view", share.NewPermissions(), share.SharePermissionView, true},
		{"default has download", share.NewPermissions(), share.SharePermissionDownload, true},
		{"default no edit", share.NewPermissions(), share.SharePermissionEdit, false},
		{"default no delete", share.NewPermissions(), share.SharePermissionDelete, false},
		{"edit includes download", &share.Permissions{CanEdit: true}, share.SharePermissionDownload, true},
		{"full has view", share.NewFullPermissions(), share.SharePermissionView, true},
		{"full has download", share.NewFullPermissions(), share.SharePermissionDownload, true},
		{"full has edit", share.NewFullPermissions(), share.SharePermissionEdit, true},
		{"full has delete", share.NewFullPermissions(), share.SharePermissionDelete, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.perms.HasPermission(tt.permission))
		})
	}

	t.Run("unknown permission returns false", func(t *testing.T) {
		perms := share.NewFullPermissions()
		assert.False(t, perms.HasPermission(share.Permission("unknown")))
	})
}
