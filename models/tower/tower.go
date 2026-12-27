// Package tower manages tower instances and their connections in the Weblens distributed system.
package tower

import (
	"context"
	"net/http"
	"time"

	backup_model "github.com/ethanrous/weblens/models/backup"
	"github.com/ethanrous/weblens/models/db"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Role represents a tower's role in the system.
type Role string

// TowerCollectionKey is the MongoDB collection name for towers.
const TowerCollectionKey = "towers"

// Tower role constants.
const (
	RoleUninitialized Role = "init"
	// RoleCore is the role of each initialized server, and of a remote that this server backs up.
	RoleCore Role = "core"
	// RoleBackup is the role of a remote that backs up this server.
	RoleBackup Role = "backup"
	// RoleRestore is the role of a blank server that waits for the data of a lost one. Its IncomingKey is the code for that.
	RoleRestore Role = "restore"
	// RoleFinishRestore is the role of a server that has all data of a lost one, but does not use it yet.
	RoleFinishRestore Role = "finishRestore"
)

// ErrTowerNotFound is returned when a tower cannot be found.
var ErrTowerNotFound = wlerrors.Statusf(http.StatusNotFound, "no tower found")

// ErrTowerAlreadyInitialized is returned when attempting to initialize an already initialized tower.
var ErrTowerAlreadyInitialized = wlerrors.Statusf(http.StatusConflict, "the server is already set up, or waits for a restore")

// Instance represents a Weblens tower: the local one, or a remote. A tower that the local one backs up, and that backs it up too, has a remote for each role.
type Instance struct {

	// The public ID of the tower
	TowerID string `bson:"towerID"`
	Name    string `bson:"name"`

	Role Role `bson:"towerRole"`

	// Address of a core that this tower backs up
	Address string `bson:"coreAddress"`

	// The time of the latest backup, in milliseconds since epoch
	LastBackup int64 `bson:"lastBackup"`

	// The size of the files in the latest backup, in bytes
	LastBackupSize int64 `bson:"lastBackupSizeBytes"`

	// Where the next backup of the documents of a core continues, only the core can read it
	BackupPosition string `bson:"backupPosition"`

	// The version of this server that made the latest backup
	BackupVersion string `bson:"backupVersion"`

	// The private ID of the tower only in the local database
	DbID primitive.ObjectID `bson:"_id,omitempty"`

	// The API key of this tower that a backup server uses
	IncomingKey string `bson:"incomingKey"`
	// The API key of a core that this tower uses
	OutgoingKey string `bson:"outgoingKey"`

	// If this tower instance represents the local tower
	IsThisTower bool `bson:"isThisTower"`
}

// removeConnection makes a remote one that is not connected any more.
var removeConnection = bson.M{"$set": bson.M{"coreAddress": "", "incomingKey": "", "outgoingKey": ""}}

// CreateLocal creates a new local tower instance.
func CreateLocal(ctx context.Context) (t Instance, err error) {
	t = Instance{
		DbID:        primitive.NewObjectID(),
		TowerID:     primitive.NewObjectID().Hex(),
		Role:        RoleUninitialized,
		IsThisTower: true,
	}

	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return t, wlerrors.WithStack(err)
	}

	_, err = col.InsertOne(ctx, t)
	if err != nil {
		return t, wlerrors.WithStack(err)
	}

	return t, nil
}

// ResetLocal makes the local tower uninitialized again, and removes all remotes.
func ResetLocal(ctx context.Context) error {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.UpdateMany(ctx, bson.M{"isThisTower": false}, removeConnection)
	if err != nil {
		return db.WrapError(err, "failed to remove the remotes")
	}

	_, err = col.UpdateOne(ctx, bson.M{"isThisTower": true}, bson.M{"$set": bson.M{"name": "", "towerRole": RoleUninitialized, "incomingKey": ""}})

	return db.WrapError(err, "failed to reset the local tower")
}

// SaveTower persists a tower instance to the database, in place of the one with the same ID and role.
func SaveTower(ctx context.Context, tower *Instance) error {
	err := validateNewTower(ctx, tower)
	if err != nil {
		return err
	}

	col, err := db.GetCollection[*Instance](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.ReplaceOne(ctx, bson.M{"towerID": tower.TowerID, "towerRole": tower.Role, "isThisTower": tower.IsThisTower}, tower, options.Replace().SetUpsert(true))

	return db.WrapError(err, "failed to save tower [%s]", tower.TowerID)
}

// GetRemote returns a connected remote. If the two towers back up each other and role is empty, it is the core.
func GetRemote(ctx context.Context, towerID string, role Role) (tower Instance, err error) {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return tower, err
	}

	filter := bson.M{"towerID": towerID, "isThisTower": false, "$or": bson.A{
		bson.M{"incomingKey": bson.M{"$gt": ""}},
		bson.M{"outgoingKey": bson.M{"$gt": ""}},
	}}
	if role != "" {
		filter["towerRole"] = role
	}

	err = col.FindOne(ctx, filter, options.FindOne().SetSort(bson.M{"towerRole": -1})).Decode(&tower)
	if wlerrors.Is(err, mongo.ErrNoDocuments) {
		return tower, wlerrors.WithStack(ErrTowerNotFound)
	}

	return tower, wlerrors.WithStack(err)
}

// RemoveRemote ends the connection to a remote. Its document stays, because the history needs the IDs of all cores.
func RemoveRemote(ctx context.Context, remote Instance) error {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	// Older versions saved another document for a remote that was added again
	_, err = col.UpdateMany(ctx, bson.M{"towerID": remote.TowerID, "towerRole": remote.Role, "isThisTower": false}, removeConnection)

	return db.WrapError(err, "failed to remove tower [%s]", remote.TowerID)
}

// GetLocal retrieves the local tower instance.
func GetLocal(ctx context.Context) (t Instance, err error) {
	col, err := db.GetCollection[*Instance](ctx, TowerCollectionKey)
	if err != nil {
		return t, err
	}

	tower := Instance{}

	err = col.FindOne(ctx, bson.M{"isThisTower": true}).Decode(&tower)
	if err != nil {
		return t, wlerrors.WithStack(err)
	}

	// Older versions have a role of its own for a server that backs up others
	if tower.Role == RoleBackup {
		tower.Role = RoleCore
	}

	return tower, nil
}

// SetLastBackup updates the last backup timestamp for a tower.
func SetLastBackup(ctx context.Context, tower Instance, lastBackup time.Time, backupSizeBytes int64) error {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.UpdateOne(ctx, bson.M{"_id": tower.DbID}, bson.M{"$set": bson.M{
		"lastBackup":          lastBackup.UnixMilli(),
		"lastBackupSizeBytes": backupSizeBytes,
	}})
	if err != nil {
		return err
	}

	return nil
}

// SetBackupPosition saves where the next backup of a core continues, and the version of this server. It fails if the core was added again since it was read.
func SetBackupPosition(ctx context.Context, core Instance, position, version string) error {
	col, err := db.GetCollection[Instance](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	_, err = col.UpdateOne(ctx, bson.M{"_id": core.DbID, "backupPosition": bson.M{"$in": bson.A{core.BackupPosition, nil}}}, bson.M{"$set": bson.M{"backupPosition": position, "backupVersion": version}})

	return db.WrapError(err, "failed to save the backup position of tower [%s]", core.TowerID)
}

// InitializeLocal saves the role and name of an uninitialized tower. Of several concurrent calls, only one succeeds.
func InitializeLocal(ctx context.Context, tower *Instance) error {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	res, err := col.ReplaceOne(ctx, bson.M{"_id": tower.DbID, "towerRole": RoleUninitialized}, tower)
	if err != nil {
		return db.WrapError(err, "failed to initialize tower")
	}

	if res.MatchedCount == 0 {
		return wlerrors.WithStack(ErrTowerAlreadyInitialized)
	}

	return nil
}

// ChangeRole gives the local tower another role. It fails if the tower does not have the role from, so only one of several calls succeeds.
func ChangeRole(ctx context.Context, from, to Role) error {
	col, err := db.GetCollection[*Instance](ctx, TowerCollectionKey)
	if err != nil {
		return err
	}

	res, err := col.UpdateMany(ctx, bson.M{"isThisTower": true, "towerRole": from}, bson.M{"$set": bson.M{"towerRole": to}})
	if err == nil && res.MatchedCount == 0 {
		return wlerrors.WithStack(ErrTowerAlreadyInitialized)
	}

	return db.WrapError(err, "failed to change the role of this server to [%s]", to)
}

// AcceptRestore ends the wait for the documents of a core. It fails if they do not have the core itself, which comes last, or if this server no longer waits.
func AcceptRestore(ctx context.Context, coreID string) error {
	return db.WithTransaction(ctx, func(ctx context.Context) error {
		col, err := db.GetCollection[struct{}](ctx, backup_model.CollectionKey(TowerCollectionKey))
		if err != nil {
			return err
		}

		// A backup of a server in the last step of a restore has this role too, and only one core may have it
		_, err = col.UpdateMany(ctx, bson.M{"row.towerRole": RoleFinishRestore}, bson.M{"$set": bson.M{"row.towerRole": RoleCore}})
		if err != nil {
			return db.WrapError(err, "failed to reset the role of other cores")
		}

		// The copies that the core had of other servers are not in its backup
		_, err = col.UpdateMany(ctx, bson.M{"towerID": coreID}, bson.M{"$set": bson.M{"row.backupPosition": "", "row.lastBackup": 0, "row.lastBackupSizeBytes": 0}})
		if err == nil {
			_, err = col.UpdateOne(ctx, bson.M{"towerID": coreID, "row.isThisTower": true}, bson.M{"$set": bson.M{"row.towerRole": RoleFinishRestore}})
		}

		if err != nil {
			return wlerrors.Statusf(http.StatusConflict, "some documents of the server are missing, start the restore again: %w", err)
		}

		return ChangeRole(ctx, RoleRestore, RoleFinishRestore)
	})
}

// GetAcceptedRestore returns the ID of the core that AcceptRestore accepted.
func GetAcceptedRestore(ctx context.Context) (coreID string, err error) {
	col, err := db.GetCollection[backup_model.Row[Instance]](ctx, backup_model.CollectionKey(TowerCollectionKey))
	if err != nil {
		return "", err
	}

	core, err := col.FindOneAs(ctx, bson.M{"row.isThisTower": true, "row.towerRole": RoleFinishRestore})

	return core.TowerID, db.WrapError(err, "failed to find the documents of the restore")
}

// GetRemotes retrieves all remote tower instances, also those that are removed or that an older version copied from a core.
func GetRemotes(ctx context.Context) ([]Instance, error) {
	col, err := db.GetCollection[any](ctx, TowerCollectionKey)
	if err != nil {
		return nil, err
	}

	cursor, err := col.Find(ctx, bson.M{"isThisTower": false})
	if err != nil {
		return nil, err
	}

	var remotes []Instance

	err = cursor.All(ctx, &remotes)
	if err != nil {
		return nil, err
	}

	return remotes, nil
}

// IsCore returns true if the local tower backs up this one.
func (t *Instance) IsCore() bool {
	return t.OutgoingKey != ""
}

// IsBackup returns true if this tower backs up the local one.
func (t *Instance) IsBackup() bool {
	return t.IncomingKey != ""
}

// SocketType returns the websocket client type for this tower.
func (t *Instance) SocketType() websocket_mod.ClientType {
	return websocket_mod.TowerClient
}
