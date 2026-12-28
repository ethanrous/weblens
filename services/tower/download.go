package tower

import (
	"context"
	"io"
	"net/http"

	api "github.com/ethanrous/weblens/api"
	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/netwrk"
	"github.com/ethanrous/weblens/modules/wlerrors"
)

// DownloadContentFromCore streams a content from a core server to the destination. If the core does not have it, the error is ErrFileNotFound.
func DownloadContentFromCore(ctx context.Context, core tower_model.Instance, contentID string, dest io.Writer) error {
	return stream(ctx, core, streamTransport{dest: dest}, func(client *api.APIClient) (*http.Response, error) {
		_, resp, err := client.TowersAPI.GetBackupContent(ctx, contentID).Execute()

		return resp, err
	})
}

// stream makes a request with a client that does not read the bodies into memory. If the other server does not have the content, the error is ErrFileNotFound.
func stream(ctx context.Context, tower tower_model.Instance, transport streamTransport, request func(client *api.APIClient) (*http.Response, error)) error {
	client, err := getAPIClient(ctx, tower)
	if err != nil {
		return err
	}

	client.GetConfig().HTTPClient = &http.Client{Transport: transport}

	resp, err := request(client)
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return wlerrors.Errorf("%w on [%s]", file_model.ErrFileNotFound, tower.Address)
	} else if err != nil {
		return netwrk.ReadError(ctx, resp, err)
	}

	return nil
}

// streamTransport sends body, whose size is -1 if it is not known, and writes the body of a successful response to dest and leaves it empty.
type streamTransport struct {
	body io.ReadCloser
	size int64
	dest io.Writer
}

// RoundTrip implements http.RoundTripper.
func (t streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.body != nil {
		req = req.Clone(req.Context())
		req.Body, req.ContentLength = t.body, t.size
	}

	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || t.dest == nil || resp.StatusCode != http.StatusOK {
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
