package tower

import (
	"context"

	auth_model "github.com/ethanrous/weblens/models/auth"
	session_model "github.com/ethanrous/weblens/models/session"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// ResetTower resets the local tower to its initial state, ends all sessions, deletes all API keys, removes all remotes and disconnects all clients.
// The owner becomes an admin, because the next setup makes a new owner.
func ResetTower(ctx context.Context) error {
	err := session_model.DeleteAll(ctx)
	if err != nil {
		return err
	}

	err = auth_model.DeleteAllTokens(ctx)
	if err != nil {
		return err
	}

	err = user_model.DemoteOwner(ctx)
	if err != nil {
		return err
	}

	err = tower_model.ResetLocal(ctx)
	if err != nil {
		return err
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get app context")
	}

	appCtx.ClearCache()
	appCtx.ClientService.ReconnectCores()

	return appCtx.ClientService.DisconnectAll(ctx)
}
