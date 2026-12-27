package tower

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"

	api "github.com/ethanrous/weblens/api"
	backup_model "github.com/ethanrous/weblens/models/backup"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/startup"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/google/uuid"
)

// restorePrefix and the ID of an attempt take the place of the ID of a core in the backup collections, for the documents that a restore sends to this server.
const restorePrefix = "restore-"

// SendBackup sends the backup of a core to a blank server and makes it that core. It returns the paths of the files that the server cannot create.
func SendBackup(ctx context.Context, core, target tower_model.Instance, sendContents func(contents []history.Content) error) (missing []string, err error) {
	_, info, err := getServerInfo(ctx, target.Address)
	if err != nil {
		return nil, err
	}

	switch {
	case info.Role == string(tower_model.RoleCore) && info.Id == core.TowerID:
		// The answer of the last request of an earlier attempt was lost
		return nil, nil
	case info.Role != string(tower_model.RoleRestore):
		return nil, wlerrors.Statusf(http.StatusConflict, "the server at [%s] does not wait for a restore, look at its setup page", target.Address)
	case info.GetBuildVersion() != config.BuildVersion():
		return nil, wlerrors.Statusf(http.StatusConflict, "the server at [%s] has the version [%s], a restore needs the version of this server [%s]", target.Address, info.GetBuildVersion(), config.BuildVersion())
	}

	client, err := getAPIClient(ctx, target)
	if err != nil {
		return nil, err
	}

	_, resp, err := client.TowersAPI.GetRestoreContents(ctx).Execute()

	received, err := readResponse[map[string]int64](ctx, resp, err)
	if err != nil {
		return nil, err
	}

	attempt := uuid.NewString()

	err = sendDocuments(ctx, core, target, attempt)
	if err != nil {
		return nil, err
	}

	stored, err := file_service.GetStoredContents(core.TowerID)
	if err != nil {
		return nil, err
	}

	unsent := []history.Content{}

	for contentID, size := range stored {
		if received[contentID] != size {
			unsent = append(unsent, history.Content{ID: contentID, Size: size})
		}
	}

	err = sendContents(unsent)
	if err != nil {
		return nil, err
	}

	_, resp, err = client.TowersAPI.FinishRestore(ctx, attempt).Execute()

	return readResponse[[]string](ctx, resp, err)
}

// sendDocuments sends all documents in the backup of a core.
func sendDocuments(ctx context.Context, core, target tower_model.Instance, attempt string) error {
	for _, c := range backupCollections {
		ids, err := backup_model.GetIDs(ctx, c.name, core.TowerID)
		if err != nil {
			return err
		}

		for chunk := range slices.Chunk(ids, backupChunkSize) {
			documents, err := c.load(ctx, core.TowerID, chunk)
			if err != nil {
				return err
			}

			err = stream(ctx, target, streamTransport{body: io.NopCloser(bytes.NewReader(documents)), size: int64(len(documents))}, func(client *api.APIClient) (*http.Response, error) {
				return client.TowersAPI.SaveRestoreDocuments(ctx, attempt, c.name).Execute()
			})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// StartRestore makes this server wait for the data of a lost one, and returns the code that its backup server needs.
func StartRestore(ctx context.Context) (code string, err error) {
	err = requireBlank(ctx)
	if err != nil {
		return "", err
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return "", err
	}

	random, err := cryptography.RandomBytes(32)
	if err != nil {
		return "", err
	}

	local.Role, local.IncomingKey = tower_model.RoleRestore, base64.StdEncoding.EncodeToString(random)

	return local.IncomingKey, tower_model.InitializeLocal(ctx, &local)
}

// requireBlank returns an error if this server has anything that a restore would replace.
func requireBlank(ctx context.Context) error {
	hasFiles, err := file_service.HasUserFiles()
	if err != nil {
		return err
	}

	existing, err := GetBackupChanges(ctx, "", backupCollectionNames())
	if err != nil {
		return err
	}

	count := 0
	for _, ids := range existing.IDs {
		count += len(ids)
	}

	// Each server has a document about itself
	if hasFiles || count > 1 {
		return wlerrors.Statusf(http.StatusConflict, "this server has users, files or other servers, a restore needs one with an empty database and an empty data folder")
	}

	return nil
}

// deleteRestoreDocuments deletes the documents of all attempts to restore this server.
func deleteRestoreDocuments(ctx context.Context) error {
	for _, c := range backupCollections {
		err := backup_model.Delete(ctx, c.name, restorePrefix)
		if err != nil {
			return err
		}
	}

	return nil
}

// SaveRestoreDocuments keeps documents of the lost server until the end of the restore, apart from those of other attempts.
func SaveRestoreDocuments(ctx context.Context, attempt, collection string, documents json.RawMessage) error {
	c, err := getBackupCollection(collection)
	if err != nil {
		return err
	}

	return c.save(ctx, restorePrefix+attempt, []string{}, documents)
}

// FinishRestore turns this server into the lost one, if the attempt sent all documents. It returns the paths of the files that it cannot create.
func FinishRestore(ctx context.Context, cnf config.Provider, attempt string) (missing []string, err error) {
	err = requireBlank(ctx)
	if err != nil {
		return nil, err
	}

	// Only one attempt gets past this, and from here on the server needs nobody else
	err = tower_model.AcceptRestore(ctx, restorePrefix+attempt)
	if err != nil {
		return nil, err
	}

	return CompleteRestore(ctx, cnf)
}

// CompleteRestore copies the documents of a restore to their place, builds the files and starts the services with them.
// Until the role changes at the end, a start of the server repeats it.
func CompleteRestore(ctx context.Context, cnf config.Provider) (missing []string, err error) {
	defer func() {
		err = wlerrors.Wrap(err, "the new server has all data, but could not finish the restore. Restart it, and if that does not help, empty its database and its data folder and restore again")
	}()

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, wlerrors.WithStack(context_service.ErrNoContext)
	}

	coreID, err := tower_model.GetAcceptedRestore(ctx)
	if err != nil {
		return nil, err
	}

	for _, c := range backupCollections {
		err = backup_model.Restore(ctx, c.name, coreID)
		if err != nil {
			return nil, err
		}
	}

	missing, err = file_service.RebuildFiles(ctx)
	if err != nil {
		return nil, err
	}

	err = tower_model.ChangeRole(ctx, tower_model.RoleFinishRestore, tower_model.RoleCore)
	if err != nil {
		return nil, err
	}

	appCtx.ClearCache()

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return nil, err
	}

	appCtx = appCtx.WithTowerID(local.TowerID)

	err = startup.RunStartups(appCtx, cnf)
	if err != nil {
		return nil, err
	}

	appCtx.ClientService.ReconnectCores()

	// Thumbnails and search data are not in a backup
	users, err := appCtx.FileService.GetFileByID(appCtx, file_model.UsersTreeKey)
	if err != nil {
		return nil, err
	}

	_, err = appCtx.DispatchJob(job.ScanDirectoryTask, job.IndexMeta{File: users}, nil)
	if err != nil {
		return nil, err
	}

	// The restore is complete, also if some of them stay
	deleteErr := deleteRestoreDocuments(ctx)
	if deleteErr != nil {
		appCtx.Log().Error().Stack().Err(deleteErr).Msg("Failed to delete the received documents after the restore")
	}

	return missing, nil
}
