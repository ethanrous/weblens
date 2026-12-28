package tower

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	api "github.com/ethanrous/weblens/api"
	auth_model "github.com/ethanrous/weblens/models/auth"
	backup_model "github.com/ethanrous/weblens/models/backup"
	cover_model "github.com/ethanrous/weblens/models/cover"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/featureflags"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	share_model "github.com/ethanrous/weblens/models/share"
	tag_model "github.com/ethanrous/weblens/models/tag"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"go.mongodb.org/mongo-driver/bson"
)

// backupChunkSize is the number of documents in one request.
const backupChunkSize = 1000

// backupCollections lists what a backup contains.
var backupCollections = []backupCollection{
	newBackupCollection[user_model.User](user_model.UserCollectionKey),
	newBackupCollection[auth_model.Token](auth_model.TokenCollectionKey),
	newBackupCollection[tower_model.Instance](tower_model.TowerCollectionKey),
	newBackupCollection[history.FileAction](history.FileHistoryCollectionKey),
	newBackupCollection[share_model.FileShare](share_model.ShareCollectionKey),
	newBackupCollection[tag_model.Tag](tag_model.TagCollectionKey),
	newBackupCollection[cover_model.Photo](cover_model.CoverPhotoCollectionKey),
	newBackupCollection[media_model.Media](media_model.MediaCollectionKey),
	newBackupCollection[featureflags.Bundle](featureflags.FeatureFlagCollectionKey),
}

type backupCollection struct {
	name string

	// load returns the documents of a core that have the given IDs, by ID, as Extended JSON of MongoDB. They are those of this server if coreID is empty.
	load func(ctx context.Context, coreID string, ids []string) (json.RawMessage, error)

	// save stores the documents that a core returned for the given IDs, and deletes those that it no longer has. It stores them as those of this server if coreID is empty.
	save func(ctx context.Context, coreID string, ids []string, documents json.RawMessage) error
}

// GetContentFile returns the file for a content of a core that this server backs up. It does not have to exist.
func GetContentFile(coreID, contentID string) *file_model.WeblensFileImpl {
	return file_model.NewWeblensFile(file_model.NewFileOptions{Path: file_model.RestoreDirPath.Child(coreID, true).Child(contentID, false)})
}

func init() {
	for _, c := range backupCollections {
		db.RegisterIndexes(backup_model.CollectionKey(c.name), backup_model.IndexModels)
	}
}

func newBackupCollection[T any](name string) backupCollection {
	return backupCollection{
		name: name,
		load: func(ctx context.Context, coreID string, ids []string) (json.RawMessage, error) {
			documents, err := backup_model.GetByIDs[T](ctx, name, coreID, ids)
			if err != nil {
				return nil, err
			}

			return bson.MarshalExtJSON(documents, false, false)
		},
		save: func(ctx context.Context, coreID string, ids []string, documents json.RawMessage) error {
			rows := map[string]*T{}

			err := bson.UnmarshalExtJSON(documents, false, &rows)
			if err != nil {
				return wlerrors.WithStack(err)
			}

			return backup_model.Save(ctx, name, coreID, ids, rows)
		},
	}
}

func getBackupCollection(name string) (backupCollection, error) {
	i := slices.IndexFunc(backupCollections, func(c backupCollection) bool { return c.name == name })
	if i == -1 {
		return backupCollection{}, wlerrors.Statusf(http.StatusBadRequest, "[%s] is not a collection of a backup", name)
	}

	return backupCollections[i], nil
}

func backupCollectionNames() []string {
	return wlslices.Map(backupCollections, func(c backupCollection) string { return c.name })
}

// GetBackupChanges returns the documents of this server that changed after position. It refuses collections that this server does not back up.
func GetBackupChanges(ctx context.Context, position string, collections []string) (changes wlstructs.BackupChanges, err error) {
	known := backupCollectionNames()
	if slices.ContainsFunc(collections, func(name string) bool { return !slices.Contains(known, name) }) {
		return changes, wlerrors.Statusf(http.StatusBadRequest, "the core can only back up %v, update it first", known)
	}

	changes.IDs, changes.Position, changes.IsFull, err = backup_model.GetChangedIDs(ctx, position, collections)

	return changes, err
}

// GetBackupDocuments returns the documents of this server that have the given IDs, by ID.
func GetBackupDocuments(ctx context.Context, collection string, ids []string) (json.RawMessage, error) {
	c, err := getBackupCollection(collection)
	if err != nil {
		return nil, err
	}

	return c.load(ctx, "", ids)
}

// BackUpDocuments copies the documents of a core that changed since the last backup to this server.
func BackUpDocuments(ctx context.Context, core tower_model.Instance) error {
	client, err := getAPIClient(ctx, core)
	if err != nil {
		return err
	}

	// The models of another version can have other fields, so its position does not count
	version, position := config.BuildVersion(), core.BackupPosition
	if core.BackupVersion != version {
		position = ""
	}

	_, resp, err := client.TowersAPI.GetBackupChanges(ctx).Position(position).Collections(backupCollectionNames()).Execute()

	changes, err := readResponse[wlstructs.BackupChanges](ctx, resp, err)
	if err != nil {
		return wlerrors.Wrapf(err, "failed to get the changes of core [%s] at [%s]", core.Name, core.Address)
	}

	for _, c := range backupCollections {
		ids := changes.IDs[c.name]

		// A row that the core no longer has comes back without a document, so it is deleted
		if changes.IsFull {
			stored, err := backup_model.GetIDs(ctx, c.name, core.TowerID)
			if err != nil {
				return err
			}

			ids = set.New(append(ids, stored...)...).ToSlice()
		}

		// Oldest first, so a deleted document leaves before a newer one with the same unique value comes
		slices.Sort(ids)

		for chunk := range slices.Chunk(ids, backupChunkSize) {
			_, resp, err := client.TowersAPI.GetBackupDocuments(ctx).Request(api.BackupDocumentsParams{Collection: c.name, Ids: chunk}).Execute()

			documents, err := readResponse[json.RawMessage](ctx, resp, err)
			if err != nil {
				return err
			}

			err = c.save(ctx, core.TowerID, chunk, documents)
			if err != nil {
				return err
			}
		}
	}

	return tower_model.SetBackupPosition(ctx, core, changes.Position, version)
}
