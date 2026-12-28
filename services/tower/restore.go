package tower

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"

	api "github.com/ethanrous/weblens/api"
	backup_model "github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"go.mongodb.org/mongo-driver/bson"
)

// documentChunk is one of the JSON values in the stream of all documents.
type documentChunk struct {
	Collection string          `json:"collection"`
	Documents  json.RawMessage `json:"documents"`
}

// SendBackup sends the backup of a core to a blank server and makes it that core. It returns the paths of the files that the server cannot create.
func SendBackup(ctx context_service.AppContext, core, target tower_model.Instance, sendContents func(contents []history.Content) error) (missing []string, err error) {
	_, info, err := getServerInfo(ctx, target.Address)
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
		_ = dest.CloseWithError(writeDocuments(ctx, core.TowerID, dest))
	}()

	err = stream(ctx, target, streamTransport{body: body, size: -1}, func(client *api.APIClient) (resp *http.Response, err error) {
		missing, resp, err = client.TowersAPI.SaveRestoreDocuments(ctx).Execute()

		return resp, err
	})

	return missing, err
}

// SendContent streams a content of a core from its backup to a new server. If the backup has another content under this ID, the error is ErrFileNotFound.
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

// writeDocuments writes all documents in the backup of a core.
func writeDocuments(ctx context.Context, coreID string, dest io.Writer) error {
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

// ReadDocuments replaces the documents of this server with those from writeDocuments, and can be repeated.
// It returns the lost server itself without saving it, because that turns this server into the lost one.
func ReadDocuments(ctx context.Context, src io.Reader) (local *tower_model.Instance, err error) {
	// The users leave last and come first, because a restart without users makes this server blank
	for _, c := range slices.Backward(backupCollections) {
		if c.name != tower_model.TowerCollectionKey {
			err = db.DeleteDocuments(ctx, c.name)
			if err != nil {
				return nil, err
			}
		}
	}

	towers := map[string]*tower_model.Instance{}
	decoder := json.NewDecoder(src)

	for {
		chunk := documentChunk{}

		err = decoder.Decode(&chunk)
		if err == io.EOF { //nolint:errorlint // Other errors can wrap it
			break
		} else if err != nil {
			return nil, wlerrors.Statusf(http.StatusBadRequest, "could not read the documents: %w", err)
		}

		c, err := getBackupCollection(chunk.Collection)
		if err != nil {
			return nil, err
		}

		if c.name == tower_model.TowerCollectionKey {
			err = bson.UnmarshalExtJSON(chunk.Documents, false, &towers)
		} else {
			err = c.save(ctx, "", nil, chunk.Documents)
		}

		if err != nil {
			return nil, wlerrors.WithStack(err)
		}
	}

	remotes := slices.Collect(maps.Values(towers))

	i := slices.IndexFunc(remotes, func(t *tower_model.Instance) bool { return t.IsThisTower })
	if i == -1 {
		return nil, wlerrors.Statusf(http.StatusBadRequest, "the documents of the server are not complete")
	}

	local = remotes[i]

	return local, tower_model.ReplaceRemotes(ctx, slices.Delete(remotes, i, i+1))
}
