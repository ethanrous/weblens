// Package file provides services for managing files, folders, and file operations in the Weblens system.
package file

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	tag_model "github.com/ethanrous/weblens/models/tag"
	takeout_model "github.com/ethanrous/weblens/models/takeout"
	task_model "github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/cryptography"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/rs/zerolog"
)

var _ file_model.Service = &ServiceImpl{}

// ServiceImpl implements the FileService interface for managing files and directories.
type ServiceImpl struct {
	contentIDCache map[string]*file_model.WeblensFileImpl
	contentIDLock  sync.RWMutex
	fileTaskLink   map[string][]*task_model.Task
	fileTaskLock   sync.RWMutex
	files          map[string]*file_model.WeblensFileImpl
	treeLock       sync.RWMutex
}

// FolderCoverPair represents a mapping between a folder and its cover image.
type FolderCoverPair struct {
	FolderID  string `bson:"folderID"`
	ContentID string `bson:"coverID"`
}

// NewFileService creates and initializes a new FileService instance.
func NewFileService(
	_ context.Context,
) (*ServiceImpl, error) {
	fs := &ServiceImpl{
		fileTaskLink: make(map[string][]*task_model.Task),
		files:        make(map[string]*file_model.WeblensFileImpl),
	}

	return fs, nil
}

// Size returns the total size of files in the specified tree.
func (fs *ServiceImpl) Size(_ string) int64 {
	// tree := fs.trees[treeAlias]
	// if tree == nil {
	// 	return -1
	// }
	//
	// return tree.GetRoot().Size()
	return -1
}

// AddFile adds one or more files to the file service and their parent directories.
func (fs *ServiceImpl) AddFile(ctx context.Context, files ...*file_model.WeblensFileImpl) (err error) {
	for _, f := range files {
		newID := f.ID()
		if newID == "" {
			return wlerrors.WithStack(file_model.ErrNoFileID)
		} else if !f.IsDir() && f.Size() != 0 && f.GetContentID() == "" && f.GetPortablePath().RootName() == file_model.UsersTreeKey {
			return wlerrors.Wrapf(file_model.ErrNoContentID, "failed to add [%s] to file service", f.GetPortablePath())
		}

		// Ensure the file has a parent directory
		p := f.GetParent()
		if p == nil {
			return wlerrors.Wrapf(file_model.ErrNoParent, "failed to add file [%s] to file service", f.GetPortablePath())
		}

		// Check for existing file with the same ID
		if _, exists := fs.getFileInternal(f.ID()); exists {
			wlog.FromContext(ctx).Warn().CallerSkipFrame(1).Msgf("File [%s] already exists in file service, skipping", f.GetPortablePath())

			continue
		}

		// Add the file to its parent directory if not already present
		if _, err = p.GetChild(f.GetPortablePath().Filename()); err != nil {
			err = p.AddChild(f)
			if err != nil {
				return err
			}
		}

		fs.setFileInternal(f.ID(), f)

		wlog.FromContext(ctx).Trace().Msgf("Added file [%s] to file service with id [%s] (%p)", f.GetPortablePath(), f.ID(), f)
	}

	return nil
}

// GetFileByID retrieves a file by its unique identifier.
func (fs *ServiceImpl) GetFileByID(ctx context.Context, id string) (*file_model.WeblensFileImpl, error) {
	f, ok := fs.getFileInternal(id)

	if ok {
		if f.ID() != id {
			return nil, wlerrors.Errorf("Mismatched fileID getting file by id %s != %s", f.ID(), id)
		}

		return f, nil
	}

	path, err := journal.GetLatestPathByID(ctx, id)
	if err != nil {
		return nil, wlerrors.WrapStatus(http.StatusNotFound, wlerrors.Wrap(file_model.ErrFileNotFound, err.Error()))
	}

	return fs.GetFileByFilepath(ctx, path)
}

// GetFileByFilepath retrieves a file by its portable filepath, optionally loading directories as needed.
func (fs *ServiceImpl) GetFileByFilepath(ctx context.Context, filepath file_system.Filepath, dontLoadNew ...bool) (*file_model.WeblensFileImpl, error) {
	root, err := fs.GetFileByID(ctx, filepath.RootName())
	if err != nil {
		return nil, fmt.Errorf("failed to get root file [%s]: %w", filepath.RootName(), err)
	}

	childFile := root

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, wlerrors.WithStack(context_service.ErrNoContext)
	}

	shouldLoadNew := true
	if len(dontLoadNew) != 0 && dontLoadNew[0] {
		shouldLoadNew = false
	}

	for child := range strings.SplitSeq(filepath.RelPath, "/") {
		if child == "" {
			continue
		}

		if !childFile.ChildrenLoaded() && shouldLoadNew {
			_, err = loadOneDirectory(appCtx, childFile)
			if err != nil {
				return nil, err
			}
		} else if !shouldLoadNew {
			return nil, wlerrors.ReplaceStack(wlerrors.Errorf("failed to load childFile [%s]: %w", childFile.GetPortablePath().String(), file_model.ErrFileNotFound))
		}

		childFile, err = childFile.GetChild(child)
		if err != nil {
			return nil, err
		}
	}

	return childFile, nil
}

// GetFileByContentID retrieves a file by its content identifier.
func (fs *ServiceImpl) GetFileByContentID(ctx context.Context, contentID string) (*file_model.WeblensFileImpl, error) {
	media, err := media_model.GetMediaByContentID(ctx, contentID)
	if err != nil {
		return nil, err
	}

	for _, fID := range media.FileIDs {
		f, err := fs.GetFileByID(ctx, fID)
		if err != nil {
			if wlerrors.Is(err, file_model.ErrFileNotFound) {
				continue // Skip files that are not found
			}

			return nil, err // Return other errors
		}

		if f.GetContentID() == media.ContentID {
			return f, nil
		}

		return nil, wlerrors.Errorf("file [%s] does not match media content ID [%s]", f.GetPortablePath(), media.ContentID)
	}

	return nil, wlerrors.Errorf("Failed getting file from media: %w", file_model.ErrFileNotFound)
}

// CreateFile creates a new file in the specified parent directory with optional initial data.
func (fs *ServiceImpl) CreateFile(ctx context.Context, parent *file_model.WeblensFileImpl, filename string, data ...[]byte) (
	*file_model.WeblensFileImpl, error,
) {
	if err := cryptography.ValidateFilename(filename); err != nil {
		return nil, wlerrors.Errorf("invalid filename: %w", err)
	}

	return fs.createIn(ctx, parent, func() (*file_model.WeblensFileImpl, error) {
		newF, err := touch(parent.GetPortablePath().Child(filename, false), os.O_EXCL)
		if err != nil || len(data) == 0 {
			return newF, err
		}

		for _, d := range data {
			_, err = newF.Write(d)
			if err != nil {
				return nil, err
			}
		}

		wlog.FromContext(ctx).Trace().Msgf("Generating content ID for new file [%s] (size now %d ## %d)", newF.GetPortablePath(), newF.Size(), len(data))

		_, err = file_model.GenerateContentID(ctx, newF)

		return newF, err
	})
}

// CreateFolder creates a new folder in the specified parent directory.
func (fs *ServiceImpl) CreateFolder(ctx context.Context, parent *file_model.WeblensFileImpl, folderName string) (*file_model.WeblensFileImpl, error) {
	if err := cryptography.ValidateFilename(folderName); err != nil {
		return nil, wlerrors.Errorf("invalid folder name: %w", err)
	}

	return fs.createIn(ctx, parent, func() (*file_model.WeblensFileImpl, error) {
		return mkdir(parent.GetPortablePath().Child(folderName, true))
	})
}

// MoveFiles moves one or more files to a destination folder. The lock keeps the free names it picks from other changes to the folder.
func (fs *ServiceImpl) MoveFiles(ctx context.Context, files []*file_model.WeblensFileImpl, destFolder *file_model.WeblensFileImpl) error {
	err := refuseUserDirectories(files...)
	if err != nil {
		return err
	}

	return destFolder.WithLock(func() error {
		for _, file := range files {
			if file.IsDir() && file.GetPortablePath().IsParentOf(destFolder.GetPortablePath()) {
				return wlerrors.Statusf(http.StatusBadRequest, "cannot move folder [%s] into itself", file.GetPortablePath())
			}
		}

		return db.WithTransaction(ctx, func(ctx context.Context) error {
			return fs.moveFilesWithTransaction(ctx, files, destFolder)
		})
	})
}

// DeleteFiles removes files being pointed to from the tree and moves them to the restore tree.
func (fs *ServiceImpl) DeleteFiles(ctx context.Context, files ...*file_model.WeblensFileImpl) error {
	// A client that stops waiting does not cancel the delete
	ctx = context.WithoutCancel(ctx)

	err := refuseUserDirectories(files...)
	if err != nil {
		return err
	}

	if len(files) == 0 {
		return nil
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	if local.Role == tower_model.RoleBackup {
		for _, file := range files {
			err = fs.discardFile(ctx, file)
			if err != nil {
				return err
			}
		}

		return nil
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get app context from context")
	}

	_, skipJournal := ctx.Value(SkipJournalKey).(bool)

	// Only files in memory are journaled and linked to the restore tree
	loadCtx := appCtx.WithValue(doFileCreationContextKey{}, true)
	paths := make(map[string]file_system.Filepath, len(files))

	// This can hash large files, which can take longer than a transaction may
	for _, file := range files {
		paths[file.ID()] = file.GetPortablePath()

		err = file.RecursiveMap(func(f *file_model.WeblensFileImpl) error {
			if !f.IsDir() && skipJournal {
				return nil
			} else if !f.IsDir() {
				return checkContent(ctx, f)
			}

			return f.WithLock(func() error { return addMissingChildren(loadCtx, f) })
		})
		if err != nil {
			return err
		}
	}

	// Another request can have deleted or moved a file in the meantime
	files = wlslices.Filter(files, func(file *file_model.WeblensFileImpl) bool {
		_, ok := fs.getFileInternal(file.ID())

		return ok && file.GetPortablePath() == paths[file.ID()]
	})
	if len(files) == 0 {
		return nil
	}

	var notifs [][]websocket_mod.WsResponseInfo

	err = db.WithTransaction(ctx, func(ctx context.Context) (err error) {
		notifs, err = deleteFilesWithTransaction(ctx, files)

		return err
	})
	if err != nil {
		return err
	}

	var errs []error

	for i, file := range files {
		err = file.GetParent().WithLock(func() error {
			if _, ok := fs.getFileInternal(file.ID()); !ok {
				return nil
			}

			return fs.discardFile(ctx, file)
		})
		if err != nil {
			errs = append(errs, err)

			continue
		}

		appCtx.Notify(ctx, notifs[i]...)
	}

	// All files *should* share the same parent: the trash folder, so pulling
	// just the first one to do the update on will work fine.
	errs = append(errs, fs.notifyResized(ctx, appCtx, files[0].GetParent()))

	return errors.Join(errs...)
}

// restorePair tracks a file to be restored along with its destination parent.
type restorePair struct {
	parent *file_model.WeblensFileImpl
	fileID string
}

// RestoreFiles restores files to a previous state from their history at the specified time.
// It reconstructs past file states and hard-links content from the RESTORE tree back into the USERS tree.
func (fs *ServiceImpl) RestoreFiles(ctx context.Context, ids []string, newParent *file_model.WeblensFileImpl, restoreTime time.Time) error {
	queue := make([]restorePair, 0, len(ids))
	for _, id := range ids {
		queue = append(queue, restorePair{parent: newParent, fileID: id})
	}

	actions := make([]history.FileAction, 0)
	restoredFiles := make([]*file_model.WeblensFileImpl, 0)

	// Actions created during a transaction automatically get an event ID and timestamp, so we don't need to set those manually here
	err := db.WithTransaction(ctx, func(ctx context.Context) error {
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]

			pastFile, err := journal.GetPastFileByID(ctx, current.fileID, restoreTime)
			if err != nil {
				return wlerrors.Wrapf(err, "failed to get past file [%s] at time [%s]", current.fileID, restoreTime)
			}

			restoredFile, restoreAction, err := fs.restoreFile(ctx, pastFile, current.parent)
			if wlerrors.Is(err, file_model.ErrFileNotFound) && current.parent != newParent {
				wlog.FromContext(ctx).Warn().Err(err).Msgf("Restoring a folder without [%s]", pastFile.GetPortablePath())

				continue
			} else if err != nil {
				return err
			}

			actions = append(actions, restoreAction)
			restoredFiles = append(restoredFiles, restoredFile)

			// Enqueue children for restoration
			for _, child := range pastFile.GetChildren() {
				queue = append(queue, restorePair{parent: restoredFile, fileID: child.ID()})
			}
		}

		err := history.SaveActions(ctx, actions)
		if err != nil {
			return wlerrors.Wrap(err, "failed to save restore actions")
		}

		return nil
	})
	if err != nil {
		return err
	}

	err = fs.ResizeUp(ctx, newParent)
	if err != nil {
		return err
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get app context")
	}

	parentInfo, err := reshape.WeblensFileToFileInfo(ctx, newParent)
	if err != nil {
		return err
	}

	notifs := notify.NewFileNotification(ctx, parentInfo, websocket_mod.FileUpdatedEvent)
	for _, f := range restoredFiles {
		fInfo, infoErr := reshape.WeblensFileToFileInfo(ctx, f)
		if infoErr != nil {
			continue
		}

		notifs = append(notifs, notify.NewFileNotification(ctx, fInfo, websocket_mod.FileCreatedEvent)...)
	}

	appCtx.Notify(ctx, notifs...)

	return nil
}

// RestoreHistory replays a series of file actions to restore file history.
func (fs *ServiceImpl) RestoreHistory(ctx context.Context, actions []*history.FileAction) error { //nolint:revive
	return wlerrors.New("not implemented")
}

// NewZip creates a new zip file for archiving purposes.
func (fs *ServiceImpl) NewZip(ctx context.Context, zipName string, owner *user_model.User) (*file_model.WeblensFileImpl, error) { //nolint:revive
	newZipPath := file_model.ZipsDirPath.Child(zipName, false)

	zipsDir, err := fs.GetFileByFilepath(ctx, file_model.ZipsDirPath)
	if err != nil {
		return nil, err
	}

	newZip := file_model.NewWeblensFile(file_model.NewFileOptions{Path: newZipPath, GenerateID: true})

	err = newZip.CreateSelf()
	if err != nil {
		return nil, err
	}

	err = newZip.SetParent(zipsDir)
	if err != nil {
		return nil, err
	}

	err = fs.AddFile(ctx, newZip)
	if err != nil {
		return nil, err
	}

	return newZip, nil
}

// GetZip retrieves a zip file by its identifier.
func (fs *ServiceImpl) GetZip(ctx context.Context, id string) (*file_model.WeblensFileImpl, error) {
	zipPath := file_model.ZipsDirPath.Child(id, false)
	f, err := fs.GetFileByFilepath(ctx, zipPath)

	return f, err
}

// DeleteZips permanently deletes all finished zip files from the takeout cache.
func (fs *ServiceImpl) DeleteZips(ctx context.Context) error {
	return fs.DeleteZipsWithPrefix(ctx, "")
}

// DeleteZipsWithPrefix permanently deletes the zip files whose name starts with prefix from the takeout cache.
// It keeps zips without a takeout record, because those are still being written.
func (fs *ServiceImpl) DeleteZipsWithPrefix(ctx context.Context, prefix string) error {
	zipFolder, err := fs.GetFileByFilepath(ctx, file_model.ZipsDirPath)
	if err != nil {
		return err
	}

	zipPaths, err := getChildFilepaths(file_model.ZipsDirPath)
	if err != nil {
		return err
	}

	for _, zip := range zipFolder.GetChildren() {
		if !strings.HasPrefix(zip.Name(), prefix) {
			continue
		}

		_, err := takeout_model.GetZip(ctx, zip.ID())
		if db.IsNotFound(err) {
			continue
		} else if err != nil {
			return err
		}

		if err := fs.DeleteCacheFile(ctx, zip); err != nil {
			return err
		}
	}

	for _, zipPath := range zipPaths {
		// Zips from before a restart are on disk, but not in the file tree.
		_, err := zipFolder.GetChild(zipPath.Filename())
		if err == nil || !strings.HasPrefix(zipPath.Filename(), prefix) {
			continue
		}

		if err := remove(zipPath); err != nil {
			return err
		}
	}

	return nil
}

// RenameFile changes the name of a file and updates its path in the file service.
func (fs *ServiceImpl) RenameFile(ctx context.Context, file *file_model.WeblensFileImpl, newName string) error {
	if err := cryptography.ValidateFilename(newName); err != nil {
		return wlerrors.Errorf("invalid filename: %w", err)
	}

	err := refuseUserDirectories(file)
	if err != nil {
		return err
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.WithStack(context_service.ErrNoContext)
	}

	// Database lookups come first, so their errors leave the file unchanged.
	fInfo, err := reshape.WeblensFileToFileInfo(ctx, file)
	if err != nil {
		return err
	}

	// Only children in memory get a history entry
	err = fs.RecursiveEnsureChildrenLoaded(ctx, file)
	if err != nil {
		return err
	}

	oldPath := file.GetPortablePath()
	ctx = history.WithFileEvent(ctx)

	actions, err := moveActions(ctx, file, oldPath.Dir().Child(newName, oldPath.IsDir()))
	if err != nil {
		return err
	}

	appCtx.Log().Debug().Msgf("Renaming file [%s] to [%s]", oldPath, newName)

	parent := file.GetParent()

	err = parent.RenameChild(file, newName)
	if err != nil {
		return err
	}

	err = db.WithTransaction(ctx, func(ctx context.Context) error {
		return history.SaveActions(ctx, actions)
	})
	if err != nil {
		return errors.Join(err, parent.RenameChild(file, oldPath.Filename()))
	}

	parent.SetModifiedTime(time.Now())

	fInfo.PortablePath = file.GetPortablePath().String()

	notif := notify.NewFileNotification(ctx, fInfo, websocket_mod.FileUpdatedEvent)
	appCtx.Notify(ctx, notif...)

	return nil
}

// GetChildren retrieves all child files of a directory, loading them if necessary.
func (fs *ServiceImpl) GetChildren(ctx context.Context, folder *file_model.WeblensFileImpl) ([]*file_model.WeblensFileImpl, error) {
	if !folder.IsDir() {
		return nil, wlerrors.WithStack(file_model.ErrDirectoryRequired)
	}

	if !folder.ChildrenLoaded() {
		appCtx, ok := context_service.FromContext(ctx)
		if !ok {
			return nil, wlerrors.WithStack(context_service.ErrNoContext)
		}

		appCtx = appCtx.WithValue(doFileCreationContextKey{}, true)

		_, err := loadOneDirectory(appCtx, folder)
		if err != nil {
			return nil, err
		}
	}

	return folder.GetChildren(), nil
}

// RecursiveEnsureChildrenLoaded loads everything below a directory. A regular file has nothing to load.
func (fs *ServiceImpl) RecursiveEnsureChildrenLoaded(ctx context.Context, file *file_model.WeblensFileImpl) error {
	return file.RecursiveMap(func(f *file_model.WeblensFileImpl) error {
		if !f.IsDir() {
			return nil
		}

		_, err := fs.GetChildren(ctx, f)

		return err
	})
}

// InitBackupDirectory returns the folder that holds the files of a core, and creates it and its restore folder if they are missing.
func (fs *ServiceImpl) InitBackupDirectory(ctx context.Context, core tower_model.Instance) (*file_model.WeblensFileImpl, error) {
	backupRoot, err := fs.GetFileByID(ctx, file_model.BackupTreeKey)
	if err != nil {
		return nil, err
	}

	backupDir, err := backupRoot.GetChild(core.TowerID)
	if err == nil {
		return backupDir, nil
	}

	backupPath := backupRoot.GetPortablePath().Child(core.TowerID, true)

	for _, path := range []file_system.Filepath{backupPath, file_model.RestoreDirPath.Child(core.TowerID, true)} {
		_, err = mkdir(path)
		if err != nil && !wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
			return nil, err
		}
	}

	backupDir = file_model.NewWeblensFile(file_model.NewFileOptions{Path: backupPath, FileID: core.TowerID})

	err = backupDir.SetParent(backupRoot)
	if err != nil {
		return nil, err
	}

	return backupDir, fs.AddFile(ctx, backupDir)
}

// AddTask associates a task with a file for tracking purposes.
func (fs *ServiceImpl) AddTask(f *file_model.WeblensFileImpl, t *task_model.Task) error {
	fs.fileTaskLock.Lock()
	defer fs.fileTaskLock.Unlock()

	tasks, ok := fs.fileTaskLink[f.ID()]
	if !ok {
		tasks = []*task_model.Task{}
	} else if slices.Contains(tasks, t) {
		return file_model.ErrFileAlreadyHasTask
	}

	fs.fileTaskLink[f.ID()] = append(tasks, t)

	return nil
}

// RemoveTask removes a task from the file's task list.
func (fs *ServiceImpl) RemoveTask(f *file_model.WeblensFileImpl, t *task_model.Task) error {
	fs.fileTaskLock.Lock()
	defer fs.fileTaskLock.Unlock()

	tasks, ok := fs.fileTaskLink[f.ID()]
	if !ok {
		return file_model.ErrFileNoTask
	}

	i := slices.Index(tasks, t)
	if i == -1 {
		return file_model.ErrFileNoTask
	}

	fs.fileTaskLink[f.ID()] = slices.Delete(tasks, i, i+1)

	return nil
}

// GetTasks returns all tasks associated with a file.
func (fs *ServiceImpl) GetTasks(f *file_model.WeblensFileImpl) []*task_model.Task {
	fs.fileTaskLock.RLock()
	defer fs.fileTaskLock.RUnlock()

	return fs.fileTaskLink[f.ID()]
}

// ResizeUp updates the size of parent directories when a file changes.
func (fs *ServiceImpl) ResizeUp(ctx context.Context, f *file_model.WeblensFileImpl) error {
	// ctx.Log().Trace().Msgf("Resizing up [%s]", f.GetPortablePath())
	// tree := fs.trees[f.GetPortablePath().RootName()]
	// if tree == nil {
	// 	return nil
	// }
	//
	// err := tree.ResizeUp(f, event, nil)
	//
	// if err != nil {
	// 	return err
	// }
	//
	// return nil
	f, err := fs.GetFileByID(ctx, file_model.UsersTreeKey)
	if err != nil {
		return err
	}

	f.Size()

	return nil
}

// CreateUserHome initializes a home directory and trash for a new user.
func (fs *ServiceImpl) CreateUserHome(ctx context.Context, user *user_model.User) error {
	if user.Username == "" {
		return wlerrors.Wrapf(user_model.ErrUsernameTooShort, "failed to create home folder for user")
	}

	parent, err := fs.GetFileByID(ctx, file_model.UsersTreeKey)
	if err != nil {
		return err
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.ReplaceStack(context_service.ErrNoContext)
	}

	appCtx = appCtx.WithValue(doFileCreationContextKey{}, true)

	home, err := fs.CreateFolder(ctx, parent, user.GetUsername())
	if wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		home, err = fs.GetFileByFilepath(appCtx, file_model.UsersRootPath.Child(user.GetUsername(), true))
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	user.HomeID = home.ID()

	trash, err := fs.CreateFolder(appCtx, home, file_model.UserTrashDirName)
	if wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		trash, err = fs.GetFileByFilepath(appCtx, home.GetPortablePath().Child(file_model.UserTrashDirName, true))
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	user.TrashID = trash.ID()

	err = fs.AddFile(appCtx, home, trash)
	if err != nil {
		return wlerrors.Wrapf(err, "failed to add home and trash for user [%s]", user.GetUsername())
	}

	return nil
}

func (fs *ServiceImpl) getFileInternal(id string) (*file_model.WeblensFileImpl, bool) {
	fs.treeLock.RLock()
	defer fs.treeLock.RUnlock()

	f, ok := fs.files[id]

	return f, ok
}

func (fs *ServiceImpl) setFileInternal(id string, f *file_model.WeblensFileImpl) {
	fs.treeLock.Lock()
	defer fs.treeLock.Unlock()

	fs.files[id] = f
}

// SkipJournalKey can be set in the context to skip journaling for file operations.
const SkipJournalKey = "skipJournal"

// createIn creates a file or folder on disk and adds it to parent. A load of parent sees it only after both.
func (fs *ServiceImpl) createIn(ctx context.Context, parent *file_model.WeblensFileImpl, create func() (*file_model.WeblensFileImpl, error)) (newF *file_model.WeblensFileImpl, err error) {
	err = parent.WithLock(func() error {
		newF, err = create()
		if err != nil {
			return err
		}

		return fs.createCommon(ctx, newF, parent)
	})
	if err != nil {
		return nil, err
	}

	return newF, nil
}

// createCommon contains common logic for creating files and folders.
// This includes setting the parent, adding to the parent's children, journaling the creation action, and notifying listeners.
func (fs *ServiceImpl) createCommon(ctx context.Context, newF, parent *file_model.WeblensFileImpl) error {
	err := newF.SetParent(parent)
	if err != nil {
		return err
	}

	err = parent.AddChild(newF)
	if err != nil {
		return err
	}

	if _, ok := history.FileEventFromContext(ctx); !ok {
		ctx = history.WithFileEvent(ctx)
	}

	action := history.NewCreateAction(ctx, newF)

	_, ok := ctx.Value(SkipJournalKey).(bool)
	if !ok {
		err = history.SaveAction(ctx, &action)
		if err != nil {
			return err
		}
	}

	newF.SetID(action.FileID)

	err = fs.AddFile(ctx, newF)
	if err != nil {
		return err
	}

	notifier, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get notifier from context")
	}

	fInfo, err := reshape.WeblensFileToFileInfo(ctx, newF)
	if err != nil {
		return err
	}

	notif := notify.NewFileNotification(ctx, fInfo, websocket_mod.FileCreatedEvent)
	notifier.Notify(ctx, notif...)

	context_mod.ToZ(ctx).Log().Trace().Func(func(e *zerolog.Event) {
		e.Msgf("Created file at [%s] with id [%s]", newF.GetPortablePath().ToAbsolute(), newF.ID())
	})

	return nil
}

// moveActions returns the history entries for moving a file to newPath, one for the file and one for each descendant in memory.
func moveActions(ctx context.Context, file *file_model.WeblensFileImpl, newPath file_system.Filepath) ([]history.FileAction, error) {
	actions := []history.FileAction{}

	if _, skipJournal := ctx.Value(SkipJournalKey).(bool); skipJournal {
		return actions, nil
	}

	oldPath := file.GetPortablePath()

	err := file.RecursiveMap(func(f *file_model.WeblensFileImpl) error {
		origin := f.GetPortablePath()

		destination, err := origin.ReplacePrefix(oldPath, newPath)
		if err != nil {
			return err
		}

		actions = append(actions, history.NewMoveAction(ctx, origin, destination, f))

		return nil
	})

	return actions, err
}

func (fs *ServiceImpl) moveFilesWithTransaction(ctx context.Context, files []*file_model.WeblensFileImpl, destFolder *file_model.WeblensFileImpl) error {
	if len(files) == 0 {
		return nil
	}

	notifier, ok := context_service.FromContext(ctx)
	if !ok {
		return wlerrors.New("failed to get notifier from context")
	}

	oldParents := []*file_model.WeblensFileImpl{}

	for _, file := range files {
		oldPath := file.GetPortablePath()

		newPath, err := MakeUniqueChildName(destFolder.GetPortablePath(), file.GetPortablePath().Filename(), file.IsDir())
		if err != nil {
			return err
		}

		actions, err := moveActions(ctx, file, newPath)
		if err != nil {
			return err
		}

		// Remove the file from the old parent
		oldParent := file.GetParent()

		err = oldParent.RemoveChild(file.GetPortablePath().Filename())
		if err != nil {
			return err
		}

		err = history.SaveActions(ctx, actions)
		if err != nil {
			return err
		}

		file.SetPathRecursive(newPath)

		err = rename(oldPath, newPath)
		if err != nil {
			return err
		}

		// Add the file to the new parent
		err = destFolder.AddChild(file)
		if err != nil {
			return err
		}

		err = file.SetParent(destFolder)
		if err != nil {
			return err
		}

		if !slices.ContainsFunc(oldParents, func(p *file_model.WeblensFileImpl) bool {
			return p.ID() == oldParent.ID()
		}) {
			oldParents = append(oldParents, oldParent)
		}

		fInfo, err := reshape.WeblensFileToFileInfo(ctx, file)
		if err != nil {
			return err
		}

		notif := notify.NewFileNotification(ctx, fInfo, websocket_mod.FileUpdatedEvent, notify.FileNotificationOptions{PreMoveParentID: oldParent.ID()})
		notifier.Notify(ctx, notif...)
	}

	for _, oldParent := range oldParents {
		// Notify the old parent that it has been updated
		oldParentInfo, err := reshape.WeblensFileToFileInfo(ctx, oldParent)
		if err != nil {
			return err
		}

		notif := notify.NewFileNotification(ctx, oldParentInfo, websocket_mod.FileUpdatedEvent)
		notifier.Notify(ctx, notif...)
	}

	destFolder.Size()

	destFInfo, err := reshape.WeblensFileToFileInfo(ctx, destFolder)
	if err != nil {
		return err
	}

	notif := notify.NewFileNotification(ctx, destFInfo, websocket_mod.FileUpdatedEvent)
	notifier.Notify(ctx, notif...)

	return nil
}

// deleteFilesWithTransaction records a delete and returns the notifications for each file. It may be retried, so it leaves disk and tree alone.
func deleteFilesWithTransaction(ctx context.Context, files []*file_model.WeblensFileImpl) ([][]websocket_mod.WsResponseInfo, error) {
	_, skipJournal := ctx.Value(SkipJournalKey).(bool)

	actions := []history.FileAction{}
	notifs := make([][]websocket_mod.WsResponseInfo, len(files))

	for i, file := range files {
		err := file.RecursiveMap(
			func(f *file_model.WeblensFileImpl) error {
				err := rmFileMedia(ctx, f)
				if err != nil {
					return err
				}

				if !skipJournal {
					actions = append(actions, history.NewDeleteAction(ctx, f))
				}

				if !skipJournal && !f.IsDir() && f.Size() != 0 {
					err = linkToRestore(ctx, f)
					if err != nil && f.Exists() {
						return err
					}
				}

				fInfo, err := reshape.WeblensFileToFileInfo(ctx, f)
				if err != nil {
					return err
				}

				notifs[i] = append(notifs[i], notify.NewFileNotification(ctx, fInfo, websocket_mod.FileDeletedEvent)...)

				return nil
			},
		)
		if err != nil {
			return nil, err
		}
	}

	err := tag_model.RemoveFilesFromAllTags(ctx, wlslices.Map(actions, func(a history.FileAction) string { return a.FileID }))
	if err != nil {
		return nil, err
	}

	return notifs, history.SaveActions(ctx, actions)
}

// discardFile removes a file and its descendants from disk and from the tree. What is on disk but not in the tree moves to the restore tree.
func (fs *ServiceImpl) discardFile(ctx context.Context, file *file_model.WeblensFileImpl) error {
	files := []*file_model.WeblensFileImpl{}

	err := file.RecursiveMap(func(f *file_model.WeblensFileImpl) error {
		files = append(files, f)

		return nil
	})
	if err != nil {
		return err
	}

	// Children come after their parent, so a folder is empty by its turn, unless it holds entries that are not in the tree.
	for _, f := range slices.Backward(files) {
		err = removeSingle(f.GetPortablePath())
		if err != nil {
			return err
		}
	}

	path := file.GetPortablePath()
	if exists(path) {
		keptPath, err := MakeUniqueChildName(file_model.RestoreDirPath, file.ID(), true)
		if err != nil {
			return err
		}

		err = rename(path, keptPath)
		if err != nil {
			return err
		}

		wlog.FromContext(ctx).Warn().Msgf("Deleted folder [%s] has files that are not in the file tree, keeping them in [%s]", path, keptPath)
	}

	return fs.forget(ctx, file)
}

// forget removes a file and its descendants from the tree.
func (fs *ServiceImpl) forget(ctx context.Context, file *file_model.WeblensFileImpl) error {
	err := file.GetParent().RemoveChild(file.GetPortablePath().Filename())
	if err != nil {
		return err
	}

	return file.RecursiveMap(func(f *file_model.WeblensFileImpl) error {
		return fs.removeFileByID(ctx, f.ID())
	})
}

// notifyResized recomputes the size of a folder and tells clients about it.
func (fs *ServiceImpl) notifyResized(ctx context.Context, appCtx context_service.AppContext, folder *file_model.WeblensFileImpl) error {
	err := fs.ResizeUp(ctx, folder)
	if err != nil {
		return err
	}

	folderInfo, err := reshape.WeblensFileToFileInfo(ctx, folder)
	if err != nil {
		return err
	}

	appCtx.Notify(ctx, notify.NewFileNotification(ctx, folderInfo, websocket_mod.FileUpdatedEvent)...)

	return nil
}

// restoreFile recreates a past file or folder in parent under a free name. Content is hard-linked from the RESTORE tree (or live USERS tree).
func (fs *ServiceImpl) restoreFile(ctx context.Context, pastFile, parent *file_model.WeblensFileImpl) (restored *file_model.WeblensFileImpl, action history.FileAction, err error) {
	create := mkdir

	if !pastFile.IsDir() {
		contentID := pastFile.GetContentID()

		// An empty file has no kept content, but its live file can have content that was written outside of Weblens.
		wasEmpty := pastFile.Size() == 0 && file_model.IsEmptyContentID(contentID)
		if wasEmpty {
			contentID = ""
		}

		// Finding the source can load other folders, so it comes before the lock.
		sourcePath, err := fs.findRestoreSource(ctx, pastFile.ID(), contentID)
		if err != nil && !wasEmpty {
			return nil, action, wlerrors.Wrapf(err, "failed to find restore source for file [%s]", pastFile.ID())
		}

		create = func(destPath file_system.Filepath) (*file_model.WeblensFileImpl, error) {
			if sourcePath.IsZero() {
				_, err = touch(destPath, os.O_EXCL)
			} else {
				err = link(sourcePath, destPath)
			}

			if err != nil {
				return nil, err
			}

			f := file_model.NewWeblensFile(file_model.NewFileOptions{Path: destPath, ContentID: contentID, Size: pastFile.Size()})
			_, err = file_model.GenerateContentID(ctx, f)

			return f, err
		}
	}

	err = parent.WithLock(func() error {
		destPath, err := MakeUniqueChildName(parent.GetPortablePath(), pastFile.GetPortablePath().Filename(), pastFile.IsDir())
		if err != nil {
			return err
		}

		restored, err = create(destPath)
		if err != nil {
			return err
		}

		err = restored.SetParent(parent)
		if err != nil {
			return err
		}

		err = parent.AddChild(restored)
		if err != nil {
			return err
		}

		action = history.NewRestoreAction(ctx, restored, pastFile.ID())

		return fs.AddFile(ctx, restored)
	})

	return restored, action, err
}

// findRestoreSource locates the content for a file being restored,
// checking the RESTORE tree first, then falling back to the live USERS tree.
func (fs *ServiceImpl) findRestoreSource(ctx context.Context, fileID, contentID string) (file_system.Filepath, error) {
	restorePath := file_system.BuildFilePath(file_model.RestoreTreeKey, contentID)
	if contentID != "" && exists(restorePath) {
		return restorePath, nil
	}

	// Fall back to the live file if it still exists
	liveFile, err := fs.GetFileByID(ctx, fileID)
	if err == nil && liveFile.ID() == fileID {
		livePath := liveFile.GetPortablePath()
		if info, statErr := os.Stat(livePath.ToAbsolute()); statErr == nil && (contentID != "" || info.Size() != 0) {
			return livePath, nil
		}
	}

	return file_system.Filepath{}, wlerrors.Errorf("%w: content [%s] is not in the restore tree or live tree for file [%s]", file_model.ErrFileNotFound, contentID, fileID)
}
