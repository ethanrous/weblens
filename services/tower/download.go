package tower

import (
	"context"
	"io"
	"net/http"

	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
)

// DownloadContentFromCore streams a content from a core server to the destination. If the core does not have it, the error is ErrFileNotFound.
func DownloadContentFromCore(ctx context.Context, core tower_model.Instance, contentID string, dest io.Writer) error {
	client, err := getAPIClient(ctx, core, clientOpts{})
	if err != nil {
		return err
	}

	client.GetConfig().HTTPClient = &http.Client{Transport: streamTransport{dest: dest}}

	_, resp, err := client.TowersAPI.GetBackupContent(ctx, contentID).Execute()
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return wlerrors.Errorf("%w on core: %s", file_model.ErrFileNotFound, contentID)
	}

	return err
}

// streamTransport writes the body of a successful response to dest and leaves it empty, because the API client reads each body into memory.
type streamTransport struct {
	dest io.Writer
}

// RoundTrip implements http.RoundTripper.
func (t streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}

	defer resp.Body.Close() //nolint:errcheck

	_, err = io.Copy(t.dest, resp.Body)
	if err != nil {
		return nil, err
	}

	resp.Body = http.NoBody

	return resp, nil
}
