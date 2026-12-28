// Package backup stores the documents of the cores that this server backs up.
package backup

import (
	"context"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Row is a document of a core that this server backs up.
type Row[T any] struct {
	// The ID of the core that the document comes from
	TowerID string `bson:"towerID"`

	// The ID of the document on the core. Documents of two cores can have the same ID.
	ID string `bson:"id"`

	Row T `bson:"row"`
}

const towerIDAndIDIndexKey = "towerID_id_unique_index"

// IndexModels defines MongoDB indexes for each backup collection.
var IndexModels = []mongo.IndexModel{
	{
		Keys:    bson.D{{Key: "towerID", Value: 1}, {Key: "id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName(towerIDAndIDIndexKey),
	},
}

// CollectionKey returns the name of the collection for the documents that cores have in the given collection.
func CollectionKey(collection string) string {
	return "backup." + collection
}

// Save saves the rows of a core and deletes those IDs that have no row.
func Save[T any](ctx context.Context, collection, towerID string, ids []string, rows map[string]*T) error {
	return db.WithTransaction(ctx, func(ctx context.Context) error {
		col, err := db.GetCollection[Row[*T]](ctx, CollectionKey(collection))
		if err != nil {
			return err
		}

		_, err = col.DeleteMany(ctx, bson.M{"towerID": towerID, "id": bson.M{"$in": ids}})
		if err != nil || len(rows) == 0 {
			return db.WrapError(err, "failed to delete the old backup of collection [%s]", collection)
		}

		documents := make([]any, 0, len(rows))
		for id, row := range rows {
			documents = append(documents, Row[*T]{TowerID: towerID, ID: id, Row: row})
		}

		_, err = col.InsertMany(ctx, documents)

		return db.WrapError(err, "failed to save the backup of collection [%s]", collection)
	})
}

// GetIDs returns the IDs of the documents that this server has of a core.
func GetIDs(ctx context.Context, collection, towerID string) ([]string, error) {
	return db.GetIDs(ctx, CollectionKey(collection), bson.M{"towerID": towerID}, "$id")
}

// GetDocuments returns the documents of a core that have one of the given IDs, as they were in the collection of the core.
func GetDocuments(ctx context.Context, collection, towerID string, ids []string) ([]any, error) {
	col, err := db.GetCollection[Row[bson.M]](ctx, CollectionKey(collection))
	if err != nil {
		return nil, err
	}

	rows := []Row[bson.M]{}

	cursor, err := col.Find(ctx, bson.M{"towerID": towerID, "id": bson.M{"$in": ids}})
	if err == nil {
		err = cursor.All(ctx, &rows)
	}

	return wlslices.Map(rows, func(r Row[bson.M]) any {
		// Not every model has the ID of its document
		if r.Row["_id"] == nil {
			r.Row["_id"] = db.ParseID(r.ID)
		}

		return r.Row
	}), db.WrapError(err, "failed to read the backup of collection [%s]", collection)
}
