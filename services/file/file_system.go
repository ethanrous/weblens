package file

import (
	"errors"
	"os"
	"slices"
	"syscall"
	"time"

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
	return wlerrors.Wrapf(errors.Unwrap(os.Link(source.ToAbsolute(), dest.ToAbsolute())), "link %s to %s", source, dest)
}

// isSameFile reports whether two paths are names of one file.
func isSameFile(a, b wlfs.Filepath) bool {
	aInfo, aErr := os.Stat(a.ToAbsolute())
	bInfo, bErr := os.Stat(b.ToAbsolute())

	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

// mkdirAll creates a folder and its missing parents.
func mkdirAll(filepath wlfs.Filepath) error {
	return file_model.PortableError(os.MkdirAll(filepath.ToAbsolute(), os.ModePerm), filepath)
}

func setModTime(filepath wlfs.Filepath, modTime time.Time) error {
	return file_model.PortableError(os.Chtimes(filepath.ToAbsolute(), time.Time{}, modTime), filepath)
}

// isUnusableName reports whether err comes from a name that the disk refuses, or that something else has.
func isUnusableName(err error) bool {
	return slices.ContainsFunc([]error{os.ErrExist, syscall.ENOTDIR, syscall.EISDIR, syscall.ENAMETOOLONG, syscall.EINVAL, syscall.EILSEQ}, func(target error) bool {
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
