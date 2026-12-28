package file

import (
	"cmp"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/google/uuid"
)

// StoreContent writes a file into a folder, with its content ID as name. If it gets another content, the error is ErrFileNotFound.
func (fs *ServiceImpl) StoreContent(folder wlfs.Filepath, contentID string, write func(dest io.Writer) error) error {
	_, err := mkdir(folder)
	if wlerrors.Ignore(err, file_model.ErrDirectoryAlreadyExists) != nil {
		return err
	}

	partial, err := touch(folder.Child(uuid.NewString(), false), os.O_EXCL)
	if err != nil {
		return err
	}

	defer removeSingle(partial.GetPortablePath()) //nolint:errcheck

	dest, err := partial.Writer()
	if err != nil {
		return err
	}

	defer dest.Close() //nolint:errcheck

	contentHash := sha256.New()

	err = write(io.MultiWriter(dest, contentHash))
	if err == nil {
		// Without this, a power loss can leave an empty file under a content ID
		err = dest.Sync()
	}

	if err != nil {
		return file_model.PortableError(err, partial.GetPortablePath())
	}

	receivedID := file_model.HashToContentID(contentHash)
	if receivedID != contentID {
		return wlerrors.Statusf(http.StatusNotFound, "%w: received the content [%s] in place of [%s]", file_model.ErrFileNotFound, receivedID, contentID)
	}

	return rename(partial.GetPortablePath(), folder.Child(contentID, false))
}

// GetFileSizes returns the sizes of the files in a folder by name. They are 0 for the folders in it. A folder that does not exist has no files.
func (fs *ServiceImpl) GetFileSizes(folder wlfs.Filepath) (map[string]int64, error) {
	paths, err := getChildFilepaths(folder)

	sizes := make(map[string]int64, len(paths))
	for _, path := range paths {
		sizes[path.Filename()] = file_model.NewWeblensFile(file_model.NewFileOptions{Path: path}).Size()
	}

	return sizes, wlerrors.Ignore(err, os.ErrNotExist)
}

// FindContent returns the place of a content of this server, in the restore tree or of a file that has it.
func (fs *ServiceImpl) FindContent(ctx context.Context, contentID string) (wlfs.Filepath, error) {
	if contentID == "" {
		return wlfs.Filepath{}, wlerrors.WrapStatus(http.StatusNotFound, file_model.ErrFileNotFound)
	}

	actions, err := history.GetActionsByContentID(ctx, contentID)
	if err != nil {
		return wlfs.Filepath{}, err
	}

	fileIDs := set.New(wlslices.Map(actions, func(a history.FileAction) string { return a.FileID })...)

	// If one of several files was changed on the disk, another one still has the content
	hasContent := func(path wlfs.Filepath) bool {
		if !isTaken(path) || fileIDs.Len() == 1 {
			return isTaken(path)
		}

		actualID, hashErr := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: path}))
		err = cmp.Or(err, hashErr)

		return actualID == contentID
	}

	restorePath := wlfs.BuildFilePath(file_model.RestoreTreeKey, contentID)
	if fileIDs.Len() != 0 && hasContent(restorePath) {
		return restorePath, nil
	}

	for fileID := range fileIDs {
		// Another file can have the path of a deleted one
		file, fileErr := fs.GetFileByID(ctx, fileID)
		if fileErr == nil && file.ID() == fileID && hasContent(file.GetPortablePath()) {
			return file.GetPortablePath(), nil
		}

		err = cmp.Or(err, wlerrors.Ignore(fileErr, file_model.ErrFileNotFound))
	}

	return wlfs.Filepath{}, cmp.Or(err, wlerrors.WrapStatus(http.StatusNotFound, file_model.ErrFileNotFound))
}
