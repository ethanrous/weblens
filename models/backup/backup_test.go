package backup_test

import (
	"testing"

	"github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const collectionKey = "documents"

type document struct {
	Name  string `bson:"name"`
	Value int    `bson:"value"`
}

func TestSave(t *testing.T) {
	ctx := db.SetupTestDB(t, backup.CollectionKey(collectionKey), backup.IndexModels...)

	save := func(towerID string, value int, ids []string, deleted ...string) {
		rows := map[string]*document{}
		for _, id := range ids {
			rows[id] = &document{Name: id, Value: value}
		}

		require.NoError(t, backup.Save(ctx, collectionKey, towerID, append(ids, deleted...), rows))
	}

	requireRows := func(towerID string, want ...document) {
		t.Helper()

		col, err := db.GetCollection[backup.Row[document]](ctx, backup.CollectionKey(collectionKey))
		require.NoError(t, err)

		cursor, err := col.Find(ctx, bson.M{"towerID": towerID}, options.Find().SetSort(bson.M{"id": 1}))
		require.NoError(t, err)

		rows := []backup.Row[document]{}
		require.NoError(t, cursor.All(ctx, &rows))
		require.Equal(t, want, wlslices.Map(rows, func(r backup.Row[document]) document { return r.Row }))

		ids, err := backup.GetIDs(ctx, collectionKey, towerID)
		require.NoError(t, err)
		require.ElementsMatch(t, wlslices.Map(want, func(d document) string { return d.Name }), ids)
	}

	// Two cores can have documents with the same ID
	save("core-a", 1, []string{"unchanged", "changed", "deleted"})
	save("core-b", 1, []string{"unchanged", "changed", "deleted"})

	save("core-a", 2, []string{"changed", "added"}, "deleted", "unknown")
	requireRows("core-a", document{Name: "added", Value: 2}, document{Name: "changed", Value: 2}, document{Name: "unchanged", Value: 1})
	requireRows("core-b", document{Name: "changed", Value: 1}, document{Name: "deleted", Value: 1}, document{Name: "unchanged", Value: 1})
}

func TestGetChangedIDs(t *testing.T) {
	// The collections of Weblens have an ObjectID or a string as ID
	type changedDocument struct {
		ID    any `bson:"_id"`
		Value int `bson:"value"`
	}

	const otherCollectionKey = "otherCollection"

	ctx := db.SetupTestDB(t, collectionKey)
	db.SetupTestDB(t, otherCollectionKey)

	col, err := db.GetCollection[changedDocument](ctx, collectionKey)
	require.NoError(t, err)

	otherCol, err := db.GetCollection[changedDocument](ctx, otherCollectionKey)
	require.NoError(t, err)

	insert := func(col *db.ContextualizedCollection[changedDocument], id any) {
		_, err := col.InsertOne(ctx, changedDocument{ID: id})
		require.NoError(t, err)
	}

	objectID, stringID := primitive.NewObjectID(), "ff"
	insert(col, objectID)
	insert(col, "deleted")

	position := ""

	requireChanges := func(wantFull bool, wantIDs, wantOtherIDs []string) {
		t.Helper()

		ids, next, isFull, err := backup.GetChangedIDs(ctx, position, []string{collectionKey, otherCollectionKey})
		require.NoError(t, err)
		assert.Equal(t, wantFull, isFull)
		assert.ElementsMatch(t, wantIDs, ids[collectionKey])
		assert.ElementsMatch(t, wantOtherIDs, ids[otherCollectionKey])

		position = next
	}

	// Without a position, the list has the documents from before
	requireChanges(true, []string{objectID.Hex(), "deleted"}, nil)
	requireChanges(false, nil, nil)

	insert(col, stringID)
	insert(otherCol, "other")

	for value := 1; value <= 2; value++ {
		_, err = col.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$set": bson.M{"value": value}})
		require.NoError(t, err)
	}

	_, err = col.DeleteOne(ctx, bson.M{"_id": "deleted"})
	require.NoError(t, err)

	requireChanges(false, []string{objectID.Hex(), stringID, "deleted"}, []string{"other"})
	requireChanges(false, nil, nil)

	documents, err := backup.GetByIDs[changedDocument](ctx, collectionKey, "", []string{objectID.Hex(), stringID, "deleted"})
	require.NoError(t, err)
	assert.Equal(t, map[string]*changedDocument{objectID.Hex(): {ID: objectID, Value: 2}, stringID: {ID: stringID}}, documents)

	// MongoDB refuses the first of these positions, like one that its log no longer has
	for _, position = range []string{"{}", "not a position"} {
		requireChanges(true, []string{objectID.Hex(), stringID}, []string{"other"})
		requireChanges(false, nil, nil)
	}

	// There is no change event for each document of a dropped collection
	require.NoError(t, col.Drop(ctx))
	requireChanges(true, nil, []string{"other"})
	requireChanges(false, nil, nil)
}
