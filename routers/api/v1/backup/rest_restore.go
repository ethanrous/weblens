package backup

import (
	"crypto/rand"
	"io"
	"net/http"
	"slices"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// RestoreCore godoc
//
//	@ID			RestoreCore
//
//	@Summary	Restore a core from its backup on a new tower
//	@Tags		Towers
//	@Accept		json
//
//	@Security	SessionAuth[owner]
//	@Security	ApiKeyAuth[owner]
//
//	@Param		serverID	path	string						true	"Tower ID of the core"
//	@Param		request		body	wlstructs.RestoreCoreParams	true	"The new tower"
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
		_, err = ctx.DispatchJob(job.RestoreCoreTask, job.RestoreCoreMeta{Core: core, Target: target}, nil)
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
//	@Summary	Make a blank tower wait for a restore
//	@Tags		Towers
//	@Produce	plain
//
//	@Success	201	{string}	string	"One-time code for the backup tower"
//	@Failure	403	{object}	wlstructs.WeblensErrorInfo	"Setup is only allowed from a private network"
//	@Failure	409	{object}	wlstructs.WeblensErrorInfo	"The tower has data, or a restore has already started"
//	@Failure	500
//	@Router		/tower/restore [post]
func StartRestore(ctx ctxservice.RequestContext) {
	users, err := user_model.GetAllUsers(ctx)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	root, err := ctx.FileService.GetFileByID(ctx, file_model.UsersTreeKey)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	homes, err := ctx.FileService.GetChildren(ctx, root)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	if len(users) != 0 || slices.ContainsFunc(homes, (*file_model.WeblensFileImpl).Exists) {
		ctx.Error(http.StatusConflict, wlerrors.New("this server has users or files, a restore needs one with an empty database and an empty data folder"))

		return
	}

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	local.Role, local.IncomingKey = tower_model.RoleRestore, rand.Text()

	err = tower_model.InitializeLocal(ctx, &local)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.SetHeader("Content-Type", "text/plain")
	ctx.Bytes(http.StatusCreated, []byte(local.IncomingKey))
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
//	@Success	200	{array}	string	"Content IDs"
//	@Failure	401
//	@Failure	500
//	@Router		/tower/restore/content [get]
func GetRestoreContents(ctx ctxservice.RequestContext) {
	root, err := ctx.FileService.GetFileByID(ctx, file_model.RestoreTreeKey)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	contents, err := ctx.FileService.GetChildren(ctx, root)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, wlslices.Map(contents, (*file_model.WeblensFileImpl).Name))
}

// SaveRestoreContent godoc
//
//	@ID				SaveRestoreContent
//
//	@Summary		Send a content of the lost tower to the new one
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
//	@Router			/tower/restore/content/{contentID} [put]
func SaveRestoreContent(ctx ctxservice.RequestContext) {
	root, err := ctx.FileService.GetFileByID(ctx, file_model.RestoreTreeKey)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	contentID := ctx.Path("contentID")

	_, err = ctx.FileService.WriteContent(ctx, root, contentID, contentID, func(dest io.Writer) error {
		_, err := io.Copy(dest, ctx.Req.Body)

		return err
	})
	if wlerrors.Ignore(err, file_model.ErrFileAlreadyExists) != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// ShowRestoreProgress godoc
//
//	@ID			ShowRestoreProgress
//
//	@Summary	Show the progress of a restore on the setup page of the new tower
//	@Tags		Towers
//	@Accept		json
//
//	@Security	ApiKeyAuth
//
//	@Param		request	body	wlstructs.RestoreProgressParams	true	"The progress"
//	@Success	200
//	@Failure	400
//	@Failure	401
//	@Router		/tower/restore/progress [put]
func ShowRestoreProgress(ctx ctxservice.RequestContext, params wlstructs.RestoreProgressParams) {
	event := websocket_mod.RestoreProgressEvent
	if params.Error != "" {
		event = websocket_mod.RestoreFailedEvent
	}

	// Nobody has a login on this tower, so all clients are setup pages
	notif := notify.NewSystemNotification(event, websocket_mod.WsData{
		"totalBytesCopied": params.BytesCopied,
		"totalBytesToCopy": params.BytesTotal,
		"error":            params.Error,
	})
	// The clock of the backup tower can be different
	notif.TaskStartTime = time.Now().UnixMilli() - params.Duration
	ctx.Notify(ctx, notif)

	ctx.Status(http.StatusOK)
}

// SaveRestoreDocuments godoc
//
//	@ID				SaveRestoreDocuments
//
//	@Summary		Last step of the restore process. Send all documents of the lost tower to the new one, which becomes the lost one
//	@Description	The file content have to be on the replacement tower already, sent in a previous call. The body is a stream of JSON values. Each one has the name of a collection and some of its documents by ID, as Extended JSON of MongoDB.
//	@Tags			Towers
//	@Accept			json
//	@Produce		json
//
//	@Security		ApiKeyAuth
//
//	@Success		200	{array}	string	"Paths of the files that could not be restored"
//	@Failure		400
//	@Failure		401
//	@Failure		409
//	@Failure		500
//	@Router			/tower/restore/documents [put]
func SaveRestoreDocuments(ctx ctxservice.RequestContext, cnf config.Provider) {
	// Write all DB data from the backup to the local fresh DB
	lost, err := tower_service.WriteRestoreDBContent(ctx, ctx.Req.Body)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	var users *file_model.WeblensFileImpl

	// Files must already be in the .restore tree, but won't be linked yet, this links them.
	missing, err := tower_service.LinkRestoredFiles(ctx.AppContext)
	if err == nil {
		// This gives the tower its role, its ID and its keys, so everything that a new request repeats comes before
		err = tower_model.ReplaceLocal(ctx, lost)
	}

	if err == nil {
		ctx.AppContext = ctx.WithTowerID(lost.TowerID)
		err = startup.RunStartups(ctx, cnf)
		// The setup pages have no login, and look at the tower again when their connection ends
		_ = ctx.ClientService.DisconnectAll(ctx)
	}

	if err == nil {
		ctx.ClientService.ReconnectCores()

		users, err = ctx.FileService.GetFileByID(ctx, file_model.UsersTreeKey)
	}

	if err == nil {
		// Thumbnails and search data are not in a backup
		_, err = ctx.DispatchJob(job.ScanDirectoryTask, job.IndexMeta{File: users}, nil)
	}

	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "the new server has all data, but could not finish the restore. Restart it and restore again from the same backup server. For another one, empty its database and its data folder first"))

		return
	}

	ctx.JSON(http.StatusOK, missing)
}
