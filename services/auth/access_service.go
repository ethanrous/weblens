// Package auth provides authentication and authorization services for file and share access.
package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"time"

	auth_model "github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	job_model "github.com/ethanrous/weblens/models/job"
	session_model "github.com/ethanrous/weblens/models/session"
	share_model "github.com/ethanrous/weblens/models/share"
	task_model "github.com/ethanrous/weblens/models/task"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// ErrBadAuthHeader is returned when the Authorization header has an invalid format.
var ErrBadAuthHeader = wlerrors.Statusf(http.StatusBadRequest, "invalid auth header format")

// ErrMustAuthenticate is returned when authentication is required but not provided.
var ErrMustAuthenticate = wlerrors.Statusf(http.StatusUnauthorized, "user must authenticate to access this resource")

// ErrUnknownAPIKey is returned for an API key that does not exist.
var ErrUnknownAPIKey = wlerrors.Statusf(http.StatusUnauthorized, "unknown API key")

// ErrUserNotActive is returned when valid credentials belong to a deactivated user.
var ErrUserNotActive = wlerrors.Statusf(http.StatusUnauthorized, "user is not active")

// ErrFileAccessNotPermitted is returned when a user lacks permission to access a file.
var ErrFileAccessNotPermitted = wlerrors.Statusf(http.StatusForbidden, "file access not permitted")

// ErrShareDoesNotPermitFile is returned when a share does not grant access to a specific file.
var ErrShareDoesNotPermitFile = wlerrors.Statusf(http.StatusForbidden, "share does not permit access to this file")

func doesSharePermitFile(_ context.Context, file *file_model.WeblensFileImpl, share *share_model.FileShare) bool {
	if share == nil || !share.Enabled || file.IsPastFile() || file_model.IsFileInTrash(file) {
		return false
	}

	for {
		if share.FileID == file.ID() {
			return true
		}

		file = file.GetParent()

		if file == nil {
			break
		}
	}

	return false
}

// CanUserAccessFile checks if a user has permission to access a file through a share.
func CanUserAccessFile(ctx context.Context, user *user_model.User, file *file_model.WeblensFileImpl, share *share_model.FileShare, requiredPerms ...share_model.Permission) (*share_model.Permissions, error) {
	if user == nil {
		return &share_model.Permissions{}, ErrMustAuthenticate
	}

	if file.GetPortablePath() == file_model.UsersRootPath {
		if user.IsOwner() {
			return share_model.NewPermissions(), nil
		}

		return &share_model.Permissions{}, wlerrors.Statusf(http.StatusForbidden, "cannot access the USERS root path")
	}

	ownerName, err := file_model.GetFileOwnerName(ctx, file)
	if err != nil {
		wlog.FromContext(ctx).Error().Stack().Err(err).Msg("Failed to get file owner name")

		return &share_model.Permissions{}, err
	}

	// if user.IsPublic() {
	// 	if share != nil && share.IsPublic() {
	// 		return share_model.NewPermissions(), nil
	// 	}
	//
	// 	return &share_model.Permissions{}, ErrMustAuthenticate
	// }

	// The public user represents every anonymous requester, so it never owns a file.
	isOwner := ownerName == user.GetUsername() && ownerName != user_model.PublicUserName

	// If the user is the owner of the file, we can access it regardless of the share
	// FIXME: Make admin access more granular.
	if isOwner || user.IsAdmin() {
		return share_model.NewFullPermissions(), nil
	}

	// Check that the share permits access to the specific file we are trying to access
	if !doesSharePermitFile(ctx, file, share) {
		if share != nil {
			shareID := share.ShareID.Hex()

			return &share_model.Permissions{}, wlerrors.ReplaceStack(wlerrors.Errorf("denying user [%s] access to file [%s] using share [%s]: %w", user.Username, file.ID(), shareID, ErrShareDoesNotPermitFile))
		}

		return &share_model.Permissions{}, wlerrors.ReplaceStack(wlerrors.Errorf("denying user [%s] access to file [%s]: %w", user.Username, file.ID(), ErrFileAccessNotPermitted))
	}

	// The "system" user has access to everything. Users cannot authenticate as the system user, so
	// this is only used for internal system operations that need to bypass permission checks.
	if user.IsSystemUser() && user.Username == user_model.SystemUserName {
		return share_model.NewFullPermissions(), nil
	}

	allowedPerms := share.GetUserPermissions(user.GetUsername())
	if allowedPerms == nil {
		if !share.Public {
			// If the user is not in the accessors list, we cannot access it
			return &share_model.Permissions{}, ErrFileAccessNotPermitted
		}

		allowedPerms = share.GetUserPermissions(user_model.PublicUserName)
	}

	// A public share without a PUBLIC entry grants the default permissions.
	if allowedPerms == nil {
		allowedPerms = share_model.NewPermissions()
	}

	for _, requiredPerm := range requiredPerms {
		if !allowedPerms.HasPermission(requiredPerm) {
			wlog.FromContext(ctx).Debug().Msgf("User [%s] does not have permission: %s", user.GetUsername(), requiredPerm)

			return &share_model.Permissions{}, ErrFileAccessNotPermitted
		}
	}

	return allowedPerms, nil
}

// CanUserModifyShare checks if a user has permission to modify a share.
func CanUserModifyShare(user *user_model.User, share share_model.FileShare) bool {
	return user.GetUsername() == share.GetOwner()
}

// CanUserAccessShare checks if a user has permission to read a share's metadata.
// This is true if the user is the owner or is listed as an accessor.
func CanUserAccessShare(user *user_model.User, share share_model.FileShare) bool {
	if user.GetUsername() == share.GetOwner() {
		return true
	}

	return share.GetUserPermissions(user.GetUsername()) != nil
}

// CanUserAccessTask checks if a user has permission to follow or cancel a task.
// This is true for admins, for the users who requested the task, and for users who can see the files it scans, also through the share.
func CanUserAccessTask(ctx context.Context, user *user_model.User, t *task_model.Task, share *share_model.FileShare) bool {
	if user.IsAdmin() {
		return true
	}

	isSignedIn := !slices.Contains([]string{"", user_model.PublicUserName, user_model.UnknownUserName}, user.GetUsername())
	if isSignedIn && t.IsRequestedBy(user.GetUsername()) {
		return true
	}

	meta, ok := t.GetMeta().(job_model.IndexMeta)
	if !ok {
		return false
	}

	_, err := CanUserAccessFile(ctx, user, meta.File, share, share_model.SharePermissionView)

	return err == nil
}

// SetSessionToken starts a session for the authenticated user and sets its cookies.
func SetSessionToken(ctx context_service.RequestContext) error {
	if ctx.Requester == nil {
		return wlerrors.New("requester is nil")
	}

	secure := ctx.Req.TLS != nil

	session, err := session_model.Create(ctx, ctx.Requester.GetUsername())
	if err != nil {
		return err
	}

	sessionCookie, err := GenerateJWTCookie(session, secure)
	if err != nil {
		return err
	}

	ctx.SetHeader("Set-Cookie", sessionCookie)

	usernameCookie := GenerateUserCookie(ctx.Requester, secure)
	ctx.AddHeader("Set-Cookie", usernameCookie)

	return nil
}

// GenerateJWTCookie creates a session cookie containing a JWT for the session.
func GenerateJWTCookie(session *session_model.Session, secure bool) (string, error) {
	token, err := cryptography.GenerateJWT(session.ID, session.Expires)
	if err != nil {
		return "", err
	}

	cookie := (&http.Cookie{
		Name:     cryptography.SessionTokenCookie,
		Value:    token,
		Path:     "/",
		Expires:  session.Expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}).String()

	return cookie, nil
}

// GenerateUserCookie creates a cookie containing the username.
func GenerateUserCookie(user *user_model.User, secure bool) string {
	expires := time.Now().Add(time.Hour * 24 * 7).In(time.UTC)

	cookie := (&http.Cookie{
		Name:     cryptography.UserCrumbCookie,
		Value:    user.GetUsername(),
		Path:     "/",
		Expires:  expires,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}).String()

	return cookie
}

// GetUserFromJWT validates a JWT token string and returns its session ID and the user who owns that session.
func GetUserFromJWT(ctx context.Context, tokenStr string) (*user_model.User, string, error) {
	sessionID, err := cryptography.GetSessionIDFromToken(tokenStr)
	if err != nil {
		return nil, "", err
	}

	session, err := session_model.GetByID(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}

	u, err := getActiveUser(ctx, session.Owner)
	if err != nil {
		return nil, "", err
	}

	return u, sessionID, nil
}

// GetUserFromAuthHeader validates an Authorization header and returns the user who owns its API key and the ID of that key.
func GetUserFromAuthHeader(ctx context.Context, authHeader string) (*user_model.User, string, error) {
	if len(authHeader) < 7 || authHeader[:7] != "Bearer " {
		return nil, "", wlerrors.WrapStatus(http.StatusBadRequest, ErrBadAuthHeader)
	}

	var tokenStr string

	_, err := fmt.Sscanf(authHeader, "Bearer %s", &tokenStr)
	if err != nil {
		return nil, "", wlerrors.WithStack(ErrUnknownAPIKey)
	}

	tokenByteSlice, err := base64.StdEncoding.DecodeString(tokenStr)
	if err != nil {
		return nil, "", wlerrors.WithStack(ErrUnknownAPIKey)
	}

	var tokenBytes [32]byte

	copy(tokenBytes[:], tokenByteSlice)

	token, err := auth_model.GetToken(ctx, tokenBytes)
	if db.IsNotFound(err) {
		return nil, "", wlerrors.WithStack(ErrUnknownAPIKey)
	} else if err != nil {
		return nil, "", err
	}

	u, err := getActiveUser(ctx, token.Owner)
	if err != nil {
		return nil, "", err
	}

	return u, token.ID.Hex(), nil
}

// Authenticate returns the user of a request, and the ID of the session or API key it authenticated with. The user is nil if there is neither.
func Authenticate(ctx context_service.RequestContext) (*user_model.User, string, error) {
	if authHeader := ctx.Header("Authorization"); authHeader != "" {
		return GetUserFromAuthHeader(ctx, authHeader)
	}

	sessionCookie, err := ctx.GetCookie(cryptography.SessionTokenCookie)
	if err != nil {
		return nil, "", nil //nolint:nilerr
	}

	return GetUserFromJWT(ctx, sessionCookie)
}

func getActiveUser(ctx context.Context, username string) (*user_model.User, error) {
	u, err := user_model.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}

	if !u.IsActive() {
		return nil, ErrUserNotActive
	}

	return u, nil
}
