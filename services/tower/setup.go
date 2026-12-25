package tower

import (
	"cmp"
	"context"
	"slices"

	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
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

// InitializeFromConfig sets up a new server if the config has a role for it.
func InitializeFromConfig(ctx context.Context, cnf config.Provider) error {
	localTower, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	if localTower.Role != tower_model.RoleUninitialized {
		return nil
	}

	// Only a new server sets itself up. One that was reset still has its users.
	users, err := user_model.GetAllUsers(ctx)
	if err != nil {
		return err
	} else if len(users) != 0 {
		return nil
	}

	params := wlstructs.InitServerParams{Username: "admin", Password: "adminadmin1", Role: cnf.InitRole}

	switch tower_model.Role(cnf.InitRole) {
	case tower_model.RoleCore:
		params.Name, params.FullName = "Weblens Core", "Weblens Admin"
	case tower_model.RoleBackup:
		params.Name, params.FullName = "Weblens Backup", "Weblens Backup Admin"
	default:
		return nil
	}

	return Initialize(ctx, params, cnf)
}

// setupStep is one step of the setup of a tower. undo reverts a completed run, and is nil if a run leaves nothing to revert.
type setupStep struct {
	run  func() error
	undo func() error
}

// Initialize gives an uninitialized tower its role and its owner. If a step fails, the steps before it are undone in reverse order.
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

	local.Role = tower_model.Role(initBody.Role)
	local.Name = initBody.Name

	appCtx.Log().Info().Msgf("Initializing server [%s] with role [%s]", local.Name, local.Role)

	owner := &user_model.User{
		Username:    initBody.Username,
		Password:    initBody.Password,
		DisplayName: initBody.FullName,
		UserPerms:   user_model.UserPermissionOwner,
		Activated:   true,
		CreatedBy:   local.TowerID,
	}

	// The setup replaces an existing user with the same username
	err = user_model.ValidateUser(ctx, owner)
	replacesUser := wlerrors.Is(err, user_model.ErrUsernameTaken)

	if err != nil && !replacesUser {
		return err
	}

	saveRole := setupStep{
		run: func() error { return tower_model.InitializeLocal(ctx, &local) },
		undo: func() error {
			_, err := tower_model.ResetLocal(ctx)

			return err
		},
	}
	createOwner := setupStep{
		run: func() error { return saveOwner(appCtx, local, owner) },
		undo: func() error {
			// An account from before the setup stays, as after a reset
			if replacesUser {
				return user_model.DemoteOwner(ctx)
			}

			return owner.Delete(ctx)
		},
	}
	createCredentials := setupStep{run: func() error { return createOwnerCredentials(ctx, local, owner, cnf) }}
	startServices := setupStep{run: func() error { return startup.RunStartups(ctx, cnf) }}

	var steps []setupStep

	if local.IsCore() {
		local.Address = initBody.CoreAddress

		// The home folder of the owner needs the file service of a core
		steps = []setupStep{saveRole, startServices, createOwner, createCredentials}
	} else {
		core, err := FindCore(ctx, cmp.Or(cnf.CoreAddress, initBody.CoreAddress), cmp.Or(cnf.CoreToken, initBody.CoreKey))
		if err != nil {
			return err
		}

		saveCore := setupStep{run: func() error { return tower_model.SaveRemote(ctx, &core) }}
		attach := setupStep{run: func() error { return AttachToCore(ctx, core) }}

		// The services of a backup start the first backup, which needs all of the other steps
		steps = []setupStep{saveRole, attach, createOwner, createCredentials, saveCore, startServices}
	}

	return runSetupSteps(ctx, steps)
}

func runSetupSteps(ctx context.Context, steps []setupStep) error {
	for i, step := range steps {
		err := step.run()
		if err == nil {
			continue
		}

		for _, done := range slices.Backward(steps[:i]) {
			if done.undo == nil {
				continue
			}

			if undoErr := done.undo(); undoErr != nil {
				wlog.FromContext(ctx).Error().Stack().Err(undoErr).Msg("Failed to undo a step of the server setup")
			}
		}

		return err
	}

	return nil
}

// FindCore returns the core tower that a backup tower connects to, after a check that it is reachable.
func FindCore(ctx context.Context, address, key string) (tower_model.Instance, error) {
	core := tower_model.Instance{
		Role:        tower_model.RoleCore,
		Address:     address,
		OutgoingKey: key,
	}

	if core.Address == "" {
		return core, wlerrors.New("core address is required")
	}

	if core.OutgoingKey == "" {
		return core, wlerrors.New("core token is required")
	}

	coreInfo, err := Ping(ctx, core)
	if err != nil {
		return core, err
	}

	if tower_model.Role(coreInfo.GetRole()) != tower_model.RoleCore {
		return core, tower_model.ErrNotCore
	}

	core.TowerID = coreInfo.GetId()
	core.Name = coreInfo.GetName()

	return core, nil
}

// saveOwner saves the owner in place of any user with the same username. On a core, it creates the home folder too.
func saveOwner(ctx context_service.AppContext, local tower_model.Instance, owner *user_model.User) error {
	if local.IsCore() {
		err := ctx.FileService.CreateUserHome(ctx, owner)
		if err != nil {
			return err
		}
	}

	return db.WithTransaction(ctx, func(ctx context.Context) error {
		// SaveUser hashes the password in place, and MongoDB can run this function again
		saved := *owner

		err := saved.Delete(ctx)
		if err != nil {
			return err
		}

		return user_model.SaveUser(ctx, &saved)
	})
}

// createOwnerCredentials signs in the owner if the setup is an API request, and creates the initial API token if the config asks for it.
func createOwnerCredentials(ctx context.Context, local tower_model.Instance, owner *user_model.User, cnf config.Provider) error {
	reqCtx, ok := context_service.ReqFromContext(ctx)
	if ok {
		reqCtx.Requester = owner

		err := access_service.SetSessionToken(reqCtx)
		if err != nil {
			return err
		}
	}

	if local.IsCore() && cnf.GenerateAdminAPIToken {
		wlog.FromContext(ctx).Debug().Msgf("Generating initial admin API token for user [%s]", owner.GetUsername())

		_, err := auth.GenerateNewToken(ctx, "Initial Admin API Token", owner.GetUsername(), local.TowerID)
		if err != nil {
			return err
		}
	}

	return nil
}
