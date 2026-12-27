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
	file_service "github.com/ethanrous/weblens/services/file"
)

// DownloadContentFromCore streams a content from a core server to the destination. If the core does not have it, the error is ErrFileNotFound.
func DownloadContentFromCore(ctx context.Context, core tower_model.Instance, contentID string, dest io.Writer) error {
	return stream(ctx, core, streamTransport{dest: dest}, func(client *api.APIClient) (*http.Response, error) {
		_, resp, err := client.TowersAPI.GetBackupContent(ctx, contentID).Execute()

		return resp, err
	})
}

// SendContent streams a content of a core from its backup to a new server. If the backup has another content under this ID, the error is ErrFileNotFound.
func SendContent(ctx context.Context, core, target tower_model.Instance, contentID string) error {
	content := file_service.GetStoredContent(core.TowerID, contentID)

	body, err := content.Readable()
	if err != nil {
		return err
	}

	return stream(ctx, target, streamTransport{body: body, size: content.Size()}, func(client *api.APIClient) (*http.Response, error) {
		return client.TowersAPI.SaveRestoreContent(ctx, contentID).Execute()
	})
}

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

// streamTransport sends body, and writes the body of a successful response to dest and leaves it empty, because the API client reads each body into memory.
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
