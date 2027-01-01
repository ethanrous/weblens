package websocket

import (
	"encoding/json"

	client_model "github.com/ethanrous/weblens/models/client"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	tower_service "github.com/ethanrous/weblens/services/tower"
	gorilla "github.com/gorilla/websocket"
)

// connectForRestore connects a client without a login, which RequireSocketAccess only lets in while this tower waits for a restore.
func connectForRestore(ctx context_service.RequestContext, conn *gorilla.Conn) {
	// Only the backup tower has the code. Its events go to the setup pages
	if ctx.Header("Authorization") != "" {
		ctx.Remote = tower_model.Instance{TowerID: ctx.Header(tower_service.TowerIDHeader), Role: tower_model.RoleBackup}

		go wsMain(ctx, ctx.ClientService.RemoteConnect(ctx, conn, &ctx.Remote, client_model.Login{}), requireRestore, handleRestoreEvent)

		return
	}

	client, err := ctx.ClientService.ClientConnect(ctx, conn, user_model.GetPublicUser(), client_model.Login{})
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msg("Failed to connect setup page")

		return
	}

	// The messages of a setup page are ignored
	go wsMain(ctx, client, requireRestore, func(context_service.RequestContext, []byte, *client_model.WsClient) error { return nil })
}

// handleRestoreEvent passes an event about the restore of this tower on to the setup pages.
func handleRestoreEvent(ctx context_service.RequestContext, msgBuf []byte, _ *client_model.WsClient) error {
	var msg websocket_mod.WsResponseInfo

	err := json.Unmarshal(msgBuf, &msg)
	if err != nil {
		return wlerrors.WithStack(err)
	}

	if msg.EventTag == websocket_mod.RestoreProgressEvent || msg.EventTag == websocket_mod.RestoreFailedEvent {
		notif := newPageEvent(ctx, msg)
		notif.BroadcastType, notif.SubscribeKey = websocket_mod.UserSubscribe, user_model.PublicUserName
		ctx.Notify(ctx, notif)
	}

	return nil
}

// requireRestore runs after the client is registered, because the end of a restore only disconnects those.
func requireRestore(ctx context_service.RequestContext, _ *client_model.WsClient) error {
	local, err := tower_model.GetLocal(ctx)
	if err == nil && local.Role != tower_model.RoleRestore {
		return wlerrors.New("this tower does not wait for a restore")
	}

	return err
}
