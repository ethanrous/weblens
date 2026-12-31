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

// GetActionAtFilepath retrieves the most recent FileAction for a given filepath.
func GetActionAtFilepath(ctx context.Context, filepath wlfs.Filepath) (*FileAction, error) {
	filter := bson.M{"$or": bson.A{bson.M{"filepath": filepath.ToPortable()}, bson.M{"destinationPath": filepath.ToPortable()}}}

	col, err := openHistory(ctx, filter)
	if err != nil {
		return nil, err
	}

	action := &FileAction{}

	err = col.FindOne(ctx, filter, options.FindOne().SetSort(newestFirst)).Decode(action)
	if err != nil {
		return nil, db.WrapError(err, "GetActionAtFilepath looking for %s", filepath)
	}

	return action, nil
}

// GetLastActionByFileIDBefore retrieves the most recent FileAction for a file before a given timestamp.
func GetLastActionByFileIDBefore(ctx context.Context, fileID string, ts time.Time) (action FileAction, err error) {
	filter := bson.M{"fileID": fileID, "timestamp": bson.M{"$lte": ts}}

	col, err := openHistory(ctx, filter)
	if err != nil {
		return
	}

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

	creates, err := findActions(ctx, bson.M{"actionType": FileCreate, "fileID": bson.M{"$in": fileIDs}})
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

// openHistory returns the history of this server, and makes filter skip the actions that older versions saved there for other servers.
func openHistory(ctx context.Context, filter bson.M) (*db.ContextualizedCollection[*FileAction], error) {
	remotes, err := tower.GetRemotes(ctx)
	if err != nil {
		return nil, err
	}

	// Actions with an unknown tower ID are from an older ID of this server
	filter["towerID"] = bson.M{"$nin": wlslices.FilterMap(remotes, func(r tower.Instance) (string, bool) { return r.TowerID, r.Role == tower.RoleCore })}

	return db.GetCollection[*FileAction](ctx, FileHistoryCollectionKey)
}

// findActions returns the actions of this server that match the filter.
func findActions(ctx context.Context, filter bson.M, opts ...*options.FindOptions) ([]FileAction, error) {
	col, err := openHistory(ctx, filter)
	if err != nil {
		return nil, err
	}

	cursor, err := col.Find(ctx, filter, opts...)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	var actions []FileAction

	err = cursor.All(ctx, &actions)

	return actions, db.WrapError(err, "failed to read the file history")
}

func getActionsAtPath(ctx context.Context, path wlfs.Filepath, timestamp time.Time, before bool, opts ...GetActionsOptions) ([]FileAction, error) {
	o := GetActionsOptions{}
	if len(opts) > 0 {
		o = opts[0]
	}

	depth := 0
	if o.IncludeChildren {
		depth = 1
	}

	filter := pathPrefixReFilter(path, depth)

	if before {
		filter["timestamp"] = bson.M{"$lte": timestamp}
	} else {
		filter["timestamp"] = bson.M{"$gt": timestamp}
	}

	if len(o.ActionTypes) > 0 {
		filter["actionType"] = bson.M{"$in": o.ActionTypes}
	}

	return findActions(ctx, filter, options.Find().SetSort(newestFirst))
}

// GetActionsByContentID returns the actions on files that have or had a content.
func GetActionsByContentID(ctx context.Context, contentID string) ([]FileAction, error) {
	return findActions(ctx, bson.M{"contentID": contentID})
}

// HasContent reports whether a file had this content and size when an entry was saved, in the second of the given time or later.
func HasContent(ctx context.Context, fileID, contentID string, size int64, since time.Time) (bool, error) {
	// A move or restore does not read the content. The timestamp can be the start of an upload, the ID has the time when the entry was saved.
	actions, err := findActions(ctx, bson.M{
		"_id":        bson.M{"$gte": primitive.NewObjectIDFromTimestamp(since.Add(-time.Second))},
		"actionType": bson.M{"$nin": bson.A{FileMove, FileRestore}},
		"contentID":  contentID,
		"fileID":     fileID,
		"size":       size,
	})

	return len(actions) != 0, err
}

// GetActionsPage retrieves a paginated list of FileActions from the database, in the reverse order in which they were made.
func GetActionsPage(ctx context.Context, pageSize, pageNum int) ([]FileAction, error) {
	return findActions(ctx, bson.M{}, options.Find().SetSort(bson.M{"_id": -1}).SetSkip(int64(pageSize*pageNum)).SetLimit(int64(pageSize)))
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
