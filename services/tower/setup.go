package tower

import (
	"cmp"
	"context"
	"slices"

	"github.com/ethanrous/weblens/models/auth"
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

func initTower(ctx context.Context, cnf config.Provider) error {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return context_service.ErrNoContext
	}

	localTower, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	// If no init role is set, skip automatic initialization.
	if localTower.Role != tower_model.RoleUninitialized {
		return nil
	}

	// Check if initialization is needed based on the configured role. If the
	// config has an init role, and the tower is uninitialized, we set up the server automatically.
	initRole := tower_model.Role(cnf.InitRole)

	// Check for required files based on the init role. If they are not present, defer initialization.
	switch initRole {
	case tower_model.RoleCore:
		_, err := appCtx.FileService.GetFileByID(appCtx, file_model.UsersTreeKey)
		if err != nil {
			return startup.ErrDeferStartup
		}
	case tower_model.RoleBackup:
		_, err := appCtx.FileService.GetFileByID(appCtx, file_model.BackupTreeKey)
		if err != nil {
			return startup.ErrDeferStartup
		}
	}

	if localTower.Role == initRole {
		return nil
	}

	// Perform initialization based on the configured role.
	switch initRole {
	case tower_model.RoleCore:
		err = Initialize(ctx, wlstructs.InitServerParams{
			Name:     "Weblens Core",
			Username: "admin",
			Password: "adminadmin1",
			FullName: "Weblens Admin",
			Role:     string(tower_model.RoleCore),
		}, cnf)
		if err != nil {
			return err
		}
	case tower_model.RoleBackup:
		err = Initialize(ctx, wlstructs.InitServerParams{
			Name:     "Weblens Backup",
			Username: "admin",
			Password: "adminadmin1",
			FullName: "Weblens Backup Admin",
			Role:     string(tower_model.RoleBackup),
		}, cnf)
		if err != nil {
			return err
		}
	}

	return nil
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

	uninitialized, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	local := uninitialized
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
	if err != nil && !wlerrors.Is(err, user_model.ErrUsernameTaken) {
		return err
	}

	saveRole := setupStep{
		run:  func() error { return tower_model.InitializeLocal(ctx, &local) },
		undo: func() error { return tower_model.SaveTower(ctx, &uninitialized) },
	}
	createOwner := setupStep{
		run:  func() error { return saveOwner(appCtx, local, owner) },
		undo: func() error { return owner.Delete(ctx) },
	}
	createCredentials := setupStep{run: func() error { return createOwnerCredentials(ctx, local, owner, cnf) }}
	startServices := setupStep{run: func() error { return startup.RunStartups(ctx, cnf) }}

	var steps []setupStep

	if local.IsCore() {
		local.Address = initBody.CoreAddress
		cnf.InitRole = initBody.Role

		// The home folder of the owner needs the file service of a core
		steps = []setupStep{saveRole, startServices, createOwner, createCredentials}
	} else {
		core, err := findCore(ctx, initBody, cnf)
		if err != nil {
			return err
		}

		saveCore := setupStep{
			run:  func() error { return tower_model.SaveTower(ctx, &core) },
			undo: func() error { return tower_model.DeleteTowerByID(ctx, core.TowerID) },
		}
		attach := setupStep{
			run:  func() error { return AttachToCore(ctx, core) },
			undo: func() error { return DetachFromCore(ctx, core) },
		}

		// The services of a backup start the first backup, which needs all of the other steps
		steps = []setupStep{saveRole, createOwner, saveCore, attach, createCredentials, startServices}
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

// findCore returns the core tower that a new backup tower connects to, after a check that it is reachable.
func findCore(ctx context.Context, initBody wlstructs.InitServerParams, cnf config.Provider) (tower_model.Instance, error) {
	core := tower_model.Instance{
		Role:        tower_model.RoleCore,
		Address:     cmp.Or(cnf.CoreAddress, initBody.CoreAddress),
		OutgoingKey: cmp.Or(cnf.CoreToken, initBody.CoreKey),
	}

	if core.Address == "" {
		return core, wlerrors.New("core address is required for backup server initialization")
	}

	if core.OutgoingKey == "" {
		return core, wlerrors.New("core token is required for backup server initialization")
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
	err := owner.Delete(ctx)
	if err != nil {
		return err
	}

	if local.IsCore() {
		err = ctx.FileService.CreateUserHome(ctx, owner)
		if err != nil {
			return err
		}
	}

	return user_model.SaveUser(ctx, owner)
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
