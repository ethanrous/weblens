package history

import (
	"maps"
	"slices"
	"strings"

	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlfs"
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

// GetFileState returns the files and folders that exist after the given actions, parents first, and the paths that are no longer in use, children first.
// Of several files that claim the same path, or a path inside of each other, only the newest one exists.
func GetFileState(actions []*FileAction) ([]FileState, []PastPath) {
	latest := map[string]*FileAction{}
	contentIDs := map[string]string{}
	deleted := set.New[string]()

	for _, a := range actions {
		if a.ContentID != "" {
			contentIDs[a.FileID] = a.ContentID
		}

		last := latest[a.FileID]

		if a.ActionType == FileDelete {
			deleted.Add(a.FileID)
		} else if last == nil || a.Timestamp.After(last.Timestamp) ||
			// Actions of one event have the same time, and each one starts where the one before it ends
			a.Timestamp.Equal(last.Timestamp) && a.GetOriginPath() == last.GetDestinationPath() {
			latest[a.FileID] = a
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

	for _, a := range actions {
		for _, path := range []wlfs.Filepath{a.GetOriginPath(), a.GetDestinationPath()} {
			if _, used := files[path.AsFile()]; used {
				continue
			}

			p := past[path.AsFile()]
			p.Path = path

			if contentID := contentIDs[a.FileID]; contentID != "" && !slices.Contains(p.ContentIDs, contentID) {
				p.ContentIDs = append(p.ContentIDs, contentID)
			}

			past[path.AsFile()] = p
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
