package history

import (
	"context"
	"crypto/sha256"

	backup_model "github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// Content is the content of one or more files.
type Content struct {
	ID   string `bson:"_id"`
	Size int64  `bson:"size"`
}

// GetBackupContents returns all contents in the backup of the history of a core, also of deleted files.
func GetBackupContents(ctx context.Context, coreID string) ([]Content, error) {
	col, err := db.GetCollection[Content](ctx, backup_model.CollectionKey(FileHistoryCollectionKey))
	if err != nil {
		return nil, err
	}

	cursor, err := col.Aggregate(ctx, mongo.Pipeline{
		// Folders and unfinished uploads have no content ID, and empty content needs no copy
		{{Key: "$match", Value: bson.M{"towerID": coreID, "row.contentID": bson.M{"$gt": "", "$ne": file_model.HashToContentID(sha256.New())}}}},
		// A file that grew on the disk of the core can have its new size with its old content ID, so the smallest size counts
		{{Key: "$group", Value: bson.M{"_id": "$row.contentID", "size": bson.M{"$min": "$row.size"}}}},
	})
	if err != nil {
		return nil, err
	}

	var contents []Content

	err = cursor.All(ctx, &contents)

	return contents, db.WrapError(err, "failed to read the contents of core [%s]", coreID)
}
