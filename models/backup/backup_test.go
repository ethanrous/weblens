package backup_test

import (
	"testing"

	"github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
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
