package tower

import (
	"context"
	"errors"

	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlstructs"
	access_service "github.com/ethanrous/weblens/services/auth"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

func init() {
	startup.RegisterHook(initTower)
}

// Initialize gives an uninitialized tower its name and its owner. A setup that fails leaves no owner, and can run again.
func Initialize(ctx context.Context, initBody wlstructs.InitServerParams, cnf config.Provider) error {
	if initBody.Name == "" || initBody.Username == "" || initBody.Password == "" {
		return wlerrors.New("missing required fields for server initialization")
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.WithStack(context_service.ErrNoContext)
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	local.Role = tower_model.RoleCore
	local.Name = initBody.Name

	appCtx.Log().Info().Msgf("Initializing server [%s]", local.Name)

	owner := &user_model.User{
		Username:    initBody.Username,
		Password:    initBody.Password,
		DisplayName: initBody.FullName,
		UserPerms:   user_model.UserPermissionOwner,
		Activated:   true,
	}

	// The setup replaces an existing user with the same username
	err = user_model.ValidateUser(ctx, owner)
	if err != nil && !wlerrors.Is(err, user_model.ErrUsernameTaken) {
		return err
	}

	err = tower_model.InitializeLocal(ctx, &local)
	if err != nil {
		return err
	}

	// The home folder of the owner needs the file service of an initialized server
	err = startup.RunStartups(ctx, cnf)
	if err == nil {
		err = createOwner(appCtx, owner, cnf)
	}

	if err != nil {
		return errors.Join(err, tower_model.ResetLocal(ctx))
	}

	return nil
}

func initTower(ctx context.Context, cnf config.Provider) error {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return context_service.ErrNoContext
	}

	localTower, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	if localTower.Role != tower_model.RoleUninitialized || tower_model.Role(cnf.InitRole) != tower_model.RoleCore {
		return nil
	}

	// A tower that was reset has users, and waits for the setup page
	users, err := user_model.GetAllUsers(ctx)
	if err != nil || len(users) != 0 {
		return err
	}

	// The setup needs the file tree. If it is not loaded, defer initialization.
	_, err = appCtx.FileService.GetFileByID(appCtx, file_model.RestoreTreeKey)
	if err != nil {
		return startup.ErrDeferStartup
	}

	params := wlstructs.InitServerParams{Name: "Weblens Core", Username: "admin", Password: "adminadmin1", FullName: "Weblens Admin"}

	return Initialize(ctx, params, cnf)
}

// createOwner saves the owner in place of any user with the same username, and creates the home folder and the credentials.
func createOwner(ctx context_service.AppContext, owner *user_model.User, cnf config.Provider) error {
	err := ctx.FileService.CreateUserHome(ctx, owner)
	if err != nil {
		return err
	}

	return db.WithTransaction(ctx, func(ctx context.Context) error {
		// SaveUser hashes the password in place, and MongoDB can run this function again
		saved := *owner

		err := saved.Delete(ctx)
		if err != nil {
			return err
		}

		err = user_model.SaveUser(ctx, &saved)
		if err != nil {
			return err
		}

		return createOwnerCredentials(ctx, &saved, cnf)
	})
}

// createOwnerCredentials signs in the owner if the setup is an API request, and creates the initial API token if the config asks for it.
func createOwnerCredentials(ctx context.Context, owner *user_model.User, cnf config.Provider) error {
	reqCtx, ok := context_service.ReqFromContext(ctx)
	if ok {
		// The context of the request does not have the transaction
		reqCtx.BasicContext = context_service.NewBasicContext(ctx, reqCtx.Log())
		reqCtx.Requester = owner

		err := access_service.SetSessionToken(reqCtx)
		if err != nil {
			return err
		}
	}

	if cnf.GenerateAdminAPIToken {
		wlog.FromContext(ctx).Debug().Msgf("Generating initial admin API token for user [%s]", owner.GetUsername())

		_, err := auth.GenerateNewToken(ctx, "Initial Admin API Token", owner.GetUsername())
		if err != nil {
			return err
		}
	}

	return nil
}
