// Package backup provides REST API handlers for backup operations.
package backup

import (
	"net/http"

	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/websocket"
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
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		serverID	path	string	true	"Server ID of a core to back up, or of a backup server to ask for a backup"
//	@Param		role		query	string	false	"What the server is for this one, if they back up each other"	Enums(core, backup)
//
//	@Success	200
//	@Router		/tower/{serverID}/backup [post]
func LaunchBackup(ctx ctxservice.RequestContext) {
	remote, err := tower_model.GetRemote(ctx, ctx.Path("serverID"), tower_model.Role(ctx.Query("role")))
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if remote.IsCore() {
		_, err = jobs.BackupOne(ctx, remote)
	} else {
		// Only the backup server knows the address of the other side, so it gets the request over the connection that it opened
		err = ctx.ClientService.GetRemoteClient(remote).Send(websocket.WsResponseInfo{
			EventTag: "do_backup",
			Content:  websocket.WsData{"coreID": ctx.LocalTowerID},
		})
	}

	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusAccepted)
}
