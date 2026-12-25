package tower

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
)

// DownloadFileFromCore streams a file from a core server to the destination, and returns a modification time that identifies this version of the file.
// If the core does not have the file, the error is ErrFileNotFound. If current has the size and that time, nothing is written, and the error is ErrFileNotModified.
func DownloadFileFromCore(ctx context.Context, core tower_model.Instance, fileID string, current os.FileInfo, dest io.Writer) (time.Time, error) {
	client, err := getAPIClient(ctx, core, clientOpts{})
	if err != nil {
		return time.Time{}, err
	}

	client.GetConfig().HTTPClient = &http.Client{Transport: streamTransport{current: current, dest: dest}}

	_, resp, err := client.FilesAPI.DownloadFile(ctx, fileID).Execute()
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return time.Time{}, wlerrors.Errorf("%w on core: %s", file_model.ErrFileNotFound, fileID)
	} else if resp != nil && resp.StatusCode == http.StatusNotModified {
		return time.Time{}, wlerrors.WithStack(file_model.ErrFileNotModified)
	} else if err != nil {
		return time.Time{}, err
	}

	return versionTime(resp), nil
}

// versionTime returns the time of the last change of a downloaded file, with a fraction of a second that other files do not have.
func versionTime(resp *http.Response) time.Time {
	// The zero time of a missing header never matches a file
	changedAt, _ := http.ParseTime(resp.Header.Get("Last-Modified"))

	return changedAt.Add(123456 * time.Microsecond)
}

// streamTransport writes the body of a successful response to dest and leaves it empty, because the API client reads each body into memory.
type streamTransport struct {
	current os.FileInfo
	dest    io.Writer
}

// RoundTrip implements http.RoundTripper.
func (t streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}

	defer resp.Body.Close() //nolint:errcheck

	if t.current != nil && resp.ContentLength == t.current.Size() && versionTime(resp).Equal(t.current.ModTime()) {
		resp.StatusCode = http.StatusNotModified
	} else if _, err = io.Copy(t.dest, resp.Body); err != nil {
		return nil, err
	}

	resp.Body = http.NoBody

	return resp, nil
}
