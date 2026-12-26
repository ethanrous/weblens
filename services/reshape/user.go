package reshape

import (
	"context"

	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlstructs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// UserToUserInfo converts a User model to a UserInfo transfer object.
func UserToUserInfo(ctx context.Context, u *user_model.User) wlstructs.UserInfo {
	userIsOnline := getUserIsOnline(ctx, u.Username)

	return wlstructs.UserInfo{
		Username:        u.Username,
		FullName:        u.DisplayName,
		HomeID:          u.HomeID,
		TrashID:         u.TrashID,
		PermissionLevel: int(u.UserPerms),
		Activated:       u.Activated,
		IsOnline:        userIsOnline,
		UpdatedAt:       u.UpdatedAt,
	}
}

func getUserIsOnline(ctx context.Context, username string) bool {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return false
	}

	client := appCtx.ClientService.GetClientByUsername(username)

	return client != nil
}
