// Package journal provides functionalities to manage and retrieve file action histories and lifetimes.
package journal

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/option"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SkipKey can be set in the context to skip journaling for file operations.
const SkipKey = "skipJournal"

type restoredFileKey struct{}

// WithRestoredFile returns a context in which a new file counts as the restore of a past one. It gets the same ID if the whole tower is restored.
func WithRestoredFile(ctx context.Context, pastFileID string) context.Context {
	return context.WithValue(ctx, restoredFileKey{}, pastFileID)
}

// RecordNewFile adds a new file to the history of this tower, and gives the file its ID.
func RecordNewFile(ctx context.Context, file *file_model.WeblensFileImpl) error {
	// Only the files of users have a history
	if file.GetPortablePath().RootName() != file_model.UsersTreeKey {
		file.SetID(primitive.NewObjectID().Hex())

		return nil
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	pastFileID, isRestored := ctx.Value(restoredFileKey{}).(string)

	// The history of the lost tower has all of its files already
	if local.Role == tower_model.RoleRestore {
		file.SetID(pastFileID)

		return nil
	}

	if _, ok := history.FileEventFromContext(ctx); !ok {
		ctx = history.WithFileEvent(ctx)
	}

	action := history.NewCreateAction(ctx, file)
	if isRestored {
		action = history.NewRestoreAction(ctx, file, pastFileID)
	}

	if _, skip := ctx.Value(SkipKey).(bool); !skip {
		err = history.SaveAction(ctx, &action)
	}

	file.SetID(action.FileID)

	return err
}

// RecordContent completes the entry of a file that was recorded without content, but has content on the disk now.
func RecordContent(ctx context.Context, action *history.FileAction, path wlfs.Filepath) (err error) {
	file := file_model.NewWeblensFile(file_model.NewFileOptions{Path: path})
	if file.IsDir() || file.Size() == 0 || !file_model.IsEmptyContentID(action.ContentID) {
		return nil
	}

	action.ContentID, err = file_model.GenerateContentID(ctx, file)
	if err != nil {
		return err
	}

	action.Size = file.Size()

	return history.UpdateAction(ctx, action)
}

// GetPastFileByID retrieves the historical state of a file by its ID at a specific point in time.
// It uses the file ID instead of the path, because multiple files may have existed at the same path over time.
func GetPastFileByID(ctx context.Context, fileID string, timestamp time.Time) (*file_model.WeblensFileImpl, error) {
	wlog.FromContext(ctx).Trace().Msgf("Getting past file by ID [%s] at time [%s]", fileID, timestamp)

	lastActionInPast, err := history.GetLastActionByFileIDBefore(ctx, fileID, timestamp)
	if err != nil && !db.IsNotFound(err) {
		return nil, err
	} else if db.IsNotFound(err) {
		// If we didn't find any actions for this file ID before the timestamp, it might be because the file was created after the timestamp.
		// We have to check if there was a file at this *path* in the past, at the timestamp, but perhaps with a different ID. This is a bit of an edge case,
		// but it can happen if a file was deleted and then a new file was created/moved/restored/etc at the same path.

		// Get the current path of the file ID, and then check if there was a different file at that path in the past.
		latestPath, err := GetLatestPathByID(ctx, fileID)
		if err != nil {
			return nil, err
		}

		lastActionInPast, err = getPastActionAtPath(ctx, latestPath, timestamp)
		if err != nil {
			return nil, err
		}
	} else if !lastActionInPast.IsCreateIsh() {
		return nil, wlerrors.WithStack(file_model.ErrFileNotFound)
	}

	complete, err := history.FillContent(ctx, &lastActionInPast)
	if err != nil {
		return nil, err
	} else if len(complete) == 0 {
		return nil, wlerrors.WithStack(file_model.ErrFileNotFound)
	}

	// Only the delete entry has a change that was made outside of Weblens
	last, err := history.GetLastActionByFileIDBefore(ctx, lastActionInPast.FileID, time.Now())
	if err != nil {
		return nil, err
	} else if last.ActionType == history.FileDelete && !last.Filepath.IsDir() {
		lastActionInPast.ContentID, lastActionInPast.Size = last.ContentID, last.Size
	}

	path := lastActionInPast.GetDestinationPath()

	newFile := file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:         path,
		FileID:       lastActionInPast.FileID,
		IsPastFile:   true,
		ContentID:    lastActionInPast.ContentID,
		Size:         lastActionInPast.Size,
		ModifiedDate: option.Of(lastActionInPast.Timestamp),
	})

	// WARN: this might need to be uncommented
	if newFile.IsDir() {
		_, err = getPastFileChildren(ctx, newFile, timestamp)
		if err != nil {
			return nil, wlerrors.Errorf("failed to get past file children: %w", err)
		}
	}

	parentPath := path.Dir()

	parentFileID, err := getPastFileIDAtPath(ctx, parentPath, timestamp)
	if err != nil {
		return nil, err
	}

	parent := file_model.NewWeblensFile(file_model.NewFileOptions{Path: parentPath, FileID: parentFileID, IsPastFile: true})

	err = newFile.SetParent(parent)
	if err != nil {
		return nil, err
	}

	err = parent.AddChild(newFile)
	if err != nil {
		return nil, err
	}

	return newFile, nil
}

// GetActionsPage retrieves a paginated list of file actions.
func GetActionsPage(ctx context.Context, pageSize, pageNum int) ([]history.FileAction, error) {
	return history.GetActionsPage(ctx, pageSize, pageNum)
}

// GetLatestPathByID retrieves the most recent path where a file with the given ID was located.
func GetLatestPathByID(ctx context.Context, fileID string) (wlfs.Filepath, error) {
	action, err := history.GetLastActionByFileIDBefore(ctx, fileID, time.Now())

	return action.GetDestinationPath(), err
}

// getPastActionAtPath returns the action that put a file at the given path, if the file was still there at the given time.
func getPastActionAtPath(ctx context.Context, path wlfs.Filepath, time time.Time) (history.FileAction, error) {
	actions, err := history.GetActionsAtPathBefore(ctx, path, time, history.GetActionsOptions{IncludeChildren: false})
	if err != nil {
		return history.FileAction{}, err
	}

	// Actions are sorted newest first. A file that is moved or deleted leaves the path.
	if len(actions) == 0 || !actions[0].IsCreateIsh() || actions[0].GetDestinationPath() != path {
		return history.FileAction{}, wlerrors.WithStack(file_model.ErrFileNotFound)
	}

	return actions[0], nil
}

// getPastFileIDAtPath retrieves the file ID that existed at the given path at a specific point in time.
// Returns the root alias for root paths, otherwise queries the journal to find the file ID.
func getPastFileIDAtPath(ctx context.Context, path wlfs.Filepath, time time.Time) (string, error) {
	if path.IsRoot() {
		// The root path's file ID is always the root alias
		return path.RootAlias, nil
	}

	action, err := getPastActionAtPath(ctx, path, time)

	return action.FileID, err
}

// getPastFileChildren retrieves the children of a past file at a specific point in time.
func getPastFileChildren(ctx context.Context, pastFile *file_model.WeblensFileImpl, time time.Time) (map[wlfs.Filepath]*file_model.WeblensFileImpl, error) {
	if !pastFile.IsDir() {
		return nil, wlerrors.Wrapf(file_model.ErrDirectoryRequired, "cannot get children of non-directory file [%s]", pastFile.GetPortablePath())
	}

	path := pastFile.GetPortablePath()

	actions, err := history.GetActionsAtPathBefore(ctx, path, time, history.GetActionsOptions{IncludeChildren: true})
	if err != nil {
		return nil, err
	}

	// The newest action on a path decides if a file is there. A file that is moved or deleted leaves its origin path.
	newerPaths := set.New[wlfs.Filepath]()
	childActions := []*history.FileAction{}

	for i := range actions {
		action := &actions[i]
		destPath := action.GetDestinationPath()

		if action.IsCreateIsh() && destPath.Dir() == path && !newerPaths.Has(destPath) {
			childActions = append(childActions, action)
		}

		newerPaths.Add(destPath, action.GetOriginPath())
	}

	childActions, err = history.FillContent(ctx, childActions...)
	if err != nil {
		return nil, err
	}

	children := make(map[wlfs.Filepath]*file_model.WeblensFileImpl)

	for _, action := range childActions {
		destPath := action.GetDestinationPath()

		child := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:         destPath,
			FileID:       action.FileID,
			IsPastFile:   true,
			Size:         action.Size,
			ContentID:    action.ContentID,
			ModifiedDate: option.Of(action.Timestamp),
		})

		err = child.SetParent(pastFile)
		if err != nil {
			return nil, err
		}

		err = pastFile.AddChild(child)
		if err != nil {
			return nil, err
		}

		children[destPath] = child
	}

	return children, nil
}
