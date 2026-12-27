package db

import (
	"context"

	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// BackupRow is a document of a core that this server backs up.
type BackupRow[T any] struct {
	// The ID of the core that the document comes from
	TowerID string `bson:"towerID"`

	// The ID of the document on the core. Documents of two cores can have the same ID.
	ID string `bson:"id"`

	Row T `bson:"row"`
}

const towerIDAndIDIndexKey = "towerID_id_unique_index"

// BackupIndexModels defines MongoDB indexes for each backup collection.
var BackupIndexModels = []mongo.IndexModel{
	{
		Keys:    bson.D{{Key: "towerID", Value: 1}, {Key: "id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName(towerIDAndIDIndexKey),
	},
}

// RegisterBackupIndexes creates the indexes for the documents that cores have in the given collection.
func RegisterBackupIndexes(ctx context.Context, collection string) error {
	col, err := GetCollection[BackupRow[struct{}]](ctx, BackupCollectionKey(collection))
	if err != nil {
		return err
	}

	for _, idx := range BackupIndexModels {
		if err := col.NewIndex(idx); err != nil {
			return err
		}
	}

	return nil
}

// BackupCollectionKey returns the name of the collection for the documents that cores have in the given collection.
func BackupCollectionKey(collection string) string {
	return "backup." + collection
}

// find returns the documents that match the filter, with the fields that the options select for T.
func find[T any](ctx context.Context, collection string, filter bson.M, opts *options.FindOptions) (results []T, err error) {
	col, err := GetCollection[T](ctx, collection)
	if err != nil {
		return nil, err
	}

	cursor, err := col.Find(ctx, filter, opts)
	if err != nil {
		return nil, WrapError(err, "failed to find documents of collection [%s]", collection)
	}

	err = cursor.All(ctx, &results)

	return results, WrapError(err, "failed to read documents of collection [%s]", collection)
}

// findIDs returns the IDs that the documents that match the filter have in the given field. An ObjectID becomes its hex form.
func findIDs(ctx context.Context, collection, field string, filter bson.M) ([]string, error) {
	type document struct {
		ID string `bson:"id"`
	}

	documents, err := find[document](ctx, collection, filter, options.Find().SetProjection(bson.M{"_id": 0, "id": bson.M{"$toString": "$" + field}}))

	return wlslices.Map(documents, func(d document) string { return d.ID }), err
}

// GetByIDs returns the documents that have one of the given IDs, by ID.
func GetByIDs[T any](ctx context.Context, collection string, ids []string) (map[string]*T, error) {
	keys := make(bson.A, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, id)

		objectID, err := primitive.ObjectIDFromHex(id)
		if err == nil {
			keys = append(keys, objectID)
		}
	}

	rows, err := find[BackupRow[*T]](ctx, collection, bson.M{"_id": bson.M{"$in": keys}}, options.Find().SetProjection(bson.M{"id": bson.M{"$toString": "$_id"}, "row": "$$ROOT"}))

	documents := make(map[string]*T, len(rows))
	for _, row := range rows {
		documents[row.ID] = row.Row
	}

	return documents, err
}

// SaveBackup saves the rows of a core and deletes those IDs that have no row.
func SaveBackup[T any](ctx context.Context, collection, towerID string, ids []string, rows map[string]*T) error {
	col, err := GetCollection[BackupRow[*T]](ctx, BackupCollectionKey(collection))
	if err != nil {
		return err
	}

	writes := wlslices.Map(ids, func(id string) mongo.WriteModel {
		filter := bson.M{"towerID": towerID, "id": id}

		row, ok := rows[id]
		if !ok {
			return mongo.NewDeleteOneModel().SetFilter(filter)
		}

		return mongo.NewReplaceOneModel().SetFilter(filter).SetReplacement(BackupRow[*T]{TowerID: towerID, ID: id, Row: row}).SetUpsert(true)
	})

	_, err = col.BulkWrite(ctx, writes)

	return WrapError(err, "failed to save the backup of collection [%s]", collection)
}

// GetBackupIDs returns the IDs of the documents that this server has of a core.
func GetBackupIDs(ctx context.Context, collection, towerID string) ([]string, error) {
	return findIDs(ctx, BackupCollectionKey(collection), "id", bson.M{"towerID": towerID})
}
