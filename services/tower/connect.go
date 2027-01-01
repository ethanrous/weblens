// Package tower provides services for connecting and communicating with tower instances.
package tower

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	api "github.com/ethanrous/weblens/api"
	client_model "github.com/ethanrous/weblens/models/client"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/netwrk"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/gorilla/websocket"
)

// TowerIDHeader is the HTTP header name used to identify the source tower in requests.
const TowerIDHeader = "Weblens-TowerID"

// connectTimeout is the longest wait for the first answer of another tower.
const connectTimeout = time.Second * 10

// AddCore registers this server as a backup server of the core at address, saves the core and connects to it. Its errors are for the user.
func AddCore(ctx context.Context, address, key string) (core tower_model.Instance, err error) {
	core = tower_model.Instance{Role: tower_model.RoleCore, Address: address}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return core, wlerrors.WithStack(context_service.ErrNoContext)
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return core, err
	}

	client, info, err := getTowerInfo(ctx, address)
	if err != nil {
		return core, err
	}

	switch {
	case info.Id == local.TowerID:
		return core, wlerrors.Statusf(http.StatusBadRequest, "[%s] is the address of this server, it cannot back up itself", address)
	case tower_model.Role(info.Role) == tower_model.RoleUninitialized, tower_model.Role(info.Role) == tower_model.RoleRestore:
		return core, wlerrors.Statusf(http.StatusBadRequest, "the server at [%s] is not set up yet", address)
	case tower_model.Role(info.Role) != tower_model.RoleCore:
		return core, wlerrors.Statusf(http.StatusBadRequest, "the server at [%s] is a backup server of an older version, update it first", address)
	}

	core.TowerID, core.Name, core.OutgoingKey = info.Id, info.Name, key
	client.GetConfig().AddDefaultHeader("Authorization", "Bearer "+key)

	role := string(tower_model.RoleBackup)

	_, resp, err := client.TowersAPI.CreateRemote(ctx).Request(api.NewServerParams{ServerID: &local.TowerID, Name: &local.Name, Role: &role, UsingKey: &key}).Execute()
	if err != nil {
		return core, wlerrors.Statusf(http.StatusBadRequest, "the server at [%s] refuses this API key, it has to be a key of its owner: %w", address, netwrk.ReadError(ctx, resp, err))
	}

	err = tower_model.SaveTower(ctx, &core)
	if err != nil {
		return core, err
	}

	appCtx.ClientService.ReconnectCores()

	return core, nil
}

// Dial opens a websocket to another tower. The caller has to read from it, and to disconnect it at the end.
func Dial(ctx context_service.AppContext, remote tower_model.Instance) (*client_model.WsClient, error) {
	address, err := url.Parse(remote.Address)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	// http becomes ws, and https becomes wss
	address.Scheme = strings.Replace(address.Scheme, "http", "ws", 1)
	address.Path = "/api/v1/ws"

	header := http.Header{}
	header.Add("Authorization", "Bearer "+remote.OutgoingKey)
	header.Add(TowerIDHeader, ctx.LocalTowerID)

	dialer := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: connectTimeout}

	conn, _, err := dialer.DialContext(ctx, address.String(), header)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	return ctx.ClientService.RemoteConnect(ctx, conn, &remote, client_model.Login{}), nil
}

// getAPIClient returns a client for another server. A core without an ID does not know this server yet, so it gets no header with the ID of this one.
func getAPIClient(ctx context.Context, tower tower_model.Instance) (*api.APIClient, error) {
	towerURL, err := url.Parse(tower.Address)
	if err != nil || towerURL.Host == "" {
		return nil, wlerrors.Statusf(http.StatusBadRequest, "[%s] is not an address like https://weblens.example.com", tower.Address)
	}

	context_mod.ToZ(ctx).Log().Trace().Msgf("Building API client for tower [%s]", tower.Address)

	cnf := api.NewConfiguration()
	cnf.Scheme = towerURL.Scheme
	cnf.Host = towerURL.Host

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("failed to get appContext from context")
	}

	if tower.TowerID != "" {
		cnf.DefaultHeader["Authorization"] = "Bearer " + tower.OutgoingKey
		cnf.DefaultHeader[TowerIDHeader] = appCtx.LocalTowerID
	}

	return api.NewAPIClient(cnf), nil
}

// readResponse decodes a response into the type that the other server encodes, without the generated one in between.
func readResponse[T any](ctx context.Context, resp *http.Response, respErr error) (body T, err error) {
	if respErr != nil {
		return body, netwrk.ReadError(ctx, resp, wlerrors.WithStack(respErr))
	}

	err = json.NewDecoder(resp.Body).Decode(&body)

	return body, wlerrors.Wrap(err, "failed to read the response")
}

// getTowerInfo returns what the tower at address says about itself, and a client for it. Its error is for the user.
func getTowerInfo(ctx context.Context, address string) (*api.APIClient, *api.TowerInfo, error) {
	client, err := getAPIClient(ctx, tower_model.Instance{Address: address})
	if err != nil {
		return nil, nil, err
	}

	timeout, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	// Without a key, a tower that answers and a key that it refuses are two different errors
	info, resp, err := client.TowersAPI.GetServerInfo(timeout).Execute()
	if err != nil {
		return nil, nil, wlerrors.Statusf(http.StatusBadRequest, "no Weblens server answers at [%s]: %w", address, netwrk.ReadError(ctx, resp, err))
	}

	return client, info, nil
}
