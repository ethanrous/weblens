package history_test

import (
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestGetLifetimes_RestoredFileIncluded(t *testing.T) {
	ctx := db.SetupTestDB(t, history.FileHistoryCollectionKey)

	now := time.Now()
	fileID := primitive.NewObjectID().Hex()
	eventID := primitive.NewObjectID().Hex()
	fp := wlfs.BuildFilePath("USERS", "testuser/restored-file.txt")

	col, err := db.GetCollection[any](ctx, history.FileHistoryCollectionKey)
	require.NoError(t, err)

	// Insert a fileRestore action
	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileRestore",
		"fileID":     fileID,
		"filepath":   fp.ToPortable(),
		"eventID":    eventID,
		"towerID":    "test-tower",
		"timestamp":  now,
	})
	require.NoError(t, err)

	lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{
		ActiveOnly: true,
		TowerID:    "test-tower",
	})
	require.NoError(t, err)

	require.Equal(t, 1, len(lifetimes), "restored file should appear in active lifetimes")
	assert.Equal(t, fileID, lifetimes[0].ID)
}

func TestGetLifetimes_MultipleRestoredFilesNotDeduped(t *testing.T) {
	ctx := db.SetupTestDB(t, history.FileHistoryCollectionKey)

	now := time.Now()
	eventID := primitive.NewObjectID().Hex()

	col, err := db.GetCollection[any](ctx, history.FileHistoryCollectionKey)
	require.NoError(t, err)

	// Insert 3 restored files from the same event, each with unique fileID and filepath
	files := []struct {
		fileID string
		path   string
	}{
		{primitive.NewObjectID().Hex(), "testuser/file-a.txt"},
		{primitive.NewObjectID().Hex(), "testuser/file-b.txt"},
		{primitive.NewObjectID().Hex(), "testuser/file-c.txt"},
	}

	for _, f := range files {
		fp := wlfs.BuildFilePath("USERS", f.path)
		_, err = col.InsertOne(ctx, bson.M{
			"actionType": "fileRestore",
			"fileID":     f.fileID,
			"filepath":   fp.ToPortable(),
			"eventID":    eventID,
			"towerID":    "test-tower",
			"timestamp":  now,
		})
		require.NoError(t, err)
	}

	lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{
		ActiveOnly: true,
		TowerID:    "test-tower",
	})
	require.NoError(t, err)

	require.Equal(t, 3, len(lifetimes), "all 3 restored files should appear, not deduped to 1")

	gotIDs := make(map[string]bool)
	for _, lt := range lifetimes {
		gotIDs[lt.ID] = true
	}

	for _, f := range files {
		assert.True(t, gotIDs[f.fileID], "missing restored file %s", f.fileID)
	}
}

func TestGetLifetimes_MovedFileNotDroppedByRestoreAtSamePath(t *testing.T) {
	ctx := db.SetupTestDB(t, history.FileHistoryCollectionKey)

	col, err := db.GetCollection[any](ctx, history.FileHistoryCollectionKey)
	require.NoError(t, err)

	t0 := time.Now()
	t1 := t0.Add(time.Second)
	t2 := t0.Add(2 * time.Second)

	originalFileID := primitive.NewObjectID().Hex()
	restoredFileID := primitive.NewObjectID().Hex()
	createPath := wlfs.BuildFilePath("USERS", "admin/photo.jpg")
	movedPath := wlfs.BuildFilePath("USERS", "admin/.user_trash/photo.jpg")

	// File created at photo.jpg
	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileCreate", "fileID": originalFileID,
		"filepath": createPath.ToPortable(), "towerID": "test-tower",
		"eventID": primitive.NewObjectID().Hex(), "timestamp": t0,
	})
	require.NoError(t, err)

	// File moved to trash
	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileMove", "fileID": originalFileID,
		"originPath": createPath.ToPortable(), "destinationPath": movedPath.ToPortable(),
		"towerID": "test-tower", "eventID": primitive.NewObjectID().Hex(), "timestamp": t1,
	})
	require.NoError(t, err)

	// New file restored at the same original path
	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileRestore", "fileID": restoredFileID,
		"filepath": createPath.ToPortable(), "towerID": "test-tower",
		"eventID": primitive.NewObjectID().Hex(), "timestamp": t2,
	})
	require.NoError(t, err)

	lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{
		ActiveOnly: true,
		TowerID:    "test-tower",
	})
	require.NoError(t, err)

	require.Equal(t, 2, len(lifetimes), "both the moved file and the restored file should appear")

	gotIDs := make(map[string]bool)
	for _, lt := range lifetimes {
		gotIDs[lt.ID] = true
	}

	assert.True(t, gotIDs[originalFileID], "moved-to-trash file should still be in lifetimes")
	assert.True(t, gotIDs[restoredFileID], "restored file should be in lifetimes")

	// A folder has only its own files, each with its complete history
	lifetimes, err = history.GetLifetimes(ctx, history.GetLifetimesOptions{ActiveOnly: true, PathPrefix: movedPath.Dir()})
	require.NoError(t, err)
	require.Len(t, lifetimes, 1)
	assert.Equal(t, originalFileID, lifetimes[0].ID)
	assert.Len(t, lifetimes[0].Actions, 2)
}

func TestDoesFileExistInHistory_Restore(t *testing.T) {
	ctx := db.SetupTestDB(t, history.FileHistoryCollectionKey)

	now := time.Now()
	fileID := primitive.NewObjectID().Hex()
	fp := wlfs.BuildFilePath("USERS", "testuser/restored.txt")

	col, err := db.GetCollection[any](ctx, history.FileHistoryCollectionKey)
	require.NoError(t, err)

	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileRestore",
		"fileID":     fileID,
		"filepath":   fp.ToPortable(),
		"eventID":    primitive.NewObjectID().Hex(),
		"towerID":    "test-tower",
		"timestamp":  now,
	})
	require.NoError(t, err)

	action, err := history.DoesFileExistInHistory(ctx, fp)
	require.NoError(t, err)
	require.NotNil(t, action, "DoesFileExistInHistory should find fileRestore action")
	assert.Equal(t, fileID, action.FileID)

	// A file can be deleted in the millisecond it arrived in
	_, err = col.InsertOne(ctx, bson.M{
		"actionType": "fileDelete",
		"fileID":     fileID,
		"filepath":   fp.ToPortable(),
		"eventID":    primitive.NewObjectID().Hex(),
		"towerID":    "test-tower",
		"timestamp":  now,
	})
	require.NoError(t, err)

	action, err = history.DoesFileExistInHistory(ctx, fp)
	require.NoError(t, err)
	assert.Nil(t, action)
}

func TestDoesFileExistInHistory_NoMatch(t *testing.T) {
	ctx := db.SetupTestDB(t, history.FileHistoryCollectionKey)

	fp := wlfs.BuildFilePath("USERS", "testuser/nonexistent.txt")

	action, err := history.DoesFileExistInHistory(ctx, fp)
	require.NoError(t, err)
	assert.Nil(t, action, "should return nil when no history exists")
}

func TestGetFileState(t *testing.T) {
	path := func(relPath string) wlfs.Filepath { return wlfs.Filepath{RootAlias: "USERS", RelPath: relPath} }

	create := func(minute int, fileID, to string) *history.FileAction {
		return &history.FileAction{ActionType: history.FileCreate, Timestamp: time.Unix(int64(minute)*60, 0), FileID: fileID, Filepath: path(to)}
	}

	move := func(minute int, fileID, from, to string) *history.FileAction {
		return &history.FileAction{ActionType: history.FileMove, Timestamp: time.Unix(int64(minute)*60, 0), FileID: fileID, OriginPath: path(from), DestinationPath: path(to)}
	}

	tests := []struct {
		name    string
		actions []*history.FileAction
		files   []string
		past    []string
	}{
		{
			"newer file replaces a folder and its files",
			[]*history.FileAction{create(1, "folder", "bob/notes/"), create(2, "child", "bob/notes/child"), create(3, "file", "bob/notes")},
			[]string{"bob/", "bob/notes"},
			[]string{"bob/notes/child"},
		},
		{
			"folder with a newer file replaces a file",
			[]*history.FileAction{create(1, "folder", "bob/notes/"), create(2, "file", "bob/notes"), create(3, "child", "bob/notes/child")},
			[]string{"bob/", "bob/notes/", "bob/notes/child"},
			[]string{},
		},
		{
			"file that moves twice in one event",
			[]*history.FileAction{move(2, "file", "bob/b", "bob/c"), move(2, "file", "bob/a", "bob/b"), create(1, "file", "bob/a")},
			[]string{"bob/", "bob/c"},
			[]string{"bob/b", "bob/a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, past := history.GetFileState(tt.actions)

			filePaths := []string{}
			for _, f := range files {
				filePaths = append(filePaths, f.Path.RelPath)
			}

			pastPaths := []string{}
			for _, p := range past {
				pastPaths = append(pastPaths, p.Path.RelPath)
			}

			assert.Equal(t, tt.files, filePaths)
			assert.Equal(t, tt.past, pastPaths)
		})
	}
}
