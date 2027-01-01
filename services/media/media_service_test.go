package media_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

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

func TestIsCached(t *testing.T) {
	appCtx, _ := newMediaTestContext(t)

	// Only the low-res cache file exists. The high-res version of a video is the video itself.
	for mime, want := range map[string]bool{"video/mp4": true, "image/jpeg": false} {
		t.Run(mime, func(t *testing.T) {
			m := &media_model.Media{ContentID: "testcontentid123", MimeType: mime, PageCount: 1}

			_, err := appCtx.FileService.NewCacheFile(m.ID(), string(media_model.LowRes), 0)
			require.NoError(t, err)

			cached, err := media_service.IsCached(appCtx, m)
			require.NoError(t, err)
			require.Equal(t, want, cached)
		})
	}
}

func TestImportMediaFromFile(t *testing.T) {
	for _, fixture := range []string{"DSC08113.jpg", "wide.png", "tall.png"} {
		t.Run(fixture, func(t *testing.T) {
			appCtx, thumbsDir := newMediaTestContext(t)
			f := copyFixtureToUsersTree(t, fixture, fixture)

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
		})
	}
}

func TestImportMediaFromFile_Video(t *testing.T) {
	appCtx, _ := newMediaTestContext(t)

	// ffmpeg and ffprobe are stubbed, so the content only has to be something agno cannot open.
	f := copyFixtureToUsersTree(t, "DSC08113.jpg", "clip.mov")
	require.NoError(t, os.WriteFile(f.GetPortablePath().ToAbsolute(), []byte("not an image"), 0644))

	binDir := t.TempDir()
	t.Setenv("PATH", binDir)

	stubCommand := func(name, output string) {
		require.NoError(t, os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\necho '"+output+"'\n"), 0755))
	}
	stubCommand("ffmpeg", "thumbnail")

	const (
		videoStream   = `{"width": 640, "height": 480}`
		rotatedStream = `{"width": 480, "height": 640, "side_data_list": [{"side_data_type": "Display Matrix", "rotation": -90}]}`
	)

	tests := []struct {
		name    string
		streams string
		format  string
		wantMs  int
	}{
		{"shorter than one second", videoStream, `{"duration": "0.500000"}`, 500},
		{"rotated", rotatedStream, `{"duration": "0.500000"}`, 500},
		{"missing duration", videoStream, `{}`, 0},
		{"zero duration", videoStream, `{"duration": "0.000000"}`, 0},
		{"no video stream", ``, `{"duration": "0.500000"}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubCommand("ffprobe", `{"streams": [`+tt.streams+`], "format": `+tt.format+`}`)

			m, err := media_service.ImportMediaFromFile(appCtx, f)
			if tt.wantMs == 0 {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.wantMs, m.Duration)
			require.Equal(t, []int{640, 480}, []int{m.Width, m.Height})
		})
	}

	tagTests := []struct {
		name         string
		tags         string
		wantDate     time.Time
		wantLocation [2]float64
	}{
		{
			"local recording date before container date",
			`"com.apple.quicktime.creationdate": "2023-03-06T12:37:39-0500", "creation_time": "2024-05-06T07:08:09.000000Z", "com.apple.quicktime.location.ISO6709": "+44.1478-072.9162+1007.463/"`,
			time.Date(2023, 3, 6, 17, 37, 39, 0, time.UTC),
			[2]float64{44.1478, -72.9162},
		},
		{
			"container date",
			`"creation_time": "2024-05-06T07:08:09.000000Z"`,
			time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC),
			[2]float64{},
		},
		{
			"clock not set",
			`"creation_time": "1904-01-01T00:00:00.000000Z", "location": "+52.5200+013.4050/"`,
			f.ModTime(),
			[2]float64{52.52, 13.405},
		},
	}
	for _, tt := range tagTests {
		t.Run(tt.name, func(t *testing.T) {
			stubCommand("ffprobe", `{"streams": [`+videoStream+`], "format": {"duration": "1.000000", "tags": {`+tt.tags+`}}}`)

			m, err := media_service.ImportMediaFromFile(appCtx, f)
			require.NoError(t, err)
			require.WithinDuration(t, tt.wantDate, m.CreateDate, 0)
			require.Equal(t, tt.wantLocation, m.Location)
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

	// A video that cannot be read leaves no empty thumbnail, so the next scan tries again
	require.NoError(t, os.WriteFile(clipPath.ToAbsolute(), []byte("not a video"), 0o600))

	_, err = media_service.HandleCacheCreation(
		appCtx,
		&media_model.Media{ContentID: "brokencontentid1", MimeType: "video/mp4"},
		file_model.NewWeblensFile(file_model.NewFileOptions{Path: clipPath}),
	)
	require.Error(t, err)

	thumbs, err := os.ReadDir(file_model.ThumbsDirPath.ToAbsolute())
	require.NoError(t, err)
	require.Len(t, thumbs, 1)
}

func TestImportMediaFromFile_VideoWithoutDuration(t *testing.T) {
	appCtx, _ := newMediaTestContext(t)

	// The header of a live recording has no duration.
	video, err := exec.Command("ffmpeg", "-f", "lavfi", "-i", "color", "-t", "1", "-output_ts_offset", "5", "-live", "1", "-f", "matroska", "pipe:").Output()
	require.NoError(t, err)

	f := copyFixtureToUsersTree(t, "DSC08113.jpg", "clip.mkv")
	require.NoError(t, os.WriteFile(f.GetPortablePath().ToAbsolute(), video, 0644))

	m, err := media_service.ImportMediaFromFile(appCtx, f)
	require.NoError(t, err)
	require.Equal(t, 1000, m.Duration)

	streamer := media_model.NewVideoStreamer(f, file_model.ThumbsDirPath).Encode(f)

	require.Eventually(t, func() bool { return !streamer.IsTranscoding() }, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, streamer.Err())

	_, err = streamer.GetChunk("unknown.ts")
	require.ErrorIs(t, err, media_model.ErrChunkNotFound)

	// Clients see the error for a video that cannot be read
	require.NoError(t, os.WriteFile(f.GetPortablePath().ToAbsolute(), []byte("not a video"), 0644))
	streamer.Encode(f)

	require.Eventually(t, func() bool { return !streamer.IsTranscoding() }, 10*time.Second, 10*time.Millisecond)
	require.EqualError(t, streamer.Err(), "cannot read video ["+f.GetPortablePath().String()+"]")
}
