package history

import (
	"bytes"
	"context"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlslices"
)

// FileState is a file or folder that exists according to the file history.
type FileState struct {
	Path wlfs.Filepath
	// FileID is empty for a folder that the history only knows from the paths of its files.
	FileID    string
	ContentID string
	Size      int64
}

// PastPath is a path that no file has any more, with the content IDs of the files that had it.
type PastPath struct {
	Path       wlfs.Filepath
	ContentIDs []string
}

// GetBackupActions returns all actions of a core on the given files, and on the files that the given actions belong to.
func GetBackupActions(ctx context.Context, coreID string, fileIDs, actionIDs []string) ([]*FileAction, error) {
	changed, err := db.GetBackupWhere[FileAction](ctx, FileHistoryCollectionKey, coreID, "id", actionIDs)
	if err != nil {
		return nil, err
	}

	fileIDs = append(fileIDs, wlslices.Map(changed, func(a *FileAction) string { return a.FileID })...)
	actions, err := db.GetBackupWhere[FileAction](ctx, FileHistoryCollectionKey, coreID, "row.fileID", fileIDs)

	// To sort them, MongoDB would read all actions of the core in the order of their IDs
	slices.SortFunc(actions, func(a, b *FileAction) int { return bytes.Compare(a.ID[:], b.ID[:]) })

	return actions, err
}

// GetFileState returns the files and folders that exist after the given actions, parents first, and the paths that are no longer in use, children first.
// The actions come in the order in which they were made, and only the latest one of each file stays in memory. There can be many past paths, so only those that keepPath returns true for are returned.
// Of several files that claim the same path, or a path inside of each other, only the newest one exists.
func GetFileState(actions iter.Seq[*FileAction], keepPath func(wlfs.Filepath) bool) ([]FileState, []PastPath) {
	latest := map[string]*FileAction{}
	contentIDs := map[string]string{}
	deleted := set.New[string]()
	// The IDs of the files that had a path
	owners := map[wlfs.Filepath][]string{}

	for a := range actions {
		if a.ContentID != "" {
			contentIDs[a.FileID] = a.ContentID
		}

		last := latest[a.FileID]

		if a.ActionType == FileDelete {
			deleted.Add(a.FileID)
			delete(latest, a.FileID)
		} else if last == nil || a.Timestamp.After(last.Timestamp) ||
			// Actions of one event have the same time, and each one starts where the one before it ends
			a.Timestamp.Equal(last.Timestamp) && a.GetOriginPath() == last.GetDestinationPath() {
			latest[a.FileID] = a
		}

		for _, path := range []wlfs.Filepath{a.GetOriginPath().AsFile(), a.GetDestinationPath().AsFile()} {
			fileIDs, isKept := owners[path]
			if isKept || keepPath(path) {
				owners[path] = wlslices.AddToSet(fileIDs, a.FileID)
			}
		}
	}

	existing := make([]*FileAction, 0, len(latest))

	for fileID, a := range latest {
		if !deleted.Has(fileID) {
			existing = append(existing, a)
		}
	}

	// Newest first
	slices.SortFunc(existing, func(a, b *FileAction) int {
		if order := b.Timestamp.Compare(a.Timestamp); order != 0 {
			return order
		}

		return strings.Compare(b.FileID, a.FileID)
	})

	files := map[wlfs.Filepath]FileState{}

	for _, a := range existing {
		path := a.GetDestinationPath()

		if claimPath(files, path) {
			files[path.AsFile()] = FileState{Path: path, FileID: a.FileID, ContentID: contentIDs[a.FileID], Size: a.Size}
		}
	}

	past := map[wlfs.Filepath]PastPath{}

	for path, fileIDs := range owners {
		if _, used := files[path]; !used {
			past[path] = PastPath{Path: path, ContentIDs: wlslices.Map(fileIDs, func(fileID string) string { return contentIDs[fileID] })}
		}
	}

	return sortByPath(files, 1), sortByPath(past, -1)
}

// claimPath reports whether path is still free, and adds its parent folders to files if it is.
func claimPath(files map[wlfs.Filepath]FileState, path wlfs.Filepath) bool {
	taken, ok := files[path.AsFile()]
	if ok && (taken.FileID != "" || !path.IsDir()) {
		return false
	}

	newParents := []wlfs.Filepath{}

	for dir := path.Dir(); !dir.IsRoot(); dir = dir.Dir() {
		parent, ok := files[dir.AsFile()]
		if ok && !parent.Path.IsDir() {
			return false
		} else if ok {
			break
		}

		newParents = append(newParents, dir)
	}

	for _, dir := range newParents {
		files[dir.AsFile()] = FileState{Path: dir}
	}

	return true
}

// sortByPath returns the values ordered by their path. A parent comes before its children, or after them if direction is negative.
func sortByPath[T any](byPath map[wlfs.Filepath]T, direction int) []T {
	paths := slices.SortedFunc(maps.Keys(byPath), func(a, b wlfs.Filepath) int { return direction * strings.Compare(a.RelPath, b.RelPath) })

	values := make([]T, 0, len(paths))
	for _, path := range paths {
		values = append(values, byPath[path])
	}

	return values
}
