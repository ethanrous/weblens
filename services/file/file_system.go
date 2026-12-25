package file

import (
	"io"
	"net/http"
	"os"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/google/uuid"
)

func isCacheFile(filepath wlfs.Filepath) bool {
	return filepath.RootAlias == file_model.CachesTreeKey
}

// touch creates an empty file. If the file exists, os.O_EXCL refuses it and os.O_TRUNC empties it.
func touch(filepath wlfs.Filepath, ifExists int) (f *file_model.WeblensFileImpl, err error) {
	osf, err := os.OpenFile(filepath.ToAbsolute(), os.O_RDWR|os.O_CREATE|ifExists, 0o666)
	if os.IsExist(err) {
		return nil, wlerrors.WrapStatus(http.StatusConflict, wlerrors.Wrap(file_model.ErrFileAlreadyExists, filepath.String()))
	} else if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	err = osf.Close()
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	f = file_model.NewWeblensFile(file_model.NewFileOptions{Path: filepath})

	return
}

func mkdir(filepath wlfs.Filepath) (f *file_model.WeblensFileImpl, err error) {
	err = os.Mkdir(filepath.ToAbsolute(), os.ModePerm)
	if err != nil {
		if os.IsExist(err) {
			return nil, wlerrors.Wrap(file_model.ErrDirectoryAlreadyExists, filepath.ToAbsolute())
		}

		return
	}

	f = file_model.NewWeblensFile(file_model.NewFileOptions{Path: filepath})

	return
}

func exists(filepath wlfs.Filepath) bool {
	_, err := os.Stat(filepath.ToAbsolute())
	if os.IsNotExist(err) {
		return false
	}

	if err != nil {
		panic(err)
	}

	return true
}

// isTaken reports whether anything on disk has the name of the path: a file, a folder or a symlink, also a broken one.
func isTaken(filepath wlfs.Filepath) bool {
	_, err := os.Lstat(filepath.AsFile().ToAbsolute())

	return !os.IsNotExist(err)
}

// isUnreadable reports whether err comes from reading a file or folder on disk.
func isUnreadable(err error) bool {
	var pathErr *os.PathError

	return wlerrors.As(err, &pathErr)
}

// writeAtomic creates the file at filepath only once write has succeeded, replacing any existing file.
func writeAtomic(filepath wlfs.Filepath, write func(dest io.Writer) error) error {
	partial, err := os.Create(filepath.ToAbsolute() + "." + uuid.NewString())
	if err != nil {
		return wlerrors.WithStack(err)
	}

	defer os.Remove(partial.Name()) //nolint:errcheck
	defer partial.Close()           //nolint:errcheck

	err = write(partial)
	if err != nil {
		return err
	}

	err = partial.Close()
	if err != nil {
		return wlerrors.WithStack(err)
	}

	return wlerrors.WithStack(os.Rename(partial.Name(), filepath.ToAbsolute()))
}

func rename(oldPath, newPath wlfs.Filepath) error {
	return wlerrors.WithStack(os.Rename(oldPath.ToAbsolute(), newPath.ToAbsolute()))
}

func remove(filepath wlfs.Filepath) error {
	return wlerrors.WithStack(os.RemoveAll(filepath.ToAbsolute()))
}

func getChildFilepaths(filepath wlfs.Filepath) ([]wlfs.Filepath, error) {
	childs, err := os.ReadDir(filepath.ToAbsolute())
	if err != nil {
		return nil, err
	}

	childPaths := make([]wlfs.Filepath, 0, len(childs))

	for _, child := range childs {
		childPath := filepath.Child(child.Name(), child.IsDir())
		childPaths = append(childPaths, childPath)
	}

	return childPaths, nil
}
