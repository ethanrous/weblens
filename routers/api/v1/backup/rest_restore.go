package backup

import (
	"cmp"
	"crypto/rand"
	"io"
	"net/http"
	"slices"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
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
	local, err := tower_model.GetLocal(ctx)
	users, usersErr := user_model.GetAllUsers(ctx)
	files, filesErr := getChildren(ctx, file_model.UsersTreeKey)

	err = cmp.Or(err, usersErr, filesErr)
	if err == nil && (len(users) != 0 || slices.ContainsFunc(files, (*file_model.WeblensFileImpl).Exists)) {
		err = wlerrors.Statusf(http.StatusConflict, "this server has users or files, a restore needs one with an empty database and an empty data folder")
	}

	if err == nil {
		local.Role, local.IncomingKey = tower_model.RoleRestore, rand.Text()
		err = tower_model.InitializeLocal(ctx, &local)
	}

	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.SetHeader("Content-Type", "text/plain")
	ctx.Bytes(http.StatusCreated, []byte(local.IncomingKey))
}

func getChildren(ctx ctxservice.RequestContext, rootKey string) ([]*file_model.WeblensFileImpl, error) {
	root, err := ctx.FileService.GetFileByID(ctx, rootKey)
	if err != nil {
		return nil, err
	}

	return ctx.FileService.GetChildren(ctx, root)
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
	contents, err := getChildren(ctx, file_model.RestoreTreeKey)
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
//	@Router			/tower/restore/content/{contentID} [put]
func SaveRestoreContent(ctx ctxservice.RequestContext) {
	err := tower_service.SaveContent(ctx.AppContext, "", ctx.Path("contentID"), func(dest io.Writer) error {
		_, err := io.Copy(dest, ctx.Req.Body)

		return err
	})
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// SaveRestoreDocuments godoc
//
//	@ID				SaveRestoreDocuments
//
//	@Summary		Send all documents of the lost server to the new one, which becomes the lost one
//	@Description	The contents have to be there already. The body is a stream of JSON values. Each one has the name of a collection and some of its documents by ID, as Extended JSON of MongoDB.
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
	lost, err := tower_service.WriteDocuments(ctx, ctx.Req.Body)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	var users *file_model.WeblensFileImpl

	missing, err := placeFiles(ctx)
	if err == nil {
		// This gives the server its role, its ID and its keys, so everything that a new request repeats comes before
		err = tower_model.ReplaceLocal(ctx, lost)
	}

	if err == nil {
		ctx.AppContext = ctx.WithTowerID(lost.TowerID)
		err = startup.RunStartups(ctx, cnf)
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

// placeFiles creates the files and folders that the file history has, and can be repeated. It returns the paths of those that it cannot create.
func placeFiles(ctx ctxservice.RequestContext) (missing []string, err error) {
	lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{ActiveOnly: true})
	if err != nil {
		return nil, err
	}

	files := wlslices.Map(lifetimes, func(lt history.FileLifetime) history.FileAction {
		file := lt.Actions[len(lt.Actions)-1]
		for _, a := range slices.Backward(lt.Actions) {
			file.ContentID = cmp.Or(file.ContentID, a.ContentID)
		}

		return file
	})

	// Folders come before what is in them
	slices.SortFunc(files, func(a, b history.FileAction) int {
		return cmp.Compare(a.GetDestinationPath().String(), b.GetDestinationPath().String())
	})

	missing = []string{}

	for _, file := range files {
		err = placeFile(ctx, file)
		if wlerrors.Ignore(err, file_model.ErrFileNotFound, file_model.ErrUnusableFilename, file_model.ErrDirectoryRequired) != nil {
			return nil, err
		} else if err != nil {
			ctx.Log().Warn().Err(err).Msgf("Cannot restore [%s]", file.GetDestinationPath())

			missing = append(missing, file.GetDestinationPath().String())
		}
	}

	return missing, nil
}

func placeFile(ctx ctxservice.RequestContext, file history.FileAction) error {
	path := file.GetDestinationPath()

	parent, err := ctx.FileService.GetFileByFilepath(ctx, path.Dir())
	if err != nil {
		return err
	}

	placeCtx := journal.WithRestoredFile(ctx, file.FileID)

	switch {
	case path.IsDir():
		_, err = ctx.FileService.CreateFolder(placeCtx, parent, path.Filename())
	case file.Size == 0 && file_model.IsEmptyContentID(file.ContentID):
		_, err = ctx.FileService.CreateFile(placeCtx, parent, path.Filename(), []byte{})
	default:
		_, err = ctx.FileService.LinkContent(placeCtx, parent, path.Filename(), file.ContentID)
	}

	// An earlier request can have created it
	return wlerrors.Ignore(err, file_model.ErrFileAlreadyExists, file_model.ErrDirectoryAlreadyExists)
}
