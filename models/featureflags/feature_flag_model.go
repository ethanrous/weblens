// Package featureflags provides feature flag management for Weblens.
package featureflags

import (
	"context"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// FeatureFlagCollectionKey is the database collection name for feature flag document(s).
const FeatureFlagCollectionKey = "featureFlags"

// FeatureFlagDocumentID is the ID of the main feature flag document.
const FeatureFlagDocumentID = "ff"

// FlagKey represents a feature flag key used to identify specific flags.
type FlagKey = string

// Feature Flag keys for Weblens settings.
const (
	// AllowRegistrations controls whether new user registration is allowed.
	AllowRegistrations FlagKey = "auth.allow_registrations"
	// EnableEmbed controls whether the embedding service is called for image and file processing.
	EnableEmbed FlagKey = "embed.processing_enabled"
)

// Bundle represents the application feature flag document.
type Bundle struct {
	AllowRegistrations bool `bson:"auth.allow_registrations" json:"auth.allow_registrations"`
	EnableEmbed        bool `bson:"embed.processing_enabled" json:"embed.processing_enabled"`
} //	@name	Bundle

// Default returns the default flags
func Default() Bundle {
	return Bundle{
		AllowRegistrations: true,
		EnableEmbed:        false,
	}
}

// GetFlags retrieves the saved flags, or the default flags if none are saved.
func GetFlags(ctx context.Context) (Bundle, error) {
	col, err := db.GetCollection[*Bundle](ctx, FeatureFlagCollectionKey)
	if err != nil {
		return Bundle{}, err
	}

	flags := Bundle{}

	err = col.FindOne(ctx, bson.M{"_id": FeatureFlagDocumentID}).Decode(&flags)
	if wlerrors.Is(err, mongo.ErrNoDocuments) {
		return Default(), nil
	}

	return flags, db.WrapError(err, "failed to get feature flags")
}

// SaveFlags saves the flags to the database.
func SaveFlags(ctx context.Context, ffs Bundle) error {
	col, err := db.GetCollection[Bundle](ctx, FeatureFlagCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.ReplaceOne(ctx, bson.M{"_id": FeatureFlagDocumentID}, ffs, options.Replace().SetUpsert(true))

	return db.WrapError(err, "update feature flag config")
}
