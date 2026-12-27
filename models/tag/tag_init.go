// Package tag provides file tagging functionality for organizing files across folders.
package tag

import (
	"github.com/ethanrous/weblens/models/db"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const ownerNameIndexKey = "owner_name_unique_index"
const fileIDsIndexKey = "fileIDs_index"

// IndexModels defines MongoDB indexes for the tags collection.
var IndexModels = []mongo.IndexModel{
	{
		Keys:    bson.D{{Key: "owner", Value: 1}, {Key: "name", Value: 1}},
		Options: options.Index().SetUnique(true).SetName(ownerNameIndexKey),
	},
	{
		Keys:    bson.D{{Key: "fileIDs", Value: 1}},
		Options: options.Index().SetName(fileIDsIndexKey),
	},
}

func init() {
	db.RegisterIndexes(TagCollectionKey, IndexModels)
}
