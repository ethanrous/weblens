package file_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/file"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRoot is the root alias used for testing.
const TestRoot = "test"

// testSetup creates a temporary directory for testing and returns a cleanup function.
func testSetup(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "weblens_test_*")
	require.NoError(t, err)

	err = file_system.RegisterAbsolutePrefix(TestRoot, tempDir)
	if err != nil {
		t.Fatalf("Failed to register test root: %v", err)
	}

	cleanup := func() {
		err := os.RemoveAll(tempDir)
		if err != nil {
			t.Logf("Failed to cleanup test directory: %v", err)
		}
	}

	t.Cleanup(cleanup)
}

func TestWeblensFile_BasicOperations(t *testing.T) {
	testSetup(t)

	t.Run("CreateAndVerifyFile", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "test.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		data := []byte("test content")
		n, err := f.Write(data)
		assert.NoError(t, err)
		assert.Equal(t, len(data), n)

		assert.True(t, f.Exists())

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, data, content)
	})

	t.Run("CreateDirectory", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "testdir/")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		err := f.CreateSelf()
		assert.NoError(t, err)

		assert.True(t, f.Exists())
		assert.True(t, f.IsDir())
	})
}

func TestWeblensFile_HierarchyOperations(t *testing.T) {
	testSetup(t)

	t.Run("ParentChildRelationships", func(t *testing.T) {
		parentPath := file_system.BuildFilePath(TestRoot, "parent/")
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path: parentPath,
		})
		err := parent.CreateSelf()
		require.NoError(t, err)

		childPath := file_system.BuildFilePath(TestRoot, "parent/child.txt")
		child := file.NewWeblensFile(file.NewFileOptions{
			Path: childPath,
		})

		err = child.SetParent(parent)
		assert.NoError(t, err)
		err = parent.AddChild(child)
		assert.NoError(t, err)

		assert.Equal(t, parent, child.GetParent())
		children := parent.GetChildren()
		assert.Contains(t, children, child)

		retrievedChild, err := parent.GetChild(child.Name())
		assert.NoError(t, err)
		assert.Equal(t, child, retrievedChild)
	})

	t.Run("RemoveChild", func(t *testing.T) {
		parentPath := file_system.BuildFilePath(TestRoot, "parent2/")
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path: parentPath,
		})
		err := parent.CreateSelf()
		require.NoError(t, err)

		childPath := file_system.BuildFilePath(TestRoot, "parent2/child.txt")
		child := file.NewWeblensFile(file.NewFileOptions{
			Path: childPath,
		})

		err = parent.AddChild(child)
		require.NoError(t, err)

		err = parent.RemoveChild(child.Name())
		assert.NoError(t, err)

		_, err = parent.GetChild(child.Name())
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrFileNotFound)
	})
}

func TestWeblensFile_ContentOperations(t *testing.T) {
	testSetup(t)

	t.Run("WriteAndRead", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "content.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		data := []byte("test content")
		n, err := f.Write(data)
		assert.NoError(t, err)
		assert.Equal(t, len(data), n)

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, data, content)

		reader, err := f.Readable()
		assert.NoError(t, err)

		buf := make([]byte, 4)

		n, err = reader.Read(buf)
		assert.NoError(t, err)
		assert.Equal(t, 4, n)
		assert.Equal(t, []byte("test"), buf)
	})

	t.Run("Errors have the portable path", func(t *testing.T) {
		folder := file.NewWeblensFile(file.NewFileOptions{Path: file_system.BuildFilePath(TestRoot, "missing/")})
		f := file.NewWeblensFile(file.NewFileOptions{Path: folder.GetPortablePath().Child("file.txt", false)})
		require.NoError(t, f.SetParent(folder))
		require.NoError(t, folder.AddChild(f))

		_, readErr := f.Readable()
		_, readAllErr := f.ReadAll()
		_, writerErr := f.Writer()
		_, writeErr := f.Write([]byte("content"))
		_, statErr := f.LoadStat()

		for i, err := range []error{readErr, readAllErr, writerErr, writeErr, statErr, f.WriteAt([]byte("content"), 0), f.CreateSelf(), folder.RenameChild(f, "new.txt")} {
			require.ErrorIs(t, err, os.ErrNotExist, i)
			assert.ErrorContains(t, err, f.GetPortablePath().String(), i)
			assert.NotContains(t, err.Error(), f.GetPortablePath().ToAbsolute(), i)
		}
	})

	t.Run("LargeFileOperations", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "large.bin")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		data := make([]byte, 10*1024*1024)
		_, err := rand.Read(data)
		require.NoError(t, err)

		n, err := f.Write(data)
		assert.NoError(t, err)
		assert.Equal(t, len(data), n)

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, data, content)
	})
}

func TestWeblensFile_ConcurrentOperations(t *testing.T) {
	testSetup(t)

	t.Run("ConcurrentReads", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "concurrent.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		data := []byte("test content for concurrent reading")
		_, err := f.Write(data)
		require.NoError(t, err)

		var wg sync.WaitGroup

		numGoroutines := 10
		wg.Add(numGoroutines)

		for range numGoroutines {
			go func() {
				defer wg.Done()

				content, err := f.ReadAll()
				assert.NoError(t, err)
				assert.Equal(t, data, content)
			}()
		}

		wg.Wait()
	})

	t.Run("ConcurrentWritesAndReads", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "concurrent_rw.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		err := f.CreateSelf()
		require.NoError(t, err)

		var wg sync.WaitGroup

		numWriters := 5
		numReaders := 5

		wg.Add(numWriters + numReaders)

		for i := range numWriters {
			go func(id int) {
				defer wg.Done()

				data := fmt.Appendf(nil, "writer_%d", id)

				err := f.WriteAt(data, 0)
				assert.NoError(t, err)
				time.Sleep(10 * time.Millisecond)
			}(i)
		}

		for range numReaders {
			go func() {
				defer wg.Done()

				_, err := f.ReadAll()
				assert.NoError(t, err)
				time.Sleep(10 * time.Millisecond)
			}()
		}

		wg.Wait()
	})
}

func TestWeblensFile_ErrorHandling(t *testing.T) {
	testSetup(t)

	t.Run("ReadNonExistentFile", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "nonexistent.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})

		_, err := f.ReadAll()
		assert.Error(t, err)
	})

	t.Run("WriteToDirectory", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "testdir/")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: path,
		})
		err := f.CreateSelf()
		require.NoError(t, err)

		_, err = f.Write([]byte("test"))
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrDirectoryNotAllowed)
	})

	t.Run("InvalidParentChild", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "parent/"),
		})
		child := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath("different", "path/child"),
		})

		err := child.SetParent(parent)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrNotChild)
	})
}

func TestWeblensFile_MemoryOperations(t *testing.T) {
	t.Run("MemOnlyFile", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:    file_system.BuildFilePath("memory", "memory.txt"),
			FileID:  "mem1",
			MemOnly: true,
		})

		data := []byte("memory only content")
		n, err := f.Write(data)
		assert.NoError(t, err)
		assert.Equal(t, len(data), n)

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, data, content)

		assert.False(t, f.Exists())
	})

	t.Run("MemOnlyWithBuffer", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:    file_system.BuildFilePath("memory", "buffer.txt"),
			FileID:  "mem2",
			MemOnly: true,
		})

		buf := bytes.NewBuffer(nil)
		data := []byte("buffer test")
		_, err := buf.Write(data)
		require.NoError(t, err)

		n, err := f.Write(buf.Bytes())
		assert.NoError(t, err)
		assert.Equal(t, buf.Len(), n)

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, data, content)
	})
}

func TestWeblensFile_Identity(t *testing.T) {
	testSetup(t)

	t.Run("ID and SetID", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:   file_system.BuildFilePath(TestRoot, "identity.txt"),
			FileID: "initial-id",
		})

		assert.Equal(t, "initial-id", f.ID())

		f.SetID("new-id")
		assert.Equal(t, "new-id", f.ID())
	})

	t.Run("Name returns filename", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "subdir/myfile.txt"),
		})

		assert.Equal(t, "myfile.txt", f.Name())
	})

	t.Run("Name returns directory name", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "subdir/mydir/"),
		})

		assert.Equal(t, "mydir", f.Name())
	})

	t.Run("GetPortablePath and SetPortablePath", func(t *testing.T) {
		originalPath := file_system.BuildFilePath(TestRoot, "original.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: originalPath,
		})

		assert.Equal(t, originalPath, f.GetPortablePath())

		newPath := file_system.BuildFilePath(TestRoot, "renamed.txt")
		f.SetPortablePath(newPath)
		assert.Equal(t, newPath, f.GetPortablePath())
	})

	t.Run("GetFileOwnerName", func(t *testing.T) {
		originalPath := file_system.BuildFilePath(file.UsersTreeKey, "someuser", "file.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: originalPath,
		})

		ownerName, err := file.GetFileOwnerName(context.Background(), f)
		if err != nil {
			t.Fatalf("Failed to get file owner name: %v", err)
		}

		assert.Equal(t, "someuser", ownerName)
	})

	t.Run("IsFileInTrash", func(t *testing.T) {
		trashPath := file_system.BuildFilePath(file.UsersTreeKey, "someuser", file.UserTrashDirName, "file.txt")
		trashF := file.NewWeblensFile(file.NewFileOptions{
			Path: trashPath,
		})

		isInTrash := file.IsFileInTrash(trashF)
		assert.True(t, isInTrash)

		nonTrashPath := file_system.BuildFilePath(file.UsersTreeKey, "someuser2", "anyotherpath", "notes on "+file.UserTrashDirName)
		nonTrashF := file.NewWeblensFile(file.NewFileOptions{
			Path: nonTrashPath,
		})

		isInTrash = file.IsFileInTrash(nonTrashF)
		assert.False(t, isInTrash)
	})
}

func TestWeblensFile_FileInfo(t *testing.T) {
	testSetup(t)

	t.Run("Size", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "size.txt"),
			Size: 100,
		})

		assert.Equal(t, int64(100), f.Size())
	})

	// t.Run("Size for memory-only past file", func(t *testing.T) {
	// 	f := file.NewTestFile(file.TestFileOptions{
	// 		RootName:   TestRoot,
	// 		RelPath:    "pastsize.txt",
	// 		Size:       500,
	// 		IsPastFile: true,
	// 	})
	//
	// 	assert.Equal(t, int64(500), f.Size())
	// })

	t.Run("LoadStat for existing file", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "loadstat.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		data := []byte("test content for loadstat")
		_, err := f.Write(data)
		require.NoError(t, err)

		// The size of a new file is not loaded yet
		newSize, err := file.NewWeblensFile(file.NewFileOptions{Path: path}).LoadStat()
		assert.NoError(t, err)
		assert.Equal(t, int64(len(data)), newSize)
	})

	t.Run("LoadStat while children change", func(t *testing.T) {
		dir := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "stat_concurrent/"),
			CreateNow: true,
		})
		child := file.NewWeblensFile(file.NewFileOptions{Path: dir.GetPortablePath().Child("child.txt", false), Size: 1})

		var wg sync.WaitGroup

		wg.Go(func() {
			for range 1000 {
				_, err := dir.LoadStat()
				assert.NoError(t, err)
			}
		})

		wg.Go(func() {
			for range 1000 {
				assert.NoError(t, dir.AddChild(child))
				assert.NoError(t, dir.RemoveChild(child.Name()))
			}
		})

		wg.Wait()
	})

	t.Run("LoadStat for non-existent file returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "nonexistent_loadstat.txt"),
		})

		_, err := f.LoadStat()
		assert.Error(t, err)
	})
}

func TestWeblensFile_IOOperations(t *testing.T) {
	testSetup(t)

	t.Run("children can change while they are read", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{Path: file_system.BuildFilePath(TestRoot, "readdir_concurrent/")})

		var wg sync.WaitGroup

		for i := range 10 {
			wg.Go(func() {
				child := file.NewWeblensFile(file.NewFileOptions{
					Path: file_system.BuildFilePath(TestRoot, fmt.Sprintf("readdir_concurrent/child%d.txt", i)),
				})
				assert.NoError(t, parent.AddChild(child))

				_ = parent.GetChildren()

				assert.NoError(t, parent.RemoveChild(child.Name()))
			})
		}

		wg.Wait()
		assert.Empty(t, parent.GetChildren())
	})

	t.Run("Writer returns write closer", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writer.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		writer, err := f.Writer()
		assert.NoError(t, err)
		assert.NotNil(t, writer)

		n, err := writer.Write([]byte("written via writer"))
		assert.NoError(t, err)
		assert.Equal(t, 18, n)

		err = writer.Close()
		assert.NoError(t, err)

		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, []byte("written via writer"), content)
	})

	t.Run("Writer on directory returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "writer_dir/"),
			CreateNow: true,
		})

		_, err := f.Writer()
		assert.Error(t, err)
	})

	t.Run("Readable on directory returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "readable_dir/"),
			CreateNow: true,
		})

		_, err := f.Readable()
		assert.Error(t, err)
	})
}

func TestWeblensFile_StateOperations(t *testing.T) {
	testSetup(t)

	t.Run("WithLock executes function under lock", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "withlock.txt"),
			CreateNow: true,
		})

		executed := false
		err := f.WithLock(func() error {
			executed = true

			return nil
		})

		assert.NoError(t, err)
		assert.True(t, executed)
	})

	t.Run("WithLock propagates error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "withlock_err.txt"),
			CreateNow: true,
		})

		expectedErr := fmt.Errorf("test error")
		err := f.WithLock(func() error {
			return expectedErr
		})

		assert.Error(t, err)
		assert.Equal(t, expectedErr, err)
	})
}

func TestWeblensFile_ContentID(t *testing.T) {
	testSetup(t)

	t.Run("GetContentID and SetContentID", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "contentid.txt"),
			ContentID: "initial-content-id",
		})

		assert.Equal(t, "initial-content-id", f.GetContentID())

		f.SetContentID("new-content-id")
		assert.Equal(t, "new-content-id", f.GetContentID())
	})

	t.Run("GenerateContentID for file", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "generateid.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		data := []byte("content for hashing")
		_, err := f.Write(data)
		require.NoError(t, err)

		ctx := t.Context()
		contentID, err := file.GenerateContentID(ctx, f)
		assert.NoError(t, err)
		assert.NotEmpty(t, contentID)
		assert.Equal(t, 20, len(contentID))

		// Calling again should return same ID
		contentID2, err := file.GenerateContentID(ctx, f)
		assert.NoError(t, err)
		assert.Equal(t, contentID, contentID2)
	})

	t.Run("GenerateContentID for directory returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "contentid_dir/"),
			CreateNow: true,
		})

		ctx := t.Context()
		_, err := file.GenerateContentID(ctx, f)
		assert.Error(t, err)
	})

	t.Run("GenerateContentID for empty file", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "empty_contentid.txt"),
			CreateNow: true,
		})

		ctx := t.Context()
		contentID, err := file.GenerateContentID(ctx, f)
		assert.NoError(t, err)
		assert.True(t, file.IsEmptyContentID(contentID))
	})
}

func TestWeblensFile_HierarchyExtended(t *testing.T) {
	testSetup(t)

	t.Run("ChildrenLoaded returns false for uninitialized", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "unloaded_dir/"),
		})

		assert.False(t, f.ChildrenLoaded())
	})

	t.Run("IsParentOf returns true for child", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "isparent/"),
			CreateNow: true,
		})

		child := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "isparent/child.txt"),
			CreateNow: true,
		})

		assert.True(t, parent.IsParentOf(child))
	})

	// t.Run("IsParentOf returns true for grandchild", func(t *testing.T) {
	// 	// Using test files that don't need to exist on disk
	// 	grandparent := file.NewTestFile(file.TestFileOptions{
	// 		RootName: TestRoot,
	// 		RelPath:  "isgrandparent/",
	// 		IsDir:    true,
	// 	})
	//
	// 	grandchild := file.NewTestFile(file.TestFileOptions{
	// 		RootName: TestRoot,
	// 		RelPath:  "isgrandparent/parent/child.txt",
	// 	})
	//
	// 	assert.True(t, grandparent.IsParentOf(grandchild))
	// })

	// t.Run("IsParentOf returns false for unrelated files", func(t *testing.T) {
	// 	// Using test files that don't need to exist on disk
	// 	f1 := file.NewTestFile(file.TestFileOptions{
	// 		RootName: TestRoot,
	// 		RelPath:  "unrelated1/",
	// 		IsDir:    true,
	// 	})
	//
	// 	f2 := file.NewTestFile(file.TestFileOptions{
	// 		RootName: TestRoot,
	// 		RelPath:  "unrelated2/file.txt",
	// 	})
	//
	// 	assert.False(t, f1.IsParentOf(f2))
	// })

	// t.Run("IsParentOf returns false for different roots", func(t *testing.T) {
	// 	f1 := file.NewTestFile(file.TestFileOptions{
	// 		RootName: "root1",
	// 		RelPath:  "parent/",
	// 		IsDir:    true,
	// 	})
	//
	// 	f2 := file.NewTestFile(file.TestFileOptions{
	// 		RootName: "root2",
	// 		RelPath:  "parent/child.txt",
	// 	})
	//
	// 	assert.False(t, f1.IsParentOf(f2))
	// })
}

func TestWeblensFile_Lifecycle(t *testing.T) {
	testSetup(t)

	t.Run("SetModifiedTime updates modification time", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:       file_system.BuildFilePath(TestRoot, "setmodtime.txt"),
			IsPastFile: true,
		})

		newTime := time.Date(2023, 6, 15, 12, 0, 0, 0, time.UTC)
		f.SetModifiedTime(newTime)

		// For past files, ModTime returns the set time directly
		assert.Equal(t, newTime, f.ModTime())
	})
}

func TestWeblensFile_DirectorySize(t *testing.T) {
	testSetup(t)

	t.Run("Size calculates directory size from children", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "dirsize/"),
			CreateNow: true,
		})

		child1 := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "dirsize/child1.txt"),
			CreateNow: true,
		})
		_, err := child1.Write([]byte("12345"))
		require.NoError(t, err)
		require.NoError(t, child1.SetParent(parent))
		require.NoError(t, parent.AddChild(child1))

		child2 := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "dirsize/child2.txt"),
			CreateNow: true,
		})
		_, err = child2.Write([]byte("1234567890"))
		require.NoError(t, err)
		require.NoError(t, child2.SetParent(parent))
		require.NoError(t, parent.AddChild(child2))

		// Directory size should be sum of children
		size := parent.Size()
		assert.Equal(t, int64(15), size)
	})
}

func TestWeblensFile_AddChildErrors(t *testing.T) {
	testSetup(t)

	t.Run("AddChild to non-directory returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "notadir.txt"),
			CreateNow: true,
		})

		child := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "notadir.txt/child.txt"),
		})

		err := f.AddChild(child)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrDirectoryRequired)
	})

	t.Run("AddChild duplicate returns error", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "dupparent/"),
			CreateNow: true,
		})

		child := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "dupparent/child.txt"),
		})

		err := parent.AddChild(child)
		require.NoError(t, err)

		// Add same child again
		err = parent.AddChild(child)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrFileAlreadyExists)
	})
}

func TestWeblensFile_RemoveChildErrors(t *testing.T) {
	testSetup(t)

	t.Run("RemoveChild from empty directory returns error", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "empty_remove/"),
			CreateNow: true,
		})

		err := f.RemoveChild("nonexistent")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrNoChildren)
	})

	t.Run("RemoveChild nonexistent returns error", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "remove_nonexistent/"),
			CreateNow: true,
		})

		child := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "remove_nonexistent/exists.txt"),
		})
		require.NoError(t, parent.AddChild(child))

		err := parent.RemoveChild("nonexistent.txt")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrFileNotFound)
	})
}

func TestWeblensFile_GetChildErrors(t *testing.T) {
	testSetup(t)

	t.Run("GetChild with empty name returns error", func(t *testing.T) {
		parent := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "getchild_empty/"),
			CreateNow: true,
		})
		require.NoError(t, parent.AddChild(file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "getchild_empty/child.txt"),
		})))

		_, err := parent.GetChild("")
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrFileNotFound)
	})
}

func TestWeblensFile_RecursiveMapError(t *testing.T) {
	testSetup(t)

	t.Run("RecursiveMap propagates error", func(t *testing.T) {
		root := file.NewWeblensFile(file.NewFileOptions{
			Path:      file_system.BuildFilePath(TestRoot, "recursive_err/"),
			CreateNow: true,
		})

		child := file.NewWeblensFile(file.NewFileOptions{
			Path: file_system.BuildFilePath(TestRoot, "recursive_err/child.txt"),
		})
		require.NoError(t, root.AddChild(child))

		expectedErr := fmt.Errorf("recursive error")
		err := root.RecursiveMap(func(f *file.WeblensFileImpl) error {
			if f.Name() == "child.txt" {
				return expectedErr
			}

			return nil
		})

		assert.Error(t, err)
		assert.Equal(t, expectedErr, err)
	})
}

func TestWeblensFile_WriteAt(t *testing.T) {
	testSetup(t)

	t.Run("BasicWriteAt", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		// Write initial content
		initialData := []byte("Hello World")
		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, len(initialData), n)

		// Write at specific position
		newData := []byte("NEW")
		err = f.WriteAt(newData, 6) // Position after "Hello "
		assert.NoError(t, err)

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, []byte("Hello NEWld"), content)
	})

	t.Run("WriteAtZeroPosition", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat_zero.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		// Write initial content
		initialData := []byte("Hello World")
		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, len(initialData), n)

		// Write at beginning
		newData := []byte("Start")
		err = f.WriteAt(newData, 0)
		assert.NoError(t, err)

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, []byte("Start World"), content)
	})

	t.Run("WriteAtBeyondFileSize", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat_beyond.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		// Write initial content
		initialData := []byte("Short")
		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, len(initialData), n)

		// Write beyond current file size
		newData := []byte("Extended")
		err = f.WriteAt(newData, 10)
		assert.NoError(t, err)

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		// Should have null bytes between "Short" and "Extended"
		expected := append([]byte("Short"), make([]byte, 5)...) // 5 null bytes
		expected = append(expected, []byte("Extended")...)
		assert.Equal(t, expected, content)
	})

	t.Run("ConcurrentWriteAt", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat_concurrent.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})

		// Write initial content
		initialData := []byte("0000000000") // 10 zeros
		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, len(initialData), n)

		var wg sync.WaitGroup

		numGoroutines := 5

		// Concurrently write at different positions
		wg.Add(numGoroutines)

		for i := range numGoroutines {
			go func(pos int) {
				defer wg.Done()

				data := fmt.Appendf(nil, "%d", pos)

				err := f.WriteAt(data, int64(pos))
				assert.NoError(t, err)
			}(i)
		}

		wg.Wait()

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, 10, len(content))

		// Verify that first 5 positions contain digits 0-4
		for i := range numGoroutines {
			assert.Equal(t, byte('0'+i), content[i])
		}
	})

	t.Run("WriteAtToDirectory", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat_dir/")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})
		require.NotNil(t, f)

		// Attempt to write to directory
		err := f.WriteAt([]byte("test"), 0)
		assert.Error(t, err)
		assert.ErrorIs(t, err, file.ErrDirectoryNotAllowed)
	})

	t.Run("MemOnlyWriteAt", func(t *testing.T) {
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:    file_system.BuildFilePath("memory", "writeat_mem.txt"),
			FileID:  "mem_writeat",
			MemOnly: true,
		})
		require.NotNil(t, f)

		// Write initial content
		initialData := []byte("Hello World")
		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, len(initialData), n)

		// Write at specific position
		newData := []byte("NEW")
		err = f.WriteAt(newData, 6)
		assert.NoError(t, err)

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, []byte("Hello NEWld"), content)
		assert.False(t, f.Exists()) // Memory-only file should not exist on disk
	})

	t.Run("LargeWriteAt", func(t *testing.T) {
		path := file_system.BuildFilePath(TestRoot, "writeat_large.txt")
		f := file.NewWeblensFile(file.NewFileOptions{
			Path:      path,
			CreateNow: true,
		})
		require.NotNil(t, f)

		// Write initial large content
		initialSize := 1024 * 1024 // 1MB

		initialData := make([]byte, initialSize)
		for i := range initialData {
			initialData[i] = 'A'
		}

		n, err := f.Write(initialData)
		require.NoError(t, err)
		require.Equal(t, initialSize, n)

		// Write large chunk at middle
		writeSize := 512 * 1024 // 512KB

		writeData := make([]byte, writeSize)
		for i := range writeData {
			writeData[i] = 'B'
		}

		err = f.WriteAt(writeData, int64(initialSize/2))
		assert.NoError(t, err)

		// Verify content
		content, err := f.ReadAll()
		assert.NoError(t, err)
		assert.Equal(t, initialSize, len(content))

		// Verify first quarter is 'A's
		for i := 0; i < initialSize/4; i++ {
			assert.Equal(t, byte('A'), content[i])
		}

		// Verify middle half is 'B's
		for i := initialSize / 2; i < initialSize/2+writeSize; i++ {
			assert.Equal(t, byte('B'), content[i])
		}
	})
}
