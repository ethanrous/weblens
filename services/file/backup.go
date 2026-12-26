package file

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/google/uuid"
)

// IsBackedUp reports whether a file or folder is at its place on the backup. A file has to be a link to its content in the restore folder.
func IsBackedUp(f history.FileState) bool {
	info, err := os.Stat(f.Path.AsFile().ToAbsolute())
	if err != nil || info.IsDir() != f.Path.IsDir() {
		return false
	}

	if f.ContentID == "" {
		return info.IsDir() || info.Size() == 0
	}

	return isSameFile(f.Path, restorePath(f.Path, f.ContentID))
}

// PlaceBackup puts a file or folder at its place on the backup. It returns false if the content has to be checked or copied with CopyToBackup.
func PlaceBackup(ctx context.Context, f history.FileState) (bool, error) {
	content := restorePath(f.Path, f.ContentID)

	if IsBackedUp(f) && (f.ContentID == "" || hasSize(content, f.Size)) {
		return true, nil
	}

	info, err := os.Stat(f.Path.AsFile().ToAbsolute())
	if err == nil && f.ContentID != "" && !info.IsDir() {
		return false, nil
	}

	err = RemoveFromBackup(ctx, history.PastPath{Path: f.Path})
	if err != nil {
		return false, err
	} else if isTaken(f.Path) {
		return false, wlerrors.Errorf("cannot back up [%s]: the folder at its place has files that are not in the history of the core", f.Path)
	} else if f.ContentID != "" && !hasContent(ctx, content, f.ContentID) {
		return false, nil
	}

	switch {
	case f.Path.IsDir():
		_, err = mkdir(f.Path)
	case f.ContentID == "":
		_, err = touch(f.Path, os.O_EXCL)
	default:
		err = link(content, f.Path)
	}

	return err == nil, err
}

// Download writes a file of a core to dest, and returns a modification time that identifies this version of the file.
// If current has the size and time of the version that the core has, it writes nothing and returns ErrFileNotModified.
type Download func(fileID string, current os.FileInfo, dest io.Writer) (time.Time, error)

// CopyToBackup puts files that have the same content ID at their place on the backup, and returns the ones that are there now. Files that the core no longer has are left out.
// A file that was changed on the disk of the core is returned with the content ID and size it really has.
func CopyToBackup(ctx context.Context, files []history.FileState, download Download) ([]history.FileState, error) {
	contentID := files[0].ContentID
	content := restorePath(files[0].Path, contentID)
	isAvailable := hasContent(ctx, content, contentID)

	if !isAvailable {
		i := slices.IndexFunc(files, func(f history.FileState) bool { return hasContent(ctx, f.Path, contentID) })
		if i != -1 {
			err := replaceWithLink(files[i].Path, content)
			if err != nil {
				return nil, err
			}

			isAvailable = true
		}
	}

	copied := make([]history.FileState, 0, len(files))
	errs := make([]error, 0, len(files))

	for _, f := range files {
		if !isAvailable {
			var err error

			f, err = downloadToRestore(ctx, f, download)
			if err != nil {
				errs = append(errs, wlerrors.Ignore(err, file_model.ErrFileNotFound))

				continue
			}

			isAvailable = f.ContentID == contentID
		}

		err := keepContent(ctx, history.PastPath{Path: f.Path, ContentIDs: []string{f.ContentID}})
		if err == nil {
			err = replaceWithLink(restorePath(f.Path, f.ContentID), f.Path)
		}

		if err == nil {
			copied = append(copied, f)
		}

		errs = append(errs, err)
	}

	return copied, errors.Join(errs...)
}

// downloadToRestore puts the content of a file into the restore folder, and returns the file with the content ID and size that it really has.
func downloadToRestore(ctx context.Context, f history.FileState, download Download) (history.FileState, error) {
	current, err := os.Stat(f.Path.ToAbsolute())
	if err != nil {
		current = nil
	}

	partial, err := touch(restorePath(f.Path, uuid.NewString()), os.O_EXCL)
	if err != nil {
		return f, err
	}

	defer removeSingle(partial.GetPortablePath()) //nolint:errcheck

	dest, err := partial.Writer()
	if err != nil {
		return f, err
	}

	defer dest.Close() //nolint:errcheck

	contentHash := sha256.New()

	version, err := download(f.FileID, current, io.MultiWriter(dest, contentHash))
	if wlerrors.Is(err, file_model.ErrFileNotModified) {
		f.Size = current.Size()
		f.ContentID, err = file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: f.Path}))

		return f, err
	} else if err != nil {
		return f, file_model.PortableError(err, partial.GetPortablePath())
	}

	err = dest.Close()
	if err != nil {
		return f, file_model.PortableError(err, partial.GetPortablePath())
	}

	f.Size = partial.Size()

	contentID := file_model.HashToContentID(contentHash)
	if contentID != f.ContentID {
		wlog.FromContext(ctx).Warn().Msgf("The content of [%s] on the core does not match its history, backing up what the core has", f.Path)

		err = os.Chtimes(partial.GetPortablePath().ToAbsolute(), version, version)
		if err != nil {
			return f, file_model.PortableError(err, partial.GetPortablePath())
		}

		f.ContentID = contentID
	}

	return f, rename(partial.GetPortablePath(), restorePath(f.Path, contentID))
}

// RemoveFromBackup removes a file or an empty folder from the backup, and keeps the content of the file in the restore folder. A folder that is not empty stays.
func RemoveFromBackup(ctx context.Context, past history.PastPath) error {
	err := keepContent(ctx, past)
	if err != nil {
		return err
	}

	return wlerrors.Ignore(removeSingle(past.Path.AsFile()), syscall.ENOTDIR)
}

// keepContent makes sure that the restore folder has the content of the file at a path. The content IDs are the ones that the file is expected to have.
func keepContent(ctx context.Context, past history.PastPath) error {
	info, err := os.Lstat(past.Path.AsFile().ToAbsolute())
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return file_model.PortableError(wlerrors.Ignore(err, os.ErrNotExist, syscall.ENOTDIR), past.Path)
	}

	if slices.ContainsFunc(past.ContentIDs, func(contentID string) bool { return isSameFile(past.Path, restorePath(past.Path, contentID)) }) {
		return nil
	}

	contentID, err := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: past.Path.AsFile()}))
	if err != nil {
		return err
	}

	content := restorePath(past.Path, contentID)
	if hasContent(ctx, content, contentID) {
		return nil
	}

	return replaceWithLink(past.Path, content)
}

// replaceWithLink makes dest a link to the file at source, in one step.
func replaceWithLink(source, dest file_system.Filepath) error {
	tmpLink := file_model.RestoreDirPath.Child(uuid.NewString(), false)

	err := link(source.AsFile(), tmpLink)
	if err != nil {
		return err
	}

	// A rename onto another link to the same file succeeds, but leaves both
	defer removeSingle(tmpLink) //nolint:errcheck

	return rename(tmpLink, dest)
}

// restorePath returns the place of a content in the restore folder of the core that a backup path belongs to.
func restorePath(backupPath file_system.Filepath, contentID string) file_system.Filepath {
	towerID, _, _ := strings.Cut(backupPath.RelPath, "/")

	return file_model.RestoreDirPath.Child(towerID, true).Child(contentID, false)
}

// hasContent reports whether the file at the given path exists and its content matches contentID.
func hasContent(ctx context.Context, path file_system.Filepath, contentID string) bool {
	if !isTaken(path) {
		return false
	}

	actualID, err := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: path}))

	return err == nil && actualID == contentID
}

func hasSize(path file_system.Filepath, size int64) bool {
	info, err := os.Stat(path.ToAbsolute())

	return err == nil && info.Size() == size
}

func isSameFile(a, b file_system.Filepath) bool {
	infoA, errA := os.Stat(a.AsFile().ToAbsolute())
	infoB, errB := os.Stat(b.AsFile().ToAbsolute())

	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// GetCoreFiles returns the files that a core has and the paths it no longer uses, with their places on the backup, and an error for each action it refuses.
func GetCoreFiles(ctx context.Context, core tower_model.Instance) (files []history.FileState, past []history.PastPath, refused []error, err error) {
	actions, err := db.GetBackup[history.FileAction](ctx, history.FileHistoryCollectionKey, core.TowerID)
	if err != nil {
		return nil, nil, nil, err
	}

	towers, err := db.GetBackup[tower_model.Instance](ctx, tower_model.TowerCollectionKey, core.TowerID)
	if err != nil {
		return nil, nil, nil, err
	}

	actions = slices.DeleteFunc(actions, func(a *history.FileAction) bool {
		// The history of a core can also have cache files, and the files of other servers if it was a backup before
		isForeign := slices.ContainsFunc(towers, func(t *tower_model.Instance) bool { return t.TowerID == a.TowerID && t.TowerID != core.TowerID })
		if isForeign || a.GetOriginPath().RootName() != file_model.UsersTreeKey {
			return true
		}

		err := translateBackupAction(a, core)
		if err != nil {
			refused = append(refused, err)
		}

		return err != nil
	})

	files, past = history.GetFileState(actions)

	files = slices.DeleteFunc(files, func(f history.FileState) bool {
		isUnknown := !f.Path.IsDir() && f.ContentID == "" && f.Size != 0
		if isUnknown {
			wlog.FromContext(ctx).Warn().Msgf("File [%s] is not backed up, the core has no content ID for it", f.Path)
		}

		return isUnknown
	})

	return files, past, refused, nil
}

// translateBackupAction changes the paths of a core's action to the places on the backup. It refuses names that would lead out of the folders of the core.
func translateBackupAction(action *history.FileAction, core tower_model.Instance) error {
	if action.ContentID != "" && (!isLocal(action.ContentID) || strings.Contains(action.ContentID, "/")) {
		return wlerrors.Errorf("refusing content ID [%s]", action.ContentID)
	}

	for _, path := range []*file_system.Filepath{&action.Filepath, &action.OriginPath, &action.DestinationPath} {
		if path.IsZero() {
			continue
		}

		relPath := path.AsFile().RelPath
		if path.RootName() != file_model.UsersTreeKey || !isLocal(relPath) {
			return wlerrors.Errorf("refusing path [%s], it is not in the users folder", path)
		}

		*path = file_model.BackupRootPath.Child(core.TowerID, true).Child(relPath, path.IsDir())
	}

	return nil
}

// isLocal reports whether a relative path is in its shortest form and stays inside of its folder.
func isLocal(relPath string) bool {
	return filepath.IsLocal(relPath) && filepath.Clean(relPath) == relPath
}

func loadFsBackup(ctx context_service.AppContext) error {
	ctx.Log().Debug().Msg("Loading backup file system")

	remotes, err := tower_model.GetRemotes(ctx)
	if err != nil {
		return err
	}

	for _, remote := range remotes {
		// Only load core remotes
		if remote.Role != tower_model.RoleCore {
			continue
		}

		remoteDir, err := ctx.FileService.InitBackupDirectory(ctx, remote)
		if err != nil {
			return err
		}

		files, _, _, err := GetCoreFiles(ctx, remote)
		if err != nil {
			return err
		}

		err = RefreshBackupTree(ctx, remoteDir, slices.DeleteFunc(files, func(f history.FileState) bool { return !isTaken(f.Path) }))
		if err != nil {
			return err
		}
	}

	return nil
}

// RefreshBackupTree makes the file tree below the folder of a core consist of the given files, parents first. All of them have to be on disk.
func RefreshBackupTree(ctx context_service.AppContext, coreFolder *file_model.WeblensFileImpl, files []history.FileState) error {
	fs := ctx.FileService.(*ServiceImpl)

	expected := make(map[file_system.Filepath]history.FileState, len(files))
	for _, f := range files {
		expected[f.Path] = f
	}

	// A file ID can only be in the tree once, so the old places go first
	err := coreFolder.RecursiveMap(func(file *file_model.WeblensFileImpl) error {
		f, ok := expected[file.GetPortablePath()]
		if file == coreFolder || ok && (f.FileID == "" || f.FileID == file.ID()) && (file.IsDir() || f.Size == file.Size()) {
			return nil
		}

		return fs.forget(ctx, file)
	})
	if err != nil {
		return err
	}

	folders := map[file_system.Filepath]*file_model.WeblensFileImpl{coreFolder.GetPortablePath(): coreFolder}

	for _, f := range files {
		if f.Path == coreFolder.GetPortablePath() {
			continue
		}

		parent, ok := folders[f.Path.Dir()]
		if !ok {
			continue
		}

		file, err := parent.GetChild(f.Path.Filename())
		if err != nil {
			file = file_model.NewWeblensFile(file_model.NewFileOptions{Path: f.Path, FileID: f.FileID, ContentID: f.ContentID, GenerateID: f.FileID == ""})

			err = file.SetParent(parent)
			if err != nil {
				return err
			}

			err = fs.AddFile(ctx, file)
			if err != nil {
				return err
			}
		}

		if file.IsDir() {
			folders[f.Path] = file
		}
	}

	// What else is on disk is not a file of the core
	for _, folder := range folders {
		folder.SetChildrenLoaded()
	}

	return nil
}
