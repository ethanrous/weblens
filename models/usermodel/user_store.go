package usermodel

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// SaveUser validates and saves a new user to the database, hashing the password before storage.
// The user of another tower is valid and hashed already. It replaces the stored one with the same name, if something changed.
func SaveUser(ctx context.Context, u *User) (err error) {
	if u.TowerID == "" {
		if err := ValidateUser(ctx, u); err != nil {
			return err
		}

		// FIXME: This smells
		if u.Password, err = cryptography.HashUserPassword(ctx, u.Password); err != nil {
			return err
		}

		u.UpdatedAt = time.Now().UnixMilli()
	} else {
		stored, err := getUser(ctx, bson.D{{Key: "username", Value: u.Username}, {Key: "towerID", Value: u.TowerID}})
		if err == nil {
			u.ID = stored.ID

			if *u == *stored {
				return nil
			}
		} else if !db.IsNotFound(err) {
			return err
		}
	}

	if u.ID.IsZero() {
		u.ID = primitive.NewObjectID()
	}

	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.ReplaceOne(ctx, bson.M{"_id": u.ID}, u, options.Replace().SetUpsert(true))

	return err
}

// localAccounts limits a filter to the accounts of this server. The collection also has the users of the cores that it backs up, who can have the same names.
func localAccounts(filter ...bson.E) bson.D {
	return append(filter, bson.E{Key: "towerID", Value: nil})
}

func getUser(ctx context.Context, filter bson.D) (*User, error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return nil, err
	}

	u := &User{}

	err = col.FindOne(ctx, filter).Decode(u)
	if err != nil {
		return nil, db.WrapError(err, "failed to get user")
	}

	return u, nil
}

// GetUserByUsername retrieves an account of this server from the database by its username.
func GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return getUser(ctx, localAccounts(bson.E{Key: "username", Value: username}))
}

// DoesUserExist checks if a user with the given username exists in the database.
func DoesUserExist(ctx context.Context, username string) (bool, error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return false, err
	}

	filter := localAccounts(bson.E{Key: "username", Value: username})

	count, err := col.CountDocuments(ctx, filter)
	if err != nil {
		return false, db.WrapError(err, "failed to check if username [%s] exists", username)
	}

	return count > 0, nil
}

// GetAllUsers retrieves all accounts of this server from the database.
func GetAllUsers(ctx context.Context) (us []*User, err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	res, err := col.Find(ctx, localAccounts())
	if err != nil {
		return
	}

	err = wlerrors.WithStack(res.All(ctx, &us))

	return
}

// GetServerOwner retrieves the user with owner permissions from the database.
func GetServerOwner(ctx context.Context) (*User, error) {
	return getUser(ctx, localAccounts(bson.E{Key: "userPerms", Value: UserPermissionOwner}))
}

// UpdatePassword validates and updates the user's password, hashing it before storage.
func (u *User) UpdatePassword(ctx context.Context, newPass string) (err error) {
	if err = validatePassword(newPass); err != nil {
		return
	}

	if u.Password, err = cryptography.HashUserPassword(ctx, newPass); err != nil {
		return err
	}

	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"password": u.Password}})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	return
}

// UpdatePermissionLevel changes the user's permission level in the database.
func (u *User) UpdatePermissionLevel(ctx context.Context, newPermissionLevel Permissions) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"userPerms": newPermissionLevel}})
	if err != nil {
		return db.WrapError(err, "failed to update user permission level")
	}

	return
}

// DemoteOwner makes the owner an admin.
func DemoteOwner(ctx context.Context) error {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.UpdateMany(ctx, bson.M{"userPerms": UserPermissionOwner}, bson.M{"$set": bson.M{"userPerms": UserPermissionAdmin}})

	return db.WrapError(err, "failed to demote owner")
}

// UpdateHomeID updates the user's home directory ID in the database.
func (u *User) UpdateHomeID(ctx context.Context, newHomeID string) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"homeID": newHomeID}})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	u.HomeID = newHomeID

	return
}

// UpdateTrashID updates the user's trash directory ID in the database.
func (u *User) UpdateTrashID(ctx context.Context, newTrashID string) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"trashID": newTrashID}})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	u.TrashID = newTrashID

	return
}

// UpdateActivationStatus updates the user's account activation status in the database. Deactivating ends their sessions.
func (u *User) UpdateActivationStatus(ctx context.Context, active bool) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"activated": active}})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	if !active {
		return session.DeleteByOwner(ctx, u.Username)
	}

	return
}

// UpdateDisplayName changes the user's display name in the database.
func (u *User) UpdateDisplayName(ctx context.Context, newName string) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	u.UpdatedAt = time.Now().UnixMilli()

	_, err = col.UpdateOne(ctx, bson.M{"_id": u.ID}, bson.M{"$set": bson.M{"fullName": newName}})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	u.DisplayName = newName

	return
}

// Delete removes the user, their sessions and their API keys from the database.
func (u *User) Delete(ctx context.Context) (err error) {
	err = session.DeleteByOwner(ctx, u.Username)
	if err != nil {
		return
	}

	err = auth.DeleteTokensByOwner(ctx, u.Username)
	if err != nil {
		return
	}

	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	_, err = col.DeleteOne(ctx, localAccounts(bson.E{Key: "username", Value: u.Username}))
	if err != nil {
		return wlerrors.WithStack(err)
	}

	return
}

// SearchByUsername searches for users whose username matches the partial string.
func SearchByUsername(ctx context.Context, partialUsername string) ([]*User, error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return nil, err
	}

	opts := options.Find().SetLimit(10)

	ret, err := col.Find(context.Background(), localAccounts(bson.E{Key: "username", Value: bson.M{"$regex": partialUsername, "$options": "i"}}), opts)
	if err != nil {
		return nil, err
	}

	var users []*User

	err = ret.All(ctx, &users)
	if err != nil {
		return nil, err
	}

	return users, nil
}

// DeleteAllUsers removes all users from the database.
func DeleteAllUsers(ctx context.Context) (err error) {
	col, err := db.GetCollection[any](ctx, UserCollectionKey)
	if err != nil {
		return
	}

	_, err = col.DeleteMany(ctx, bson.M{})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	return
}
