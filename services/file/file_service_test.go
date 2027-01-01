package file //nolint:testpackage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	ctxservice "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNewFileService(t *testing.T) {
	t.Run("creates file service", func(t *testing.T) {
		ctx := newTestContext()

		fs, err := NewFileService(ctx)

		require.NoError(t, err)
		assert.NotNil(t, fs)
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

		// Verify: IDs are kept when the tree is loaded again, also in a folder that has only a new file in memory during a move
		ctx, fs = reloadFileService(t, ctx)
		movedSubfolder, err = fs.GetFileByID(ctx, movedSubfolder.ID())
		require.NoError(t, err)
		createTestFile(t, ctx, fs, movedSubfolder, "new.txt", []byte("new"))

		movedFolder = movedSubfolder.GetParent()
		require.NoError(t, fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{movedFolder}, movedFolder.GetParent().GetParent()))

		ctx, fs = reloadFileService(t, ctx)
		movedFile, err = fs.GetFileByID(ctx, movedFile.ID())
		require.NoError(t, err)
		assert.Equal(t, file_model.UsersRootPath.Child("testuser/folder/subfolder/file.txt", false), movedFile.GetPortablePath())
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
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "delete.txt", []byte("delete me"))
		fileID := file.ID()
		filePath := file.GetPortablePath()

		caches, err := fs.GetFileByFilepath(ctx, file_model.CacheRootPath)
		require.NoError(t, err)

		_, err = fs.CreateFolder(ctx, caches, file_model.ZipsDirPath.Filename())
		require.NoError(t, err)

		zip, err := fs.NewZip(ctx, "takeout.zip")
		require.NoError(t, err)

		for _, path := range []wlfs.Filepath{userHome.GetPortablePath(), file_model.UsersRootPath, file_model.CacheRootPath, file_model.ZipsDirPath, file_model.RestoreDirPath} {
			folder, err := fs.GetFileByFilepath(ctx, path)
			require.NoError(t, err)
			require.ErrorContains(t, fs.DeleteFiles(ctx, folder), "cannot move, rename or delete", path)
		}

		// A file whose content cannot be kept or read is not deleted
		restoreDir := filepath.Clean(file_model.RestoreDirPath.ToAbsolute())
		require.NoError(t, os.Rename(restoreDir, restoreDir+".gone"))
		require.ErrorIs(t, fs.DeleteFiles(ctx, file), os.ErrNotExist)
		require.NoError(t, os.Rename(restoreDir+".gone", restoreDir))

		require.NoError(t, os.Chtimes(filePath.ToAbsolute(), time.Now(), time.Now().Add(time.Hour)))
		require.NoError(t, os.Chmod(filePath.ToAbsolute(), 0))
		require.ErrorIs(t, fs.DeleteFiles(ctx, file), os.ErrPermission)
		assertFileExistsOnDisk(t, filePath)

		action, err := history.GetLastActionByFileIDBefore(ctx, fileID, time.Now())
		require.NoError(t, err)
		assert.Equal(t, history.FileCreate, action.ActionType)

		// An unchanged file is not read, and a client that gives up does not stop the delete
		require.NoError(t, os.Chtimes(filePath.ToAbsolute(), time.Now(), file.ModTime()))

		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		err = fs.DeleteFiles(canceledCtx, zip, file)
		require.NoError(t, err)

		// The content is kept, also if the first file is not one of a user
		assertFileExistsOnDisk(t, file_model.RestoreDirPath.Child(file.GetContentID(), false))

		action, err = history.GetLastActionByFileIDBefore(ctx, fileID, time.Now())
		require.NoError(t, err)
		assert.Equal(t, history.FileDelete, action.ActionType)

		// Files outside of USERS are removed without a copy
		zip, err = fs.NewZip(ctx, "takeout.zip")
		require.NoError(t, err)
		require.NoError(t, fs.DeleteFiles(ctx, zip))
		assertFileNotExistsOnDisk(t, file_model.RestoreDirPath.Child(zip.ID(), false))

		// Verify: file removed from service
		assertFileNotInService(t, ctx, fs, fileID)

		// Verify: file removed from original location
		assertFileNotExistsOnDisk(t, filePath)

		// Verify: a second delete does not touch a new file with the same name
		newFile := createTestFile(t, ctx, fs, userHome, "delete.txt", []byte("new"))
		require.NoError(t, fs.DeleteFiles(ctx, file))
		assertFileExistsOnDisk(t, newFile.GetPortablePath())

		atPath, err := history.GetActionAtFilepath(ctx, filePath)
		require.NoError(t, err)
		assert.Equal(t, newFile.ID(), atPath.FileID)
	})

	t.Run("keeps the content that a file had last", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		trash, err := fs.GetFileByFilepath(ctx, userHome.GetPortablePath().Child(file_model.UserTrashDirName, true))
		require.NoError(t, err)

		// An older version kept other content under the ID of some of the files
		contentID := createTestFile(t, ctx, fs, userHome, "first", []byte("12345")).GetContentID()
		require.NoError(t, os.WriteFile(file_model.RestoreDirPath.Child(contentID, false).ToAbsolute(), []byte("only copy"), 0o600))

		for _, tt := range []struct {
			name     string
			loaded   [][]byte
			onDisk   string
			modified time.Duration
		}{
			{"unchanged", [][]byte{[]byte("12345")}, "12345", -2 * time.Hour},
			{"copy", [][]byte{[]byte("12345")}, "12345", -2 * time.Hour},
			{"same size", [][]byte{[]byte("12345")}, "54321", -time.Minute},
			{"replaced by an older file", [][]byte{[]byte("loaded")}, "changed", -2 * time.Hour},
			{"loaded as empty", nil, "not empty", 0},
			{"emptied", [][]byte{[]byte("loaded")}, "", 0},
		} {
			file, err := fs.CreateFile(context.WithValue(ctx, SkipJournalKey, true), userHome, tt.name, tt.loaded...) //nolint:staticcheck
			require.NoError(t, err)
			require.NoError(t, media_model.SaveMedia(ctx, &media_model.Media{ContentID: tt.name, FileIDs: []string{file.ID()}}))

			// The file is an hour old
			created := history.NewCreateAction(ctx, file)
			created.ID = primitive.NewObjectIDFromTimestamp(time.Now().Add(-time.Hour))
			require.NoError(t, history.SaveAction(ctx, &created))

			path := file.GetPortablePath().ToAbsolute()
			modified := time.Now().Add(tt.modified)
			require.NoError(t, os.WriteFile(path, []byte(tt.onDisk), 0o600))
			require.NoError(t, os.Chtimes(path, modified, modified))
			require.NoError(t, fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{file}, trash))

			require.NoError(t, fs.DeleteFiles(ctx, file))

			deletion, err := history.GetLastActionByFileIDBefore(ctx, file.ID(), time.Now())
			require.NoError(t, err)

			media, err := media_model.GetMediaByContentID(ctx, tt.name)
			require.NoError(t, err)
			assert.Empty(t, media.FileIDs)

			past, err := journal.GetPastFileByID(ctx, file.ID(), deletion.Timestamp.Add(-time.Millisecond))
			require.NoError(t, err)
			assert.EqualValues(t, len(tt.onDisk), past.Size(), tt.name)

			if tt.onDisk != "" {
				kept, err := os.ReadFile(file_model.RestoreDirPath.Child(past.GetContentID(), false).ToAbsolute())
				require.NoError(t, err)
				assert.Equal(t, tt.onDisk, string(kept), tt.name)
			}
		}

		// A restored file is a link to the kept one, so an edit in place changes both. The next deleted copy replaces what is kept.
		deleteCopy := func() string {
			file := createTestFile(t, ctx, fs, userHome, "copy", []byte("original"))
			require.NoError(t, fs.DeleteFiles(ctx, file))

			return file.GetContentID()
		}
		restore := func(name, contentID string) *file_model.WeblensFileImpl {
			restored, err := fs.LinkContent(journal.WithRestoredFile(ctx, name), userHome, name, contentID)
			require.NoError(t, err)

			return restored
		}
		edit := func(file *file_model.WeblensFileImpl) {
			require.NoError(t, os.WriteFile(file.GetPortablePath().ToAbsolute(), []byte(file.Name()), 0o600))
		}

		originalID := deleteCopy()

		require.NoError(t, fs.DeleteFiles(ctx, restore("restored", originalID)))
		edit(restore("edited", deleteCopy()))
		require.NoError(t, fs.DeleteFiles(ctx, restore("restored after the edit", originalID)))

		editedLater := restore("edited later", deleteCopy())

		deleteCopy()
		edit(editedLater)

		require.NoError(t, fs.DeleteFiles(ctx, createTestFile(t, ctx, fs, userHome, "twin", []byte("twins")), createTestFile(t, ctx, fs, userHome, "other twin", []byte("twins"))))

		// Nothing is lost or there twice. Only content that had the place of another one is not under its ID.
		paths, err := getChildFilepaths(file_model.RestoreDirPath)
		require.NoError(t, err)

		kept := []string{}

		for _, path := range paths {
			content, err := os.ReadFile(path.ToAbsolute())
			require.NoError(t, err)

			contentID, err := hashContent(ctx, path)
			require.NoError(t, err)

			kept = append(kept, fmt.Sprint(string(content), path.Filename() == contentID))
		}

		assert.ElementsMatch(t, []string{"12345true", "54321true", "changedtrue", "not emptytrue", "originaltrue", "editedfalse", "editedtrue", "twinstrue", "only copyfalse"}, kept)

		// On Linux, a deleted symlink is kept as a symlink. The delete of its target replaces it.
		target := createTestFile(t, ctx, fs, userHome, "target", []byte("target"))
		keptPath := file_model.RestoreDirPath.Child(target.GetContentID(), false).ToAbsolute()
		require.NoError(t, os.Symlink(target.GetPortablePath().ToAbsolute(), keptPath))
		require.NoError(t, fs.DeleteFiles(ctx, target))

		content, err := os.ReadFile(keptPath)
		require.NoError(t, err)
		assert.Equal(t, "target", string(content))
	})

	t.Run("deletes only the requested files while other requests change them", func(t *testing.T) {
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		// Two requests delete a folder, and a new one gets its name before the slower one ends
		createFull := func() *file_model.WeblensFileImpl {
			full := createTestFolder(t, ctx, fs, userHome, "full")
			for i := range 60 {
				createTestFile(t, ctx, fs, full, fmt.Sprint(i), fmt.Append(nil, i))
			}

			return full
		}

		full := createFull()
		results := make(chan error, 2)

		for range cap(results) {
			go func() { results <- fs.DeleteFiles(ctx, full) }()
		}

		require.NoError(t, <-results)

		full = createFull()

		require.NoError(t, <-results)

		onDisk, err := getChildFilepaths(full.GetPortablePath())
		require.NoError(t, err)
		assert.Len(t, onDisk, 60)

		// The delete waits for the last folder, while the files before it are changed, moved away and added
		folder := createTestFolder(t, ctx, fs, userHome, "folder")
		blocked := createTestFolder(t, ctx, fs, userHome, "blocked")
		changed := createTestFile(t, ctx, fs, folder, "changed", []byte("original"))
		moved := []*file_model.WeblensFileImpl{createTestFile(t, ctx, fs, folder, "moved", []byte("moved")), createTestFile(t, ctx, fs, userHome, "moved too", []byte("moved too"))}
		last := createTestFile(t, ctx, fs, userHome, "last", []byte("last"))

		require.NoError(t, blocked.WithLock(func() error {
			go func() { results <- fs.DeleteFiles(ctx, folder, moved[1], last, blocked) }()

			require.Eventually(t, func() bool { return exists(file_model.RestoreDirPath.Child(last.GetContentID(), false)) }, 10*time.Second, 5*time.Millisecond)

			createTestFile(t, ctx, fs, folder, "late", []byte("content of late"))

			for _, f := range []*file_model.WeblensFileImpl{changed, last} {
				path := f.GetPortablePath().ToAbsolute()
				require.NoError(t, os.Remove(path))
				require.NoError(t, os.WriteFile(path, []byte("content of "+f.Name()), 0o600))
			}

			return fs.MoveFiles(ctx, moved, full)
		}))
		require.NoError(t, <-results)

		for _, f := range []*file_model.WeblensFileImpl{folder, last, blocked} {
			assertFileNotExistsOnDisk(t, f.GetPortablePath())
		}

		// What arrived or changed in the meantime is kept too
		keptFolder := file_model.RestoreDirPath.Child(folder.ID(), true)
		for name, path := range map[string]wlfs.Filepath{"late": keptFolder.Child("late", false), "changed": keptFolder.Child("changed", false), "last": file_model.RestoreDirPath.Child(last.ID(), false)} {
			kept, err := os.ReadFile(path.ToAbsolute())
			require.NoError(t, err)
			assert.Equal(t, "content of "+name, string(kept))
		}

		for _, f := range moved {
			assertFileExistsOnDisk(t, f.GetPortablePath())

			lastAction, err := history.GetLastActionByFileIDBefore(ctx, f.ID(), time.Now())
			require.NoError(t, err)
			assert.Equal(t, history.FileMove, lastAction.ActionType)
		}

		// A file that moves away after the delete is recorded stays too
		first, second := createTestFile(t, ctx, fs, full, "first", []byte("first")), createTestFile(t, ctx, fs, userHome, "second", []byte("second"))

		require.NoError(t, full.WithLock(func() error {
			go func() { results <- fs.DeleteFiles(ctx, first, second) }()

			require.Eventually(t, func() bool {
				lastAction, err := history.GetLastActionByFileIDBefore(ctx, second.ID(), time.Now())

				return err == nil && lastAction.ActionType == history.FileDelete
			}, 10*time.Second, 5*time.Millisecond)

			return fs.MoveFiles(ctx, []*file_model.WeblensFileImpl{second}, createTestFolder(t, ctx, fs, userHome, "other"))
		}))
		require.NoError(t, <-results)
		assertFileExistsOnDisk(t, second.GetPortablePath())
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

		// On the disk, a folder has the name of this one
		replacedPath := createTestFile(t, ctx, fs, folder, "replaced", []byte("replaced")).GetPortablePath().ToAbsolute()
		require.NoError(t, os.Remove(replacedPath))
		require.NoError(t, os.Mkdir(replacedPath, 0o700))

		// This one is gone from the disk before the folder is deleted
		require.NoError(t, os.Remove(createTestFile(t, ctx, fs, subfolder, "gone.txt", []byte("gone")).GetPortablePath().ToAbsolute()))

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

		for i := range folders {
			folders[i] = createTestFolder(t, ctx, fs, userHome, strconv.Itoa(i))
			deleted[i] = createTestFile(t, ctx, fs, folders[i], "source.txt", []byte(fmt.Sprintf("deleted-%d", i)))
		}

		require.NoError(t, fs.DeleteFiles(ctx, deleted...))

		// Create destination folder with a file of the same name
		destFolder := createTestFolder(t, ctx, fs, userHome, "dest")
		_ = createTestFile(t, ctx, fs, destFolder, "source.txt", []byte("existing content"))
		contents := []string{"existing content"}

		// Link, move and rename files at the same time - the linked and moved files should get renamed
		var wg sync.WaitGroup

		wg.Go(func() {
			for _, file := range deleted {
				err := wlerrors.WithStack(file_model.ErrFileAlreadyExists)
				for wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
					path, pathErr := MakeUniqueChildName(destFolder.GetPortablePath(), "source.txt", false)
					assert.NoError(t, pathErr)

					_, err = fs.LinkContent(ctx, destFolder, path.Filename(), file.GetContentID())
				}

				assert.NoError(t, err)
			}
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

		assert.ElementsMatch(t, []string{"child1.txt", "child2.txt", "child3.txt", "locked"}, names)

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
		skipCtx := context.WithValue(ctx, SkipJournalKey, true) //nolint:staticcheck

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
		ctx, _ := newIntegrationTestContext(t)
		appCtx, ok := ctxservice.FromContext(ctx)
		require.True(t, ok)

		fs := appCtx.GetFileService()

		userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
		require.NoError(t, err)

		file := createTestFile(t, ctx, fs, userHome, "deleteskip.txt", []byte("content"))
		filePath := file.GetPortablePath()

		// Add skip journal to context
		skipCtx := context.WithValue(ctx, SkipJournalKey, true) //nolint:staticcheck

		err = fs.DeleteFiles(skipCtx, file)
		require.NoError(t, err)

		assertFileNotExistsOnDisk(t, filePath)
		assertFileNotExistsOnDisk(t, file_model.RestoreDirPath.Child(file.GetContentID(), false))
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

func TestLinkContent(t *testing.T) {
	ctx, _ := newIntegrationTestContext(t)
	appCtx, ok := ctxservice.FromContext(ctx)
	require.True(t, ok)

	fs := appCtx.GetFileService()

	userHome, err := fs.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("testuser", true))
	require.NoError(t, err)

	original := createTestFile(t, ctx, fs, userHome, "original", []byte("content"))

	linked, err := fs.LinkContent(ctx, userHome, "linked", original.GetContentID())
	require.NoError(t, err)

	content, err := os.ReadFile(linked.GetPortablePath().ToAbsolute())
	require.NoError(t, err)
	assert.Equal(t, "content", string(content))

	action, err := history.GetLastActionByFileIDBefore(ctx, linked.ID(), time.Now())
	require.NoError(t, err)
	assert.Equal(t, history.FileCreate, action.ActionType)
	assert.Equal(t, original.GetContentID(), action.ContentID)
	assert.NotEqual(t, original.ID(), linked.ID())

	// The history can name a file outside of the restore tree
	outside := history.FileAction{ActionType: history.FileCreate, TowerID: "tower", FileID: "outside", ContentID: "../outside", Filepath: userHome.GetPortablePath().Child("outside", false), Timestamp: time.Now()}
	require.NoError(t, history.SaveAction(ctx, &outside))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(file_model.RestoreDirPath.ToAbsolute()), "outside"), []byte("outside"), 0o600))

	// Older entries can have an empty content ID
	_, err = appCtx.DB.Collection(history.FileHistoryCollectionKey).InsertOne(ctx, bson.M{"fileID": "folder", "contentID": "", "actionType": history.FileCreate})
	require.NoError(t, err)

	for _, tt := range []struct {
		name, contentID string
		want            error
	}{
		{"linked", original.GetContentID(), file_model.ErrFileAlreadyExists},
		{"a/b", original.GetContentID(), file_model.ErrInvalidFilename},
		{"lost", "lost", file_model.ErrFileNotFound},
		{"without content", "", file_model.ErrFileNotFound},
		{"other", outside.ContentID, file_model.ErrFileNotFound},
	} {
		_, err = fs.LinkContent(ctx, userHome, tt.name, tt.contentID)
		assert.ErrorIs(t, err, tt.want, tt.name)
	}
}

func TestWriteContent(t *testing.T) {
	ctx, _ := newIntegrationTestContext(t)
	appCtx, ok := ctxservice.FromContext(ctx)
	require.True(t, ok)

	fs := appCtx.GetFileService()

	folder, err := fs.GetFileByFilepath(ctx, file_model.RestoreDirPath)
	require.NoError(t, err)

	contentHash := sha256.New()
	_, _ = io.WriteString(contentHash, "first half, second half")
	contentID := file_model.HashToContentID(contentHash)

	errInterrupted := wlerrors.New("interrupted")
	errs := make([]error, 5)

	// These downloads run at the same time. The first one ends early, the second one has other content.
	var started, done sync.WaitGroup

	started.Add(len(errs))

	for i := range errs {
		done.Go(func() {
			_, errs[i] = fs.WriteContent(ctx, folder, contentID, contentID, func(dest io.Writer) error {
				_, err := io.WriteString(dest, "first half, ")
				assert.NoError(t, err)

				started.Done()
				started.Wait()

				switch i {
				case 0:
					return errInterrupted
				case 1:
					return nil
				}

				_, err = io.WriteString(dest, "second half")

				return err
			})
		})
	}

	done.Wait()

	require.ErrorIs(t, errs[0], errInterrupted)
	require.ErrorIs(t, errs[1], file_model.ErrFileNotFound)

	written := 0

	for _, err := range errs[2:] {
		if err == nil {
			written++
		} else {
			require.ErrorIs(t, err, file_model.ErrFileAlreadyExists)
		}
	}

	assert.Equal(t, 1, written)

	entries, err := os.ReadDir(folder.GetPortablePath().ToAbsolute())
	require.NoError(t, err)
	require.Len(t, entries, 1)

	content, err := os.ReadFile(folder.GetPortablePath().Child(contentID, false).ToAbsolute())
	require.NoError(t, err)
	assert.Equal(t, "first half, second half", string(content))
}

func newTestContext() context.Context {
	logger := wlog.NewZeroLogger()
	basicCtx := ctxservice.NewBasicContext(context.Background(), logger)

	return ctxservice.NewAppContext(basicCtx)
}
