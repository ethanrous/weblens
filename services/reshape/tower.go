// Package reshape provides functions for converting between domain models and API transfer objects.
package reshape

import (
	"context"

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

	info := wlstructs.TowerInfo{
		ID:         tower.TowerID,
		Name:       tower.Name,
		Role:       string(tower.Role),
		Address:    tower.Address,
		LastBackup: tower.LastBackup,
		Started:    true,
		BackupSize: tower.LastBackupSize,

		// TODO: Get real reported role
		ReportedRole: string(tower.Role),
		Online:       tower.IsThisTower || appCtx.ClientService.GetRemoteClient(tower) != nil,
	}

	if tower.IsThisTower {
		info.BuildVersion = config.BuildVersion()
	}

	return info
}
