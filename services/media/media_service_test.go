package media_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	file_model "github.com/ethanrous/weblens/models/file"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	media_service "github.com/ethanrous/weblens/services/media"
	"github.com/stretchr/testify/require"
	"github.com/viccon/sturdyc"
)

const testMediaDir = "../../images/testMedia"

// newMediaTestContext creates an AppContext with a real FileService over a temp
// filesystem, and returns the context along with the absolute thumbs directory.
func newMediaTestContext(t *testing.T) (ctxservice.AppContext, string) {
	t.Helper()

	tempDir := t.TempDir()
	usersDir := filepath.Join(tempDir, "USERS")
	cachesDir := filepath.Join(tempDir, "CACHES")
	thumbsDir := filepath.Join(cachesDir, file_model.ThumbsDirName)

	require.NoError(t, wlfs.RegisterAbsolutePrefix(file_model.UsersTreeKey, usersDir))
	require.NoError(t, wlfs.RegisterAbsolutePrefix(file_model.CachesTreeKey, cachesDir))
	require.NoError(t, os.MkdirAll(thumbsDir, 0755))

	logger := wlog.NewZeroLogger()
	basicCtx := ctxservice.NewBasicContext(context.Background(), logger)

	fsSvc, err := file_service.NewFileService(basicCtx)
	require.NoError(t, err)

	appCtx := ctxservice.AppContext{
		BasicContext: basicCtx,
		FileService:  fsSvc,
		Cache:        make(map[string]*sturdyc.Client[any]),
		WG:           &sync.WaitGroup{},
	}

	return appCtx, thumbsDir
}

// copyFixtureToUsersTree copies a test media file into the users tree as filename
// and returns its WeblensFileImpl.
func copyFixtureToUsersTree(t *testing.T, fixture, filename string) *file_model.WeblensFileImpl {
	t.Helper()

	photoPath := file_model.UsersRootPath.Child("testuser", true).Child(filename, false)

	require.NoError(t, os.MkdirAll(filepath.Dir(photoPath.ToAbsolute()), 0755))

	src, err := os.Open(filepath.Join(testMediaDir, fixture))
	require.NoError(t, err)

	defer src.Close() //nolint:errcheck

	dst, err := os.Create(photoPath.ToAbsolute())
	require.NoError(t, err)

	defer dst.Close() //nolint:errcheck

	_, err = io.Copy(dst, src)
	require.NoError(t, err)

	return file_model.NewWeblensFile(file_model.NewFileOptions{
		Path:      photoPath,
		ContentID: "testcontentid123",
	})
}

func TestImportMediaFromFile(t *testing.T) {
	appCtx, thumbsDir := newMediaTestContext(t)
	f := copyFixtureToUsersTree(t, "DSC08113.jpg", "DSC08113.jpg")

	m, err := media_service.ImportMediaFromFile(appCtx, f)
	require.NoError(t, err)
	require.NotNil(t, m)

	require.Equal(t, media_model.ContentID("testcontentid123"), m.ID())
	require.Equal(t, 1, m.PageCount)
	require.Greater(t, m.Width, 0)
	require.Greater(t, m.Height, 0)

	// Both thumbnail qualities must exist on disk with real content
	for _, quality := range []media_model.Quality{media_model.LowRes, media_model.HighRes} {
		name, err := media_model.FmtCacheFileName(m.ID(), quality, 0)
		require.NoError(t, err)

		info, err := os.Stat(filepath.Join(thumbsDir, name))
		require.NoError(t, err, "expected %s cache file to exist", quality)
		require.Greater(t, info.Size(), int64(0), "%s cache file should not be empty", quality)
	}
}

func TestImportMediaFromFile_VideoDuration(t *testing.T) {
	appCtx, _ := newMediaTestContext(t)

	// A raw photo stands in for a video: agno only reads its EXIF size, and ffmpeg and ffprobe are stubbed.
	f := copyFixtureToUsersTree(t, "ETH00168.ARW", "clip.mov")

	binDir := t.TempDir()
	t.Setenv("PATH", binDir)

	stubCommand := func(name, output string) {
		require.NoError(t, os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\necho '"+output+"'\n"), 0755))
	}
	stubCommand("ffmpeg", "thumbnail")

	tests := []struct {
		name   string
		format string
		wantMs int
	}{
		{"shorter than one second", `{"duration": "0.500000"}`, 500},
		{"missing", `{}`, 0},
		{"zero", `{"duration": "0.000000"}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubCommand("ffprobe", `{"format": `+tt.format+`}`)

			m, err := media_service.ImportMediaFromFile(appCtx, f)
			if tt.wantMs == 0 {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.wantMs, m.Duration)
		})
	}
}

func TestHandleCacheCreation_SingleFrameVideo(t *testing.T) {
	appCtx, _ := newMediaTestContext(t)

	clipPath := file_model.UsersRootPath.Child("clip.mp4", false)
	require.NoError(t, os.MkdirAll(filepath.Dir(clipPath.ToAbsolute()), 0755))
	require.NoError(t, exec.Command("ffmpeg", "-f", "lavfi", "-i", "color", "-frames:v", "1", clipPath.ToAbsolute()).Run())

	thumb, err := media_service.HandleCacheCreation(
		appCtx,
		&media_model.Media{ContentID: "testcontentid123", MimeType: "video/mp4"},
		file_model.NewWeblensFile(file_model.NewFileOptions{Path: clipPath}),
	)
	require.NoError(t, err)
	require.NotEmpty(t, thumb)
}
