package file

import (
	"context"
	"io"
	"os"
	"syscall"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// EnsureBackupRestoreFile returns the restore file holding contentID for a tower, calling download to write it if there is no intact copy.
func EnsureBackupRestoreFile(ctx context.Context, contentID, remoteTowerID string, download func(dest io.Writer) error) (*file_model.WeblensFileImpl, error) {
	restorePath := file_model.RestoreDirPath.Child(remoteTowerID, true).Child(contentID, false)

	if !hasContent(ctx, restorePath, contentID) {
		err := writeAtomic(restorePath, download)
		if err != nil {
			return nil, err
		}
	}

	return file_model.NewWeblensFile(file_model.NewFileOptions{Path: restorePath, ContentID: contentID}), nil
}

// hasContent reports whether the file at the given path exists and its content matches contentID.
func hasContent(ctx context.Context, filepath file_system.Filepath, contentID string) bool {
	if !exists(filepath) {
		return false
	}

	actualID, err := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: filepath}))

	return err == nil && actualID == contentID
}

// HasBackup reports whether the backup of a tower has the file at path, with the right content.
func HasBackup(ctx context.Context, path file_system.Filepath, size int64, contentID, remoteTowerID string) bool {
	info, err := os.Stat(path.ToAbsolute())
	if err != nil {
		return false
	}

	// A link to the restore file does not have to be read. Incomplete restore files have the wrong size.
	restoreInfo, err := os.Stat(file_model.RestoreDirPath.Child(remoteTowerID, true).Child(contentID, false).ToAbsolute())
	if err == nil && os.SameFile(info, restoreInfo) && info.Size() == size {
		return true
	}

	return hasContent(ctx, path, contentID)
}

// EnsureBackupFolder returns the folder at path, creating it and its parents if the backup does not have them. A new folder gets a new ID if id is empty.
func EnsureBackupFolder(ctx context_service.AppContext, path file_system.Filepath, id string) (*file_model.WeblensFileImpl, error) {
	info, err := os.Stat(path.AsFile().ToAbsolute())
	if err == nil && !info.IsDir() {
		err = DiscardBackup(ctx, path)
		if err != nil {
			return nil, err
		}
	}

	folder, err := findBackup(ctx, path)
	if err != nil {
		return nil, err
	}

	if folder == nil {
		parent, err := EnsureBackupFolder(ctx, path.Dir(), "")
		if err != nil {
			return nil, err
		}

		folder = file_model.NewWeblensFile(file_model.NewFileOptions{Path: path, FileID: id, GenerateID: id == ""})

		err = folder.SetParent(parent)
		if err != nil {
			return nil, err
		}

		err = ctx.FileService.AddFile(ctx, folder)
		if err != nil {
			return nil, err
		}
	}

	return folder, wlerrors.WithStack(os.MkdirAll(path.ToAbsolute(), os.ModePerm))
}

// MoveBackup moves a file or folder on the backup, replacing what is at the new path. A file that it cannot move is discarded, and has to be copied again.
func MoveBackup(ctx context_service.AppContext, oldPath, newPath file_system.Filepath) error {
	file, err := findBackup(ctx, oldPath)
	if err != nil || oldPath == newPath {
		return err
	} else if file == nil || !file.Exists() {
		return DiscardBackup(ctx, oldPath)
	}

	newParent, err := EnsureBackupFolder(ctx, newPath.Dir(), "")
	if err != nil {
		return err
	}

	err = DiscardBackup(ctx, newPath)
	if err != nil {
		return err
	} else if exists(newPath) {
		return DiscardBackup(ctx, oldPath)
	}

	if oldPath.Dir() != newPath.Dir() {
		err = ctx.FileService.MoveFiles(ctx, []*file_model.WeblensFileImpl{file}, newParent)
		if err != nil {
			return err
		}
	}

	if file.GetPortablePath() != newPath {
		return ctx.FileService.RenameFile(ctx, file, newPath.Filename())
	}

	return nil
}

// DiscardBackup removes what the backup has at path, if anything. A folder that is not in the file tree is only removed if it is empty.
func DiscardBackup(ctx context_service.AppContext, path file_system.Filepath) error {
	file, err := findBackup(ctx, path)
	if err != nil {
		return err
	} else if file != nil {
		return ctx.FileService.DeleteFiles(ctx, file)
	}

	err = os.Remove(path.AsFile().ToAbsolute())

	return wlerrors.WithStack(wlerrors.Ignore(err, os.ErrNotExist, os.ErrExist, syscall.ENOTDIR))
}

// findBackup returns the file at path in the file tree, or nil if there is none.
func findBackup(ctx context_service.AppContext, path file_system.Filepath) (*file_model.WeblensFileImpl, error) {
	file, err := ctx.FileService.GetFileByFilepath(ctx, path)

	return file, wlerrors.Ignore(err, file_model.ErrFileNotFound, file_model.ErrDirectoryRequired)
}

// IsBackupTowerRoot checks if the given path is a backup tower root directory.
// Backup paths are in the form of BACKUP:<tower_id>/<path>
// So we check if the root name is BACKUP and the parent of the path is the root (i.e. BACKUP:)
func IsBackupTowerRoot(path file_system.Filepath) bool {
	return path.RootName() == file_model.BackupTreeKey && !path.IsRoot() && path.Dir().IsRoot()
}

// TranslateBackupPath translates a user path to its corresponding backup path for a given tower.
func TranslateBackupPath(ctx context_service.AppContext, path file_system.Filepath, core tower_model.Instance) (file_system.Filepath, error) {
	if path.RootName() == file_model.BackupTreeKey {
		// Already a backup path
		return path, nil
	}

	if path.RootName() != file_model.UsersTreeKey {
		return file_system.Filepath{}, wlerrors.Errorf("Path %s is not a user path", path)
	}

	newPath, err := path.ReplacePrefix(file_model.UsersRootPath, file_model.BackupRootPath.Child(core.TowerID, true))
	if err != nil {
		return file_system.Filepath{}, err
	}

	ctx.Log().Trace().Msgf("Translating path %s -> %s", path, newPath)

	return newPath, nil
}

func loadFsTransactionBackup(ctx context.Context) error {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("not an app context")
	}

	appCtx.Log().Debug().Msg("Loading backup file system")

	backupRoot, err := appCtx.FileService.GetFileByID(ctx, file_model.BackupTreeKey)
	if err != nil {
		return err
	}

	remotes, err := tower_model.GetRemotes(ctx)
	if err != nil {
		return err
	}

	for _, remote := range remotes {
		// Only load core remotes
		if remote.Role != tower_model.RoleCore {
			continue
		}

		lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{ActiveOnly: true, TowerID: remote.TowerID})
		if err != nil {
			return err
		}

		fpMap := make(map[file_system.Filepath]history.FileAction, len(lifetimes))

		for _, lt := range lifetimes {
			a := lt.Actions[len(lt.Actions)-1]

			if a.ActionType == history.FileDelete {
				continue
			}

			a.ContentID = lt.Actions[0].ContentID

			translatedPath, err := TranslateBackupPath(appCtx, a.GetRelevantPath(), remote)
			if err != nil {
				return err
			}

			fpMap[translatedPath] = a
		}

		remoteDir, err := appCtx.FileService.CreateFolder(ctx, backupRoot, remote.TowerID)
		if err != nil && !wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
			return err
		} else if err != nil {
			remoteDir = file_model.NewWeblensFile(file_model.NewFileOptions{
				Path:   backupRoot.GetPortablePath().Child(remote.TowerID, true),
				FileID: remote.TowerID,
			})

			err = remoteDir.SetParent(backupRoot)
			if err != nil {
				return err
			}

			err = appCtx.FileService.AddFile(ctx, remoteDir)
			if err != nil {
				return err
			}
		}

		restorePath := file_model.RestoreDirPath.Child(remote.TowerID, true)
		if !exists(restorePath) {
			appCtx.Log().Debug().Msgf("Creating restore path [%s]", restorePath.ToAbsolute())

			_, err = mkdir(restorePath)
			if err != nil {
				return err
			}
		}

		err = LoadFilesRecursively(appCtx, remoteDir)
		if err != nil {
			return err
		}
	}

	return nil
}
