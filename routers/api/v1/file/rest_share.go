package file

import (
	"maps"
	"net/http"

	"github.com/ethanrous/weblens/models/db"
	share_model "github.com/ethanrous/weblens/models/share"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/auth"
	"github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/reshape"
)

// CreateFileShare godoc
//
//	@ID			CreateFileShare
//
//	@Summary	Share a file
//	@Tags		Share
//	@Produce	json
//	@Param		request	body		wlstructs.FileShareParams	true	"New File Share Params"
//	@Success	200		{object}	wlstructs.ShareInfo			"New File Share"
//	@Failure	400
//	@Failure	409
//	@Router		/share/file [post]
func CreateFileShare(ctx ctxservice.RequestContext, shareParams wlstructs.FileShareParams) {
	file, err := ctx.FileService.GetFileByID(ctx, shareParams.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	owner, err := file_service.GetFileOwner(ctx, file)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if owner.GetUsername() != ctx.Requester.GetUsername() {
		// TODO: Obfuscate error message so that it doesn't leak information about existing files
		ctx.Error(http.StatusNotFound, wlerrors.New("you are not the owner of this file"))

		return
	}

	_, err = share_model.GetShareByFileID(ctx, shareParams.FileID)
	if err == nil {
		ctx.Error(http.StatusConflict, share_model.ErrShareAlreadyExists)

		return
	}

	if !db.IsNotFound(err) {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	accessors := make([]*user_model.User, 0, len(shareParams.Users))

	for _, un := range shareParams.Users {
		u, err := user_model.GetUserByUsername(ctx, un)
		if err != nil {
			ctx.Error(http.StatusNotFound, err)

			return
		}

		accessors = append(accessors, u)
	}

	newShare, err := share_model.NewFileShare(ctx, file.ID(), ctx.Requester, accessors, shareParams.Public, shareParams.Wormhole, shareParams.TimelineOnly)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	err = share_model.SaveFileShare(ctx, newShare)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	newShareInfo := reshape.ShareToShareInfo(ctx, newShare, file.IsDir())
	ctx.JSON(http.StatusCreated, newShareInfo)
}

// UpdateFileShare godoc
//
//	@ID			UpdateFileShare
//
//	@Summary	Update a file share
//	@Tags		Share
//	@Produce	json
//	@Param		shareID	path		string						true	"Share ID"
//	@Param		request	body		wlstructs.FileShareParams	true	"Updated File Share Params"
//	@Success	200		{object}	wlstructs.ShareInfo			"Updated File Share"
//	@Failure	400
//	@Failure	409
//	@Router		/share/{shareID} [patch]
func UpdateFileShare(ctx ctxservice.RequestContext, shareParams wlstructs.FileShareParams) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		if db.IsNotFound(err) {
			ctx.Error(http.StatusNotFound, wlerrors.New("share for specified file does not exist"))

			return
		}

		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to modify this share"))

		return
	}

	err = share.SetPublic(ctx, shareParams.Public)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	err = share.SetTimelineOnly(ctx, shareParams.TimelineOnly)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	f, err := ctx.FileService.GetFileByID(ctx, share.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	ctx.JSON(http.StatusOK, reshape.ShareToShareInfo(ctx, share, f.IsDir()))
}

// GetFileShare godoc
//
//	@ID			GetFileShare
//
//	@Summary		Get a file share
//	@Description	Only the share owner receives the owner, the accessors and all permissions. Other viewers receive only the permissions entry that applies to them
//	@Tags			Share
//	@Produce		json
//	@Param			shareID	path		string				true	"Share ID"
//	@Success		200		{object}	wlstructs.ShareInfo	"File Share"
//	@Failure		404
//	@Router			/share/{shareID} [get]
func GetFileShare(ctx ctxservice.RequestContext) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	// Public shares can be viewed by anyone; private shares require ownership or accessor status
	if !share.IsPublic() {
		if ctx.Requester.IsPublic() {
			ctx.Error(http.StatusUnauthorized, wlerrors.New("authentication required to access this share"))

			return
		} else if !auth.CanUserAccessShare(ctx.Requester, *share) {
			ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to access this share"))

			return
		}
	}

	file, err := ctx.FileService.GetFileByID(ctx, share.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		limitShareToViewer(share, ctx.Requester.Username)
	}

	shareInfo := reshape.ShareToShareInfo(ctx, share, file.IsDir())
	ctx.JSON(http.StatusOK, shareInfo)
}

// AddUserToShare godoc
//
//	@ID			AddUserToShare
//
//	@Summary	Add a user to a file share
//	@Tags		Share
//	@Produce	json
//	@Param		shareID	path		string					true	"Share ID"
//	@Param		request	body		wlstructs.AddUserParams	true	"Share Accessors"
//	@Success	200		{object}	wlstructs.ShareInfo
//	@Failure	400
//	@Failure	404
//	@Router		/share/{shareID}/accessors [post]
func AddUserToShare(ctx ctxservice.RequestContext, addUserBody wlstructs.AddUserParams) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to modify this share"))

		return
	}

	newUsername, params, err := reshape.UnpackNewUserParams(ctx, addUserBody)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	exists, err := user_model.DoesUserExist(ctx, newUsername)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	} else if !exists {
		ctx.Error(http.StatusNotFound, wlerrors.New("user does not exist"))

		return
	}

	err = share.AddUser(ctx, newUsername, params)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	file, err := ctx.FileService.GetFileByID(ctx, share.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	shareInfo := reshape.ShareToShareInfo(ctx, share, file.IsDir())
	ctx.JSON(http.StatusOK, shareInfo)
}

// RemoveUserFromShare godoc
//
//	@ID			RemoveUserFromShare
//
//	@Summary	Remove a user from a file share
//	@Tags		Share
//	@Produce	json
//	@Param		shareID		path		string	true	"Share ID"
//	@Param		username	path		string	true	"Username"
//	@Success	200			{object}	wlstructs.ShareInfo
//	@Failure	404
//	@Router		/share/{shareID}/accessors/{username} [delete]
func RemoveUserFromShare(ctx ctxservice.RequestContext) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to modify this share"))

		return
	}

	username := ctx.Path("username")

	perms := share.GetUserPermissions(username)
	if perms == nil {
		ctx.Error(http.StatusNotFound, wlerrors.New("share does not include user"))

		return
	}

	err = share.RemoveUsers(ctx, []string{username})
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	file, err := ctx.FileService.GetFileByID(ctx, share.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	shareInfo := reshape.ShareToShareInfo(ctx, share, file.IsDir())
	ctx.JSON(http.StatusOK, shareInfo)
}

// SetShareAccessors godoc
//
//	@ID			UpdateShareAccessorPermissions
//
//	@Summary	Update a share's user permissions
//	@Tags		Share
//	@Produce	json
//	@Param		shareID		path		string						true	"Share ID"
//	@Param		username	path		string						true	"Username"
//	@Param		request		body		wlstructs.PermissionsParams	true	"Share Permissions Params"
//	@Success	200			{object}	wlstructs.ShareInfo
//	@Failure	400
//	@Failure	404
//	@Router		/share/{shareID}/accessors/{username} [patch]
func SetShareAccessors(ctx ctxservice.RequestContext, permissionsBody wlstructs.PermissionsParams) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to modify this share"))

		return
	}

	username := ctx.Path("username")

	existingPerms := share.GetUserPermissions(username)
	if existingPerms == nil {
		ctx.Error(http.StatusNotFound, wlerrors.New("user does not exist"))

		return
	}

	perms, err := reshape.PermissionsParamsToPermissions(ctx, permissionsBody)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if perms.CanDelete && !existingPerms.CanEdit {
		perms.CanEdit = true
	} else if !perms.CanEdit && existingPerms.CanDelete {
		perms.CanDelete = false
	}

	err = share.SetUserPermissions(ctx, username, &perms)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	file, err := ctx.FileService.GetFileByID(ctx, share.FileID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	shareInfo := reshape.ShareToShareInfo(ctx, share, file.IsDir())
	ctx.JSON(http.StatusOK, shareInfo)
}

// DeleteShare godoc
//
//	@ID			DeleteFileShare
//
//	@Summary	Delete a file share
//	@Tags		Share
//	@Produce	json
//	@Param		shareID	path	string	true	"Share ID"
//	@Success	200
//	@Failure	404
//	@Router		/share/{shareID} [delete]
func DeleteShare(ctx ctxservice.RequestContext) {
	shareID := share_model.IDFromString(ctx.Path("shareID"))

	share, err := share_model.GetShareByID(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if !auth.CanUserModifyShare(ctx.Requester, *share) {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to delete this share"))

		return
	}

	err = share_model.DeleteShare(ctx, shareID)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Log().Debug().Msgf("Deleted share [%s]", shareID.Hex())

	ctx.Status(http.StatusOK)
}

// limitShareToViewer removes the owner, the accessors and the permissions of others from a share.
func limitShareToViewer(s *share_model.FileShare, username string) {
	if s.GetUserPermissions(username) == nil {
		username = user_model.PublicUserName
	}

	s.Owner, s.Accessors = "", nil
	maps.DeleteFunc(s.Permissions, func(name string, _ *share_model.Permissions) bool { return name != username })
}
