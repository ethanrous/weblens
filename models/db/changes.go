package db

import (
	"context"
	"slices"
	"time"

	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// changesPosition is a place in the change stream of some collections.
type changesPosition struct {
	Token       bson.Raw `bson:"token"`
	Collections []string `bson:"collections"`
}

// GetChangedIDs returns the IDs of the documents that changed after position, by collection, and the position to continue from.
// If position is empty or not usable, isFull is true and ids has every document.
func GetChangedIDs(ctx context.Context, position string, collections []string) (ids map[string][]string, next string, isFull bool, err error) {
	db, err := getDbFromContext(ctx)
	if err != nil {
		return nil, "", false, err
	}

	// The default is to wait a second for new changes
	opts := options.ChangeStream().SetMaxAwaitTime(time.Millisecond)

	var start changesPosition

	err = bson.UnmarshalExtJSON([]byte(position), true, &start)

	isFull = err != nil || !slices.Equal(start.Collections, collections)
	if !isFull {
		opts.SetResumeAfter(start.Token)
	}

	stream, err := db.Watch(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"ns.coll": bson.M{"$in": collections}}}},
		{{Key: "$project", Value: bson.M{"collection": "$ns.coll", "id": bson.M{"$toString": "$documentKey._id"}}}},
	}, opts)

	var refused mongo.CommandError

	if !isFull && wlerrors.As(err, &refused) && !mongo.IsNetworkError(err) {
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

		// A dropped collection has a single change without an ID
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
			ids[collection], err = getAllIDs(ctx, collection)
			if err != nil {
				return nil, "", false, err
			}
		}
	}

	nextBytes, err := bson.MarshalExtJSON(changesPosition{stream.ResumeToken(), collections}, true, false)

	return ids, string(nextBytes), isFull, wlerrors.WithStack(err)
}

// getAllIDs returns the IDs of all documents in a collection. An ObjectID becomes its hex form.
func getAllIDs(ctx context.Context, collection string) ([]string, error) {
	type document struct {
		ID string `bson:"_id"`
	}

	documents, err := find[document](ctx, collection, bson.M{}, options.Find().SetProjection(bson.M{"_id": bson.M{"$toString": "$_id"}}))

	return wlslices.Map(documents, func(d document) string { return d.ID }), err
}

// GetByIDs returns the documents of a collection that have one of the given IDs, by ID.
func GetByIDs[T any](ctx context.Context, collection string, ids []string) (map[string]*T, error) {
	type result struct {
		ID       string `bson:"_id"`
		Document *T     `bson:"document"`
	}

	keys := make(bson.A, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, id)

		objectID, err := primitive.ObjectIDFromHex(id)
		if err == nil {
			keys = append(keys, objectID)
		}
	}

	results, err := find[result](ctx, collection, bson.M{"_id": bson.M{"$in": keys}}, options.Find().SetProjection(bson.M{"_id": bson.M{"$toString": "$_id"}, "document": "$$ROOT"}))

	documents := make(map[string]*T, len(results))
	for _, r := range results {
		documents[r.ID] = r.Document
	}

	return documents, err
}
