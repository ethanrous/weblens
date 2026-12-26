package reshape

import (
	"context"

	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"go.mongodb.org/mongo-driver/bson/primitive"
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

// UserToUserInfoArchive converts a User model to a UserInfoArchive transfer object for backup purposes.
func UserToUserInfoArchive(ctx context.Context, u *user_model.User) wlstructs.UserInfoArchive {
	return wlstructs.UserInfoArchive{
		UserInfo:  UserToUserInfo(ctx, u),
		ID:        u.ID.Hex(),
		CreatedBy: u.CreatedBy,
		Password:  u.Password,
	}
}

// UserInfoArchiveToUser converts a UserInfoArchive transfer object to a User model.
func UserInfoArchiveToUser(_ context.Context, uInfo wlstructs.UserInfoArchive) (*user_model.User, error) {
	id, err := primitive.ObjectIDFromHex(uInfo.ID)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	return &user_model.User{
		ID:          id,
		Username:    uInfo.Username,
		DisplayName: uInfo.FullName,
		Password:    uInfo.Password,
		HomeID:      uInfo.HomeID,
		TrashID:     uInfo.TrashID,
		CreatedBy:   uInfo.CreatedBy,
		UserPerms:   user_model.Permissions(uInfo.PermissionLevel),
		Activated:   uInfo.Activated,
		UpdatedAt:   uInfo.UpdatedAt,
	}, nil
}

func getUserIsOnline(ctx context.Context, username string) bool {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return false
	}

	client := appCtx.ClientService.GetClientByUsername(username)

	return client != nil
}
