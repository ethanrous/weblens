package reshape

import (
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/modules/wlstructs"
)

// FileActionToFileActionInfo converts a FileAction to a FileActionInfo structure suitable for API responses.
func FileActionToFileActionInfo(fa history.FileAction, liveParentID string) wlstructs.FileActionInfo {
	return wlstructs.FileActionInfo{
		ActionType:      fa.ActionType,
		DestinationPath: fa.DestinationPath.ToPortable(),
		EventID:         fa.EventID,
		FileID:          fa.FileID,
		Filepath:        fa.Filepath.ToPortable(),
		OriginPath:      fa.OriginPath.ToPortable(),
		Size:            fa.Size,
		Timestamp:       fa.Timestamp.UnixMilli(),
		TowerID:         fa.TowerID,
		ContentID:       fa.ContentID,
		LiveParentID:    liveParentID,
	}
}

// FileActionToAdminFileActionInfo also includes the user who did the action, for responses that only admins can read.
func FileActionToAdminFileActionInfo(fa history.FileAction) wlstructs.FileActionInfo {
	info := FileActionToFileActionInfo(fa, "")
	info.Doer = fa.Doer

	return info
}
