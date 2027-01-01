package db_test

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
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

// contextWithDatabase shares the query cache of Z, and has another connection to the database.
type contextWithDatabase struct {
	wlcontext.Z

	database *mongo.Database
}

func (c contextWithDatabase) Value(key any) any {
	if key == db.DatabaseContextKey {
		return c.database
	}

	return c.Z.Value(key)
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

	// The result of a query that runs during a write must not stay in the cache after it
	setValue(collection, 1)

	writeDuringQuery := &event.CommandMonitor{Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
		if e.CommandName == "find" {
			setValue(collection, 2)
		}
	}}

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(config.GetConfig().MongoDBUri).SetMonitor(writeDuringQuery))
	require.NoError(t, err)

	defer client.Disconnect(ctx) //nolint:errcheck

	database := client.Database(collection.GetCollection().Database().Name())
	monitored, err := db.GetCollection[any](contextWithDatabase{wlcontext.ToZ(ctx), database}, testCollectionKey)
	require.NoError(t, err)

	assert.Equal(t, 1, getValue(monitored))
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

func TestWritesKeepResultsOfOtherDocuments(t *testing.T) {
	ctx := db.SetupTestDBWithCache(t, testCollectionKey)

	collection, err := db.GetCollection[any](ctx, testCollectionKey)
	require.NoError(t, err)

	_, err = collection.InsertMany(ctx, []any{bson.M{"_id": "a", "name": "first"}, bson.M{"_id": "b", "name": "second"}})
	require.NoError(t, err)

	inTransaction := func(write func(col *db.ContextualizedCollection[any]) error) error {
		return db.WithTransaction(ctx, func(txCtx context.Context) error {
			txCollection, err := db.GetCollection[any](wlcontext.ToZ(ctx).WithContext(txCtx), testCollectionKey)
			require.NoError(t, err)

			return write(txCollection)
		})
	}
	change := func(filter any) func(col *db.ContextualizedCollection[any]) error {
		return func(col *db.ContextualizedCollection[any]) error {
			_, err := col.UpdateOne(ctx, filter, bson.M{"$inc": bson.M{"changes": 1}})

			return err
		}
	}
	insert := func(col *db.ContextualizedCollection[any]) error {
		_, err := col.InsertOne(ctx, bson.M{"name": "third"})

		return err
	}

	tests := []struct {
		name  string
		write func() error
		keeps bool
	}{
		{"write to another document", func() error { return change(bson.M{"_id": "b"})(collection) }, true},
		{"write to another document by the field of the query", func() error { return change(bson.D{{Key: "name", Value: "second"}})(collection) }, true},
		{"insert", func() error { return insert(collection) }, true},
		{"transaction on another document", func() error { return inTransaction(change(bson.M{"_id": "b"})) }, true},
		{"write to the document by another field", func() error { return change(bson.M{"_id": "a"})(collection) }, false},
		{"write with a filter that can match any document", func() error { return change(bson.M{"_id": bson.M{"$ne": "a"}})(collection) }, false},
		{"transaction on the document", func() error { return inTransaction(change(bson.M{"_id": "a"})) }, false},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := func() (found struct{ Marker int }) {
				require.NoError(t, collection.FindOne(ctx, bson.M{"name": "first"}).Decode(&found))

				return found
			}
			cached := read()

			// The driver collection does not clear the cache, so only a new query sees the marker
			_, err := collection.GetCollection().UpdateOne(ctx, bson.M{"_id": "a"}, bson.M{"$set": bson.M{"marker": i + 1}})
			require.NoError(t, err)
			require.Equal(t, cached, read())

			require.NoError(t, tt.write())
			assert.Equal(t, tt.keeps, read() == cached)

			_, err = collection.UpdateMany(ctx, bson.M{}, bson.M{"$unset": bson.M{"changes": ""}})
			require.NoError(t, err)
		})
	}
}

// Random writes and queries run at the same time, and then each cached result has to be what the database has.
func TestCacheMatchesDatabase(t *testing.T) {
	ctx := db.SetupTestDBWithCache(t, testCollectionKey)

	collection, err := db.GetCollection[any](ctx, testCollectionKey)
	require.NoError(t, err)

	type (
		collectionType = *db.ContextualizedCollection[any]
		query          struct {
			filter bson.M
			opts   []*options.FindOneOptions
		}
	)

	pick := func(prefix string) string { return fmt.Sprint(prefix, rand.IntN(4)) }
	document := func() bson.M {
		return bson.M{"_id": pick("_id"), "name": pick("name"), "group": pick("group"), "tags": bson.A{pick("tags"), pick("tags")}, "value": rand.Int()}
	}
	content := func() bson.M {
		doc := document()
		delete(doc, "_id")

		return doc
	}

	newest := options.FindOne().SetSort(bson.D{{Key: "value", Value: -1}})
	queries := []query{}

	for i := range 4 {
		for _, field := range []string{"_id", "name", "tags"} {
			queries = append(queries, query{filter: bson.M{field: fmt.Sprint(field, i)}})
		}

		queries = append(queries, query{bson.M{"group": fmt.Sprint("group", i)}, []*options.FindOneOptions{newest}})
	}

	// Errors of duplicate IDs and of filters without a match do not matter
	writes := []func(col collectionType){
		func(col collectionType) { _, _ = col.InsertOne(ctx, document()) },
		func(col collectionType) { _, _ = col.InsertMany(ctx, []any{document(), document()}) },
		func(col collectionType) {
			_, _ = col.UpdateOne(ctx, bson.M{"_id": pick("_id")}, bson.M{"$set": content()})
		},
		func(col collectionType) {
			_, _ = col.UpdateOne(ctx, bson.D{{Key: "name", Value: pick("name")}}, bson.A{bson.M{"$set": content()}}, options.Update().SetUpsert(true))
		},
		func(col collectionType) {
			_, _ = col.UpdateMany(ctx, bson.M{"tags": pick("tags")}, bson.M{"$pull": bson.M{"tags": pick("tags")}})
		},
		func(col collectionType) {
			_, _ = col.UpdateMany(ctx, bson.M{"$or": bson.A{bson.M{"name": pick("name")}, bson.M{"group": pick("group")}}}, bson.M{"$set": bson.M{"value": rand.Int()}})
		},
		func(col collectionType) {
			_, _ = col.ReplaceOne(ctx, bson.M{"group": pick("group"), "name": pick("name")}, content(), options.Replace().SetUpsert(true))
		},
		func(col collectionType) {
			_, _ = col.BulkWrite(ctx, []mongo.WriteModel{mongo.NewDeleteOneModel().SetFilter(bson.M{"_id": pick("_id")})})
		},
		func(col collectionType) { _, _ = col.DeleteOne(ctx, bson.M{"_id": pick("_id")}) },
		func(col collectionType) { _, _ = col.DeleteMany(ctx, bson.M{"tags": pick("tags")}) },
	}
	write := func(col collectionType) { writes[rand.IntN(len(writes))](col) }

	for range 150 {
		var wg sync.WaitGroup

		for range 4 {
			wg.Go(func() {
				for range 3 {
					q := queries[rand.IntN(len(queries))]
					_ = collection.FindOne(ctx, q.filter, q.opts...)

					if rand.IntN(4) > 0 {
						write(collection)

						continue
					}

					_ = db.WithTransaction(ctx, func(txCtx context.Context) error {
						txCollection, err := db.GetCollection[any](wlcontext.ToZ(ctx).WithContext(txCtx), testCollectionKey)
						write(txCollection)

						return err
					})
				}
			})
		}

		wg.Wait()

		for _, q := range queries {
			var cached, saved bson.M

			err := collection.FindOne(ctx, q.filter, q.opts...).Decode(&cached)

			// Several documents can match, and each of them is a correct result of a query without a sort
			filter := maps.Clone(q.filter)
			if err == nil && len(q.opts) == 0 {
				filter = bson.M{"$and": bson.A{q.filter, bson.M{"_id": cached["_id"]}}}
			}

			require.Equal(t, collection.GetCollection().FindOne(ctx, filter, q.opts...).Decode(&saved), err, "query %v", q.filter)
			require.Equal(t, saved, cached, "query %v", q.filter)
		}
	}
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
