// Package session stores the login sessions that session tokens refer to.
package session

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/startup"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// CollectionKey is the MongoDB collection name for sessions.
const CollectionKey = "sessions"

// ErrSessionNotFound is returned when a session has ended or never existed.
var ErrSessionNotFound = wlerrors.New("session not found")

const (
	lifetime = 7 * 24 * time.Hour
	idLength = 32
)

// IndexModels defines MongoDB indexes for the sessions collection.
var IndexModels = []mongo.IndexModel{
	{
		Keys:    bson.D{{Key: "expires", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(0).SetName("expires_ttl_index"),
	},
}

func init() {
	startup.RegisterHook(registerIndexes)
}

func registerIndexes(ctx context.Context, _ config.Provider) error {
	col, err := db.GetCollection[any](ctx, CollectionKey)
	if err != nil {
		return err
	}

	for _, idx := range IndexModels {
		if err := col.NewIndex(idx); err != nil {
			return err
		}
	}

	return nil
}

// Session is a single login of a user.
type Session struct {
	ID    string `bson:"_id"`
	Owner string `bson:"owner"`

	// Expires is when Mongo removes the record. The session token itself enforces the expiry.
	Expires time.Time `bson:"expires"`
}

// Create starts a new session for the given user.
func Create(ctx context.Context, owner string) (*Session, error) {
	id, err := cryptography.RandomString(idLength)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	col, err := db.GetCollection[any](ctx, CollectionKey)
	if err != nil {
		return nil, err
	}

	session := &Session{ID: id, Owner: owner, Expires: time.Now().Add(lifetime)}

	_, err = col.InsertOne(ctx, session)
	if err != nil {
		return nil, db.WrapError(err, "failed to create session")
	}

	return session, nil
}

// GetByID retrieves a session by its ID. It bypasses the query cache so an ended session is never returned.
func GetByID(ctx context.Context, id string) (*Session, error) {
	col, err := db.GetCollection[*Session](ctx, CollectionKey)
	if err != nil {
		return nil, err
	}

	session, err := col.FindOneAs(ctx, bson.M{"_id": id})
	if db.IsNotFound(err) {
		return nil, wlerrors.WithStack(ErrSessionNotFound)
	}

	return session, err
}

// DeleteByID ends the session with the given ID, if it exists.
func DeleteByID(ctx context.Context, id string) error {
	return deleteMatching(ctx, bson.M{"_id": id})
}

// DeleteByOwner ends every session of the given user.
func DeleteByOwner(ctx context.Context, owner string) error {
	return deleteMatching(ctx, bson.M{"owner": owner})
}

// DeleteAll ends every session of every user.
func DeleteAll(ctx context.Context) error {
	return deleteMatching(ctx, bson.M{})
}

func deleteMatching(ctx context.Context, filter bson.M) error {
	col, err := db.GetCollection[any](ctx, CollectionKey)
	if err != nil {
		return err
	}

	_, err = col.DeleteMany(ctx, filter)

	return db.WrapError(err, "failed to delete sessions")
}
