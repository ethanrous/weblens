package backup

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/ethanrous/weblens/models/job"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// RestoreCore godoc
//
//	@ID			RestoreCore
//
//	@Summary	Restore a core from its backup on a new server
//	@Tags		Towers
//	@Accept		json
//
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		serverID	path	string						true	"Server ID of the core"
//	@Param		request		body	wlstructs.RestoreCoreParams	true	"The new server"
//	@Success	202
//	@Failure	400
//	@Failure	401
//	@Failure	404
//	@Failure	500
//	@Router		/tower/{serverID}/restore [post]
func RestoreCore(ctx ctxservice.RequestContext, params wlstructs.RestoreCoreParams) {
	core, err := tower_model.GetRemote(ctx, ctx.Path("serverID"), tower_model.RoleCore)
	if err == nil {
		target := tower_model.Instance{TowerID: core.TowerID, Address: params.Address, OutgoingKey: params.Code}
		_, err = ctx.DispatchJob(job.RestoreCoreTask, job.BackupMeta{Core: core, RestoreTo: target}, nil)
	}

	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusAccepted)
}

// StartRestore godoc
//
//	@ID			StartRestore
//
//	@Security
//
//	@Summary	Make a blank server wait for a restore
//	@Tags		Towers
//	@Produce	plain
//
//	@Success	201	{string}	string	"One-time code for the backup server"
//	@Failure	403	{object}	wlstructs.WeblensErrorInfo	"Setup is only allowed from a private network"
//	@Failure	409	{object}	wlstructs.WeblensErrorInfo	"The server has data, or a restore has already started"
//	@Failure	500
//	@Router		/tower/restore [post]
func StartRestore(ctx ctxservice.RequestContext) {
	code, err := tower_service.StartRestore(ctx)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.SetHeader("Content-Type", "text/plain")
	ctx.Bytes(http.StatusCreated, []byte(code))
}

// GetRestoreContents godoc
//
//	@ID			GetRestoreContents
//
//	@Summary	Get the contents that a restore does not have to send any more
//	@Tags		Towers
//	@Produce	json
//
//	@Security	ApiKeyAuth
//
//	@Success	200	{object}	map[string]int64	"Sizes of the contents by content ID"
//	@Failure	401
//	@Failure	500
//	@Router		/tower/restore/contents [get]
func GetRestoreContents(ctx ctxservice.RequestContext) {
	contents, err := file_service.GetStoredContents("")
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, contents)
}

// SaveRestoreDocuments godoc
//
//	@ID				SaveRestoreDocuments
//
//	@Summary		Send documents of the lost server to the new one
//	@Description	The body has the documents by ID, as Extended JSON of MongoDB.
//	@Tags			Towers
//	@Accept			json
//
//	@Security		ApiKeyAuth
//
//	@Param			attempt		path	string	true	"ID of this attempt to restore the server"
//	@Param			collection	path	string	true	"Collection of the documents"
//	@Success		200
//	@Failure		400
//	@Failure		401
//	@Failure		500
//	@Router			/tower/restore/{attempt}/documents/{collection} [put]
func SaveRestoreDocuments(ctx ctxservice.RequestContext, documents json.RawMessage) {
	err := tower_service.SaveRestoreDocuments(ctx, ctx.Path("attempt"), ctx.Path("collection"), documents)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// SaveRestoreContent godoc
//
//	@ID				SaveRestoreContent
//
//	@Summary		Send a content of the lost server to the new one
//	@Description	The body is the content.
//	@Tags			Towers
//	@Accept			octet-stream
//
//	@Security		ApiKeyAuth
//
//	@Param			contentID	path	string	true	"Content ID"
//	@Success		200
//	@Failure		401
//	@Failure		404	{object}	wlstructs.WeblensErrorInfo	"The body has another content ID"
//	@Failure		500
//	@Router			/tower/restore/contents/{contentID} [put]
func SaveRestoreContent(ctx ctxservice.RequestContext) {
	// A large file takes longer than the server waits for other requests
	err := http.NewResponseController(ctx.W).SetReadDeadline(time.Time{})
	if err == nil {
		err = file_service.StoreContent("", ctx.Path("contentID"), func(dest io.Writer) error {
			_, copyErr := io.Copy(dest, ctx.Req.Body)

			return copyErr
		})
	}

	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// FinishRestore godoc
//
//	@ID			FinishRestore
//
//	@Summary	Turn the new server into the lost one
//	@Tags		Towers
//	@Produce	json
//
//	@Security	ApiKeyAuth
//
//	@Param		attempt	path	string	true	"ID of the attempt that sent the documents"
//	@Success	200		{array}	string	"Paths of the files that could not be restored"
//	@Failure	401
//	@Failure	409
//	@Failure	500
//	@Router		/tower/restore/{attempt}/finish [post]
func FinishRestore(ctx ctxservice.RequestContext, cnf config.Provider) {
	missing, err := tower_service.FinishRestore(ctx, cnf, ctx.Path("attempt"))
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, missing)
}
