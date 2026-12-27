// Package tower provides services for connecting and communicating with tower instances.
package tower

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	api "github.com/ethanrous/weblens/api"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/netwrk"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// TowerIDHeader is the HTTP header name used to identify the source tower in requests.
const TowerIDHeader = "Weblens-TowerID"

type clientOpts struct {
	// noTowerIDHeader indicates whether to omit the TowerID header in requests.
	// This is useful for initial connections where the tower local tower is not yet known by the remote.
	noTowerIDHeader bool
}

func getAPIClient(ctx context.Context, tower tower_model.Instance, o clientOpts) (*api.APIClient, error) {
	if tower.Address == "" {
		return nil, fmt.Errorf("tower address is empty")
	}

	towerURL, err := url.Parse(tower.Address)
	if err != nil {
		return nil, err
	}

	context_mod.ToZ(ctx).Log().Trace().Msgf("Building API client for tower [%s]", tower.Address)

	cnf := api.NewConfiguration()
	cnf.Scheme = towerURL.Scheme
	cnf.Host = towerURL.Host
	cnf.DefaultHeader["Authorization"] = fmt.Sprintf("Bearer %s", tower.OutgoingKey)

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("failed to get appContext from context")
	}

	if !o.noTowerIDHeader {
		cnf.DefaultHeader[TowerIDHeader] = appCtx.LocalTowerID
	}

	return api.NewAPIClient(cnf), nil
}

// Ping checks if a tower is reachable and returns its information.
func Ping(ctx context.Context, tower tower_model.Instance) (*api.TowerInfo, error) {
	client, err := getAPIClient(ctx, tower, clientOpts{noTowerIDHeader: true})
	if err != nil {
		return nil, wlerrors.Wrapf(err, "failed to create API client for tower at [%s]", tower.Address)
	}

	towerInfo, _, err := client.TowersAPI.GetServerInfo(ctx).Execute()
	if err != nil {
		return nil, wlerrors.Wrapf(err, "failed to ping tower at [%s]", tower.Address)
	}

	return towerInfo, nil
}

// GetBackup retrieves backup information from a tower for all changes since the specified time.
func GetBackup(ctx context.Context, tower tower_model.Instance, since time.Time) (*wlstructs.BackupInfo, error) {
	client, err := getAPIClient(ctx, tower, clientOpts{})
	if err != nil {
		return nil, err
	}

	_, resp, err := client.TowersAPI.GetBackupInfo(ctx).Timestamp(strconv.FormatInt(since.UnixMilli(), 10)).Execute()

	return readResponse[*wlstructs.BackupInfo](ctx, resp, err)
}

// readResponse decodes a response into the type that the other server encodes, without the generated one in between.
func readResponse[T any](ctx context.Context, resp *http.Response, respErr error) (body T, err error) {
	if respErr != nil {
		return body, netwrk.ReadError(ctx, resp, wlerrors.WithStack(respErr))
	}

	err = json.NewDecoder(resp.Body).Decode(&body)

	return body, wlerrors.Wrap(err, "failed to read the response")
}

// AttachToCore registers this tower as a remote with a core tower.
func AttachToCore(ctx context.Context, core tower_model.Instance) error {
	client, err := getAPIClient(ctx, core, clientOpts{noTowerIDHeader: true})
	if err != nil {
		return err
	}

	delete(client.GetConfig().DefaultHeader, TowerIDHeader)

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	role := string(local.Role)
	newParams := api.NewServerParams{
		ServerID: &local.TowerID,
		Name:     &local.Name,
		Role:     &role,
		UsingKey: &core.OutgoingKey,
	}

	_, resp, err := client.TowersAPI.CreateRemote(ctx).Request(newParams).Execute()
	if err != nil {
		return netwrk.ReadError(ctx, resp, err)
	}

	return nil
}

// DetachFromCore removes a tower from the remotes of a core tower.
func DetachFromCore(ctx context.Context, core tower_model.Instance, towerID string) error {
	client, err := getAPIClient(ctx, core, clientOpts{noTowerIDHeader: true})
	if err != nil {
		return err
	}

	_, err = client.TowersAPI.DeleteRemote(ctx, towerID).Execute()

	return wlerrors.WithStack(err)
}
