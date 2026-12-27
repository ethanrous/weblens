// Package backup provides REST API handlers for backup operations.
package backup

import (
	"net/http"

	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/jobs"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// GetChanges godoc
//
//	@ID			GetBackupChanges
//
//	@Summary	Get the IDs of the documents that a backup of this server needs
//	@Tags		Towers
//	@Produce	json
//
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		collections	query		[]string				true	"Collections that the backup server knows"
//	@Param		position	query		string					false	"Position from the last backup"
//	@Success	200			{object}	wlstructs.BackupChanges	"Changes since the position, or all documents if it is not usable"
//	@Failure	400
//	@Failure	401
//	@Failure	500
//	@Router		/tower/backup/changes [get]
func GetChanges(ctx ctxservice.RequestContext) {
	changes, err := tower_service.GetBackupChanges(ctx, ctx.Query("position"), ctx.QueryArray("collections"))
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, changes)
}

// GetDocuments godoc
//
//	@ID			GetBackupDocuments
//
//	@Summary	Get documents of this server for a backup, including password hashes and API keys
//	@Tags		Towers
//	@Produce	json
//
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		request	body		wlstructs.BackupDocumentsParams	true	"Collection and IDs of the documents"
//	@Success	200		{object}	map[string]any					"Those documents that still exist, by ID, as Extended JSON of MongoDB"
//	@Failure	400
//	@Failure	401
//	@Failure	500
//	@Router		/tower/backup/documents [post]
func GetDocuments(ctx ctxservice.RequestContext, params wlstructs.BackupDocumentsParams) {
	documents, err := tower_service.GetBackupDocuments(ctx, params.Collection, params.IDs)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, documents)
}

// GetContent godoc
//
//	@ID			GetBackupContent
//
//	@Summary	Download a content of this server for a backup, also of a deleted file
//	@Tags		Towers
//	@Produce	octet-stream
//
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		contentID	path		string	true	"Content ID"
//	@Success	200			{string}	binary	"Content"
//	@Failure	401
//	@Failure	404
//	@Failure	500
//	@Router		/tower/backup/content/{contentID} [get]
func GetContent(ctx ctxservice.RequestContext) {
	path, err := file_service.GetContentPath(ctx, ctx.FileService, ctx.Path("contentID"))
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	http.ServeFile(ctx.W, ctx.Req, path.ToAbsolute())
}

// LaunchBackup godoc
//
//	@ID			LaunchBackup
//
//	@Summary	Launch backup on a tower
//	@Tags		Towers
//
//	@Security	SessionAuth[admin]
//	@Security	ApiKeyAuth[admin]
//
//	@Param		serverID	path	string	true	"Server ID of the tower to back up"
//
//	@Success	200
//	@Router		/tower/{serverID}/backup [post]
func LaunchBackup(ctx ctxservice.RequestContext) {
	remoteTowerID := ctx.Path("serverID")

	if remoteTowerID == "" {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Server ID is required"))

		return
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if local.TowerID == remoteTowerID {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Cannot back up to the same tower"))

		return
	}

	if local.IsCore() {
		_, err := tower_model.GetTowerByID(ctx, remoteTowerID)
		if err != nil {
			ctx.Error(http.StatusNotFound, err)

			return
		}

		// A core has no address for its backup towers, so it asks over the connection that the backup tower opened
		client := ctx.ClientService.GetClientByTowerID(remoteTowerID)
		msg := websocket.WsResponseInfo{
			EventTag: "do_backup",
			Content:  websocket.WsData{"coreID": local.TowerID},
		}

		err = client.Send(msg)
		if err != nil {
			ctx.Error(http.StatusInternalServerError, err)

			return
		}
	} else {
		// If the local is a backup server, we launch the backup task here
		core, err := tower_model.GetTowerByID(ctx, remoteTowerID)
		if err != nil {
			ctx.Error(http.StatusNotFound, err)

			return
		}

		// Create the backup job
		t, err := jobs.BackupOne(ctx, core)
		if err != nil {
			ctx.Error(http.StatusInternalServerError, err)

			return
		}

		// Subscribe the client who made the request to the backup task for real-time updates
		err = ctx.ClientService.SubscribeToTask(ctx, ctx.Client(), t)
		if err != nil {
			// Log the error but do not fail the request, as the backup task has been created successfully
			ctx.Log().Warn().Err(err).Msg("Failed to subscribe client to backup task")
		}
	}

	ctx.Status(http.StatusAccepted)
}
