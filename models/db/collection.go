// Package db provides MongoDB database operations with context integration and caching support.
package db

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/rs/zerolog"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	// DatabaseContextKey is the context key for accessing the MongoDB database instance.
	DatabaseContextKey = "database"
	// CollectionContextKey is the context key for accessing the collection name.
	CollectionContextKey = "collection"
)

// ErrNoDatabase indicates that the context does not contain a database instance.
var ErrNoDatabase = wlerrors.New("context is not a DatabaseContext")

// ContextualizedCollection wraps a MongoDB collection with context for logging and caching.
type ContextualizedCollection[T any] struct {
	ctx        context.Context
	collection *mongo.Collection
}

// GetCollection returns the underlying MongoDB collection.
func (c *ContextualizedCollection[T]) GetCollection() *mongo.Collection {
	return c.collection
}

// newIndex creates a new index on the collection if it does not already exist.
func (c *ContextualizedCollection[T]) newIndex(model mongo.IndexModel) error {
	indexName := model.Options.Name
	wlog.FromContext(c.ctx).Trace().Msgf("Creating index [%s] on collection [%s]", *indexName, c.collection.Name())

	existingIndexes, err := c.collection.Indexes().List(c.ctx)
	if err != nil {
		return err
	}

	for existingIndexes.Next(c.ctx) {
		var index bson.M

		err = existingIndexes.Decode(&index)
		if err != nil {
			return err
		}

		if index["name"] == *indexName {
			wlog.FromContext(c.ctx).Debug().Msgf("Found existing index [%s] on collection [%s], will not re-create", *indexName, c.collection.Name())

			return nil
		}
	}

	wlog.FromContext(c.ctx).Debug().Msgf("Creating new index [%s] on collection [%s]", *indexName, c.collection.Name())

	_, err = c.collection.Indexes().CreateOne(c.ctx, model)
	if err != nil {
		return err
	}

	return nil
}

// RegisterIndexes adds a startup hook that creates the indexes of a collection.
func RegisterIndexes(collectionName string, models []mongo.IndexModel) {
	startup.RegisterHook(func(ctx context.Context, _ config.Provider) error {
		col, err := GetCollection[struct{}](ctx, collectionName)
		if err != nil {
			return err
		}

		for _, model := range models {
			err = col.newIndex(model)
			if err != nil {
				return wlerrors.Errorf("failed to create index [%s] on collection [%s]: %w", *model.Options.Name, collectionName, err)
			}
		}

		return nil
	})
}

// NewSearchIndex creates a new search index on the collection if it does not already exist.
func (c *ContextualizedCollection[T]) NewSearchIndex(model mongo.SearchIndexModel, opts ...*options.CreateSearchIndexesOptions) error {
	indexName := model.Options.Name
	indexType := model.Options.Type

	start := time.Now()

	existingIndexes, err := c.collection.SearchIndexes().List(c.ctx, &options.SearchIndexesOptions{Name: indexName, Type: indexType})
	if err != nil {
		elapsed := time.Since(start)

		return wlerrors.Errorf("Failed to list search indexes for collection [%s] in %s: %w", c.collection.Name(), elapsed, err)
	}

	for existingIndexes.Next(c.ctx) {
		var index bson.M

		err = existingIndexes.Decode(&index)
		if err != nil {
			return wlerrors.Errorf("Failed to decode search index for collection [%s]: %w", c.collection.Name(), err)
		}

		if index["name"] == *indexName {
			wlog.FromContext(c.ctx).Debug().Msgf("Found existing search index [%s], will not re-create", *indexName)

			return nil
		}

		wlog.FromContext(c.ctx).Warn().Msgf("Index listing returned unexpected search index (%s != %s)", index["name"], *indexName)
	}

	wlog.FromContext(c.ctx).Debug().Msgf("Creating new search index [%s] on collection [%s]", *indexName, c.collection.Name())

	start = time.Now()

	_, err = c.collection.SearchIndexes().CreateOne(c.ctx, model, opts...)
	if err != nil {
		elapsed := time.Since(start)

		return wlerrors.Errorf("Failed to create search index %s after %s: %w", *indexName, elapsed, err)
	}

	return nil
}

// generations counts the writes to each collection. The count is part of every cache key, so a write makes all earlier results unreachable.
var generations sync.Map

func generation(collectionName string) *atomic.Uint64 {
	count, _ := generations.LoadOrStore(collectionName, &atomic.Uint64{})

	return count.(*atomic.Uint64)
}

// clearCache makes all cached query results of the collection unreachable. It must run after the write, when new queries see its result.
func (c *ContextualizedCollection[T]) clearCache() {
	generation(c.collection.Name()).Add(1)
}

// cacheKey returns the cache key for the result of a query, or "" if the result must not be cached.
// It must run before the query, so that a result from before a write never gets a key from after it.
func (c *ContextualizedCollection[T]) cacheKey(filter any) string {
	// A transaction can see its own uncommitted writes, or a state from before other writes
	if !config.GetConfig().DoCache || hasTransaction(c.ctx) {
		return ""
	}

	// Several fields have no fixed order
	fields, ok := filter.(bson.M)
	if !ok || len(fields) != 1 {
		return ""
	}

	filterBytes, err := bson.Marshal(fields)
	if err != nil {
		return ""
	}

	return fmt.Sprintf("%d:%s", generation(c.collection.Name()).Load(), filterBytes)
}

// InsertOne inserts a single document into the collection and invalidates the cache.
func (c *ContextualizedCollection[T]) InsertOne(_ context.Context, document any, opts ...*options.InsertOneOptions) (*mongo.InsertOneResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("Insert on collection [%s]", c.collection.Name())

	defer c.clearCache()

	return c.collection.InsertOne(c.ctx, document, opts...)
}

// InsertMany inserts multiple documents into the collection and invalidates the cache.
func (c *ContextualizedCollection[T]) InsertMany(_ context.Context, documents []any, opts ...*options.InsertManyOptions) (*mongo.InsertManyResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("Insert many on collection [%s] with %d documents", c.collection.Name(), len(documents))

	defer c.clearCache()

	return c.collection.InsertMany(c.ctx, documents, opts...)
}

// UpdateOne updates a single document matching the filter and invalidates the cache.
func (c *ContextualizedCollection[T]) UpdateOne(_ context.Context, filter, update any, opts ...*options.UpdateOptions) (*mongo.UpdateResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("UpdateOne on collection [%s] with filter %v", c.collection.Name(), filter)

	defer c.clearCache()

	res, err := c.collection.UpdateOne(c.ctx, filter, update, opts...)
	if err != nil {
		return res, err
	}

	if res.MatchedCount == 0 && res.UpsertedCount == 0 {
		return res, wlerrors.Errorf("no documents matched the filter: %v", filter)
	}

	return res, nil
}

// UpdateMany updates all documents matching the filter and invalidates the cache.
func (c *ContextualizedCollection[T]) UpdateMany(_ context.Context, filter, update any, opts ...*options.UpdateOptions) (*mongo.UpdateResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("UpdateMany on collection [%s] with filter %v", c.collection.Name(), filter)

	defer c.clearCache()

	res, err := c.collection.UpdateMany(c.ctx, filter, update, opts...)
	if err != nil {
		return res, err
	}

	return res, nil
}

// ReplaceOne replaces a single document matching the filter and invalidates the cache.
func (c *ContextualizedCollection[T]) ReplaceOne(_ context.Context, filter, replacement any, opts ...*options.ReplaceOptions) (*mongo.UpdateResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("ReplaceOne on collection [%s] with filter %v", c.collection.Name(), filter)

	defer c.clearCache()

	return c.collection.ReplaceOne(c.ctx, filter, replacement, opts...)
}

// BulkWrite runs several writes in order and invalidates the cache.
func (c *ContextualizedCollection[T]) BulkWrite(_ context.Context, writes []mongo.WriteModel, opts ...*options.BulkWriteOptions) (*mongo.BulkWriteResult, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("BulkWrite on collection [%s] with %d writes", c.collection.Name(), len(writes))

	defer c.clearCache()

	return c.collection.BulkWrite(c.ctx, writes, opts...)
}

// FindOne finds a single document matching the filter with cache support.
func (c *ContextualizedCollection[T]) FindOne(_ context.Context, filter any, opts ...*options.FindOneOptions) Decoder[T] {
	key := c.cacheKey(filter)
	if key != "" {
		cached, ok := context_mod.ToZ(c.ctx).GetCache(c.collection.Name()).Get(key)
		if ok {
			wlog.FromContext(c.ctx).Trace().CallerSkipFrame(1).Msgf("Cache hit for collection [%s] with filter %v", c.collection.Name(), filter)

			return &decoder[T]{cached.(queryResult)}
		}
	}

	wlog.FromContext(c.ctx).Trace().CallerSkipFrame(1).Msgf("FindOne on collection [%s] with filter %v", c.collection.Name(), filter)

	doc, err := c.collection.FindOne(c.ctx, filter, opts...).Raw()
	result := queryResult{doc, err}

	if key != "" && (err == nil || wlerrors.Is(err, mongo.ErrNoDocuments)) {
		context_mod.ToZ(c.ctx).GetCache(c.collection.Name()).Set(key, result)
	}

	return &decoder[T]{result}
}

// FindOneAs finds a single document matching the filter and decodes it into the result type.
func (c *ContextualizedCollection[T]) FindOneAs(_ context.Context, filter any, opts ...*options.FindOneOptions) (T, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("FindOneAs on collection [%s]", c.collection.Name())

	var result T

	err := c.collection.FindOne(c.ctx, filter, opts...).Decode(&result)
	if err != nil {
		return result, WrapError(err, "find one as")
	}

	return result, nil
}

// Find finds all documents matching the filter and returns a cursor.
func (c *ContextualizedCollection[T]) Find(_ context.Context, filter any, opts ...*options.FindOptions) (*mongo.Cursor, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("Find on collection [%s] with filter %v", c.collection.Name(), filter)

	return c.collection.Find(c.ctx, filter, opts...)
}

// CountDocuments counts the number of documents matching the filter.
func (c *ContextualizedCollection[T]) CountDocuments(_ context.Context, filter any, opts ...*options.CountOptions) (int64, error) {
	wlog.FromContext(c.ctx).Trace().Msgf("CountDocuments on collection [%s] with filter %v", c.collection.Name(), filter)

	return c.collection.CountDocuments(c.ctx, filter, opts...)
}

// DeleteOne deletes a single document matching the filter.
func (c *ContextualizedCollection[T]) DeleteOne(_ context.Context, filter any, opts ...*options.DeleteOptions) (*mongo.DeleteResult, error) {
	defer c.clearCache()

	return c.collection.DeleteOne(c.ctx, filter, opts...)
}

// DeleteMany deletes all documents matching the filter.
func (c *ContextualizedCollection[T]) DeleteMany(_ context.Context, filter any, opts ...*options.DeleteOptions) (*mongo.DeleteResult, error) {
	defer c.clearCache()

	return c.collection.DeleteMany(c.ctx, filter, opts...)
}

// Aggregate executes an aggregation pipeline and returns a cursor with the results.
func (c *ContextualizedCollection[T]) Aggregate(_ context.Context, pipeline any, opts ...*options.AggregateOptions) (*mongo.Cursor, error) {
	cursor, err := c.collection.Aggregate(c.ctx, pipeline, opts...)

	wlog.FromContext(c.ctx).Trace().Func(func(e *zerolog.Event) {
		if cursor == nil {
			e.Msgf("Aggregate on collection [%s] got nil cursor", c.collection.Name())

			return
		}

		e.Msgf("Aggregate on collection [%s] got %d results", c.collection.Name(), cursor.RemainingBatchLength())
	})

	return cursor, wlerrors.WithStack(err)
}

// Drop removes the entire collection and invalidates the cache.
func (c *ContextualizedCollection[T]) Drop(ctx context.Context) error {
	select {
	case <-c.ctx.Done():
	default:
		ctx = c.ctx
	}

	defer c.clearCache()

	return c.collection.Drop(ctx)
}

func getDbFromContext(ctx context.Context) (*mongo.Database, error) {
	if ctx == nil {
		return nil, wlerrors.WithStack(ErrNoDatabase)
	}

	dbAny := ctx.Value(DatabaseContextKey)
	if dbAny == nil {
		return nil, wlerrors.WithStack(ErrNoDatabase)
	}

	db, ok := dbAny.(*mongo.Database)
	if ok {
		return db, nil
	}

	return nil, wlerrors.WithStack(ErrNoDatabase)
}

// GetCollection retrieves a contextualized collection from the database in the context.
func GetCollection[T any](ctx context.Context, collectionName string) (*ContextualizedCollection[T], error) {
	db, err := getDbFromContext(ctx)
	if err != nil {
		return nil, err
	}

	ctxColName, ok := ctx.Value(CollectionContextKey).(string)
	if ok {
		collectionName = ctxColName
	}

	s := mongo.SessionFromContext(ctx)

	wlog.FromContext(ctx).Trace().Func(func(e *zerolog.Event) {
		if s != nil {
			e.CallerSkipFrame(4).Msgf("GetCollection [%s] with session %s", collectionName, s.ID())
		}
	})

	return &ContextualizedCollection[T]{ctx, db.Collection(collectionName)}, nil
}
