package tower

import (
	"context"
	"net/http"
	"slices"

	auth_model "github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/reshape"
)

// backupChunkSize is the number of documents in one request.
const backupChunkSize = 1000

// backupCollections lists what a backup contains. Each entry connects a collection with its field in docs.
func backupCollections(docs *wlstructs.BackupDocuments) []backupCollection {
	return []backupCollection{
		newBackupCollection(user_model.UserCollectionKey, &docs.Users, reshape.UserToUserInfoArchive, reshape.UserInfoArchiveToUser),
		newBackupCollection(auth_model.TokenCollectionKey, &docs.Tokens, reshape.TokenToTokenInfo, reshape.TokenInfoToToken),
	}
}

type backupCollection struct {
	name string

	// load fills the field with documents of this server
	load func(ctx context.Context, ids []string) error

	// save stores the documents of the field for a core, and deletes those IDs that are not in it
	save func(ctx context.Context, towerID string, ids []string) error
}

func newBackupCollection[M, D any](name string, docs *map[string]D, toInfo func(context.Context, *M) D, toModel func(context.Context, D) (*M, error)) backupCollection {
	return backupCollection{
		name: name,
		load: func(ctx context.Context, ids []string) error {
			rows, err := db.GetByIDs[M](ctx, name, ids)
			if err != nil {
				return err
			}

			*docs = make(map[string]D, len(rows))
			for id, row := range rows {
				(*docs)[id] = toInfo(ctx, row)
			}

			return nil
		},
		save: func(ctx context.Context, towerID string, ids []string) (err error) {
			rows := make(map[string]*M, len(*docs))
			for id, info := range *docs {
				rows[id], err = toModel(ctx, info)
				if err != nil {
					return err
				}
			}

			return db.SaveBackup(ctx, name, towerID, ids, rows)
		},
	}
}

func backupCollectionNames() []string {
	return wlslices.Map(backupCollections(&wlstructs.BackupDocuments{}), func(c backupCollection) string { return c.name })
}

func registerBackupIndexes(ctx context.Context, _ config.Provider) error {
	for _, name := range backupCollectionNames() {
		err := db.RegisterBackupIndexes(ctx, name)
		if err != nil {
			return err
		}
	}

	return nil
}

// GetBackupChanges returns the documents of this server that changed after position. It refuses collections that this server does not back up.
func GetBackupChanges(ctx context.Context, position string, collections []string) (changes wlstructs.BackupChanges, err error) {
	known := backupCollectionNames()
	if slices.ContainsFunc(collections, func(name string) bool { return !slices.Contains(known, name) }) {
		return changes, wlerrors.Statusf(http.StatusBadRequest, "the core can only back up %v, update it first", known)
	}

	changes.IDs, changes.Position, changes.IsFull, err = db.GetChangedIDs(ctx, position, collections)

	return changes, err
}

// GetBackupDocuments returns the documents of this server that have the given IDs, which are listed by collection.
func GetBackupDocuments(ctx context.Context, ids map[string][]string) (docs wlstructs.BackupDocuments, err error) {
	for _, c := range backupCollections(&docs) {
		err = c.load(ctx, ids[c.name])
		if err != nil {
			return docs, err
		}
	}

	return docs, nil
}

// BackUpDocuments copies the documents of a core that changed since the last backup to this server.
func BackUpDocuments(ctx context.Context, coreID string) error {
	core, err := tower_model.GetTowerByID(ctx, coreID)
	if err != nil {
		return err
	}

	client, err := getAPIClient(ctx, core, clientOpts{})
	if err != nil {
		return err
	}

	_, resp, err := client.TowersAPI.GetBackupChanges(ctx).Position(core.BackupPosition).Collections(backupCollectionNames()).Execute()

	changes, err := readResponse[wlstructs.BackupChanges](ctx, resp, err)
	if err != nil {
		return err
	}

	var docs wlstructs.BackupDocuments

	for _, c := range backupCollections(&docs) {
		ids := changes.IDs[c.name]

		// A row that the core no longer has comes back without a document, so it is deleted
		if changes.IsFull {
			stored, err := db.GetBackupIDs(ctx, c.name, coreID)
			if err != nil {
				return err
			}

			ids = set.New(append(ids, stored...)...).ToSlice()
		}

		for chunk := range slices.Chunk(ids, backupChunkSize) {
			_, resp, err = client.TowersAPI.GetBackupDocuments(ctx).Request(map[string][]string{c.name: chunk}).Execute()

			docs, err = readResponse[wlstructs.BackupDocuments](ctx, resp, err)
			if err != nil {
				return err
			}

			err = c.save(ctx, coreID, chunk)
			if err != nil {
				return err
			}
		}
	}

	return tower_model.SetBackupPosition(ctx, coreID, changes.Position)
}
