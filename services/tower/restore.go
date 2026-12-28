package tower

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"

	api "github.com/ethanrous/weblens/api"
	backup_model "github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"go.mongodb.org/mongo-driver/bson"
)

// documentChunk is one of the values in the stream of all documents, as Extended JSON of MongoDB.
type documentChunk[T any] struct {
	Collection string `bson:"collection"`
	Documents  []T    `bson:"documents"`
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

	received, err := readResponse[map[string]int64](ctx, resp, err)
	if err != nil {
		return nil, err
	}

	stored, err := ctx.FileService.GetFileSizes(ContentFolder(core.TowerID))
	if err != nil {
		return nil, err
	}

	unsent := []history.Content{}

	for contentID, size := range stored {
		if received[contentID] != size {
			unsent = append(unsent, history.Content{ID: contentID, Size: size})
		}
	}

	err = sendContents(unsent)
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
	content := file_model.NewWeblensFile(file_model.NewFileOptions{Path: ContentFolder(core.TowerID).Child(contentID, false)})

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
	for _, collection := range backupCollectionNames() {
		ids, err := backup_model.GetIDs(ctx, collection, coreID)
		if err != nil {
			return err
		}

		for chunk := range slices.Chunk(ids, backupChunkSize) {
			documents, err := backup_model.GetDocuments(ctx, collection, coreID, chunk)
			if err != nil {
				return err
			}

			value, err := bson.MarshalExtJSON(documentChunk[any]{Collection: collection, Documents: documents}, true, false)
			if err == nil {
				_, err = dest.Write(value)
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
	collections := slices.DeleteFunc(backupCollectionNames(), func(name string) bool { return name == tower_model.TowerCollectionKey })
	towers := []*tower_model.Instance{}

	err = tower_model.ReplaceRemotes(ctx, nil)
	if err != nil {
		return nil, err
	}

	// The users leave last and come first, because a restart without users makes this server blank
	for _, collection := range slices.Backward(collections) {
		err = db.DeleteDocuments(ctx, collection)
		if err != nil {
			return nil, err
		}
	}

	decoder := json.NewDecoder(src)

	for {
		value, chunk := json.RawMessage{}, documentChunk[any]{}

		err = decoder.Decode(&value)
		if err == io.EOF { //nolint:errorlint // Other errors can wrap it
			break
		}

		if err == nil {
			err = bson.UnmarshalExtJSON(value, true, &chunk)
		}

		if err != nil {
			return nil, wlerrors.Statusf(http.StatusBadRequest, "could not read the documents: %w", err)
		}

		if chunk.Collection == tower_model.TowerCollectionKey {
			servers := documentChunk[*tower_model.Instance]{}
			err = bson.UnmarshalExtJSON(value, true, &servers)
			towers = append(towers, servers.Documents...)
		} else if slices.Contains(collections, chunk.Collection) {
			err = db.InsertDocuments(ctx, chunk.Collection, chunk.Documents)
		} else {
			err = wlerrors.Statusf(http.StatusBadRequest, "[%s] is not a collection of a backup", chunk.Collection)
		}

		if err != nil {
			return nil, err
		}
	}

	i := slices.IndexFunc(towers, func(t *tower_model.Instance) bool { return t.IsThisTower })
	if i == -1 {
		return nil, wlerrors.Statusf(http.StatusBadRequest, "the documents of the server are not complete")
	}

	local = towers[i]

	return local, tower_model.ReplaceRemotes(ctx, slices.Delete(towers, i, i+1))
}
