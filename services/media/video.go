package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	ffmpeg "github.com/u2takey/ffmpeg-go"
)

// StreamVideo returns the video streamer object for the given media.
func StreamVideo(ctx context.Context, m *media_model.Media) (*media_model.VideoStreamer, error) {
	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, wlerrors.WithStack(context_service.ErrNoContext)
	}

	if !media_model.ParseMime(m.MimeType).IsVideo {
		return nil, wlerrors.WithStack(ErrMediaNotVideo)
	}

	cache := appCtx.GetCache(videoStreamerContextKey)

	streamerAny, ok := cache.Get(m.ID())
	if ok {
		return streamerAny.(*media_model.VideoStreamer), nil
	}

	f, err := appCtx.FileService.GetFileByID(ctx, m.FileIDs[0])
	if err != nil {
		return nil, err
	}

	streamer := media_model.NewVideoStreamer(f, file_model.ThumbsDirPath)

	cache.Set(m.ID(), streamer)

	return streamer, nil
}

func generateVideoThumbnail(filepath string) ([]byte, error) {
	const frameNum = 10

	buf := bytes.NewBuffer(nil)
	errOut := bytes.NewBuffer(nil)

	// Get the 10th frame of the video as the thumbnail, or the last frame of a shorter one, which tpad repeats
	// "Highres" for video is the video itself
	err := ffmpeg.Input(filepath).Filter(
		"tpad", nil, ffmpeg.KwArgs{"stop": frameNum, "stop_mode": "clone"},
	).Filter(
		"select", ffmpeg.Args{fmt.Sprintf("gte(n,%d)", frameNum)},
	).Output(
		"pipe:", ffmpeg.KwArgs{"frames:v": 1, "format": "image2", "vcodec": "mjpeg"},
	).WithOutput(buf).WithErrorOutput(errOut).Run()
	if err != nil {
		return nil, wlerrors.WithStack(wlerrors.New(err.Error() + errOut.String()))
	}

	return buf.Bytes(), nil
}

// videoDateTags lists the tags that can hold the recording date, in order of preference.
var videoDateTags = []struct{ name, layout string }{
	{"com.apple.quicktime.creationdate", "2006-01-02T15:04:05-0700"},
	{"creation_time", time.RFC3339},
}

func setRecordingDate(m *media_model.Media, tags map[string]string) {
	for _, tag := range videoDateTags {
		date, err := time.Parse(tag.layout, tags[tag.name])

		// Containers count from 1904 or 1970, so these years mean that the date is not set.
		if err == nil && date.Year() > 1970 {
			m.CreateDate = date

			return
		}
	}
}

func setRecordingLocation(m *media_model.Media, tags map[string]string) {
	for _, name := range []string{"com.apple.quicktime.location.ISO6709", "location"} {
		var lat, lon float64

		// ISO 6709 with decimal degrees, such as +44.1478-072.9162+1007.463/
		_, err := fmt.Sscanf(tags[name], "%f%f", &lat, &lon)
		if err == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
			m.Location = [2]float64{lat, lon}

			return
		}
	}
}

// readVideoMetadata sets the dimensions and duration of m, and the recording date and location if the file has them.
// A duration of 0 is an error, because it marks a still image.
func readVideoMetadata(m *media_model.Media, filepath string) error {
	probeJSON, err := ffmpeg.Probe(filepath, ffmpeg.KwArgs{"select_streams": "V:0"})
	if err != nil {
		return wlerrors.WithStack(err)
	}

	var probe struct {
		Streams []struct {
			Width    int `json:"width"`
			Height   int `json:"height"`
			SideData []struct {
				Rotation int `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}

	err = json.Unmarshal([]byte(probeJSON), &probe)
	if err != nil {
		return wlerrors.WithStack(err)
	}

	if len(probe.Streams) == 0 {
		return wlerrors.New("ffprobe reported no video stream")
	}

	duration, err := time.ParseDuration(probe.Format.Duration + "s")
	if err != nil {
		return wlerrors.Errorf("ffprobe reported no usable duration: %w", err)
	}

	if duration < time.Millisecond {
		return wlerrors.Errorf("ffprobe reported no usable duration: %s", duration)
	}

	m.Width = probe.Streams[0].Width
	m.Height = probe.Streams[0].Height

	for _, sideData := range probe.Streams[0].SideData {
		// The stream size is the size before the rotation.
		if sideData.Rotation == 90 || sideData.Rotation == -90 {
			m.Width, m.Height = m.Height, m.Width
		}
	}

	m.Duration = int(duration.Milliseconds())
	setRecordingDate(m, probe.Format.Tags)
	setRecordingLocation(m, probe.Format.Tags)

	return nil
}
