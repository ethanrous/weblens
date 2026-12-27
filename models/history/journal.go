package history

import (
	"context"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var fileIDIndexKey = "fileID_index"
var filepathIndexKey = "filepath_index"
var originPathIndexKey = "originPath_index"
var destinationPathIndexKey = "destinationPath_index"
var contentIDIndexKey = "contentID_index"

// IndexModels defines MongoDB indexes for the fileHistory collection.
var IndexModels = []mongo.IndexModel{
	{
		Keys:    bson.D{{Key: "fileID", Value: 1}},
		Options: options.Index().SetName(fileIDIndexKey),
	},
	{
		Keys:    bson.D{{Key: "filepath", Value: 1}},
		Options: options.Index().SetName(filepathIndexKey),
	},
	{
		Keys:    bson.D{{Key: "originPath", Value: 1}},
		Options: options.Index().SetName(originPathIndexKey),
	},
	{
		Keys:    bson.D{{Key: "destinationPath", Value: 1}},
		Options: options.Index().SetName(destinationPathIndexKey),
	},
	{
		Keys:    bson.D{{Key: "contentID", Value: 1}},
		Options: options.Index().SetName(contentIDIndexKey),
	},
}

func init() {
	db.RegisterIndexes(FileHistoryCollectionKey, IndexModels)
}

// FileHistoryCollectionKey is the MongoDB collection name for storing file history.
const FileHistoryCollectionKey = "fileHistory"

// GetLifetimesOptions specifies filtering options for retrieving file lifetimes.
type GetLifetimesOptions struct {
	ActiveOnly bool
	PathPrefix wlfs.Filepath
	Depth      int
}

// compileLifetimeOpts merges multiple GetLifetimesOptions into a single compiled option set.
// The function applies the last non-zero value for each option field, with a minimum depth of 1.
func compileLifetimeOpts(opts ...GetLifetimesOptions) GetLifetimesOptions {
	o := GetLifetimesOptions{}
	o.Depth = 1 // Minimum depth

	for _, opt := range opts {
		if !opt.PathPrefix.IsZero() {
			o.PathPrefix = opt.PathPrefix
		}

		if opt.ActiveOnly {
			o.ActiveOnly = opt.ActiveOnly
		}

		if opt.Depth != 0 && opt.Depth > o.Depth {
			o.Depth = opt.Depth
		}
	}

	return o
}

// GetLifetimes retrieves file lifetimes based on the provided filtering options.
func GetLifetimes(ctx context.Context, opts ...GetLifetimesOptions) (lifetimes []FileLifetime, err error) {
	err = EachLifetime(ctx, func(lt FileLifetime) error {
		lifetimes = append(lifetimes, lt)

		return nil
	}, opts...)

	return lifetimes, err
}

// EachLifetime calls handle for each file lifetime that matches the options, without loading all of them.
func EachLifetime(ctx context.Context, handle func(FileLifetime) error, opts ...GetLifetimesOptions) error {
	filter := bson.M{}

	col, err := openHistory(ctx, filter)
	if err != nil {
		return err
	}

	o := compileLifetimeOpts(opts...)

	pipe := bson.A{}

	if !o.PathPrefix.IsZero() {
		pipe = append(pipe,
			bson.D{{Key: "$match", Value: pathPrefixReFilter(o.PathPrefix, o.Depth)}},
			// Continue with all actions of the matching files, also those at other paths
			bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$fileID"}}}},
			bson.D{{Key: "$lookup", Value: bson.D{
				{Key: "from", Value: FileHistoryCollectionKey},
				{Key: "localField", Value: "_id"},
				{Key: "foreignField", Value: "fileID"},
				{Key: "as", Value: "action"},
			}}},
			bson.D{{Key: "$unwind", Value: "$action"}},
			bson.D{{Key: "$replaceRoot", Value: bson.D{{Key: "newRoot", Value: "$action"}}}},
		)
	}

	pipe = append(pipe, bson.D{{Key: "$match", Value: filter}})

	fileIDGroup := bson.D{
		{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$fileID"},
			{Key: "actions", Value: bson.D{{Key: "$push", Value: "$$ROOT"}}},
		},
		},
	}

	if o.ActiveOnly {
		pipe = append(pipe,
			// The actions of one event have the same time. Their IDs have the order in which they were made.
			bson.D{{Key: "$sort", Value: bson.D{{Key: "timestamp", Value: 1}, {Key: "_id", Value: 1}}}},
			fileIDGroup,
			bson.D{{Key: "$match", Value: bson.D{{Key: "actions", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "actionType", Value: "fileDelete"}}}}}}}}}},
			// Compute the file's current path from its last action (destinationPath for moves, filepath otherwise)
			bson.D{
				{Key: "$addFields", Value: bson.D{
					{Key: "lastAction", Value: bson.D{{Key: "$last", Value: "$actions"}}},
				}},
			},
			bson.D{
				{Key: "$addFields", Value: bson.D{
					{Key: "currentPath", Value: bson.D{
						{Key: "$ifNull", Value: bson.A{"$lastAction.destinationPath", "$lastAction.filepath"}},
					}},
				}},
			},
			// Dedup by current path: if multiple files claim the same path, keep the most recently active one
			bson.D{{Key: "$sort", Value: bson.D{{Key: "lastAction.timestamp", Value: -1}}}},
			bson.D{
				{Key: "$group", Value: bson.D{
					{Key: "_id", Value: "$currentPath"},
					{Key: "doc", Value: bson.D{{Key: "$first", Value: "$$ROOT"}}},
				}},
			},
			bson.D{{Key: "$replaceRoot", Value: bson.D{{Key: "newRoot", Value: "$doc"}}}},
			bson.D{
				{Key: "$project", Value: bson.D{
					{Key: "lastAction", Value: 0},
					{Key: "currentPath", Value: 0},
				}},
			},
		)
	} else {
		pipe = append(pipe, fileIDGroup)
	}

	cur, err := col.Aggregate(ctx, pipe)
	if err != nil {
		return err
	}

	defer cur.Close(ctx) //nolint:errcheck

	for cur.Next(ctx) {
		var lt FileLifetime

		err = cur.Decode(&lt)
		if err == nil {
			err = handle(lt)
		}

		if err != nil {
			return wlerrors.WithStack(err)
		}
	}

	return db.WrapError(cur.Err(), "failed to read the file lifetimes")
}
