package file //nolint:testpackage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	tag_model "github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/task"
	task_model "github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	ctxservice "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func newTestContext() context.Context {
	logger := wlog.NewZeroLogger()
	basicCtx := ctxservice.NewBasicContext(context.Background(), logger)

	return ctxservice.NewAppContext(basicCtx)
}

func TestNewFileService(t *testing.T) {
	t.Run("creates file service", func(t *testing.T) {
		ctx := newTestContext()

		fs, err := NewFileService(ctx)

		require.NoError(t, err)
		assert.NotNil(t, fs)
	})
}

func TestFileService_Size(t *testing.T) {
	t.Run("returns -1 when tree not set", func(t *testing.T) {
		ctx := newTestContext()
		fs, err := NewFileService(ctx)
		require.NoError(t, err)

		size := fs.Size("USERS")
		assert.Equal(t, int64(-1), size)
	})
}

func TestFileService_AddTask(t *testing.T) {
	ctx := newTestContext()
	fs, err := NewFileService(ctx)
	require.NoError(t, err)

	t.Run("adds task to file", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		testTask := task_model.NewTestTask(
			"test-task-id",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		err := fs.AddTask(file, testTask)
		assert.NoError(t, err)

		// Verify task is associated with file
		tasks := fs.GetTasks(file)
		assert.Len(t, tasks, 1)
		assert.Equal(t, testTask, tasks[0])
	})

	t.Run("returns error when adding duplicate task", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file2.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		testTask := task_model.NewTestTask(
			"test-task-id-2",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		err := fs.AddTask(file, testTask)
		require.NoError(t, err)

		// Adding same task again should fail
		err = fs.AddTask(file, testTask)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileAlreadyHasTask)
	})
}

func TestFileService_RemoveTask(t *testing.T) {
	ctx := newTestContext()
	fs, err := NewFileService(ctx)
	require.NoError(t, err)

	t.Run("removes task from file", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file3.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		testTask := task_model.NewTestTask(
			"test-task-id-3",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		err := fs.AddTask(file, testTask)
		require.NoError(t, err)

		err = fs.RemoveTask(file, testTask)
		assert.NoError(t, err)

		// Verify task is removed
		tasks := fs.GetTasks(file)
		assert.Empty(t, tasks)
	})

	t.Run("returns error when removing non-existent task", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file4.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		testTask := task_model.NewTestTask(
			"non-existent-task",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		err := fs.RemoveTask(file, testTask)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNoTask)
	})
}

func TestFileService_GetTasks(t *testing.T) {
	ctx := newTestContext()
	fs, err := NewFileService(ctx)
	require.NoError(t, err)

	t.Run("returns empty list for file without tasks", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file5.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		tasks := fs.GetTasks(file)
		assert.Empty(t, tasks)
	})

	t.Run("returns all tasks for file", func(t *testing.T) {
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("testuser/file6.txt", false),
			MemOnly:    true,
			GenerateID: true,
		})

		task1 := task_model.NewTestTask(
			"task-1",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		task2 := task_model.NewTestTask(
			"task-2",
			"TestJob",
			1,
			task.TaskSuccess,
			task.Result{},
			time.Now(),
		)

		err := fs.AddTask(file, task1)
		require.NoError(t, err)

		err = fs.AddTask(file, task2)
		require.NoError(t, err)

		tasks := fs.GetTasks(file)
		assert.Len(t, tasks, 2)
	})
}

func TestFileService_MoveFiles_Integration(t *testing.T) {
	t.Run("moves single file to new folder", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Get user home directory
		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create source file and destination folder
		sourceFile := createTestFile(t, ctx, fs, userHome, "source.txt", []byte("test content"))
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")

		// The folder has a file on disk that is not loaded yet
		require.NoError(t, os.WriteFile(destFolder.GetPortablePath().Child("on-disk.txt", false).ToAbsolute(), []byte("on disk"), 0o600))

		// Move the file
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{sourceFile}, destFolder)
		require.NoError(t, err)

		children, err := fs.GetChildren(ctx, destFolder)
		require.NoError(t, err)
		assert.Len(t, children, 2)

		// Verify: file at new location
		expectedPath := file_model.UsersRootPath.Child("testuser/dest/source.txt", false)
		movedFile, err := fs.GetFileByFilepath(ctx, expectedPath)
		require.NoError(t, err)
		assert.Equal(t, sourceFile.ID(), movedFile.ID())
		assertFileExistsOnDisk(t, expectedPath)

		// Verify: old location doesn't exist
		oldPath := file_model.UsersRootPath.Child("testuser/source.txt", false)
		assertFileNotExistsOnDisk(t, oldPath)

		// Verify: parent-child relationships updated
		assert.Equal(t, destFolder.ID(), movedFile.GetParent().ID())
	})

	t.Run("moves multiple files to destination", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Get user home directory
		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create 3 source files and destination folder
		file1 := createTestFile(t, ctx, fs, userHome, "file1.txt", []byte("content 1"))
		file2 := createTestFile(t, ctx, fs, userHome, "file2.txt", []byte("content 2"))
		file3 := createTestFile(t, ctx, fs, userHome, "file3.txt", []byte("content 3"))
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")

		// Move all files
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file1, file2, file3}, destFolder)
		require.NoError(t, err)

		// Verify: all files moved
		for _, filename := range []string{"file1.txt", "file2.txt", "file3.txt"} {
			expectedPath := file_model.UsersRootPath.Child("testuser/dest/"+filename, false)
			_, err := fs.GetFileByFilepath(ctx, expectedPath)
			assert.NoError(t, err, "file %s should exist at new location", filename)
			assertFileExistsOnDisk(t, expectedPath)

			// Verify old location doesn't exist
			oldPath := file_model.UsersRootPath.Child("testuser/"+filename, false)
			assertFileNotExistsOnDisk(t, oldPath)
		}
	})

	t.Run("moves folder with children recursively", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Get user home directory
		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create folder/subfolder/file.txt structure
		sourceFolder := createTestFolder(t, ctx, fs, userHome, "folder")
		subfolder := createTestFolder(t, ctx, fs, sourceFolder, "subfolder")
		file := createTestFile(t, ctx, fs, subfolder, "file.txt", []byte("nested content"))

		// Moving the folder into itself or below itself is refused, and changes nothing
		for _, dest := range []*file_model.WeblensFileImpl{sourceFolder, subfolder} {
			err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file, sourceFolder}, dest)

			status, _ := wlerrors.AsStatus(err, http.StatusInternalServerError)
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Same(t, subfolder, file.GetParent())
			assert.Contains(t, userHome.GetChildren(), sourceFolder)
		}

		// So is a destination that gets below the folder while the move waits for it
		busyFolder := createTestFolder(t, ctx, fs, userHome, "busy")
		moveErr := make(chan error, 1)

		require.NoError(t, busyFolder.WithLock(func() error {
			go func() { moveErr <- fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{sourceFolder}, busyFolder) }()

			time.Sleep(10 * time.Millisecond)
			busyFolder.SetPortablePath(subfolder.GetPortablePath().Child("busy", true))

			return nil
		}))

		status, _ := wlerrors.AsStatus(<-moveErr, http.StatusInternalServerError)
		assert.Equal(t, http.StatusBadRequest, status)

		// Create destination
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")

		// Move the folder
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{sourceFolder}, destFolder)
		require.NoError(t, err)

		// Verify: all descendant paths updated
		expectedFolderPath := file_model.UsersRootPath.Child("testuser/dest/folder", true)
		expectedSubfolderPath := file_model.UsersRootPath.Child("testuser/dest/folder/subfolder", true)
		expectedFilePath := file_model.UsersRootPath.Child("testuser/dest/folder/subfolder/file.txt", false)

		movedFolder, err := fs.GetFileByFilepath(ctx, expectedFolderPath)
		require.NoError(t, err)
		assert.Equal(t, sourceFolder.ID(), movedFolder.ID())
		assertFileExistsOnDisk(t, expectedFolderPath)

		movedSubfolder, err := fs.GetFileByFilepath(ctx, expectedSubfolderPath)
		require.NoError(t, err)
		assertFileExistsOnDisk(t, expectedSubfolderPath)

		movedFile, err := fs.GetFileByFilepath(ctx, expectedFilePath)
		require.NoError(t, err)
		assertFileExistsOnDisk(t, expectedFilePath)

		// Verify filesystem matches - the file still has correct parent chain
		assert.Equal(t, movedSubfolder.ID(), movedFile.GetParent().ID())
		assert.Equal(t, movedFolder.ID(), movedSubfolder.GetParent().ID())
	})
}

func TestFileService_RenameFile_Integration(t *testing.T) {
	t.Run("renames file successfully", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "old.txt", []byte("content"))
		oldPath := file.GetPortablePath()

		// Names taken on disk are refused, by another file or by a hard link to the same content
		takenPath := userHome.GetPortablePath().Child("taken.txt", false).ToAbsolute()
		require.NoError(t, os.WriteFile(takenPath, []byte("taken"), 0o600))
		require.NoError(t, os.Link(oldPath.ToAbsolute(), userHome.GetPortablePath().Child("linked.txt", false).ToAbsolute()))
		require.ErrorIs(t, fs.RenameFile(ctx, file, "taken.txt"), file_model.ErrFileAlreadyExists)
		require.ErrorIs(t, fs.RenameFile(ctx, file, "linked.txt"), file_model.ErrFileAlreadyExists)

		taken, err := os.ReadFile(takenPath)
		require.NoError(t, err)
		assert.Equal(t, "taken", string(taken))

		// A name that differs only in case is free, also on a case-insensitive filesystem
		require.NoError(t, fs.RenameFile(ctx, file, "OLD.txt"))

		err = fs.RenameFile(ctx, file, "new.txt")
		require.NoError(t, err)

		// Verify: file at new path
		newPath := file_model.UsersRootPath.Child("testuser/new.txt", false)
		renamedFile, err := fs.GetFileByFilepath(ctx, newPath)
		require.NoError(t, err)
		assert.Equal(t, file.ID(), renamedFile.ID())
		assertFileExistsOnDisk(t, newPath)

		// Verify: old path doesn't exist
		assertFileNotExistsOnDisk(t, oldPath)
	})

	t.Run("renames folder and updates children paths", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		folder := createTestFolder(t, ctx, fs, userHome, "oldfolder")
		subfolder := createTestFolder(t, ctx, fs, folder, "sub")
		file := createTestFile(t, ctx, fs, subfolder, "file.txt", []byte("content"))
		oldFilePath := file.GetPortablePath()

		// Renames that fail in the database or on disk leave the folder and its children in place
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		require.Error(t, fs.RenameFile(canceledCtx, folder, "newfolder"))

		_, err = mkdir(userHome.GetPortablePath().Child("on-disk-only", true))
		require.NoError(t, err)
		require.Error(t, fs.RenameFile(ctx, folder, "on-disk-only"))

		setHistoryValidator(t, ctx, bson.M{"actionType": bson.M{"$ne": history.FileMove}})
		require.Error(t, fs.RenameFile(ctx, folder, "newfolder"))
		setHistoryValidator(t, ctx, bson.M{})

		assert.Equal(t, oldFilePath, file.GetPortablePath())
		assertFileExistsOnDisk(t, oldFilePath)

		treeFile, err := fs.GetFileByFilepath(ctx, oldFilePath)
		require.NoError(t, err)
		assert.Same(t, file, treeFile)

		err = fs.RenameFile(ctx, folder, "newfolder")
		require.NoError(t, err)

		// Verify: all descendant paths updated
		newFolderPath := file_model.UsersRootPath.Child("testuser/newfolder", true)
		newSubfolderPath := file_model.UsersRootPath.Child("testuser/newfolder/sub", true)
		newFilePath := file_model.UsersRootPath.Child("testuser/newfolder/sub/file.txt", false)

		_, err = fs.GetFileByFilepath(ctx, newFolderPath)
		assert.NoError(t, err)
		assertFileExistsOnDisk(t, newFolderPath)

		_, err = fs.GetFileByFilepath(ctx, newSubfolderPath)
		assert.NoError(t, err)
		assertFileExistsOnDisk(t, newSubfolderPath)

		_, err = fs.GetFileByFilepath(ctx, newFilePath)
		assert.NoError(t, err)
		assertFileExistsOnDisk(t, newFilePath)
		assert.Equal(t, newFilePath, file.GetPortablePath())

		// Verify: IDs are kept when the tree is loaded again, also for children that were not in memory during a rename
		ctx, fs = reloadFileService(t, ctx)
		folder, err = fs.GetFileByID(ctx, folder.ID())
		require.NoError(t, err)
		require.NoError(t, fs.RenameFile(ctx, folder, "lastfolder"))

		ctx, fs = reloadFileService(t, ctx)
		file, err = fs.GetFileByID(ctx, file.ID())
		require.NoError(t, err)
		assert.Equal(t, file_model.UsersRootPath.Child("testuser/lastfolder/sub/file.txt", false), file.GetPortablePath())
	})

	t.Run("gives a name to one file when several want it", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		names := []string{"file1.txt", "file2.txt", "file3.txt", "file4.txt", "file5.txt"}
		files := make([]*file_model.WeblensFileImpl, len(names))
		errs := make(chan error, len(names))

		for i, name := range names {
			files[i] = createTestFile(t, ctx, fs, userHome, name, []byte(name))
		}

		for _, file := range files {
			go func() { errs <- fs.RenameFile(ctx, file, "taken.txt") }()
		}

		renamed := 0

		for range files {
			err := <-errs
			if err == nil {
				renamed++
			} else {
				assert.ErrorIs(t, err, file_model.ErrFileAlreadyExists)
			}
		}

		assert.Equal(t, 1, renamed)

		// Verify: every file is in the tree with its own content
		for i, file := range files {
			child, err := userHome.GetChild(file.GetPortablePath().Filename())
			assert.NoError(t, err)
			assert.Same(t, file, child)

			content, err := file.ReadAll()
			assert.NoError(t, err)
			assert.Equal(t, names[i], string(content))
		}
	})
}

func TestFileService_DeleteFiles_Integration(t *testing.T) {
	t.Run("deletes file on core tower", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t, withTowerRole(tower_model.RoleCore))
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "delete.txt", []byte("delete me"))
		fileID := file.ID()
		filePath := file.GetPortablePath()
		contentID := file.GetContentID()

		// Verify: a file whose content cannot be kept or read is not deleted
		restoreDir := filepath.Clean(file_model.RestoreDirPath.ToAbsolute())
		require.NoError(t, os.Rename(restoreDir, restoreDir+".gone"))
		require.Error(t, fs.DeleteFiles(ctx, file))
		require.NoError(t, os.Rename(restoreDir+".gone", restoreDir))

		require.NoError(t, os.Chtimes(filePath.ToAbsolute(), time.Now(), time.Now().Add(time.Hour)))
		require.NoError(t, os.Chmod(filePath.ToAbsolute(), 0))
		require.Error(t, fs.DeleteFiles(ctx, file))
		require.NoError(t, os.Chmod(filePath.ToAbsolute(), 0o600))

		assertFileExistsOnDisk(t, filePath)
		assert.Equal(t, contentID, file.GetContentID())

		// A client that gives up does not stop the delete
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		require.NoError(t, fs.DeleteFiles(canceledCtx, file))

		// Verify: file removed from service
		assertFileNotInService(t, ctx, fs, fileID)

		// Verify: file removed from original location
		assertFileNotExistsOnDisk(t, filePath)

		// Verify: a second delete does not touch a new file with the same name
		newFile := createTestFile(t, ctx, fs, file.GetParent(), file.Name(), []byte("new"))
		require.NoError(t, fs.DeleteFiles(ctx, file))
		assertFileExistsOnDisk(t, newFile.GetPortablePath())

		// Verify: neither does the slower one of two deletes at the same time
		createDouble := func(content string) (*file_model.WeblensFileImpl, []*file_model.WeblensFileImpl) {
			double := createTestFolder(t, ctx, fs, userHome, "double")
			files := make([]*file_model.WeblensFileImpl, 60)

			for i := range files {
				files[i] = createTestFile(t, ctx, fs, double, fmt.Sprint(i), fmt.Append(nil, content, i))
			}

			return double, files
		}

		double, _ := createDouble("old")
		results := make(chan error, 2)

		for range cap(results) {
			go func() { results <- fs.DeleteFiles(ctx, double) }()
		}

		require.NoError(t, <-results)

		_, newFiles := createDouble("new")

		require.NoError(t, <-results)

		for _, f := range newFiles {
			assertFileExistsOnDisk(t, f.GetPortablePath())
		}

		lastAction, err := history.GetLastActionByFileIDBefore(ctx, fileID, time.Now())
		require.NoError(t, err)
		assert.Equal(t, contentID, lastAction.ContentID)

		// Verify: other requests can add files to a folder during its deletion, and move files away
		folder := createTestFolder(t, ctx, fs, userHome, "folder")
		blocked := createTestFolder(t, ctx, fs, userHome, "blocked")
		dest := createTestFolder(t, ctx, fs, userHome, "dest")
		moved := []*file_model.WeblensFileImpl{
			createTestFile(t, ctx, fs, folder, "moved.txt", []byte("moved")),
			createTestFile(t, ctx, fs, userHome, "moved on its own.txt", []byte("moved on its own")),
		}
		nested := createTestFile(t, ctx, fs, folder, "nested.txt", []byte("nested"))
		deleted := make(chan error, 1)

		tag, err := tag_model.CreateTag(ctx, "tag", "#ffffff", "testuser")
		require.NoError(t, err)
		require.NoError(t, tag_model.AddFilesToTag(ctx, tag.TagID, []string{moved[0].ID(), moved[1].ID(), nested.ID()}))

		// The delete frees this place when it gets to the last file before the blocked folder
		misplaced := file_model.RestoreDirPath.Child(moved[1].GetContentID(), false)
		require.NoError(t, os.WriteFile(misplaced.ToAbsolute(), []byte("misplaced"), 0o600))

		var lateFile *file_model.WeblensFileImpl

		require.NoError(t, blocked.WithLock(func() error {
			go func() { deleted <- fs.DeleteFiles(ctx, folder, moved[1], blocked) }()

			require.Eventually(t, func() bool { return !isTaken(misplaced) }, 10*time.Second, 5*time.Millisecond)

			lateFile = createTestFile(t, ctx, fs, folder, "late.txt", []byte("late"))

			return fs.MoveFiles(ctx, moved, dest)
		}))
		require.NoError(t, <-deleted)

		assertFileNotExistsOnDisk(t, folder.GetPortablePath())
		assertFileNotExistsOnDisk(t, blocked.GetPortablePath())
		assertFileExistsOnDisk(t, file_model.RestoreDirPath.Child(lateFile.GetContentID(), false))

		for _, f := range moved {
			assertFileExistsOnDisk(t, f.GetPortablePath())

			lastAction, err := history.GetLastActionByFileIDBefore(ctx, f.ID(), time.Now())
			require.NoError(t, err)
			assert.Equal(t, history.FileMove, lastAction.ActionType)
		}

		// Verify: only the deleted file loses its tag
		tag, err = tag_model.GetTagByID(ctx, tag.TagID)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{moved[0].ID(), moved[1].ID()}, tag.FileIDs)
	})

	t.Run("deletes folder recursively", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		folder := createTestFolder(t, ctx, fs, userHome, "todelete")
		subfolder := createTestFolder(t, ctx, fs, folder, "sub")
		file := createTestFile(t, ctx, fs, subfolder, "file.txt", []byte("content"))

		// Reads the paths of all files from the history
		_, err = fs.GetChildren(ctx, createTestFolder(t, ctx, fs, userHome, "empty"))
		require.NoError(t, err)

		folderID := folder.ID()
		subfolderID := subfolder.ID()
		fileID := file.ID()

		err = fs.DeleteFiles(ctx, folder)
		require.NoError(t, err)

		// Verify: all descendants removed from service
		assertFileNotInService(t, ctx, fs, folderID)
		assertFileNotInService(t, ctx, fs, subfolderID)
		assertFileNotInService(t, ctx, fs, fileID)

		// Verify: folder removed from disk
		folderPath := file_model.UsersRootPath.Child("testuser/todelete", true)
		assertFileNotExistsOnDisk(t, folderPath)

		// Verify: a file that appears on disk at the old path is a new file
		subfolder = createTestFolder(t, ctx, fs, createTestFolder(t, ctx, fs, userHome, "todelete"), "sub")
		require.NoError(t, os.WriteFile(file.GetPortablePath().ToAbsolute(), []byte("other content"), 0o600))

		children, err := fs.GetChildren(ctx, subfolder)
		require.NoError(t, err)
		require.Len(t, children, 1)
		assert.NotEqual(t, fileID, children[0].ID())
		assert.NotEqual(t, file.GetContentID(), children[0].GetContentID())
	})

	t.Run("deletes multiple files, keeping those that fail", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file1 := createTestFile(t, ctx, fs, userHome, "del1.txt", []byte("content1"))
		folder := createTestFolder(t, ctx, fs, userHome, "del2")
		nested := createTestFile(t, ctx, fs, folder, "nested.txt", []byte("content2"))
		file3 := createTestFile(t, ctx, fs, userHome, "del3.txt", []byte("content3"))

		assertKept := func(files ...*file_model.WeblensFileImpl) {
			for _, file := range files {
				assertFileExistsOnDisk(t, file.GetPortablePath())

				byPath, err := fs.GetFileByFilepath(ctx, file.GetPortablePath())
				assert.NoError(t, err)
				assert.Same(t, file, byPath)

				byID, err := fs.GetFileByID(ctx, file.ID())
				assert.NoError(t, err)
				assert.Same(t, file, byID)
			}
		}

		// The database rejects the last file, so nothing is deleted
		setHistoryValidator(t, ctx, bson.M{"$nor": bson.A{bson.M{"fileID": file3.ID(), "actionType": history.FileDelete}}})
		require.Error(t, fs.DeleteFiles(ctx, file1, folder, file3))
		assertKept(file1, folder, nested, file3)

		deletes, err := history.GetActionsAtPathAfter(appCtx, userHome.GetPortablePath(), time.Time{}, history.GetActionsOptions{
			IncludeChildren: true,
			ActionTypes:     []history.FileActionType{history.FileDelete},
		})
		require.NoError(t, err)
		assert.Empty(t, deletes)

		setHistoryValidator(t, ctx, bson.M{})

		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}

		// The folder cannot be removed from disk, so only the folder is kept
		folderPath := folder.GetPortablePath().ToAbsolute()

		require.NoError(t, os.Chmod(folderPath, 0o555))
		t.Cleanup(func() { _ = os.Chmod(folderPath, 0o755) })

		require.ErrorIs(t, fs.DeleteFiles(ctx, file1, folder, file3), os.ErrPermission)
		assertKept(folder, nested)

		require.NoError(t, os.Chmod(folderPath, 0o755))
		require.NoError(t, fs.DeleteFiles(ctx, folder))

		// Verify: all files removed
		for _, file := range []*file_model.WeblensFileImpl{file1, folder, nested, file3} {
			assertFileNotInService(t, ctx, fs, file.ID())
			assertFileNotExistsOnDisk(t, file.GetPortablePath())
		}
	})

	t.Run("keeps user home and trash directories in place", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		usersRoot, err := fs.GetFileByID(ctx, file_model.UsersTreeKey)
		require.NoError(t, err)

		otherHome := createTestFolder(t, ctx, fs, usersRoot, "otheruser")
		homePath := file_model.UsersRootPath.Child("testuser", true)

		for _, path := range []wlfs.Filepath{homePath, homePath.Child(file_model.UserTrashDirName, true)} {
			dir, err := fs.GetFileByFilepath(ctx, path)
			require.NoError(t, err)

			for _, err := range []error{
				fs.DeleteFiles(ctx, dir),
				fs.RenameFile(ctx, dir, "renamed"),
				fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{dir}, otherHome),
			} {
				status, _ := wlerrors.AsStatus(err, http.StatusInternalServerError)
				assert.Equal(t, http.StatusForbidden, status)
			}

			assertFileExistsOnDisk(t, path)
		}
	})
}

func TestFileService_GetChildren_Integration(t *testing.T) {
	t.Run("returns children of folder", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create test folder with children
		folder := createTestFolder(t, ctx, fs, userHome, "parent")
		_ = createTestFile(t, ctx, fs, folder, "child1.txt", []byte("content1"))
		_ = createTestFile(t, ctx, fs, folder, "child2.txt", []byte("content2"))
		_ = createTestFolder(t, ctx, fs, folder, "subfolder")

		children, err := fs.GetChildren(ctx, folder)
		require.NoError(t, err)
		assert.Len(t, children, 3)
	})

	t.Run("returns error for non-directory", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "notfolder.txt", []byte("content"))

		_, err = fs.GetChildren(ctx, file)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrDirectoryRequired)
	})
}

func TestFileService_RecursiveEnsureChildrenLoaded_Integration(t *testing.T) {
	t.Run("loads all children recursively", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create nested structure
		folder := createTestFolder(t, ctx, fs, userHome, "root")
		sub1 := createTestFolder(t, ctx, fs, folder, "sub1")
		sub2 := createTestFolder(t, ctx, fs, folder, "sub2")
		_ = createTestFile(t, ctx, fs, sub1, "file1.txt", []byte("content1"))
		_ = createTestFile(t, ctx, fs, sub2, "file2.txt", []byte("content2"))

		err = fs.RecursiveEnsureChildrenLoaded(ctx, folder)
		require.NoError(t, err)

		// Verify all children are accessible
		assert.True(t, folder.ChildrenLoaded())
		assert.True(t, sub1.ChildrenLoaded())
		assert.True(t, sub2.ChildrenLoaded())

		// Verify a load continues below folders that are loaded already
		sub3 := createTestFolder(t, ctx, fs, folder, "sub3")
		require.NoError(t, os.WriteFile(sub3.GetPortablePath().Child("file3.txt", false).ToAbsolute(), []byte("content3"), 0o600))
		require.NoError(t, LoadFilesRecursively(appCtx.WithValue(doFileCreationContextKey{}, true), folder))
		assert.Len(t, sub3.GetChildren(), 1)
	})
}

func TestFileService_MoveFiles_EmptyList(t *testing.T) {
	t.Run("handles empty file list", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")

		// Move empty list should succeed without error
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{}, destFolder)
		assert.NoError(t, err)
	})
}

func TestFileService_DeleteFiles_EmptyList(t *testing.T) {
	t.Run("handles empty file list", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)

		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Delete empty list should succeed without error
		err := fs.DeleteFiles(ctx)
		assert.NoError(t, err)
	})
}

func TestFileService_GetMediaCacheByFilename(t *testing.T) {
	t.Run("returns error for non-existent cache file", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		_, err := fs.GetMediaCacheByFilename(ctx, "nonexistent.jpg")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNotFound)
	})
}

func TestFileService_AddFile_Integration(t *testing.T) {
	t.Run("returns error for file without ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a file without ID
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:    userHome.GetPortablePath().Child("noID.txt", false),
			MemOnly: true,
		})

		err = file.SetParent(userHome)
		require.NoError(t, err)

		err = fs.AddFile(ctx, file)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrNoFileID)
	})

	t.Run("returns error for directory file without parent", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Create a directory file without parent (directories don't need content ID)
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("orphan/", true),
			MemOnly:    true,
			GenerateID: true,
		})

		err := fs.AddFile(ctx, file)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrNoParent)
	})
}

func TestFileService_GetFileByID_Integration(t *testing.T) {
	t.Run("returns file by ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "findme.txt", []byte("content"))

		found, err := fs.GetFileByID(ctx, file.ID())
		require.NoError(t, err)
		assert.Equal(t, file.ID(), found.ID())
	})

	t.Run("returns error for non-existent ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		_, err := fs.GetFileByID(ctx, "nonexistent-id")
		assert.Error(t, err)
	})
}

func TestFileService_CreateFile_Integration(t *testing.T) {
	t.Run("creates empty file", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file, err := fs.CreateFile(ctx, userHome, "empty.txt")
		require.NoError(t, err)
		assert.NotNil(t, file)
		assertFileExistsOnDisk(t, file.GetPortablePath())

		// A file that is only on disk keeps its content
		takenPath := userHome.GetPortablePath().Child("taken.txt", false).ToAbsolute()
		require.NoError(t, os.WriteFile(takenPath, []byte("taken"), 0o600))

		_, err = fs.CreateFile(ctx, userHome, "taken.txt")
		require.ErrorIs(t, err, file_model.ErrFileAlreadyExists)

		status, _ := wlerrors.AsStatus(err, http.StatusInternalServerError)
		assert.Equal(t, http.StatusConflict, status)

		taken, err := os.ReadFile(takenPath)
		require.NoError(t, err)
		assert.Equal(t, "taken", string(taken))
	})
	t.Run("adds a file once while its folder is loaded", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		for i := range 10 {
			folder := createTestFolder(t, ctx, fs, userHome, strconv.Itoa(i))
			names := []string{"1", "2", "3", "4", "5"}

			var wg sync.WaitGroup

			for _, name := range names {
				wg.Go(func() {
					_, err := fs.CreateFile(ctx, folder, name)
					assert.NoError(t, err)
				})
				wg.Go(func() {
					_, err := fs.GetChildren(ctx, folder)
					assert.NoError(t, err)
				})
			}

			wg.Wait()

			creates, err := history.GetActionsAtPathAfter(ctx, folder.GetPortablePath(), time.Time{}, history.GetActionsOptions{IncludeChildren: true})
			require.NoError(t, err)
			assert.Len(t, creates, len(names)+1)
		}
	})
}

func TestFileService_CreateFolder_Integration(t *testing.T) {
	t.Run("returns error when folder already exists", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		_, err = fs.CreateFolder(ctx, userHome, "duplicate")
		require.NoError(t, err)

		// Try to create same folder again
		_, err = fs.CreateFolder(ctx, userHome, "duplicate")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrDirectoryAlreadyExists)
	})
}

func TestFileService_ResizeUp_Integration(t *testing.T) {
	t.Run("updates size of parent", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fsSvc := appCtx.GetFileService().(*ServiceImpl)

		userHome, err := fsSvc.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fsSvc, userHome, "sizeme.txt", []byte("some content"))

		err = fsSvc.ResizeUp(ctx, file)
		assert.NoError(t, err)
	})
}

func TestFileService_DeleteFiles_BackupRole(t *testing.T) {
	t.Run("deletes file on backup tower", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t, withTowerRole(tower_model.RoleBackup))
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "backupdelete.txt", []byte("backup content"))
		filePath := file.GetPortablePath()

		err = fs.DeleteFiles(ctx, file)
		require.NoError(t, err)

		// Verify: file removed from original location
		assertFileNotExistsOnDisk(t, filePath)
	})
}

func TestMakeUniqueChildName(t *testing.T) {
	t.Run("returns original name when no conflict", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		uniquePath, err := MakeUniqueChildName(userHome.GetPortablePath(), "newfile.txt", false)
		require.NoError(t, err)
		assert.Equal(t, "newfile.txt", uniquePath.Filename())
	})

	t.Run("appends number when name conflicts", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a file that will conflict
		_ = createTestFile(t, ctx, fs, userHome, "conflict.txt", []byte("content"))

		uniquePath, err := MakeUniqueChildName(userHome.GetPortablePath(), "conflict.txt", false)
		require.NoError(t, err)
		assert.Equal(t, "conflict.txt (1)", uniquePath.Filename())

		// A broken symlink also takes a name
		require.NoError(t, os.Symlink("missing", userHome.GetPortablePath().Child("link.txt", false).ToAbsolute()))

		uniquePath, err = MakeUniqueChildName(userHome.GetPortablePath(), "link.txt", false)
		require.NoError(t, err)
		assert.Equal(t, "link.txt (1)", uniquePath.Filename())
	})

	t.Run("handles multiple conflicts", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create files that will conflict
		_ = createTestFile(t, ctx, fs, userHome, "multi.txt", []byte("content"))
		_ = createTestFile(t, ctx, fs, userHome, "multi.txt (1)", []byte("content"))
		_ = createTestFile(t, ctx, fs, userHome, "multi.txt (2)", []byte("content"))

		uniquePath, err := MakeUniqueChildName(userHome.GetPortablePath(), "multi.txt", false)
		require.NoError(t, err)
		assert.Equal(t, "multi.txt (3)", uniquePath.Filename())
	})

	t.Run("handles folder names", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a folder and a file that will conflict
		_ = createTestFolder(t, ctx, fs, userHome, "myfolder")
		_ = createTestFile(t, ctx, fs, userHome, "myfile", []byte("content"))

		for _, name := range []string{"myfolder", "myfile"} {
			uniquePath, err := MakeUniqueChildName(userHome.GetPortablePath(), name, true)
			require.NoError(t, err)
			assert.Equal(t, name+" (1)", uniquePath.Filename())
		}
	})
}

func TestFileService_MoveFiles_WithNameConflict(t *testing.T) {
	t.Run("renames files when destination has conflict", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create and delete files with the same name in different folders
		folders := make([]*file_model.WeblensFileImpl, 5)
		deleted := make([]*file_model.WeblensFileImpl, len(folders))
		deletedIDs := make([]string, len(folders))

		for i := range folders {
			folders[i] = createTestFolder(t, ctx, fs, userHome, strconv.Itoa(i))
			deleted[i] = createTestFile(t, ctx, fs, folders[i], "source.txt", []byte(fmt.Sprintf("deleted-%d", i)))
			deletedIDs[i] = deleted[i].ID()
		}

		restoreTime := time.Now()

		time.Sleep(10 * time.Millisecond)
		require.NoError(t, fs.DeleteFiles(ctx, deleted...))

		// Create destination folder with a file of the same name
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")
		_ = createTestFile(t, ctx, fs, destFolder, "source.txt", []byte("existing content"))
		contents := []string{"existing content"}

		// Restore, move and rename files at the same time - the restored and moved files should get renamed
		var wg sync.WaitGroup

		wg.Go(func() {
			assert.NoError(t, fs.RestoreFiles(ctx, deletedIDs, destFolder, restoreTime))
		})

		for i, folder := range folders {
			moved := createTestFile(t, ctx, fs, folder, "source.txt", []byte(fmt.Sprintf("moved-%d", i)))
			renamed := createTestFile(t, ctx, fs, destFolder, strconv.Itoa(i), []byte(fmt.Sprintf("renamed-%d", i)))
			contents = append(contents, fmt.Sprintf("deleted-%d", i), fmt.Sprintf("moved-%d", i), fmt.Sprintf("renamed-%d", i))

			wg.Go(func() {
				assert.NoError(t, fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{moved}, destFolder))
			})
			wg.Go(func() {
				err := fs.RenameFile(ctx, renamed, fmt.Sprintf("source.txt (%d)", i+1))
				assert.NoError(t, wlerrors.Ignore(err, file_model.ErrFileAlreadyExists))
			})
		}

		wg.Wait()

		// Verify: every file kept its own content
		children, err := fs.GetChildren(ctx, destFolder)
		require.NoError(t, err)

		found := []string{}

		for _, child := range children {
			content, err := child.ReadAll()
			assert.NoError(t, err)

			found = append(found, string(content))
		}

		assert.ElementsMatch(t, contents, found)

		// Verify: moved files have a unique name
		expectedPath := file_model.UsersRootPath.Child("testuser/dest/source.txt (1)", false)
		_, err = fs.GetFileByFilepath(ctx, expectedPath)
		assert.NoError(t, err)
		assertFileExistsOnDisk(t, expectedPath)
	})
}

func TestFileService_GetFileByFilepath_Variations(t *testing.T) {
	t.Run("gets nested file by path", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create nested structure
		folder := createTestFolder(t, ctx, fs, userHome, "level1")
		subfolder := createTestFolder(t, ctx, fs, folder, "level2")
		file := createTestFile(t, ctx, fs, subfolder, "deep.txt", []byte("content"))

		// Get by full path
		deepPath := file_model.UsersRootPath.Child("testuser/level1/level2/deep.txt", false)
		found, err := fs.GetFileByFilepath(ctx, deepPath)
		require.NoError(t, err)
		assert.Equal(t, file.ID(), found.ID())
	})

	t.Run("returns error for non-existent path", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		nonExistentPath := file_model.UsersRootPath.Child("testuser/nonexistent/path/file.txt", false)
		_, err := fs.GetFileByFilepath(ctx, nonExistentPath)
		assert.Error(t, err)
	})
}

func TestFileService_RenameFile_SameName(t *testing.T) {
	t.Run("handles rename to same name", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "samename.txt", []byte("content"))

		// Renaming to same name should work (no-op)
		err = fs.RenameFile(ctx, file, "samename.txt")
		assert.Error(t, err) // File already exists with same name
	})
}

func TestFileService_AddFile_ExistingFile(t *testing.T) {
	t.Run("handles adding file that already exists in service", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a file normally
		file := createTestFile(t, ctx, fs, userHome, "exists.txt", []byte("content"))

		// Try to add the same file again - should be handled gracefully
		err = fs.AddFile(ctx, file)
		assert.NoError(t, err) // Skips duplicate silently
	})
}

func TestFileService_GetChildren_LoadsNewChildren(t *testing.T) {
	t.Run("loads children from disk when not loaded", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		folder := createTestFolder(t, ctx, fs, userHome, "loadtest")
		folderPath := folder.GetPortablePath().ToAbsolute()

		require.NoError(t, os.WriteFile(filepath.Join(folderPath, "child1.txt"), []byte("content1"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(folderPath, "child2.txt"), []byte("content2"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(folderPath, "child3.txt"), []byte("content3"), 0o600))
		require.NoError(t, os.Symlink("missing", filepath.Join(folderPath, "broken-link")))
		require.NoError(t, os.Mkdir(filepath.Join(folderPath, "locked"), 0o000))
		require.NoError(t, syscall.Mkfifo(filepath.Join(folderPath, "pipe"), 0o600))

		// A lookup does not add new files, and leaves them for the next load
		_, err = fs.GetFileByFilepath(ctx, folder.GetPortablePath().Child("child1.txt", false))
		require.ErrorIs(t, err, file_model.ErrFileNotFound)

		// Files that were empty when they were added to the history. Only an upload records the content ID of an empty file.
		for name, contentID := range map[string]string{"child2.txt": "", "child3.txt": file_model.HashToContentID(sha256.New())} {
			require.NoError(t, history.SaveAction(ctx, &history.FileAction{
				ActionType: history.FileCreate,
				FileID:     name,
				ContentID:  contentID,
				TowerID:    appCtx.LocalTowerID,
				Filepath:   folder.GetPortablePath().Child(name, false),
				Timestamp:  time.Now(),
			}))
		}

		// Entries that cannot be read do not stop the others from loading
		require.NoError(t, fs.RecursiveEnsureChildrenLoaded(ctx, folder))

		children, err := fs.GetChildren(ctx, folder)
		require.NoError(t, err)

		names := []string{}
		for _, child := range children {
			names = append(names, child.Name())
		}

		assert.ElementsMatch(t, []string{"child1.txt", "child2.txt", "child3.txt", "locked", "pipe"}, names)

		for _, name := range []string{"child2.txt", "child3.txt"} {
			filled, err := history.GetLastActionByFileIDBefore(ctx, name, time.Now())
			require.NoError(t, err)
			assert.False(t, file_model.IsEmptyContentID(filled.ContentID))
			assert.EqualValues(t, len("content2"), filled.Size)
		}

		// Deleting the folder keeps what was never loaded
		require.NoError(t, fs.DeleteFiles(ctx, folder))
		assertFileNotExistsOnDisk(t, folder.GetPortablePath())

		kept, err := os.ReadDir(file_model.RestoreDirPath.Child(folder.ID(), true).ToAbsolute())
		require.NoError(t, err)
		require.Len(t, kept, 1)
		assert.Equal(t, "broken-link", kept[0].Name())
	})

	t.Run("loads files of a core on a backup tower", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t, withTowerRole(tower_model.RoleBackup))
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		coreFolder, err := fs.InitBackupDirectory(ctx, tower_model.Instance{TowerID: "core-tower"})
		require.NoError(t, err)

		backupPath := coreFolder.GetPortablePath().Child("admin", true).Child("folder", true)
		require.NoError(t, os.MkdirAll(backupPath.ToAbsolute(), os.ModePerm))

		homePath := file_model.UsersRootPath.Child("admin", true)
		require.NoError(t, history.SaveActions(ctx, []history.FileAction{
			{ActionType: history.FileCreate, FileID: "home-id", TowerID: "core-tower", Filepath: homePath},
			{ActionType: history.FileCreate, FileID: "folder-id", TowerID: "core-tower", Filepath: homePath.Child("folder", true)},
			// A backup tower can have its own entry for the same move
			{ActionType: history.FileMove, FileID: "folder-id", TowerID: appCtx.LocalTowerID, OriginPath: backupPath, DestinationPath: backupPath, Timestamp: time.Now()},
		}))

		folder, err := fs.GetFileByFilepath(ctx, backupPath)
		require.NoError(t, err)
		assert.Equal(t, "folder-id", folder.ID())
	})
}

func TestFileService_MoveFiles_SkipJournal(t *testing.T) {
	t.Run("moves file with skip journal context", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		sourceFile := createTestFile(t, ctx, fs, userHome, "skipjournal.txt", []byte("content"))
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")

		// Add skip journal to context
		skipCtx := context.WithValue(ctx, SkipJournalKey, true) //nolint:revive,staticcheck

		err = fs.MoveFiles(skipCtx, []*file_model.WeblensFileImpl{sourceFile}, destFolder)
		require.NoError(t, err)

		// Verify file moved
		expectedPath := file_model.UsersRootPath.Child("testuser/dest/skipjournal.txt", false)
		_, err = fs.GetFileByFilepath(ctx, expectedPath)
		assert.NoError(t, err)
	})
}

func TestFileService_DeleteFiles_SkipJournal(t *testing.T) {
	t.Run("deletes file with skip journal context", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t, withTowerRole(tower_model.RoleBackup))
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "deleteskip.txt", []byte("content"))
		filePath := file.GetPortablePath()

		// Add skip journal to context
		skipCtx := context.WithValue(ctx, SkipJournalKey, true) //nolint:revive,staticcheck

		err = fs.DeleteFiles(skipCtx, file)
		require.NoError(t, err)

		assertFileNotExistsOnDisk(t, filePath)
	})
}

func TestFileService_CreateFolder_Success(t *testing.T) {
	t.Run("creates folder successfully", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		folder, err := fs.CreateFolder(ctx, userHome, "newfolder")
		require.NoError(t, err)
		assert.NotNil(t, folder)
		assert.True(t, folder.IsDir())
		assertFileExistsOnDisk(t, folder.GetPortablePath())
	})
}

func TestFileService_DeleteFiles_MultipleFromSameParent(t *testing.T) {
	t.Run("deletes multiple files from same parent correctly", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create parent folder with multiple children
		parent := createTestFolder(t, ctx, fs, userHome, "parent")
		file1 := createTestFile(t, ctx, fs, parent, "child1.txt", []byte("content1"))
		file2 := createTestFile(t, ctx, fs, parent, "child2.txt", []byte("content2"))
		file3 := createTestFile(t, ctx, fs, parent, "child3.txt", []byte("content3"))

		// Delete all children
		err = fs.DeleteFiles(ctx, file1, file2, file3)
		require.NoError(t, err)

		// Verify parent still exists but is empty
		children, err := fs.GetChildren(ctx, parent)
		require.NoError(t, err)
		assert.Empty(t, children)
	})
}

func TestFileService_MoveFiles_FromMultipleParents(t *testing.T) {
	t.Run("moves files from different parents to same destination", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create two source folders
		source1 := createTestFolder(t, ctx, fs, userHome, "source1")
		source2 := createTestFolder(t, ctx, fs, userHome, "source2")
		dest := createTestFolder(t, ctx, fs, userHome, "dest")

		// Create files in different parents
		file1 := createTestFile(t, ctx, fs, source1, "file1.txt", []byte("content1"))
		file2 := createTestFile(t, ctx, fs, source2, "file2.txt", []byte("content2"))

		// Move both to destination
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file1, file2}, dest)
		require.NoError(t, err)

		// Verify both files moved
		path1 := file_model.UsersRootPath.Child("testuser/dest/file1.txt", false)
		path2 := file_model.UsersRootPath.Child("testuser/dest/file2.txt", false)

		assertFileExistsOnDisk(t, path1)
		assertFileExistsOnDisk(t, path2)
	})
}

func TestFileService_GetFileByFilepath_DontLoad(t *testing.T) {
	t.Run("returns error when dontLoadNew is true and path not in service", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Try to get a path with dontLoadNew flag
		nonExistentPath := file_model.UsersRootPath.Child("testuser/notloaded/deep.txt", false)
		_, err := fs.GetFileByFilepath(ctx, nonExistentPath, true)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNotFound)
	})
}

func TestFileService_RenameFile_WithNestedChildren(t *testing.T) {
	t.Run("renames deeply nested folder structure", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create deep structure: root/level1/level2/level3/file.txt
		root := createTestFolder(t, ctx, fs, userHome, "root")
		level1 := createTestFolder(t, ctx, fs, root, "level1")
		level2 := createTestFolder(t, ctx, fs, level1, "level2")
		level3 := createTestFolder(t, ctx, fs, level2, "level3")
		_ = createTestFile(t, ctx, fs, level3, "deepfile.txt", []byte("deep content"))

		// Rename the top folder
		err = fs.RenameFile(ctx, root, "renamed")
		require.NoError(t, err)

		// Verify all nested paths are updated
		deepFilePath := file_model.UsersRootPath.Child("testuser/renamed/level1/level2/level3/deepfile.txt", false)
		_, err = fs.GetFileByFilepath(ctx, deepFilePath)
		assert.NoError(t, err)
		assertFileExistsOnDisk(t, deepFilePath)
	})
}

func TestFileService_DeleteFiles_WithNestedStructure(t *testing.T) {
	t.Run("deletes deeply nested folder structure", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create deep structure with multiple files at each level
		root := createTestFolder(t, ctx, fs, userHome, "deeproot")
		_ = createTestFile(t, ctx, fs, root, "file1.txt", []byte("content1"))
		level1 := createTestFolder(t, ctx, fs, root, "level1")
		_ = createTestFile(t, ctx, fs, level1, "file2.txt", []byte("content2"))
		level2 := createTestFolder(t, ctx, fs, level1, "level2")
		_ = createTestFile(t, ctx, fs, level2, "file3.txt", []byte("content3"))

		rootPath := root.GetPortablePath()

		err = fs.DeleteFiles(ctx, root)
		require.NoError(t, err)

		// Verify entire structure is gone
		assertFileNotExistsOnDisk(t, rootPath)
	})
}

func TestFileService_MoveFiles_NestedFolder(t *testing.T) {
	t.Run("moves nested folder preserving structure", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create source with nested structure
		source := createTestFolder(t, ctx, fs, userHome, "source")
		nested := createTestFolder(t, ctx, fs, source, "nested")
		deepNested := createTestFolder(t, ctx, fs, nested, "deepnested")
		file := createTestFile(t, ctx, fs, deepNested, "file.txt", []byte("content"))
		fileID := file.ID()

		// Create destination
		dest := createTestFolder(t, ctx, fs, userHome, "dest")

		// Move the source folder
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{source}, dest)
		require.NoError(t, err)

		// Verify deep file is accessible at new path
		newDeepPath := file_model.UsersRootPath.Child("testuser/dest/source/nested/deepnested/file.txt", false)
		movedFile, err := fs.GetFileByFilepath(ctx, newDeepPath)
		require.NoError(t, err)
		assert.Equal(t, fileID, movedFile.ID())
		assertFileExistsOnDisk(t, newDeepPath)

		// Verify old path doesn't exist
		oldPath := file_model.UsersRootPath.Child("testuser/source", true)
		assertFileNotExistsOnDisk(t, oldPath)
	})
}

func TestFileService_CreateFolder_NestedInNewFolder(t *testing.T) {
	t.Run("creates nested folder in newly created folder", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create first folder
		folder1, err := fs.CreateFolder(ctx, userHome, "first")
		require.NoError(t, err)

		// Immediately create nested folder
		folder2, err := fs.CreateFolder(ctx, folder1, "second")
		require.NoError(t, err)

		// And another level
		folder3, err := fs.CreateFolder(ctx, folder2, "third")
		require.NoError(t, err)

		assert.True(t, folder3.IsDir())
		assertFileExistsOnDisk(t, folder3.GetPortablePath())
	})
}

func TestFileService_CreateFile_InNewFolder(t *testing.T) {
	t.Run("creates file in newly created folder", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create folder
		folder, err := fs.CreateFolder(ctx, userHome, "newfolder")
		require.NoError(t, err)

		// Immediately create file in it
		file, err := fs.CreateFile(ctx, folder, "newfile.txt")
		require.NoError(t, err)

		assert.NotNil(t, file)
		assertFileExistsOnDisk(t, file.GetPortablePath())
	})
}

func TestFileService_GetFileByID_RootFile(t *testing.T) {
	t.Run("gets USERS root by ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Get root file by tree key
		root, err := fs.GetFileByID(ctx, file_model.UsersTreeKey)
		require.NoError(t, err)
		assert.NotNil(t, root)
		assert.True(t, root.IsDir())
	})

	t.Run("gets RESTORE root by ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		root, err := fs.GetFileByID(ctx, file_model.RestoreTreeKey)
		require.NoError(t, err)
		assert.NotNil(t, root)
	})

	t.Run("gets BACKUP root by ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		root, err := fs.GetFileByID(ctx, file_model.BackupTreeKey)
		require.NoError(t, err)
		assert.NotNil(t, root)
	})
}

func TestFileService_GetFileByID_NotFound(t *testing.T) {
	t.Run("returns error for non-existent ID", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		_, err := fs.GetFileByID(ctx, "nonexistent-id")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNotFound)
	})
}

func TestFileService_GetFileByFilepath_NotFound(t *testing.T) {
	t.Run("returns error for non-existent path", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		_, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("nonexistent/path.txt", false))
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNotFound)
	})
}

func TestFileService_GetChildren_EmptyFolder(t *testing.T) {
	t.Run("returns empty slice for empty folder", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		emptyFolder := createTestFolder(t, ctx, fs, userHome, "emptyfolder")

		children, err := fs.GetChildren(ctx, emptyFolder)
		require.NoError(t, err)
		assert.Len(t, children, 0)
	})
}

func TestFileService_AddFile_NilParent(t *testing.T) {
	t.Run("returns error when parent not in service", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		// Create a directory with parent that's not in the file service
		// Use directory path (ends with /) to avoid contentID check
		file := file_model.NewWeblensFile(file_model.NewFileOptions{
			Path:       file_model.UsersRootPath.Child("nonexistent_parent/subdir/", true),
			MemOnly:    true,
			GenerateID: true,
		})

		err := fs.AddFile(ctx, file)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrNoParent)
	})
}

func TestFileService_MoveFiles_SameLocation(t *testing.T) {
	t.Run("handles move to same parent", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "stayhome.txt", []byte("content"))

		// Moving to the same folder should work (no-op or rename)
		err = fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file}, userHome)
		require.NoError(t, err)
	})
}

func TestFileService_RenameFile_EmptyName(t *testing.T) {
	t.Run("returns error for empty name", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "original.txt", []byte("content"))

		err = fs.RenameFile(ctx, file, "")
		assert.Error(t, err)
	})
}

func TestFileService_DeleteFiles_Recursive(t *testing.T) {
	t.Run("deletes folder with deep nesting", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create deeply nested structure
		level1 := createTestFolder(t, ctx, fs, userHome, "level1")
		level2 := createTestFolder(t, ctx, fs, level1, "level2")
		level3 := createTestFolder(t, ctx, fs, level2, "level3")
		_ = createTestFile(t, ctx, fs, level3, "deep.txt", []byte("deep content"))
		_ = createTestFile(t, ctx, fs, level2, "mid.txt", []byte("mid content"))
		_ = createTestFile(t, ctx, fs, level1, "top.txt", []byte("top content"))

		// Delete the top-level folder
		err = fs.DeleteFiles(ctx, level1)
		require.NoError(t, err)

		// Verify folder is gone
		_, err = fs.GetFileByID(ctx, level1.ID())
		assert.Error(t, err)
		assert.ErrorIs(t, err, file_model.ErrFileNotFound)
	})
}

func TestFileService_RestoreFiles_Integration(t *testing.T) {
	t.Run("restores a single deleted file", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a file, record the time it existed, then delete it
		content := []byte("restore me please")
		file := createTestFile(t, ctx, fs, userHome, "restore-target.txt", content)
		fileID := file.ID()

		// Record time while file exists - this is the "past" moment the user sees
		restoreTime := time.Now()

		// Small delay so delete timestamp is strictly after restoreTime
		time.Sleep(10 * time.Millisecond)

		err = fs.DeleteFiles(ctx, file)
		require.NoError(t, err)

		// Verify file is deleted
		assertFileNotInService(t, ctx, fs, fileID)

		// Restore the file
		err = fs.RestoreFiles(ctx, []string{fileID}, userHome, restoreTime)
		require.NoError(t, err)

		// Verify the restored file exists in the service and on disk
		restoredFile, err := fs.GetFileByID(ctx, fileID)
		require.NoError(t, err)
		assert.Equal(t, "restore-target.txt", restoredFile.GetPortablePath().Filename())
		assertFileExistsOnDisk(t, restoredFile.GetPortablePath())
	})

	t.Run("restores the content that a file had last", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		trash, err := fs.GetFileByFilepath(ctx, userHome.GetPortablePath().Child(file_model.UserTrashDirName, true))
		require.NoError(t, err)

		// An older version kept other content for two of the files
		for content, kept := range map[string]string{"12345": "only copy", "only copy": "other only copy"} {
			contentID := createTestFile(t, ctx, fs, userHome, content, []byte(content)).GetContentID()
			require.NoError(t, os.WriteFile(file_model.RestoreDirPath.Child(contentID, false).ToAbsolute(), []byte(kept), 0o600))
		}

		for _, tt := range []struct {
			name     string
			loaded   [][]byte
			onDisk   string
			modified time.Duration
		}{
			{"unchanged", [][]byte{[]byte("12345")}, "12345", 0},
			{"copy", [][]byte{[]byte("12345")}, "12345", 0},
			{"same size", [][]byte{[]byte("12345")}, "54321", time.Minute},
			{"replaced by an older file", [][]byte{[]byte("loaded")}, "changed", -time.Hour},
			{"loaded as empty", nil, "not empty", 0},
			{"emptied", [][]byte{[]byte("loaded")}, "", 0},
		} {
			file, err := fs.CreateFile(ctx, userHome, tt.name, tt.loaded...)
			require.NoError(t, err)
			require.NoError(t, media_model.SaveMedia(ctx, &media_model.Media{ContentID: tt.name, FileIDs: []string{file.ID()}}))

			path := file.GetPortablePath().ToAbsolute()
			modified := time.Now().Add(tt.modified)
			require.NoError(t, os.WriteFile(path, []byte(tt.onDisk), 0o600))
			require.NoError(t, os.Chtimes(path, modified, modified))
			require.NoError(t, fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file}, trash))

			restoreTime := time.Now()

			// Small delay so delete timestamp is strictly after restoreTime
			time.Sleep(10 * time.Millisecond)

			require.NoError(t, fs.DeleteFiles(ctx, file))
			assert.NoError(t, fs.RestoreFiles(ctx, []string{file.ID()}, userHome, restoreTime), tt.name)

			media, err := media_model.GetMediaByContentID(ctx, tt.name)
			require.NoError(t, err)
			assert.Empty(t, media.FileIDs)

			restored, err := os.ReadFile(path)
			assert.NoError(t, err)
			assert.Equal(t, tt.onDisk, string(restored), tt.name)
		}

		// A restored file is a link to the kept one, so an edit in place changes both. Another file with the first content still keeps it.
		deleteAndRestore := func(name string) string {
			file := createTestFile(t, ctx, fs, userHome, name, []byte("original"))
			restoreTime := time.Now()

			time.Sleep(10 * time.Millisecond)
			require.NoError(t, fs.DeleteFiles(ctx, file))
			require.NoError(t, fs.RestoreFiles(ctx, []string{file.ID()}, userHome, restoreTime))

			return file.GetPortablePath().ToAbsolute()
		}

		require.NoError(t, os.WriteFile(deleteAndRestore("edited in place"), []byte("edited"), 0o600))

		edited, err := userHome.GetChild("edited in place")
		require.NoError(t, err)
		require.NoError(t, fs.DeleteFiles(ctx, edited))

		content, err := os.ReadFile(deleteAndRestore("same content as before the edit"))
		require.NoError(t, err)
		assert.Equal(t, "original", string(content))

		// Nothing is lost, and empty content is not kept. The edited file has two names, which are links to the same file.
		paths, err := getChildFilepaths(file_model.RestoreDirPath)
		require.NoError(t, err)

		kept := make([]string, len(paths))
		for i, path := range paths {
			content, err := os.ReadFile(path.ToAbsolute())
			require.NoError(t, err)

			kept[i] = string(content)
		}

		assert.ElementsMatch(t, []string{"12345", "54321", "changed", "not empty", "original", "edited", "edited", "only copy", "other only copy"}, kept)
	})

	t.Run("restores a directory with children", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Create a folder with a child file
		folder := createTestFolder(t, ctx, fs, userHome, "restore-dir")
		childFile := createTestFile(t, ctx, fs, folder, "child.txt", []byte("child content"))

		require.NoError(t, fs.DeleteFiles(ctx, createTestFile(t, ctx, fs, folder, "deleted.txt", []byte("deleted"))))
		require.NoError(t, fs.RenameFile(ctx, childFile, "renamed.txt"))

		// The folder leaves its path and comes back
		require.NoError(t, fs.RenameFile(ctx, folder, "other-dir"))
		require.NoError(t, fs.RenameFile(ctx, folder, "restore-dir"))

		// The content of this file is lost before the folder is deleted
		lostFile := createTestFile(t, ctx, fs, folder, "lost.txt", []byte("lost"))
		require.NoError(t, os.Remove(lostFile.GetPortablePath().ToAbsolute()))

		folderID := folder.ID()
		childID := childFile.ID()

		// Files that are on disk but not in memory, in a loaded and in an unloaded folder
		_, err = fs.GetChildren(ctx, folder)
		require.NoError(t, err)

		onDisk := make(map[wlfs.Filepath][]byte)

		for _, dir := range []*file_model.WeblensFileImpl{folder, createTestFolder(t, ctx, fs, folder, "unloaded")} {
			path := dir.GetPortablePath().Child("on-disk.txt", false)
			onDisk[path] = []byte("content in " + dir.Name())
			require.NoError(t, os.WriteFile(path.ToAbsolute(), onDisk[path], 0o600))
		}

		restoreTime := time.Now()

		time.Sleep(10 * time.Millisecond)

		err = fs.DeleteFiles(ctx, folder)
		require.NoError(t, err)

		assertFileNotInService(t, ctx, fs, folderID)
		assertFileNotInService(t, ctx, fs, childID)

		// Their content is in the restore tree, under the content ID in their history
		for path, content := range onDisk {
			action, err := history.GetActionAtFilepath(ctx, path)
			require.NoError(t, err)

			kept, err := os.ReadFile(file_model.RestoreDirPath.Child(action.ContentID, false).ToAbsolute())
			assert.NoError(t, err)
			assert.Equal(t, content, kept)
		}

		// Restore the directory
		err = fs.RestoreFiles(ctx, []string{folderID}, userHome, restoreTime)
		require.NoError(t, err)

		restoredFolder, err := fs.GetFileByID(ctx, folderID)
		require.NoError(t, err)
		assert.True(t, restoredFolder.IsDir())

		for _, name := range []string{"deleted.txt", "lost.txt"} {
			_, err = restoredFolder.GetChild(name)
			assert.ErrorIs(t, err, file_model.ErrFileNotFound)
		}

		restoredChild, err := fs.GetFileByID(ctx, childID)
		require.NoError(t, err)
		assert.Equal(t, "renamed.txt", restoredChild.GetPortablePath().Filename())
		assertFileExistsOnDisk(t, restoredChild.GetPortablePath())

		// Assert all the restored files have the same eventID on their latest journal entry, indicating they were part of the same restore event
		actions, err := history.GetActionsAtPathAfter(appCtx, restoredFolder.GetPortablePath(), restoreTime, history.GetActionsOptions{
			IncludeChildren: true,
			ActionTypes:     []history.FileActionType{history.FileRestore},
		})
		require.NoError(t, err)
		require.NotEmpty(t, actions)

		restoreEventID := actions[0].EventID
		for _, action := range actions {
			assert.Equal(t, restoreEventID, action.EventID, "All restored files should have the same event ID in their journal entries, but %+v had a different one", action)
		}
	})

	t.Run("restores with name conflict generates unique name", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		for name, test := range map[string]struct {
			past    [][]byte
			deleted bool
			want    string
		}{
			"deleted.txt":       {past: [][]byte{[]byte("original")}, deleted: true, want: "original"},
			"deleted-empty.txt": {deleted: true, want: ""},
			"filled-empty.txt":  {want: "new content"},
		} {
			file, err := fs.CreateFile(ctx, userHome, name, test.past...)
			require.NoError(t, err)

			// The history can have the size from before a file had content
			action, err := history.GetLastActionByFileIDBefore(ctx, file.ID(), time.Now())
			require.NoError(t, err)

			action.Size = 0
			require.NoError(t, history.UpdateAction(ctx, &action))

			fileID := file.ID()
			restoreTime := time.Now()

			time.Sleep(10 * time.Millisecond)

			atPath := file

			// Either a new file takes the name of the past one, or the file is changed outside of Weblens
			if test.deleted {
				require.NoError(t, fs.DeleteFiles(ctx, file))

				atPath = createTestFile(t, ctx, fs, userHome, name, []byte("new content"))
			} else {
				require.NoError(t, os.WriteFile(file.GetPortablePath().ToAbsolute(), []byte("new content"), 0o600))
			}

			require.NoError(t, fs.RestoreFiles(ctx, []string{fileID}, userHome, restoreTime))

			// The restored file has a unique name
			restored, err := userHome.GetChild(name + " (1)")
			require.NoError(t, err)
			assert.NotEmpty(t, restored.GetContentID())

			content, err := os.ReadFile(restored.GetPortablePath().ToAbsolute())
			require.NoError(t, err)
			assert.Equal(t, test.want, string(content))

			// Without the kept content, the new file does not take its place
			if test.want == "original" {
				require.NoError(t, os.Remove(file_model.RestoreDirPath.Child(file.GetContentID(), false).ToAbsolute()))
				require.ErrorIs(t, fs.RestoreFiles(ctx, []string{fileID}, userHome, restoreTime), file_model.ErrFileNotFound)
				require.ErrorIs(t, fs.RestoreFiles(ctx, []string{atPath.ID()}, userHome, restoreTime), file_model.ErrFileNotFound)
			}
		}

		// The history shows a restored empty file, which can be restored again
		past, err := journal.GetPastFileByID(ctx, userHome.ID(), time.Now())
		require.NoError(t, err)

		pastEmpty, err := past.GetChild("deleted-empty.txt (1)")
		require.NoError(t, err)
		assert.NoError(t, fs.RestoreFiles(ctx, []string{pastEmpty.ID()}, userHome, time.Now()))
	})
}

func TestFileSystemErrors(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, wlfs.RegisterAbsolutePrefix(file_model.UsersTreeKey, root))

	missing := file_model.UsersRootPath.Child("missing", true)
	path := missing.Child("file", false)

	locked := file_model.UsersRootPath.Child("locked", true)

	require.NoError(t, os.MkdirAll(filepath.Join(root, "locked", "folder"), 0o700))
	require.NoError(t, os.Chmod(filepath.Join(root, "locked"), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "locked"), 0o700) })

	_, touchErr := touch(path, os.O_EXCL)
	_, mkdirErr := mkdir(missing.Child("folder", true))
	_, childrenErr := getChildFilepaths(missing)

	for name, tt := range map[string]struct {
		err    error
		path   wlfs.Filepath
		target error
	}{
		"touch":        {touchErr, path, os.ErrNotExist},
		"mkdir":        {mkdirErr, missing.Child("folder", true), os.ErrNotExist},
		"children":     {childrenErr, missing, os.ErrNotExist},
		"rename":       {rename(path, locked), locked, os.ErrNotExist},
		"link":         {link(path, locked), path, os.ErrNotExist},
		"remove":       {remove(locked.Child("folder", true)), locked.Child("folder", true), os.ErrPermission},
		"removeSingle": {removeSingle(locked.Child("folder", true)), locked.Child("folder", true), os.ErrPermission},
	} {
		require.ErrorIs(t, tt.err, tt.target, name)
		assert.ErrorContains(t, tt.err, tt.path.String(), name)
		assert.NotContains(t, tt.err.Error(), root, name)
	}

	// A path below a file is neither there nor missing
	belowFile := file_model.UsersRootPath.Child("a file", true).Child("below", false)

	require.NoError(t, os.WriteFile(filepath.Join(root, "a file"), nil, 0o600))
	assert.PanicsWithError(t, "stat "+belowFile.String()+": not a directory", func() { exists(belowFile) })

	// There is nothing to remove, or the folder is not empty
	assert.NoError(t, removeSingle(path))
	assert.NoError(t, removeSingle(locked))
	assert.DirExists(t, locked.ToAbsolute())
}
