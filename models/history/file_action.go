// Package history provides functionality for tracking and managing file action history.
package history

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/tower"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// newestFirst sorts actions. The actions of one event have the same time, and their IDs have the order in which they were made.
var newestFirst = bson.D{{Key: "timestamp", Value: -1}, {Key: "_id", Value: -1}}

// FileActionType represents the type of action performed on a file.
type FileActionType = string

// File action type constants define the different types of operations that can be performed on files.
const (
	FileCreate     FileActionType = "fileCreate"
	FileMove       FileActionType = "fileMove"
	FileSizeChange FileActionType = "fileSizeChange"
	Backup         FileActionType = "backup"
	FileDelete     FileActionType = "fileDelete"
	FileRestore    FileActionType = "fileRestore"
)

// FileAction represents a recorded action performed on a file in the system.
type FileAction struct {
	ID primitive.ObjectID `bson:"_id" json:"id"`

	Timestamp time.Time `bson:"timestamp" json:"timestamp"`

	ActionType      FileActionType `bson:"actionType" json:"actionType"`
	Filepath        wlfs.Filepath  `bson:"filepath,omitempty" json:"filepath"`
	OriginPath      wlfs.Filepath  `bson:"originPath,omitempty" json:"originPath"`
	DestinationPath wlfs.Filepath  `bson:"destinationPath,omitempty" json:"destinationPath"`
	EventID         string         `bson:"eventID" json:"eventID"`
	TowerID         string         `bson:"towerID" json:"towerID"`
	ContentID       string         `bson:"contentID,omitempty" json:"contentID"`
	FileID          string         `bson:"fileID" json:"fileID"`
	OldFileID       string         `bson:"oldFileID,omitempty" json:"oldFileID"` // Used for restore actions to reference the file being restored
	Doer            string         `bson:"doer" json:"doer"`                     // The user or system that performed the action

	Size int64 `bson:"size" json:"size"`

	file *file_model.WeblensFileImpl `bson:"-" json:"-"`
}

// FileLifetime represents the complete history of actions performed on a file.
type FileLifetime struct {
	ID      string       `bson:"_id"`
	Actions []FileAction `bson:"actions"`
}

// NewCreateAction creates a new FileAction representing a file creation event.
func NewCreateAction(ctx context.Context, file *file_model.WeblensFileImpl) FileAction {
	towerID := ctx.Value("towerID").(string)

	eventID := ""
	eventTime := time.Now()

	event, ok := FileEventFromContext(ctx)
	if ok {
		eventID = event.EventID
		eventTime = event.StartTime
	} else {
		eventID = primitive.NewObjectID().Hex()
	}

	fileID := file.ID()
	if fileID == "" {
		fileID = primitive.NewObjectID().Hex()
	}

	return FileAction{
		ActionType: FileCreate,
		ContentID:  file.GetContentID(),
		EventID:    eventID,
		FileID:     fileID,
		Filepath:   file.GetPortablePath(),
		Size:       file.Size(),
		Timestamp:  eventTime,
		TowerID:    towerID,
		Doer:       event.Doer,

		file: file,
	}
}

// NewMoveAction creates a new FileAction representing a file move event.
func NewMoveAction(ctx context.Context, originPath, destinationPath wlfs.Filepath, file *file_model.WeblensFileImpl) FileAction {
	towerID := ctx.Value("towerID").(string)

	eventID := ""
	eventTime := time.Now()

	event, ok := FileEventFromContext(ctx)
	if ok {
		eventID = event.EventID
		eventTime = event.StartTime
	} else {
		eventID = primitive.NewObjectID().Hex()
	}

	return FileAction{
		ActionType:      FileMove,
		DestinationPath: destinationPath,
		EventID:         eventID,
		FileID:          file.ID(),
		OriginPath:      originPath,
		Size:            file.Size(),
		Timestamp:       eventTime,
		TowerID:         towerID,
		ContentID:       file.GetContentID(),
		Doer:            event.Doer,
	}
}

// NewDeleteAction creates a new FileAction representing a file deletion event.
func NewDeleteAction(ctx context.Context, file *file_model.WeblensFileImpl) FileAction {
	towerID := ctx.Value("towerID").(string)

	eventID := ""
	eventTime := time.Now()

	event, ok := FileEventFromContext(ctx)
	if ok {
		eventID = event.EventID
		eventTime = event.StartTime
	} else {
		eventID = primitive.NewObjectID().Hex()
	}

	return FileAction{
		ActionType: FileDelete,
		ContentID:  file.GetContentID(),
		EventID:    eventID,
		FileID:     file.ID(),
		Filepath:   file.GetPortablePath(),
		Size:       file.Size(),
		Timestamp:  eventTime,
		TowerID:    towerID,
		Doer:       event.Doer,
	}
}

// NewRestoreAction creates a new FileAction representing a file restoration event.
func NewRestoreAction(ctx context.Context, file *file_model.WeblensFileImpl, oldFileID string) FileAction {
	towerID := ctx.Value("towerID").(string)

	eventID := ""
	eventTime := time.Now()

	event, ok := FileEventFromContext(ctx)
	if ok {
		eventID = event.EventID
		eventTime = event.StartTime
	} else {
		eventID = primitive.NewObjectID().Hex()
	}

	// Restore actions MUST create a new file, even though it may seem intuitive to reuse the same fileID as the file being restored. This is because a restore action semantically represents a new file being created from the backup of the deleted file, rather than simply "undeleting" the original file. We cannot assume the original file has been deleted, and could still exist, just moved to another path. Reusing the same fileID would cause conflicts in the journal, making it incorrectly report the restored files path and history.
	file.SetID(primitive.NewObjectID().Hex())

	return FileAction{
		ActionType: FileRestore,
		ContentID:  file.GetContentID(),
		EventID:    eventID,
		FileID:     file.ID(),
		OldFileID:  oldFileID,
		Filepath:   file.GetPortablePath(),
		Size:       file.Size(),
		Timestamp:  eventTime,
		TowerID:    towerID,
		Doer:       event.Doer,

		file: file,
	}
}

// MarshalBSON marshals the FileAction to BSON format for database storage.
func (fa *FileAction) MarshalBSON() ([]byte, error) {
	if fa.Size < 1 && fa.file != nil {
		fa.Size = fa.file.Size()
	}

	// Don't call this on the FileAction struct itself, as it will cause an infinite loop.
	type actionAlias FileAction

	return bson.Marshal((*actionAlias)(fa))
}

// FileActionKey identifies an action on every tower that stores it.
type FileActionKey struct {
	FileID          string
	EventID         string
	ActionType      FileActionType
	DestinationPath wlfs.Filepath
}

// Key returns the key that identifies the action.
func (fa *FileAction) Key() FileActionKey {
	return FileActionKey{FileID: fa.FileID, EventID: fa.EventID, ActionType: fa.ActionType, DestinationPath: fa.DestinationPath}
}

// GetTimestamp returns the timestamp of the file action.
func (fa *FileAction) GetTimestamp() time.Time {
	return fa.Timestamp
}

// SetSize sets the size of the file action.
func (fa *FileAction) SetSize(size int64) {
	fa.Size = size
}

// GetSize returns the size of the file action.
func (fa *FileAction) GetSize() int64 {
	return fa.Size
}

// IsCreateIsh returns true if the file action is a creation-like action, i.e. leaves behind a file (FileCreate, FileRestore, or FileMove).
func (fa *FileAction) IsCreateIsh() bool {
	return fa.ActionType == FileCreate || fa.ActionType == FileRestore || fa.ActionType == FileMove
}

// GetOriginPath returns the origin path of the file action, or the Filepath if no OriginPath is present.
func (fa *FileAction) GetOriginPath() wlfs.Filepath {
	if fa.OriginPath.IsZero() {
		return fa.Filepath
	}

	return fa.OriginPath
}

// GetDestinationPath returns the destination path of the file action, or the Filepath if no DestinationPath is present.
func (fa *FileAction) GetDestinationPath() wlfs.Filepath {
	if fa.DestinationPath.IsZero() {
		return fa.Filepath
	}

	return fa.DestinationPath
}

// GetActionType returns the action type of the file action.
func (fa *FileAction) GetActionType() FileActionType {
	return fa.ActionType
}

// SetFile sets the associated file for this FileAction.
func (fa *FileAction) SetFile(file *file_model.WeblensFileImpl) {
	fa.file = file
}

// SaveAction saves a FileAction to the database.
// It returns an error if the operation fails.
func SaveAction(ctx context.Context, action *FileAction) error {
	if action.TowerID == "" {
		return wlerrors.New("TowerID is empty")
	}

	if action.FileID == "" {
		return wlerrors.New("FileID is empty")
	}

	if action.file != nil && !action.file.IsDir() && action.file.GetContentID() == "" {
		err := wlerrors.Errorf("saving FileAction for file with empty content ID")
		wlog.FromContext(ctx).Warn().Stack().Err(err).Str("fileID", action.file.ID()).Str("filename", action.file.GetPortablePath().Filename()).Msg("Saving FileAction for file with empty content ID")
	}

	col, err := db.GetCollection[*FileAction](ctx, FileHistoryCollectionKey)
	if err != nil {
		return err
	}

	if action.ID.IsZero() {
		action.ID = primitive.NewObjectID()
	}

	_, err = col.InsertOne(ctx, action)
	if err != nil {
		return err
	}

	return nil
}

// SaveActions saves multiple FileActions to the database in a single operation.
func SaveActions(ctx context.Context, actions []FileAction) error {
	if len(actions) == 0 {
		return nil
	}

	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return err
	}

	for i, a := range actions {
		if a.ID.IsZero() {
			actions[i].ID = primitive.NewObjectID()
		}
	}

	anyActions := make([]any, len(actions))
	for i, a := range actions {
		anyActions[i] = a
	}

	_, err = col.InsertMany(ctx, anyActions)
	if err != nil {
		return db.WrapError(err, "failed to SaveActions")
	}

	return nil
}

// GetActionsByTowerID retrieves all FileActions associated with a specific towerID from the database.
// It returns a slice of FileActions and an error if the operation fails.
//
// Parameters:
//   - ctx: The database context used for the operation.
//   - towerID: The ID of the tower for which to retrieve file actions.
//
// Returns:
//   - A slice of FileActions associated with the specified towerID.
//   - An error if the operation fails.
func GetActionsByTowerID(ctx context_mod.DatabaseContext, towerID string) ([]*FileAction, error) {
	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return nil, err
	}

	filter := bson.M{"towerID": towerID}

	cursor, err := col.Find(ctx, filter)
	if err != nil {
		return nil, err
	}

	defer cursor.Close(ctx) //nolint:errcheck

	var actions []*FileAction

	err = cursor.All(ctx, &actions)
	if err != nil {
		return nil, err
	}

	return actions, nil
}

// CountActions counts the actions that GetActionsAtPathAfter returns for an empty path and time. Actions with the same key count once.
func CountActions(ctx context.Context) (int, error) {
	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return 0, err
	}

	filter := bson.M{}

	err = excludeOtherTowers(ctx, filter)
	if err != nil {
		return 0, err
	}

	cursor, err := col.Aggregate(ctx, bson.A{
		bson.M{"$match": filter},
		bson.M{"$group": bson.M{"_id": bson.M{"fileID": "$fileID", "eventID": "$eventID", "actionType": "$actionType", "destinationPath": "$destinationPath"}}},
		bson.M{"$count": "count"},
	})
	if err != nil {
		return 0, err
	}

	var counts []struct{ Count int }

	err = cursor.All(ctx, &counts)
	if err != nil || len(counts) == 0 {
		return 0, err
	}

	return counts[0].Count, nil
}

// GetActionAtFilepath retrieves the most recent FileAction for a given filepath.
func GetActionAtFilepath(ctx context.Context, filepath wlfs.Filepath) (*FileAction, error) {
	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return nil, err
	}

	filter := bson.M{"$or": bson.A{bson.M{"filepath": filepath.ToPortable()}, bson.M{"destinationPath": filepath.ToPortable()}}}
	action := &FileAction{}

	err = excludeOtherTowers(ctx, filter)
	if err != nil {
		return nil, err
	}

	err = col.FindOne(ctx, filter, options.FindOne().SetSort(newestFirst)).Decode(action)
	if err != nil {
		return nil, db.WrapError(err, "GetActionAtFilepath looking for %s", filepath)
	}

	return action, nil
}

// GetLastActionByFileIDBefore retrieves the most recent FileAction for a file before a given timestamp.
func GetLastActionByFileIDBefore(ctx context.Context, fileID string, ts time.Time) (action FileAction, err error) {
	col, err := db.GetCollection[*FileAction](ctx, FileHistoryCollectionKey)
	if err != nil {
		return
	}

	filter := bson.M{"fileID": fileID, "timestamp": bson.M{"$lte": ts}}

	err = col.FindOne(ctx, filter, options.FindOne().SetSort(newestFirst)).Decode(&action)
	if err != nil {
		return action, db.WrapError(err, "GetLastActionByFileIDBefore looking for fileID %s before %s", fileID, ts)
	}

	return
}

// FillContent sets the content ID and size of actions on files that were still uploading, from the create action that is saved when the upload ends.
// It returns the actions without those on files whose upload did not end.
func FillContent(ctx context.Context, actions ...*FileAction) ([]*FileAction, error) {
	incomplete := func(action *FileAction) bool {
		return action.ContentID == "" && !action.GetDestinationPath().IsDir()
	}

	fileIDs := wlslices.FilterMap(actions, func(action *FileAction) (string, bool) { return action.FileID, incomplete(action) })
	if len(fileIDs) == 0 {
		return actions, nil
	}

	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return nil, err
	}

	cursor, err := col.Find(ctx, bson.M{"actionType": FileCreate, "fileID": bson.M{"$in": fileIDs}})
	if err != nil {
		return nil, err
	}

	var creates []FileAction

	err = cursor.All(ctx, &creates)
	if err != nil {
		return nil, err
	}

	createsByID := make(map[string]FileAction, len(creates))
	for _, create := range creates {
		createsByID[create.FileID] = create
	}

	return slices.DeleteFunc(actions, func(action *FileAction) bool {
		create, ok := createsByID[action.FileID]
		if ok {
			action.ContentID, action.Size = create.ContentID, create.Size
		}

		return !ok && incomplete(action)
	}), nil
}

// UpdateAction updates an existing FileAction in the database.
func UpdateAction(ctx context.Context, action *FileAction) error {
	if action.ID.IsZero() {
		return wlerrors.New("cannot update action with zero ID")
	}

	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return err
	}

	filter := bson.M{"_id": action.ID}

	_, err = col.ReplaceOne(ctx, filter, action)
	if err != nil {
		return db.WrapError(err, "UpdateAction")
	}

	return nil
}

// GetActionsOptions defines options for retrieving FileActions, such as whether to include child paths and which action types to filter by.
type GetActionsOptions struct {
	IncludeChildren bool
	ActionTypes     []FileActionType
}

// GetActionsAtPathBefore retrieves FileActions at a path before a given timestamp, optionally including child paths. Only the first option struct is considered if multiple are provided.
func GetActionsAtPathBefore(ctx context.Context, path wlfs.Filepath, timestamp time.Time, opts ...GetActionsOptions) ([]FileAction, error) {
	return getActionsAtPath(ctx, path, timestamp, true, opts...)
}

// GetActionsAtPathAfter retrieves FileActions at a path after a given timestamp, optionally including child paths. Only the first option struct is considered if multiple are provided.
func GetActionsAtPathAfter(ctx context.Context, path wlfs.Filepath, timestamp time.Time, opts ...GetActionsOptions) ([]FileAction, error) {
	return getActionsAtPath(ctx, path, timestamp, false, opts...)
}

// excludeOtherTowers leaves the history of other towers out of filter on a core, which has it if it was a backup before.
// An unknown tower ID is an older ID of this server, and a former backup can also have a remote record of itself.
func excludeOtherTowers(ctx context.Context, filter bson.M) error {
	local, err := tower.GetLocal(ctx)
	if err != nil || !local.IsCore() {
		return err
	}

	remotes, err := tower.GetRemotes(ctx)
	if err != nil {
		return err
	}

	filter["towerID"] = bson.M{"$nin": wlslices.FilterMap(remotes, func(r tower.Instance) (string, bool) { return r.TowerID, r.TowerID != local.TowerID })}

	return nil
}

func getActionsAtPath(ctx context.Context, path wlfs.Filepath, timestamp time.Time, before bool, opts ...GetActionsOptions) ([]FileAction, error) {
	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return nil, err
	}

	o := GetActionsOptions{}
	if len(opts) > 0 {
		o = opts[0]
	}

	filter := bson.M{}

	if !path.IsZero() {
		depth := 0
		if o.IncludeChildren {
			depth = 1
		}

		filter = pathPrefixReFilter(path, depth)
	}

	if before {
		filter["timestamp"] = bson.M{"$lte": timestamp}
	} else {
		filter["timestamp"] = bson.M{"$gt": timestamp}
	}

	err = excludeOtherTowers(ctx, filter)
	if err != nil {
		return nil, err
	}

	if len(o.ActionTypes) > 0 {
		filter["actionType"] = bson.M{"$in": o.ActionTypes}
	}

	mongoOpts := options.Find().SetSort(newestFirst)

	cursor, err := col.Find(ctx, filter, mongoOpts)
	if err != nil {
		return nil, err
	}

	var actions []FileAction

	err = cursor.All(ctx, &actions)
	if err != nil {
		return nil, err
	}

	return actions, nil
}

// GetActionsPage retrieves a paginated list of FileActions from the database.
func GetActionsPage(ctx context.Context, pageSize, pageNum int, _ string) ([]FileAction, error) {
	col, err := db.GetCollection[any](ctx, FileHistoryCollectionKey)
	if err != nil {
		return nil, err
	}

	skip := pageSize * pageNum

	pipe := bson.A{
		// bson.D{
		// 	{
		// 		Key:   "$match",
		// 		Value: bson.D{{Key: "serverID", Value: serverID}},
		// 	},
		// },
		bson.D{{Key: "$sort", Value: newestFirst}},
		bson.D{{Key: "$skip", Value: skip}},
		bson.D{{Key: "$limit", Value: pageSize}},
	}

	ret, err := col.Aggregate(ctx, pipe)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	var target []FileAction

	err = ret.All(context.Background(), &target)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	return target, nil
}

// pathPrefixReFilter creates a MongoDB query filter that matches file actions at the given path
// and its descendants up to the specified depth using regular expressions.
func pathPrefixReFilter(path wlfs.Filepath, depth int) bson.M {
	pathRe := "^" + regexp.QuoteMeta(path.ToPortable())
	pathRe += `([^/]+/?){0,` + strconv.Itoa(depth) + `}/?$`

	return bson.M{
		"$or": bson.A{
			bson.M{"filepath": bson.M{"$regex": pathRe}},
			bson.M{"originPath": bson.M{"$regex": pathRe}},
			bson.M{"destinationPath": bson.M{"$regex": pathRe}},
		},
	}
}
