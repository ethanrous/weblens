package tower

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	api "github.com/ethanrous/weblens/api"
	backup_model "github.com/ethanrous/weblens/models/backup"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// progressTimeout is the longest wait for the new tower to take the progress of its restore.
const progressTimeout = 5 * time.Second

// documentChunk is one of the JSON values in the stream of all documents.
type documentChunk struct {
	Collection string          `json:"collection"`
	Documents  json.RawMessage `json:"documents"`
}

// SendBackup sends the backup of a core to a blank tower and makes it that core. It returns the paths of the files that the tower cannot create, or nil if it already is that core.
func SendBackup(ctx context_service.AppContext, core, target tower_model.Instance, sendContents func(contents []history.Content) error) (missing []string, err error) {
	_, info, err := getTowerInfo(ctx, target.Address)
	if err != nil {
		return nil, err
	}

	switch {
	case info.Role == string(tower_model.RoleCore) && info.Id == core.TowerID:
		// The answer of the last request of an earlier restore was lost
		return nil, nil
	case info.Role != string(tower_model.RoleRestore):
		return nil, wlerrors.Statusf(http.StatusConflict, "the server at [%s] does not wait for a restore, look at its setup page", target.Address)
	case info.GetBuildVersion() != config.BuildVersion():
		return nil, wlerrors.Statusf(http.StatusConflict, "the server at [%s] has the version [%s], a restore needs the version of this server [%s]", target.Address, info.GetBuildVersion(), config.BuildVersion())
	}

	client, err := getAPIClient(ctx, target)
	if err != nil {
		return nil, err
	}

	_, resp, err := client.TowersAPI.GetRestoreContents(ctx).Execute()

	received, err := readResponse[[]string](ctx, resp, err)
	if err != nil {
		return nil, err
	}

	contents, err := history.GetBackupContents(ctx, core.TowerID)
	if err != nil {
		return nil, err
	}

	receivedIDs := set.New(received...)

	err = sendContents(wlslices.Filter(contents, func(c history.Content) bool { return !receivedIDs.Has(c.ID) }))
	if err != nil {
		return nil, err
	}

	body, dest := io.Pipe()
	defer body.Close() //nolint:errcheck

	go func() {
		_ = dest.CloseWithError(readDocuments(ctx, core.TowerID, dest))
	}()

	err = stream(ctx, target, streamTransport{body: body, size: -1}, func(client *api.APIClient) (resp *http.Response, err error) {
		missing, resp, err = client.TowersAPI.SaveRestoreDocuments(ctx).Execute()

		return resp, err
	})

	return missing, err
}

// SendContent streams a content of a core from its backup to a new tower. If the backup has another content under this ID, the error is ErrFileNotFound.
func SendContent(ctx context.Context, core, target tower_model.Instance, contentID string) error {
	content := GetContentFile(core.TowerID, contentID)
	if !content.Exists() {
		return wlerrors.WithStack(file_model.ErrFileNotFound)
	}

	body, err := content.Readable()
	if err != nil {
		return err
	}

	return stream(ctx, target, streamTransport{body: body, size: content.Size()}, func(client *api.APIClient) (*http.Response, error) {
		return client.TowersAPI.SaveRestoreContent(ctx, contentID).Execute()
	})
}

// SendRestoreProgress sends the state of a restore to the new tower, which shows it on its setup page. Nothing else depends on it, so it only logs an error.
func SendRestoreProgress(ctx context_service.AppContext, target tower_model.Instance, state websocket_mod.WsResponseInfo) {
	timeout, cancel := context.WithTimeout(ctx, progressTimeout)
	defer cancel()

	client, err := getAPIClient(timeout, target)
	if err == nil {
		params := api.RestoreProgressParams{Duration: state.ConstructedTime - state.TaskStartTime}
		params.BytesCopied, _ = state.Content["totalBytesCopied"].(int64)
		params.BytesTotal, _ = state.Content["totalBytesToCopy"].(int64)

		if restoreErr, ok := state.Content["error"].(string); ok {
			params.Error = &restoreErr
		}

		_, err = client.TowersAPI.ShowRestoreProgress(timeout).Request(params).Execute()
	}

	if err != nil {
		ctx.Log().Debug().Err(err).Msgf("Could not send the progress of a restore to [%s]", target.Address)
	}
}

// readDocuments reads all documents in the backup of a core, and writes them to dest.
func readDocuments(ctx context.Context, coreID string, dest io.Writer) error {
	encoder := json.NewEncoder(dest)

	for _, c := range backupCollections {
		ids, err := backup_model.GetIDs(ctx, c.name, coreID)
		if err != nil {
			return err
		}

		for chunk := range slices.Chunk(ids, backupChunkSize) {
			documents, err := c.load(ctx, coreID, chunk)
			if err == nil {
				err = encoder.Encode(documentChunk{Collection: c.name, Documents: documents})
			}

			if err != nil {
				return wlerrors.WithStack(err)
			}
		}
	}

	return nil
}
