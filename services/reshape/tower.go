// Package reshape provides functions for converting between domain models and API transfer objects.
package reshape

import (
	"context"

	openapi "github.com/ethanrous/weblens/api"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlstructs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// TowerToTowerInfo converts a tower Instance to a TowerInfo structure suitable for API responses.
func TowerToTowerInfo(ctx context.Context, tower tower_model.Instance) wlstructs.TowerInfo {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		panic("not an app context")
	}

	online := false
	backupSize := int64(0)

	if tower.IsThisTower {
		online = true
	} else {
		client := appCtx.ClientService.GetClientByTowerID(tower.TowerID)
		online = client != nil

		towerBackupDir, err := appCtx.FileService.GetFileByID(ctx, tower.TowerID)
		if err == nil {
			backupSize = towerBackupDir.Size()
		}
	}

	info := wlstructs.TowerInfo{
		ID:         tower.TowerID,
		Name:       tower.Name,
		Role:       string(tower.Role),
		Address:    tower.Address,
		LastBackup: tower.LastBackup,
		Started:    true,
		BackupSize: backupSize,

		// TODO: Get real reported role
		ReportedRole: string(tower.Role),
		Online:       online,
	}

	if tower.IsThisTower {
		info.BuildVersion = config.BuildVersion()
	}

	return info
}

// APITowerInfoToTower converts an OpenAPI TowerInfo to a tower Instance.
func APITowerInfoToTower(t openapi.TowerInfo) tower_model.Instance {
	return tower_model.Instance{
		TowerID:     t.Id,
		Name:        t.Name,
		Role:        tower_model.Role(t.Role),
		IsThisTower: false,
		Address:     t.CoreAddress,
		LastBackup:  t.LastBackup,
	}
}
