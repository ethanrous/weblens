// Package websocket provides WebSocket connection handlers and utilities.
package websocket

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	client_model "github.com/ethanrous/weblens/models/client"
	tower_model "github.com/ethanrous/weblens/models/tower"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/jobs"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

// retryInterval defines the duration to wait between websocket connection retry attempts.
const retryInterval = time.Second
const maxRetryInterval = time.Minute * 5

// timeout specifies the maximum duration for the websocket handshake to complete.
const timeout = time.Second * 10

// ConnectToCores is the only loop that connects to cores. It keeps a websocket connection to each one open, and opens new ones after a change of the cores.
func ConnectToCores(ctx context_service.AppContext) {
	for ctx.Err() == nil {
		var retry <-chan time.Time

		// A restore changes the ID of this server
		local, localErr := tower_model.GetLocal(ctx)
		connections, disconnect := context.WithCancel(ctx.WithTowerID(local.TowerID))

		remotes, err := tower_model.GetRemotes(ctx)
		if err = cmp.Or(localErr, err); err != nil {
			ctx.Log().Error().Stack().Err(err).Msg("Failed to read the cores to connect to")

			retry = time.After(retryInterval)
		}

		for _, remote := range remotes {
			if remote.IsCore() && local.Role == tower_model.RoleCore {
				go connectToCore(connections, remote)
			}
		}

		select {
		case <-ctx.Done():
		case <-ctx.ClientService.CoresChanged():
		case <-retry:
		}

		disconnect()
	}
}

// connectToCore keeps a websocket connection to a core open until the context ends.
func connectToCore(c context.Context, core tower_model.Instance) {
	ctx, _ := context_service.FromContext(c)
	wait := retryInterval

	for {
		client, err := dial(ctx, core)
		if err == nil {
			ctx.Log().Debug().Msgf("Connected to core [%s] at [%s]", core.Name, core.Address)

			wait = retryInterval
			err = coreWsHandler(ctx, client)
		}

		if ctx.Err() != nil {
			return
		}

		ctx.Log().Warn().Err(err).Msgf("No connection to core [%s], trying again in %s", core.Name, wait)

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			wait = min(wait*2, maxRetryInterval)
		}
	}
}

func dial(ctx context_service.AppContext, core tower_model.Instance) (*client_model.WsClient, error) {
	address, err := url.Parse(core.Address)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	// http becomes ws, and https becomes wss
	address.Scheme = strings.Replace(address.Scheme, "http", "ws", 1)
	address.Path = "/api/v1/ws"

	header := http.Header{}
	header.Add("Authorization", "Bearer "+core.OutgoingKey)
	header.Add(tower_service.TowerIDHeader, ctx.LocalTowerID)

	dialer := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: timeout}

	conn, _, err := dialer.DialContext(ctx, address.String(), header)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	return ctx.ClientService.RemoteConnect(ctx, conn, &core, client_model.Login{}), nil
}

func coreWsHandler(ctx context_service.AppContext, c *client_model.WsClient) error {
	defer ctx.ClientService.ClientDisconnect(ctx, c) //nolint:errcheck
	defer context.AfterFunc(ctx, func() {
		_ = ctx.ClientService.ClientDisconnect(context.WithoutCancel(ctx), c)
	})()

	for {
		_, msgBuf, err := c.ReadOne()
		if err != nil {
			return wlerrors.WithStack(err)
		}

		wsCoreClientSwitchboard(ctx, msgBuf, c)
	}
}

func wsCoreClientSwitchboard(ctx context_service.AppContext, msgBuf []byte, c *client_model.WsClient) {
	defer wsRecover(ctx, c)

	var msg websocket_mod.WsResponseInfo

	err := json.Unmarshal(msgBuf, &msg)
	if err != nil {
		c.Error(err)

		return
	}

	c.Log().Trace().Func(func(e *zerolog.Event) {
		e.Msgf("Got wsmsg from %s [%s]: %v", c.GetInstance().Name, c.GetInstance().TowerID, msg)
	})

	switch msg.EventTag {
	case "do_backup":
		_, err = jobs.BackupOne(ctx, *c.GetInstance())
		if err != nil {
			c.Error(err)
		}
	case websocket_mod.StartupProgressEvent, websocket_mod.RemoteConnectionChangedEvent: // Do nothing
	case "error":
		c.Log().Error().Interface("websocket_msg_content", msg).Msg("Error from a core")
	default:
		c.Log().Error().Msgf("Unknown ws event %s", msg.EventTag)
	}
}
