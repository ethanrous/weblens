package db_test

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const testCollectionKey = "testCollection"

// TestDocument is a sample document structure for testing
type TestDocument struct {
	ID        primitive.ObjectID `bson:"_id"`
	Name      string             `bson:"name"`
	Value     int                `bson:"value"`
	CreatedAt time.Time          `bson:"created_at"`
	UpdatedAt time.Time          `bson:"updated_at"`
}

func TestConnectToMongoWithCancelledContext(t *testing.T) {
	// Create a context and immediately cancel it
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Attempt to connect with cancelled context
	mongodb, err := db.ConnectToMongo(ctx, config.GetConfig().MongoDBUri, testCollectionKey)

	assert.Error(t, err)
	assert.Nil(t, mongodb)
	assert.Contains(t, err.Error(), "context canceled")
}

func TestContextualizedCollection_Basic(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("GetCollection", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		assert.NoError(t, err)
		assert.NotNil(t, collection)
	})

	t.Run("GetCollection_NoDatabase", func(t *testing.T) {
		collection, err := db.GetCollection[any](context.Background(), testCollectionKey)
		assert.Error(t, err)
		assert.Nil(t, collection)
		assert.True(t, wlerrors.Is(err, db.ErrNoDatabase))
	})

	t.Run("GetCollection_NilContext", func(t *testing.T) {
		collection, err := db.GetCollection[any](context.TODO(), testCollectionKey)
		assert.Error(t, err)
		assert.Nil(t, collection)
		assert.True(t, wlerrors.Is(err, db.ErrNoDatabase))
	})
}

func TestContextualizedCollection_CRUD(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("InsertOne", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		doc := TestDocument{
			ID:        primitive.NewObjectID(),
			Name:      "test",
			Value:     42,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}

		result, err := collection.InsertOne(ctx, doc)
		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.Equal(t, doc.ID, result.InsertedID)
	})

	t.Run("InsertMany", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		docs := []any{
			TestDocument{
				ID:        primitive.NewObjectID(),
				Name:      "test1",
				Value:     1,
				CreatedAt: time.Now(),
				UpdatedAt: time.Now(),
			},
			TestDocument{
				ID:        primitive.NewObjectID(),
				Name:      "test2",
				Value:     2,
				CreatedAt: time.Now(),
				UpdatedAt: time.Now(),
			},
		}

		result, err := collection.InsertMany(ctx, docs)
		assert.NoError(t, err)
		assert.Equal(t, 2, len(result.InsertedIDs))
	})

	t.Run("FindOne", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		doc := TestDocument{
			ID:        primitive.NewObjectID(),
			Name:      "findTest",
			Value:     42,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}

		_, err = collection.InsertOne(ctx, doc)
		require.NoError(t, err)

		var found TestDocument

		err = collection.FindOne(ctx, bson.M{"name": "findTest"}).Decode(&found)
		assert.NoError(t, err)
		assert.Equal(t, doc.ID, found.ID)
		assert.Equal(t, doc.Name, found.Name)
		assert.Equal(t, doc.Value, found.Value)
	})

	t.Run("UpdateOne", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		doc := TestDocument{
			ID:        primitive.NewObjectID(),
			Name:      "updateTest",
			Value:     42,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}

		_, err = collection.InsertOne(ctx, doc)
		require.NoError(t, err)

		update := bson.M{"$set": bson.M{"value": 43}}
		result, err := collection.UpdateOne(ctx, bson.M{"_id": doc.ID}, update)
		assert.NoError(t, err)
		assert.Equal(t, int64(1), result.ModifiedCount)

		var updated TestDocument

		err = collection.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&updated)
		assert.NoError(t, err)
		assert.Equal(t, 43, updated.Value)
	})

	t.Run("DeleteOne", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		doc := TestDocument{
			ID:        primitive.NewObjectID(),
			Name:      "deleteTest",
			Value:     42,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}

		_, err = collection.InsertOne(ctx, doc)
		require.NoError(t, err)

		result, err := collection.DeleteOne(ctx, bson.M{"_id": doc.ID})
		assert.NoError(t, err)
		assert.Equal(t, int64(1), result.DeletedCount)

		err = collection.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&doc)
		assert.Equal(t, mongo.ErrNoDocuments, err)
	})
}

// func TestContextualizedCollection_Concurrency(t *testing.T) {
// 	mongodb, ctx := setupTestDB(t)
// 	ctx = context.WithValue(ctx, DatabaseContextKey, mongodb)
//
// 	t.Run("ConcurrentInserts", func(t *testing.T) {
// 		collection, err := GetCollection[any](ctx, testCollectionKey)
// 		require.NoError(t, err)
//
// 		const numGoroutines = 10
// 		const insertsPerGoroutine = 100
//
// 		var wg sync.WaitGroup
// 		wg.Add(numGoroutines)
//
// 		for i := 0; i < numGoroutines; i++ {
// 			go func(routineNum int) {
// 				defer wg.Done()
//
// 				for j := 0; j < insertsPerGoroutine; j++ {
// 					doc := TestDocument{
// 						ID:        primitive.NewObjectID(),
// 						Name:      fmt.Sprintf("concurrent_%d_%d", routineNum, j),
// 						Value:     j,
// 						CreatedAt: time.Now(),
// 						UpdatedAt: time.Now(),
// 					}
//
// 					_, err := collection.InsertOne(ctx, doc)
// 					require.NoError(t, err)
// 				}
// 			}(i)
// 		}
//
// 		wg.Wait()
//
// 		count, err := collection.CountDocuments(ctx, bson.M{})
// 		assert.NoError(t, err)
// 		assert.Equal(t, int64(numGoroutines*insertsPerGoroutine), count)
// 	})
//
// 	t.Run("ConcurrentReadsAndWrites", func(t *testing.T) {
// 		collection, err := GetCollection[any](ctx, testCollectionKey)
// 		require.NoError(t, err)
//
// 		const numDocs = 100
// 		docs := make([]interface{}, numDocs)
// 		for i := 0; i < numDocs; i++ {
// 			docs[i] = TestDocument{
// 				ID:        primitive.NewObjectID(),
// 				Name:      fmt.Sprintf("doc_%d", i),
// 				Value:     i,
// 				CreatedAt: time.Now(),
// 				UpdatedAt: time.Now(),
// 			}
// 		}
//
// 		_, err = collection.InsertMany(ctx, docs)
// 		require.NoError(t, err)
//
// 		var wg sync.WaitGroup
// 		const numReaders = 5
// 		const numWriters = 3
// 		wg.Add(numReaders + numWriters)
//
// 		// Start readers
// 		for i := 0; i < numReaders; i++ {
// 			go func() {
// 				defer wg.Done()
// 				for j := 0; j < 50; j++ {
// 					var doc TestDocument
// 					err := collection.FindOne(ctx, bson.M{}).Decode(&doc)
// 					require.NoError(t, err)
// 				}
// 			}()
// 		}
//
// 		// Start writers
// 		for i := 0; i < numWriters; i++ {
// 			go func(writerNum int) {
// 				defer wg.Done()
// 				for j := 0; j < 20; j++ {
// 					doc := TestDocument{
// 						ID:        primitive.NewObjectID(),
// 						Name:      fmt.Sprintf("writer_%d_%d", writerNum, j),
// 						Value:     j,
// 						CreatedAt: time.Now(),
// 						UpdatedAt: time.Now(),
// 					}
// 					_, err := collection.InsertOne(ctx, doc)
// 					require.NoError(t, err)
// 				}
// 			}(i)
// 		}
//
// 		wg.Wait()
// 	})
// }

func TestWritesInvalidateCache(t *testing.T) {
	ctx := db.SetupTestDBWithCache(t, testCollectionKey)

	collection, err := db.GetCollection[any](ctx, testCollectionKey)
	require.NoError(t, err)

	doc := TestDocument{
		ID:        primitive.NewObjectID(),
		Name:      "cacheInvalidateTest",
		Value:     99,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	_, err = collection.InsertOne(ctx, doc)
	require.NoError(t, err)

	// Populate the cache by reading the document
	var found TestDocument

	err = collection.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&found)
	require.NoError(t, err)
	assert.Equal(t, doc.Name, found.Name)

	// Delete the document
	result, err := collection.DeleteOne(ctx, bson.M{"_id": doc.ID})
	require.NoError(t, err)
	assert.Equal(t, int64(1), result.DeletedCount)

	// FindOne should return ErrNoDocuments, not the stale cached result
	err = collection.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&found)
	assert.ErrorIs(t, err, mongo.ErrNoDocuments)

	// FindOne should find the new document, not the cached ErrNoDocuments
	_, err = collection.InsertMany(ctx, []any{doc})
	require.NoError(t, err)
	assert.NoError(t, collection.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&found))

	getValue := func(col *db.ContextualizedCollection[any]) int {
		var found TestDocument

		require.NoError(t, col.FindOne(ctx, bson.M{"_id": doc.ID}).Decode(&found))

		return found.Value
	}
	setValue := func(col *db.ContextualizedCollection[any], value int) {
		_, err := col.UpdateOne(ctx, bson.M{"_id": doc.ID}, bson.M{"$set": bson.M{"value": value}})
		require.NoError(t, err)
	}

	// The result of a query that started before a write must not stay in the cache after it
	setValue(collection, 1)

	earlyResult := collection.FindOne(ctx, bson.M{"_id": doc.ID})

	setValue(collection, 2)
	require.NoError(t, earlyResult.Decode(&found))
	assert.Equal(t, 2, getValue(collection))

	// Only the transaction sees its write before the commit, and everybody sees it after the commit
	err = db.WithTransaction(ctx, func(txCtx context.Context) error {
		txCollection, err := db.GetCollection[any](wlcontext.ToZ(ctx).WithContext(txCtx), testCollectionKey)
		require.NoError(t, err)

		setValue(txCollection, 3)
		assert.Equal(t, 3, getValue(txCollection))
		assert.Equal(t, 2, getValue(collection))

		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 3, getValue(collection))
}

func TestContextualizedCollection_EdgeCases(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("EmptyDocument", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		_, err = collection.InsertOne(ctx, bson.M{})
		assert.NoError(t, err)
	})

	t.Run("LargeDocument", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		// Create a large document (close to 16MB limit)
		largeString := strings.Repeat("a", 15*1024*1024) // 15MB
		doc := bson.M{"data": largeString}

		_, err = collection.InsertOne(ctx, doc)
		assert.NoError(t, err)
	})

	t.Run("NestedDocument", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		doc := bson.M{
			"level1": bson.M{
				"level2": bson.M{
					"level3": bson.M{
						"level4": bson.M{
							"value": 42,
						},
					},
				},
			},
		}

		_, err = collection.InsertOne(ctx, doc)
		assert.NoError(t, err)

		var found bson.M

		err = collection.FindOne(ctx, bson.M{"level1.level2.level3.level4.value": 42}).Decode(&found)
		assert.NoError(t, err)
	})
}

func TestContextualizedCollection_Transactions(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("SuccessfulTransaction", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		err = db.WithTransaction(ctx, func(ctx context.Context) error {
			_, err := collection.InsertOne(ctx, TestDocument{
				ID:   primitive.NewObjectID(),
				Name: "transactionTest",
			})

			return err
		})
		assert.NoError(t, err)

		var doc TestDocument

		err = collection.FindOne(ctx, bson.M{"name": "transactionTest"}).Decode(&doc)
		assert.NoError(t, err)
	})

	t.Run("RollbackTransaction", func(t *testing.T) {
		err := db.WithTransaction(ctx, func(ctx context.Context) error {
			collection, err := db.GetCollection[any](ctx, testCollectionKey)
			require.NoError(t, err)

			_, err = collection.InsertOne(ctx, TestDocument{
				ID:   primitive.NewObjectID(),
				Name: "rollbackTest",
			})
			require.NoError(t, err)

			return wlerrors.New("force rollback")
		})
		assert.Error(t, err)

		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		err = collection.FindOne(ctx, bson.M{"name": "rollbackTest"}).Decode(&TestDocument{})
		assert.Equal(t, mongo.ErrNoDocuments, err)
	})
}

func TestContextualizedCollection_Indexes(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("CreateAndVerifyIndex", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		indexModel := mongo.IndexModel{
			Keys:    bson.D{{Key: "name", Value: 1}},
			Options: options.Index().SetUnique(true),
		}

		_, err = collection.GetCollection().Indexes().CreateOne(ctx, indexModel)
		require.NoError(t, err)

		// Try to insert duplicate documents
		doc1 := TestDocument{
			ID:   primitive.NewObjectID(),
			Name: "uniqueTest",
		}
		doc2 := TestDocument{
			ID:   primitive.NewObjectID(),
			Name: "uniqueTest",
		}

		_, err = collection.InsertOne(ctx, doc1)
		require.NoError(t, err)

		_, err = collection.InsertOne(ctx, doc2)
		assert.Error(t, err) // Should fail due to unique index
	})
}

func TestContextualizedCollection_ErrorHandling(t *testing.T) {
	ctx := db.SetupTestDB(t, testCollectionKey)

	t.Run("InvalidObjectID", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		err = collection.FindOne(ctx, bson.M{"_id": "invalid"}).Decode(&TestDocument{})
		assert.Error(t, err)
	})

	t.Run("InvalidQuery", func(t *testing.T) {
		collection, err := db.GetCollection[any](ctx, testCollectionKey)
		require.NoError(t, err)

		_, err = collection.Find(ctx, bson.M{"$invalid": 1})
		assert.Error(t, err)
	})

	t.Run("TimeoutContext", func(t *testing.T) {
		ctxTimeout, cancel := context.WithTimeout(ctx, 1*time.Nanosecond)
		defer cancel()

		collection, err := db.GetCollection[any](ctxTimeout, testCollectionKey)
		require.NoError(t, err)

		_, err = collection.Find(ctxTimeout, bson.M{})
		assert.Error(t, err)
	})
}

func TestNotFoundError_ClientFacingMessage(t *testing.T) {
	err := db.NewNotFoundError("file")

	status, msg := wlerrors.AsStatus(err, 0)

	assert.Equal(t, http.StatusNotFound, status)
	assert.NotContains(t, msg, "DB error")
	assert.Equal(t, 1, strings.Count(msg, "not found"))
}

func TestAlreadyExistsError_ClientFacingMessage(t *testing.T) {
	err := &db.AlreadyExistsError{Message: "username"}

	// Mirrors how routers report AlreadyExistsError: db.IsAlreadyExists + ctx.Error(http.StatusConflict, err),
	// which routes through wlerrors.AsStatus with the caller-supplied status as the default.
	status, msg := wlerrors.AsStatus(err, http.StatusConflict)

	assert.Equal(t, http.StatusConflict, status)
	assert.NotContains(t, msg, "DB error")
	assert.Equal(t, 1, strings.Count(msg, "already exists"))
}

func TestWrapError_DoesNotMisclassifyWrappedCanceledError(t *testing.T) {
	inner := wlcontext.NewCanceledError("unrelated failure")

	err := db.WrapError(inner, "some op")

	require.Error(t, err)
	// The suffix match in WrapError must key off actual context-cancellation text, not
	// merely the fact that the source error happens to be a *wlcontext.CanceledError.
	assert.Contains(t, err.Error(), "unknown database error")
	assert.Contains(t, err.Error(), "unrelated failure")
}

func TestSaveBackup(t *testing.T) {
	ctx := db.SetupTestDB(t, db.BackupCollectionKey(testCollectionKey))

	save := func(towerID string, value int, ids []string, deleted ...string) {
		rows := map[string]*TestDocument{}
		for _, id := range ids {
			rows[id] = &TestDocument{Name: id, Value: value}
		}

		require.NoError(t, db.SaveBackup(ctx, testCollectionKey, towerID, append(ids, deleted...), rows))
	}

	// The rows come in the order of their IDs
	requireRows := func(towerID string, want ...TestDocument) {
		t.Helper()

		rows, err := db.GetBackup[TestDocument](ctx, testCollectionKey, towerID)
		require.NoError(t, err)
		require.Equal(t, want, wlslices.Map(rows, func(d *TestDocument) TestDocument { return *d }))

		ids, err := db.GetBackupIDs(ctx, testCollectionKey, towerID)
		require.NoError(t, err)
		require.ElementsMatch(t, wlslices.Map(want, func(d TestDocument) string { return d.Name }), ids)
	}

	// Two cores can have documents with the same ID
	save("core-a", 1, []string{"unchanged", "changed", "deleted"})
	save("core-b", 1, []string{"unchanged", "changed", "deleted"})

	save("core-a", 2, []string{"changed", "added"}, "deleted", "unknown")
	requireRows("core-a", TestDocument{Name: "added", Value: 2}, TestDocument{Name: "changed", Value: 2}, TestDocument{Name: "unchanged", Value: 1})
	requireRows("core-b", TestDocument{Name: "changed", Value: 1}, TestDocument{Name: "deleted", Value: 1}, TestDocument{Name: "unchanged", Value: 1})
}

func TestGetChangedIDs(t *testing.T) {
	// The collections of Weblens have an ObjectID or a string as ID
	type document struct {
		ID    any `bson:"_id"`
		Value int `bson:"value"`
	}

	const otherCollectionKey = "otherCollection"

	ctx := db.SetupTestDB(t, testCollectionKey)
	db.SetupTestDB(t, otherCollectionKey)

	col, err := db.GetCollection[document](ctx, testCollectionKey)
	require.NoError(t, err)

	otherCol, err := db.GetCollection[document](ctx, otherCollectionKey)
	require.NoError(t, err)

	insert := func(col *db.ContextualizedCollection[document], id any) {
		_, err := col.InsertOne(ctx, document{ID: id})
		require.NoError(t, err)
	}

	objectID, stringID := primitive.NewObjectID(), "ff"
	insert(col, objectID)
	insert(col, "deleted")

	position := ""

	requireChanges := func(wantFull bool, want map[string][]string, collections ...string) {
		t.Helper()

		ids, next, isFull, err := db.GetChangedIDs(ctx, position, collections)
		require.NoError(t, err)
		assert.Equal(t, wantFull, isFull)
		require.Len(t, ids, len(want))

		for collection, wantIDs := range want {
			assert.ElementsMatch(t, wantIDs, ids[collection])
		}

		position = next
	}

	// Without a position, the list has the documents from before
	requireChanges(true, map[string][]string{testCollectionKey: {objectID.Hex(), "deleted"}}, testCollectionKey)
	requireChanges(false, nil, testCollectionKey)

	insert(col, stringID)
	insert(otherCol, "other")

	for value := 1; value <= 2; value++ {
		_, err = col.UpdateOne(ctx, bson.M{"_id": objectID}, bson.M{"$set": bson.M{"value": value}})
		require.NoError(t, err)
	}

	_, err = col.DeleteOne(ctx, bson.M{"_id": "deleted"})
	require.NoError(t, err)

	requireChanges(false, map[string][]string{testCollectionKey: {objectID.Hex(), stringID, "deleted"}}, testCollectionKey)
	requireChanges(false, nil, testCollectionKey)

	documents, err := db.GetByIDs[document](ctx, testCollectionKey, []string{objectID.Hex(), stringID, "deleted"})
	require.NoError(t, err)
	assert.Equal(t, map[string]*document{objectID.Hex(): {ID: objectID, Value: 2}, stringID: {ID: stringID}}, documents)

	// The documents of an added collection were never listed
	both := []string{testCollectionKey, otherCollectionKey}
	all := map[string][]string{testCollectionKey: {objectID.Hex(), stringID}, otherCollectionKey: {"other"}}
	requireChanges(true, all, both...)
	requireChanges(false, nil, both...)

	// MongoDB refuses this position, like one that its log no longer has
	position = regexp.MustCompile(`"_data":"\w+"`).ReplaceAllString(position, `"_data":""`)

	requireChanges(true, all, both...)

	// There is no change event for each document of a dropped collection
	require.NoError(t, col.Drop(ctx))
	requireChanges(true, map[string][]string{testCollectionKey: nil, otherCollectionKey: {"other"}}, both...)
	requireChanges(false, nil, both...)
}
