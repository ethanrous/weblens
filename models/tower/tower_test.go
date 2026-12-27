package tower_test

import (
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/ethanrous/weblens/models/tower"
)

const (
	testTowerName = "Test Tower"
)

func TestTower_Creation(t *testing.T) {
	ctx := db.SetupTestDB(t, tower.TowerCollectionKey)

	t.Run("CreateLocal", func(t *testing.T) {
		instance, err := tower.CreateLocal(ctx)
		assert.NoError(t, err)
		assert.NotNil(t, instance)
		assert.Equal(t, tower.RoleUninitialized, instance.Role)
		assert.True(t, instance.IsThisTower)

		// Verify tower was saved to database
		savedTower, err := tower.GetTowerByID(ctx, instance.TowerID)
		assert.NoError(t, err)
		assert.Equal(t, instance.TowerID, savedTower.TowerID)
	})

	t.Run("CreateTower", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleCore,
		}

		err := tower.SaveTower(ctx, instance)
		assert.NoError(t, err)

		// Verify tower was saved
		savedTower, err := tower.GetTowerByID(ctx, instance.TowerID)
		assert.NoError(t, err)
		assert.Equal(t, instance.TowerID, savedTower.TowerID)
		assert.Equal(t, testTowerName, savedTower.Name)
	})

	t.Run("CreateInvalidTower", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Role:    tower.RoleCore,
			// Missing Name
		}

		err := tower.SaveTower(ctx, instance)
		assert.Error(t, err)
	})
}

func TestTower_Retrieval(t *testing.T) {
	ctx := db.SetupTestDB(t, tower.TowerCollectionKey)

	t.Run("GetTowerByID", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleCore,
		}

		err := tower.SaveTower(ctx, instance)
		require.NoError(t, err)

		retrieved, err := tower.GetTowerByID(ctx, instance.TowerID)
		assert.NoError(t, err)
		assert.Equal(t, instance.TowerID, retrieved.TowerID)
		assert.Equal(t, instance.Name, retrieved.Name)
		assert.Equal(t, instance.Role, retrieved.Role)
	})

	t.Run("GetNonexistentTower", func(t *testing.T) {
		_, err := tower.GetTowerByID(ctx, "nonexistent")
		assert.Error(t, err)
		assert.ErrorIs(t, err, tower.ErrTowerNotFound)
	})

	t.Run("GetLocal", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID:     primitive.NewObjectID().Hex(),
			Name:        testTowerName,
			Role:        tower.RoleCore,
			IsThisTower: true,
		}

		err := tower.SaveTower(ctx, instance)
		require.NoError(t, err)

		local, err := tower.GetLocal(ctx)
		assert.NoError(t, err)
		assert.NotNil(t, local)
		assert.True(t, local.IsThisTower)
		assert.Equal(t, instance.TowerID, local.TowerID)
	})

	t.Run("GetAllTowersByTowerID", func(t *testing.T) {
		creatorID := primitive.NewObjectID().Hex()
		numTowers := 3

		// Create multiple towers with same creator
		for range numTowers {
			instance := &tower.Instance{
				TowerID:   primitive.NewObjectID().Hex(),
				Name:      testTowerName,
				Role:      tower.RoleCore,
				CreatedBy: creatorID,
			}
			err := tower.SaveTower(ctx, instance)
			require.NoError(t, err)
		}

		// Create a tower with different creator
		otherTower := &tower.Instance{
			TowerID:   primitive.NewObjectID().Hex(),
			Name:      testTowerName,
			Role:      tower.RoleCore,
			CreatedBy: "different_creator",
		}
		err := tower.SaveTower(ctx, otherTower)
		require.NoError(t, err)

		// Test retrieval
		towers, err := tower.GetAllTowersByTowerID(ctx, creatorID)
		assert.NoError(t, err)
		assert.Len(t, towers, numTowers)

		for _, tower := range towers {
			assert.Equal(t, creatorID, tower.CreatedBy)
		}
	})
}

func TestTower_Updates(t *testing.T) {
	ctx := db.SetupTestDB(t, tower.TowerCollectionKey)

	t.Run("SetLastBackup", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleCore,
		}

		err := tower.SaveTower(ctx, instance)
		require.NoError(t, err)

		backupTime := time.Now()
		err = tower.SetLastBackup(ctx, instance.TowerID, backupTime, 10)
		assert.NoError(t, err)

		// Verify update
		updated, err := tower.GetTowerByID(ctx, instance.TowerID)
		assert.NoError(t, err)
		assert.Equal(t, backupTime.UnixMilli(), updated.LastBackup)
	})

	t.Run("UpdateRole", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleUninitialized,
		}

		err := tower.SaveTower(ctx, instance)
		require.NoError(t, err)

		instance.Role = tower.RoleCore
		err = tower.SaveTower(ctx, instance)
		assert.NoError(t, err)

		// Verify update
		updated, err := tower.GetTowerByID(ctx, instance.TowerID)
		assert.NoError(t, err)
		assert.Equal(t, tower.RoleCore, updated.Role)
	})

	t.Run("ReplaceKnownTower", func(t *testing.T) {
		ctx := db.SetupTestDB(t, tower.TowerCollectionKey)

		local, err := tower.CreateLocal(ctx)
		require.NoError(t, err)

		// A server can also be one of its own remotes
		for _, key := range []string{"old key", "new key"} {
			require.NoError(t, tower.SaveTower(ctx, &tower.Instance{TowerID: local.TowerID, Name: testTowerName, Role: tower.RoleBackup, OutgoingKey: key}))
		}

		remotes, err := tower.GetRemotes(ctx)
		require.NoError(t, err)
		require.Len(t, remotes, 1)
		assert.Equal(t, "new key", remotes[0].OutgoingKey)

		unchanged, err := tower.GetLocal(ctx)
		require.NoError(t, err)
		assert.Equal(t, local, unchanged)
	})

	t.Run("SetBackupPosition", func(t *testing.T) {
		require.NoError(t, tower.SaveTower(ctx, &tower.Instance{TowerID: "core", Name: testTowerName, Role: tower.RoleCore, BackupPosition: "first"}))

		core, err := tower.GetTowerByID(ctx, "core")
		require.NoError(t, err)
		require.NoError(t, tower.SetBackupPosition(ctx, core, "second", "version"))

		// The core is added again while a backup runs, so the position of this backup does not count
		core, err = tower.GetTowerByID(ctx, "core")
		require.NoError(t, err)
		require.NoError(t, tower.SaveTower(ctx, &tower.Instance{TowerID: "core", Name: testTowerName, Role: tower.RoleCore}))
		require.Error(t, tower.SetBackupPosition(ctx, core, "third", "version"))

		core, err = tower.GetTowerByID(ctx, "core")
		require.NoError(t, err)
		assert.Empty(t, core.BackupPosition)
	})

	t.Run("InitializeLocal", func(t *testing.T) {
		first, err := tower.CreateLocal(ctx)
		require.NoError(t, err)

		second := first
		first.Name, first.Role = testTowerName, tower.RoleCore
		second.Name, second.Role = testTowerName, tower.RoleBackup

		require.NoError(t, tower.InitializeLocal(ctx, &first))
		require.ErrorIs(t, tower.InitializeLocal(ctx, &second), tower.ErrTowerAlreadyInitialized)

		updated, err := tower.GetTowerByID(ctx, first.TowerID)
		require.NoError(t, err)
		assert.Equal(t, tower.RoleCore, updated.Role)
	})
}

func TestTower_RoleChecks(t *testing.T) {
	ctx := db.SetupTestDB(t, tower.TowerCollectionKey)

	t.Run("RoleValidation", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleCore,
		}

		err := tower.SaveTower(ctx, instance)
		require.NoError(t, err)

		assert.True(t, instance.IsCore())
		assert.False(t, instance.IsBackup())

		instance.Role = tower.RoleBackup
		assert.False(t, instance.IsCore())
		assert.True(t, instance.IsBackup())
	})

	t.Run("ReportedRole", func(t *testing.T) {
		instance := &tower.Instance{
			TowerID: primitive.NewObjectID().Hex(),
			Name:    testTowerName,
			Role:    tower.RoleCore,
		}

		instance.SetReportedRole(tower.RoleBackup)
		assert.Equal(t, tower.RoleBackup, instance.GetReportedRole())
	})
}
