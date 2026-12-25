package tower

import (
	"context"
	"io"
	"net/http"

	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
)

// DownloadFileFromCore downloads a file from a core server and writes it to the destination. If the core does not have the file, the error is ErrFileNotFound.
func DownloadFileFromCore(ctx context.Context, core tower_model.Instance, fileID string, dest io.Writer) error {
	client, err := getAPIClient(ctx, core, clientOpts{})
	if err != nil {
		return err
	}

	_, resp, err := client.FilesAPI.DownloadFile(ctx, fileID).Execute()
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return wlerrors.Errorf("%w on core: %s", file_model.ErrFileNotFound, fileID)
	} else if err != nil {
		return err
	}

	defer resp.Body.Close() //nolint:errcheck

	_, err = io.Copy(dest, resp.Body)

	return err
}
