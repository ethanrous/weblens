// Package backup reads the documents of this server for a backup, and stores those of the cores that it backs up.
package backup

import (
	"context"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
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

// Save saves the rows of a core and deletes those IDs that have no row. If towerID is empty, it saves the documents of this server and deletes none.
func Save[T any](ctx context.Context, collection, towerID string, ids []string, rows map[string]*T) error {
	if towerID == "" {
		return saveLocal(ctx, collection, rows)
	}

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

// saveLocal saves documents of this server under the IDs that GetByIDs returns for them, also those of a model without an ID.
func saveLocal[T any](ctx context.Context, collection string, documents map[string]*T) error {
	col, err := db.GetCollection[T](ctx, collection)
	if err != nil {
		return err
	}

	writes := make([]mongo.WriteModel, 0, len(documents))
	for id, document := range documents {
		writes = append(writes, mongo.NewReplaceOneModel().SetFilter(bson.M{"_id": parseID(id)}).SetReplacement(document).SetUpsert(true))
	}

	_, err = col.BulkWrite(ctx, writes)

	return db.WrapError(err, "failed to save documents of collection [%s]", collection)
}

// Clear deletes all documents of this server in a collection.
func Clear(ctx context.Context, collection string) error {
	col, err := db.GetCollection[struct{}](ctx, collection)
	if err == nil {
		_, err = col.DeleteMany(ctx, bson.M{})
	}

	return db.WrapError(err, "failed to delete the documents of collection [%s]", collection)
}

// GetIDs returns the IDs of the documents of a core. If towerID is empty, they are those of this server. An ObjectID becomes its hex form.
func GetIDs(ctx context.Context, collection, towerID string) ([]string, error) {
	filter, idField := bson.M{}, "$_id"
	if towerID != "" {
		collection, filter, idField = CollectionKey(collection), bson.M{"towerID": towerID}, "$id"
	}

	rows, err := find[struct{}](ctx, collection, filter, idField, "")

	return wlslices.Map(rows, func(r Row[*struct{}]) string { return r.ID }), err
}

// GetByIDs returns the documents of a core that have one of the given IDs, by ID. If towerID is empty, they are those of this server.
func GetByIDs[T any](ctx context.Context, collection, towerID string, ids []string) (map[string]*T, error) {
	filter, idField, field := bson.M{"towerID": towerID, "id": bson.M{"$in": ids}}, "$id", "$row"

	if towerID == "" {
		keys := make(bson.A, 0, len(ids))
		for _, id := range ids {
			keys = append(keys, id, parseID(id))
		}

		filter, idField, field = bson.M{"_id": bson.M{"$in": keys}}, "$_id", "$$ROOT"
	} else {
		collection = CollectionKey(collection)
	}

	rows, err := find[T](ctx, collection, filter, idField, field)

	documents := make(map[string]*T, len(rows))
	for _, r := range rows {
		documents[r.ID] = r.Row
	}

	return documents, err
}

// find returns the documents that match the filter as rows, with their ID from idField and their content from field, if it is not empty.
func find[T any](ctx context.Context, collection string, filter bson.M, idField, field string) (rows []Row[*T], err error) {
	col, err := db.GetCollection[Row[*T]](ctx, collection)
	if err != nil {
		return nil, err
	}

	projection := bson.M{"_id": 0, "id": bson.M{"$toString": idField}}
	if field != "" {
		projection["row"] = field
	}

	cursor, err := col.Find(ctx, filter, options.Find().SetProjection(projection))
	if err == nil {
		err = cursor.All(ctx, &rows)
	}

	return rows, db.WrapError(err, "failed to read documents of collection [%s]", collection)
}

// parseID returns the ID of a document for the string that GetIDs has for it.
func parseID(id string) any {
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return id
	}

	return objectID
}
