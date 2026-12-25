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

// ResetTower makes the local tower uninitialized, ends all sessions, deletes all API keys, also those for other towers, and disconnects all clients.
// It keeps the tower ID, the users and the files. The owner becomes an admin, because the next setup makes a new owner.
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

	_, err = tower_model.ResetLocal(ctx)
	if err != nil {
		return err
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get app context")
	}

	appCtx.ClearCache()

	return appCtx.ClientService.DisconnectAll(ctx)
}
