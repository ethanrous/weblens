package db

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// GetChangedIDs returns the IDs of the documents that changed after position, by collection, and the position to continue from.
// If position is empty or not usable, isFull is true and ids has every document.
func GetChangedIDs(ctx context.Context, position string, collections []string) (ids map[string][]string, next string, isFull bool, err error) {
	db, err := getDbFromContext(ctx)
	if err != nil {
		return nil, "", false, err
	}

	// The default is to wait a second for new changes
	opts := options.ChangeStream().SetMaxAwaitTime(time.Millisecond)

	var token bson.Raw

	isFull = bson.UnmarshalExtJSON([]byte(position), false, &token) != nil
	if !isFull {
		opts.SetResumeAfter(token)
	}

	watched := bson.M{"$in": collections}

	stream, err := db.Watch(ctx, mongo.Pipeline{
		// $out replaces a collection with a renamed one
		{{Key: "$match", Value: bson.M{"$or": bson.A{bson.M{"ns.coll": watched}, bson.M{"to.coll": watched}}}}},
		{{Key: "$project", Value: bson.M{"collection": "$ns.coll", "id": bson.M{"$toString": "$documentKey._id"}}}},
	}, opts)
	if err != nil && !isFull {
		wlog.FromContext(ctx).Warn().Err(err).Msg("MongoDB cannot continue from the position, so all documents count as changed")

		return GetChangedIDs(ctx, "", collections)
	} else if err != nil {
		return nil, "", false, WrapError(err, "failed to open the change stream")
	}

	defer stream.Close(ctx) //nolint:errcheck

	type change struct {
		Collection string `bson:"collection"`
		ID         string `bson:"id"`
	}

	changes := set.New[change]()

	for stream.TryNext(ctx) {
		var c change

		err = stream.Decode(&c)
		if err != nil {
			return nil, "", false, WrapError(err, "failed to decode a change")
		}

		// A collection that was dropped or replaced has a single change without an ID
		if c.ID == "" {
			return GetChangedIDs(ctx, "", collections)
		}

		changes.Add(c)
	}

	if stream.Err() != nil {
		return nil, "", false, WrapError(stream.Err(), "failed to read the change stream")
	}

	ids = map[string][]string{}
	for c := range changes {
		ids[c.Collection] = append(ids[c.Collection], c.ID)
	}

	if isFull {
		for _, collection := range collections {
			ids[collection], err = GetIDs(ctx, collection, bson.M{}, "$_id")
			if err != nil {
				return nil, "", false, err
			}
		}
	}

	return ids, stream.ResumeToken().String(), isFull, nil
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

// GetIDs returns the IDs in a field of the documents that match the filter. An ObjectID becomes its hex form.
func GetIDs(ctx context.Context, collection string, filter bson.M, field string) ([]string, error) {
	type document struct {
		ID string `bson:"_id"`
	}

	documents, err := find[document](ctx, collection, filter, options.Find().SetProjection(bson.M{"_id": bson.M{"$toString": field}}))

	return wlslices.Map(documents, func(d document) string { return d.ID }), err
}

// GetByIDs returns the documents of a collection that have one of the given IDs, by ID.
func GetByIDs[T any](ctx context.Context, collection string, ids []string) (map[string]*T, error) {
	keys := make(bson.A, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, id)

		objectID, err := primitive.ObjectIDFromHex(id)
		if err == nil {
			keys = append(keys, objectID)
		}
	}

	return GetDocuments[T](ctx, collection, bson.M{"_id": bson.M{"$in": keys}}, "$_id", "$$ROOT")
}

// GetDocuments returns what the documents that match the filter have in a field, by the ID in idField. An ObjectID becomes its hex form.
func GetDocuments[T any](ctx context.Context, collection string, filter bson.M, idField, field string) (map[string]*T, error) {
	type result struct {
		ID       string `bson:"_id"`
		Document *T     `bson:"document"`
	}

	results, err := find[result](ctx, collection, filter, options.Find().SetProjection(bson.M{"_id": bson.M{"$toString": idField}, "document": field}))

	documents := make(map[string]*T, len(results))
	for _, r := range results {
		documents[r.ID] = r.Document
	}

	return documents, err
}
