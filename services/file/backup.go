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
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/google/uuid"
)

// contentFolder returns the folder for the contents of a core, or of this server if coreID is empty.
func contentFolder(coreID string) wlfs.Filepath {
	if coreID == "" {
		return file_model.RestoreDirPath
	}

	return file_model.RestoreDirPath.Child(coreID, true)
}

// GetStoredContents returns the sizes of the files in the restore folder of a core by content ID, and creates the folder if it is missing.
func GetStoredContents(coreID string) (map[string]int64, error) {
	folder := contentFolder(coreID)

	_, err := mkdir(folder)
	if err != nil && !wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		return nil, err
	}

	paths, err := getChildFilepaths(folder)

	sizes := make(map[string]int64, len(paths))
	for _, path := range paths {
		if path.IsDir() {
			continue
		}

		sizes[path.Filename()] = GetStoredContent(coreID, path.Filename()).Size()
	}

	return sizes, err
}

// GetStoredContent returns the file with a content in the restore folder of a core.
func GetStoredContent(coreID, contentID string) *file_model.WeblensFileImpl {
	return file_model.NewWeblensFile(file_model.NewFileOptions{Path: contentFolder(coreID).Child(contentID, false)})
}

// GetContentPath returns the place of a content of this server, in the restore tree or of a file that has it.
func GetContentPath(ctx context.Context, fs file_model.Service, contentID string) (wlfs.Filepath, error) {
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

// StoreContent writes a download to the restore folder of a core. If the download has another content, the error is ErrFileNotFound.
func StoreContent(coreID, contentID string, download func(dest io.Writer) error) error {
	folder := contentFolder(coreID)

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

	err = download(io.MultiWriter(dest, contentHash))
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

// HasUserFiles reports whether there is anything in the folder for the files of the users.
func HasUserFiles() (bool, error) {
	paths, err := getChildFilepaths(file_model.UsersRootPath)

	return len(paths) != 0, err
}

// RebuildFiles creates the files and folders of the users from the file history and the contents in the restore tree, and can be repeated.
// It returns the paths of those that it cannot create, because their content is missing or the disk refuses their name.
func RebuildFiles(ctx context.Context) (missing []string, err error) {
	err = history.EachLifetime(ctx, func(lt history.FileLifetime) error {
		path := lt.Actions[len(lt.Actions)-1].GetDestinationPath()
		if path.RootAlias != file_model.UsersTreeKey {
			return nil
		}

		err := rebuildFile(path, lt.Actions)
		if wlerrors.Is(err, os.ErrNotExist) || isUnusableName(err) {
			wlog.FromContext(ctx).Warn().Err(err).Msgf("Cannot restore [%s]", path)

			missing, err = append(missing, path.String()), nil
		}

		return err
	}, history.GetLifetimesOptions{ActiveOnly: true})

	return missing, err
}

func rebuildFile(path wlfs.Filepath, actions []history.FileAction) error {
	if path.IsDir() {
		return mkdirAll(path)
	}

	err := mkdirAll(path.Dir())
	if err != nil {
		return err
	}

	// If a file has several content IDs, the newest is right
	written := actions[0]
	for _, a := range actions {
		if a.ContentID != "" && a.ContentID != written.ContentID {
			written = a
		}
	}

	if !file_model.IsEmptyContentID(written.ContentID) {
		content := file_model.RestoreDirPath.Child(written.ContentID, false)

		err = link(content, path)
		if err != nil && isSameFile(content, path) {
			err = nil
		}
	} else if actions[len(actions)-1].Size > 0 {
		err = wlerrors.Errorf("the file history does not have its content: %w", os.ErrNotExist)
	} else {
		_, err = touch(path, 0)
	}

	if err != nil {
		return err
	}

	return setModTime(path, written.Timestamp)
}
