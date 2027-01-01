package file

import (
	"errors"
	"os"
	"slices"
	"syscall"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
)

func isCacheFile(filepath wlfs.Filepath) bool {
	return filepath.RootAlias == file_model.CachesTreeKey
}

// touch creates an empty file. If the file exists, os.O_EXCL refuses it and os.O_TRUNC empties it.
func touch(filepath wlfs.Filepath, ifExists int) (f *file_model.WeblensFileImpl, err error) {
	osf, err := os.OpenFile(filepath.ToAbsolute(), os.O_RDWR|os.O_CREATE|ifExists, 0o666)
	if os.IsExist(err) {
		return nil, wlerrors.Wrap(file_model.ErrFileAlreadyExists, filepath.String())
	} else if err != nil {
		return nil, file_model.PortableError(err, filepath)
	}

	err = osf.Close()
	if err != nil {
		return nil, file_model.PortableError(err, filepath)
	}

	f = file_model.NewWeblensFile(file_model.NewFileOptions{Path: filepath})

	return
}

func mkdir(filepath wlfs.Filepath) (f *file_model.WeblensFileImpl, err error) {
	err = os.Mkdir(filepath.AsFile().ToAbsolute(), os.ModePerm)
	if err != nil {
		if os.IsExist(err) {
			return nil, wlerrors.Wrap(file_model.ErrDirectoryAlreadyExists, filepath.String())
		}

		return nil, file_model.PortableError(err, filepath)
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
		panic(file_model.PortableError(err, filepath))
	}

	return true
}

// stat describes the file or folder at the path, or the target of a symlink.
func stat(filepath wlfs.Filepath) (os.FileInfo, error) {
	info, err := os.Stat(filepath.ToAbsolute())

	return info, file_model.PortableError(err, filepath)
}

// lstat describes the file, folder or symlink at the path.
func lstat(filepath wlfs.Filepath) (os.FileInfo, error) {
	info, err := os.Lstat(filepath.ToAbsolute())

	return info, file_model.PortableError(err, filepath)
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

func rename(oldPath, newPath wlfs.Filepath) error {
	return wlerrors.Wrapf(errors.Unwrap(os.Rename(oldPath.ToAbsolute(), newPath.ToAbsolute())), "rename %s to %s", oldPath, newPath)
}

// remove removes a file, or a folder with everything in it.
func remove(filepath wlfs.Filepath) error {
	return file_model.PortableError(os.RemoveAll(filepath.ToAbsolute()), filepath)
}

// link makes dest another name for the file at source.
func link(source, dest wlfs.Filepath) error {
	err := errors.Unwrap(os.Link(source.ToAbsolute(), dest.ToAbsolute()))
	if os.IsExist(err) {
		err = wlerrors.Errorf("%w: %w", file_model.ErrFileAlreadyExists, err)
	}

	return wlerrors.Wrapf(err, "link %s to %s", source, dest)
}

// isRefused reports whether the disk refuses a single name: it is not valid there, or its file has too many names already.
func isRefused(err error) bool {
	return slices.ContainsFunc([]error{syscall.ENOTDIR, syscall.ENAMETOOLONG, syscall.EINVAL, syscall.EILSEQ, syscall.EMLINK}, func(target error) bool {
		return wlerrors.Is(err, target)
	})
}

// removeSingle removes a file or an empty folder, if there is one. A folder that is not empty stays.
func removeSingle(filepath wlfs.Filepath) error {
	return file_model.PortableError(wlerrors.Ignore(os.Remove(filepath.ToAbsolute()), os.ErrNotExist, os.ErrExist), filepath)
}

func getChildFilepaths(filepath wlfs.Filepath) ([]wlfs.Filepath, error) {
	childs, err := os.ReadDir(filepath.ToAbsolute())
	if err != nil {
		return nil, file_model.PortableError(err, filepath)
	}

	childPaths := make([]wlfs.Filepath, 0, len(childs))

	for _, child := range childs {
		childPath := filepath.Child(child.Name(), child.IsDir())
		childPaths = append(childPaths, childPath)
	}

	return childPaths, nil
}
