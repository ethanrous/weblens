package tower

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"

	api "github.com/ethanrous/weblens/api"
	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/netwrk"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/google/uuid"
)

// DownloadContentFromCore streams a content from a core server to the destination. If the core does not have it, the error is ErrFileNotFound.
func DownloadContentFromCore(ctx context.Context, core tower_model.Instance, contentID string, dest io.Writer) error {
	return stream(ctx, core, streamTransport{dest: dest}, func(client *api.APIClient) (*http.Response, error) {
		_, resp, err := client.TowersAPI.GetBackupContent(ctx, contentID).Execute()

		return resp, err
	})
}

// getContentFolder returns the folder for the contents of a core that this tower backs up, or for those of this tower if coreID is empty.
func getContentFolder(ctx context_service.AppContext, coreID string) (*file_model.WeblensFileImpl, error) {
	root, err := ctx.FileService.GetFileByID(ctx, file_model.RestoreTreeKey)
	if err != nil || coreID == "" {
		return root, err
	}

	folder, err := ctx.FileService.CreateFolder(ctx, root, coreID)
	if wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		return ctx.FileService.GetFileByFilepath(ctx, root.GetPortablePath().Child(coreID, true))
	}

	return folder, err
}

// SaveContent saves a content of a core, or of this tower if coreID is empty, under its content ID. If it gets another content, the error is ErrFileNotFound.
func SaveContent(ctx context_service.AppContext, coreID, contentID string, write func(dest io.Writer) error) error {
	folder, err := getContentFolder(ctx, coreID)
	if err != nil {
		return err
	}

	// The file only gets its name when it is complete
	file, err := ctx.FileService.CreateFile(ctx, folder, uuid.NewString())
	if err != nil {
		return err
	}

	contentHash := sha256.New()

	dest, err := file.Writer()
	if err == nil {
		err = write(io.MultiWriter(dest, contentHash))
		// Without the sync, a power loss can leave an empty file under a content ID
		err = file_model.PortableError(cmp.Or(err, dest.Sync(), dest.Close()), file.GetPortablePath())
	}

	receivedID := file_model.HashToContentID(contentHash)
	if err == nil && receivedID != contentID {
		err = wlerrors.Statusf(http.StatusNotFound, "%w: received the content [%s] in place of [%s]", file_model.ErrFileNotFound, receivedID, contentID)
	}

	// A damaged content makes way for the new one
	path := folder.GetPortablePath().Child(contentID, false)

	existing, existingErr := ctx.FileService.GetFileByFilepath(ctx, path)
	if err == nil && existingErr == nil {
		existingID, _ := file_model.GenerateContentID(ctx, file_model.NewWeblensFile(file_model.NewFileOptions{Path: path}))
		if existingID != contentID {
			err = ctx.FileService.DeleteFiles(ctx, existing)
		}
	}

	if err == nil {
		err = ctx.FileService.RenameFile(ctx, file, contentID)
	}

	if err != nil {
		// If the content is there already, it is the same
		return errors.Join(wlerrors.Ignore(err, file_model.ErrFileAlreadyExists), ctx.FileService.DeleteFiles(ctx, file))
	}

	return nil
}

// stream makes a request with a client that does not read the bodies into memory. If the other tower does not have the content, the error is ErrFileNotFound.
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
