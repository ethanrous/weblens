// Package file provides HTTP handlers for file and folder operations in the Weblens API.
package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	cover_model "github.com/ethanrous/weblens/models/cover"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	share_model "github.com/ethanrous/weblens/models/share"
	tag_model "github.com/ethanrous/weblens/models/tag"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/option"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/auth"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/journal"
	media_service "github.com/ethanrous/weblens/services/media"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/lithammer/fuzzysearch/fuzzy"
	"github.com/rs/zerolog"
)

// GetFile godoc
//
//	@ID	GetFile
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Get information about a file
//	@Tags		Files
//	@Produce	json
//	@Param		fileID	path		string				true	"File ID"
//	@Param		shareID	query		string				false	"Share ID"
//	@Success	200		{object}	wlstructs.FileInfo	"File Info"
//	@Failure	401
//	@Failure	404
//	@Router		/files/{fileID} [get]
func GetFile(ctx context_service.RequestContext) {
	file := ctx.File

	// Re-check without a required permission to obtain the *Permissions value for the response.
	perms, err := auth.CanUserAccessFile(ctx, ctx.Requester, file, ctx.Share)
	if err != nil {
		ctx.Error(http.StatusForbidden, err)

		return
	}

	fileInfo, err := reshape.WeblensFileToFileInfo(&ctx.AppContext, file, reshape.FileInfoOptions{Perms: option.Of(*perms)})
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, fileInfo)
}

// GetFileText godoc
//
//	@ID	GetFileText
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Get the text of a text file
//	@Tags		Files
//	@Produce	plain
//	@Param		fileID	path		string	true	"File ID"
//	@Param		shareID	query		string	false	"Share ID"
//	@Success	200		{string}	string	"File text"
//	@Failure	400
//	@Router		/files/{fileID}/text [get]
func GetFileText(ctx context_service.RequestContext) {
	path := ctx.File.GetPortablePath()

	if path.Ext() != ".txt" {
		ctx.Error(http.StatusBadRequest, wlerrors.New("file is not a text file"))

		return
	}

	http.ServeFile(ctx.W, ctx.Req, path.ToAbsolute())
}

// GetFileStats godoc
//
//	@ID	GetFileStats
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Get the statistics of a file
//	@Tags		Files
//	@Produce	json
//	@Param		fileID	path	string	true	"File ID"
//	@Failure	400
//	@Failure	501
//	@Router		/files/{fileID}/stats [get]
func GetFileStats(ctx context_service.RequestContext) {
	// Access check is enforced by RequireFilePermissions middleware; ctx.File is the resolved file.
	_ = ctx.File

	ctx.Status(http.StatusNotImplemented)
}

// DownloadFile godoc
//
//	@ID	DownloadFile
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Download a file
//	@Tags		Files
//	@Produce	octet-stream
//	@Param		fileID		path		string						true	"File ID"
//	@Param		shareID		query		string						false	"Share ID"
//	@Param		format		query		string						false	"File format conversion"
//	@Param		quality		query		int							false	"JPEG quality (1-100)"		default(85)
//	@Param		isTakeout	query		bool						false	"Is this a takeout file"	Enums(true, false)	default(false)
//	@Success	200			{string}	binary						"File content"
//	@Success	404			{object}	wlstructs.WeblensErrorInfo	"Error Info"
//	@Router		/files/{fileID}/download [get]
func DownloadFile(ctx context_service.RequestContext) {
	file := ctx.File

	// TODO: Make sure to check if the requester is another tower
	// i := getInstanceFromCtx(r)
	//
	// if i != nil {
	// 	file, err = ctx.FileService.GetFileSafe(fileID, pack.UserService.GetRootUser(), nil)
	// 	if SafeErrorAndExit(err, w, log) {
	// 		return
	// 	}
	// }

	acceptType := ctx.Query("format")

	if acceptType != "" && acceptType != "image/webp" {
		mt := media_model.ParseMime(acceptType)
		if mt.Name == "" {
			ctx.Error(http.StatusBadRequest, wlerrors.New("invalid format"))

			return
		}

		quality := 85

		qualityStr := ctx.Query("quality")
		if qualityStr != "" {
			q, err := strconv.Atoi(qualityStr)
			if err != nil {
				ctx.Error(http.StatusBadRequest, wlerrors.New("invalid quality value"))

				return
			}

			if q < 1 {
				q = 1
			} else if q > 100 {
				q = 100
			}

			quality = q
		}

		m, err := media_model.GetMediaByContentID(ctx, file.GetContentID())
		if err != nil {
			if wlerrors.Is(err, media_model.ErrMediaNotFound) {
				ctx.Error(http.StatusNotFound, err)

				return
			}

			ctx.Error(http.StatusInternalServerError, err)

			return
		}

		convertedImg, err := media_service.GetConverted(ctx, m, mt, quality)
		if err != nil {
			ctx.Error(http.StatusInternalServerError, err)

			return
		}

		ctx.SetHeader("Content-Type", acceptType)
		ctx.Bytes(http.StatusOK, convertedImg)

		return
	}

	ctx.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Downloading file %s", file.GetPortablePath()) })

	filePath := file.GetPortablePath().ToAbsolute()
	http.ServeFile(ctx.W, ctx.Req, filePath)
}

// GetFolder godoc
//
//	@ID	GetFolder
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Get a folder
//	@Tags		Folder
//	@Accept		json
//	@Produce	json
//	@Param		folderID	path		string							true	"Folder ID"
//	@Param		shareID		query		string							false	"Share ID"
//	@Param		timestamp	query		int64							false	"Past timestamp to view the folder at, in ms since epoch"
//	@Param		sortProp	query		string							false	"Property to sort by"	Enums(name, size, updatedAt)	default(name)
//	@Param		sortOrder	query		string							false	"Sort order"			Enums(asc, desc)				default(asc)
//	@Success	200			{object}	wlstructs.FolderInfoResponse	"Folder Info"
//	@Router		/folder/{folderID} [get]
func GetFolder(ctx context_service.RequestContext) {
	folder := ctx.File

	date := time.UnixMilli(0)

	milliStr := ctx.Query("timestamp")
	if milliStr != "" {
		millis, err := strconv.ParseInt(milliStr, 10, 64)
		if err != nil {
			ctx.Error(http.StatusBadRequest, wlerrors.New("invalid timestamp format"))

			return
		}

		date = time.UnixMilli(millis)
	}

	if date.Unix() != 0 {
		err := formatRespondPastFolderInfo(ctx, folder, date)
		if err != nil {
			ctx.Error(http.StatusInternalServerError, err)
		}

		return
	}

	err := formatRespondFolderInfo(ctx, folder)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)
	}
}

// GetFolderHistory godoc
//
//	@ID			GetFolderHistory
//
//	@Security	SessionAuth
//
//	@Summary		Get actions of a folder at a given time
//	@Description	Only the owner of the folder and admins can see its history. A share does not give access to it.
//	@Tags			Folder
//	@Param			fileID	path	string						true	"File ID"
//	@Param			shareID	query	string						false	"Share ID"
//	@Success		200		{array}	wlstructs.FileActionInfo	"File actions"
//	@Failure		400
//	@Failure		403
//	@Failure		500
//	@Router		/files/{fileID}/history [get]
func GetFolderHistory(ctx context_service.RequestContext) {
	file := ctx.File

	// The history has paths outside of a share, so a share does not count here.
	if _, err := auth.CanUserAccessFile(ctx, ctx.Requester, file, nil); err != nil {
		ctx.Error(http.StatusForbidden, err)

		return
	}

	actions, err := history.GetActionsAtPathAfter(ctx, file.GetPortablePath(), time.Time{}, history.GetActionsOptions{IncludeChildren: true})
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	actionInfos := make([]wlstructs.FileActionInfo, 0, len(actions))
	activeParentPathMap := make(map[wlfs.Filepath]string)

	for _, a := range actions {
		liveParentID := ""

		// Compute the live parent ID for the action's relevant path by looking up the latest action at the parent path.
		// We want to give context to the client about where the parent file might be right now, so we can navigate to it.
		parentPath := a.GetDestinationPath().Dir()
		if cachedParentID, ok := activeParentPathMap[parentPath]; ok {
			liveParentID = cachedParentID
		} else {
			parentLatestAction, err := history.GetActionAtFilepath(ctx, parentPath)
			if err == nil && parentLatestAction.IsCreateIsh() {
				liveParentID = parentLatestAction.FileID

				// Cache the parent path to live parent ID mapping for future iterations
				activeParentPathMap[parentPath] = parentLatestAction.FileID
			}
		}

		actionInfos = append(actionInfos, reshape.FileActionToFileActionInfo(a, liveParentID))
	}

	ctx.JSON(http.StatusOK, actionInfos)
}

// CreateFolder godoc
//
//	@ID	CreateFolder
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Create a new folder
//	@Tags		Folder
//	@Accept		json
//	@Produce	json
//	@Param		request	body		wlstructs.CreateFolderBody	true	"New folder body"
//	@Param		shareID	query		string						false	"Share ID"
//	@Success	200		{object}	wlstructs.FileInfo			"File Info"
//	@Failure	400
//	@Failure	409		{object}	wlstructs.WeblensErrorInfo	"The name is already taken"
//	@Router		/folder [post]
func CreateFolder(ctx context_service.RequestContext, body wlstructs.CreateFolderBody) {
	if body.NewFolderName == "" {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Missing body parameter 'newFolderName'"))

		return
	}

	parentFolder, err := auth.RequireFileAccessOne(ctx, body.ParentFolderID, share_model.SharePermissionEdit)
	if err != nil {
		return
	}

	ctx.Log().Trace().Msgf("User [%s] DOES have permission to create a folder in [%s]", ctx.Doer().Username, parentFolder.GetPortablePath())

	// var children []*file_model.WeblensFileImpl
	// if len(body.Children) != 0 {
	// 	for _, fileID := range body.Children {
	// 		child, err := ctx.FileService.GetFileSafe(fileID, u, nil)
	// 		if err != nil {
	// 			log.Error().Stack().Err(err).Msg("")
	// 			ctx.Error(http.StatusBadRequest, errors.New(err.Error()))
	// 			return
	// 		}
	// 		children = append(children, child)
	// 	}
	// }

	newDir, err := ctx.FileService.CreateFolder(ctx, parentFolder, body.NewFolderName)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	// err = ctx.FileService.MoveFiles(children, newDir, "USERS", pack.Caster)
	// if SafeErrorAndExit(err, w, log) {
	// 	return
	// }

	newDirInfo, err := reshape.WeblensFileToFileInfo(&ctx.AppContext, newDir)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.JSON(http.StatusOK, newDirInfo)
}

// SetFolderCover godoc
//
//	@ID			SetFolderCover
//
//	@Security	SessionAuth
//
//	@Summary	Set the cover image of a folder
//	@Tags		Folder
//	@Param		folderID	path	string	true	"Folder ID"
//	@Param		contentID	query	string	true	"Content ID of the media to use as cover"
//	@Param		shareID		query	string	false	"Share ID"
//	@Success	200
//	@Failure	400
//	@Failure	404
//	@Failure	500
//	@Router		/folder/{folderID}/cover [patch]
func SetFolderCover(ctx context_service.RequestContext) {
	folder := ctx.File

	if !folder.IsDir() {
		ctx.Error(http.StatusBadRequest, wlerrors.Errorf("file is not a folder"))

		return
	}

	contentID := ctx.Query("contentID")

	media, err := media_model.GetMediaByContentID(ctx, contentID)
	if err != nil {
		if wlerrors.Is(err, media_model.ErrMediaNotFound) {
			ctx.Error(http.StatusBadRequest, err)

			return
		}

		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	hasMediaAccess := false

	for _, fileID := range media.GetFiles() {
		mediaFile, err := ctx.FileService.GetFileByID(ctx, fileID)
		if err != nil {
			continue
		}

		if _, err := auth.CanUserAccessFile(ctx, ctx.Requester, mediaFile, ctx.Share, share_model.SharePermissionViewMedia); err == nil {
			hasMediaAccess = true

			break
		}
	}

	if !hasMediaAccess {
		ctx.Error(http.StatusForbidden, wlerrors.New("not authorized to use this media as a folder cover"))

		return
	}

	_, err = cover_model.SetCoverPhoto(ctx, folder.ID(), media.ID())
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	fInfo, err := reshape.WeblensFileToFileInfo(ctx, folder)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	notif := notify.NewFileNotification(
		ctx,
		fInfo,
		websocket.FileUpdatedEvent,
		notify.FileNotificationOptions{MediaInfo: reshape.MediaToMediaInfo(media)},
	)
	ctx.Notify(ctx, notif...)

	ctx.Status(http.StatusOK)
}

// RemoveFolderCover godoc
//
//	@ID			RemoveFolderCover
//
//	@Security	SessionAuth
//
//	@Summary	Remove the cover image of a folder
//	@Tags		Folder
//	@Param		folderID	path	string	true	"Folder ID"
//	@Param		shareID		query	string	false	"Share ID"
//	@Success	200
//	@Failure	400
//	@Failure	404
//	@Failure	500
//	@Router		/folder/{folderID}/cover [delete]
func RemoveFolderCover(ctx context_service.RequestContext) {
	f := ctx.File

	if !f.IsDir() {
		ctx.Error(http.StatusBadRequest, wlerrors.Errorf("file is not a folder"))

		return
	}

	if err := cover_model.DeleteCoverByFolderID(ctx, f.ID()); err != nil {
		if db.IsNotFound(err) {
			ctx.Status(http.StatusNoContent)

			return
		}

		ctx.Error(http.StatusInternalServerError, wlerrors.Errorf("failed to remove folder cover: %w", err))

		return
	}

	fInfo, err := reshape.WeblensFileToFileInfo(ctx.AppContext, f, reshape.FileInfoOptions{})
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Errorf("failed to get file info: %w", err))

		return
	}

	notif := notify.NewFileNotification(ctx, fInfo, websocket.FileUpdatedEvent)
	ctx.Notify(ctx, notif...)

	ctx.Status(http.StatusOK)
}

// GetSharedFiles godoc
//
//	@ID			GetSharedFiles
//
//	@Security	SessionAuth
//
//	@Summary	Get files shared with the logged in user
//	@Tags		Files
//	@Success	200	{object}	wlstructs.FolderInfoResponse	"All the top-level files shared with the user"
//	@Failure	404
//	@Failure	500
//	@Router		/files/shared [get]
func GetSharedFiles(ctx context_service.RequestContext) {
	shares, err := share_model.GetSharedWithUser(ctx, ctx.Requester.Username)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	children := make([]*file_model.WeblensFileImpl, 0, len(shares))
	sharesMap := make(map[string]*share_model.FileShare, len(shares))

	for _, share := range shares {
		sharesMap[share.FileID] = &share

		f, err := ctx.FileService.GetFileByID(ctx, share.FileID)
		if err != nil {
			ctx.Log().Error().Stack().Err(err).Msg("Could not find file accompanying a file share")

			continue
		}

		if file_model.IsFileInTrash(f) {
			continue
		}

		children = append(children, f)
	}

	childInfos := make([]wlstructs.FileInfo, 0, len(children))

	for _, child := range children {
		var perms *share_model.Permissions
		if perms, err = auth.CanUserAccessFile(ctx, ctx.Requester, child, sharesMap[child.ID()]); err != nil {
			continue
		}

		fInfo, err := reshape.WeblensFileToFileInfo(&ctx.AppContext, child, reshape.FileInfoOptions{Perms: option.Of(*perms)})
		if err != nil {
			// If we can't convert the file to a FileInfo, log the error and continue
			ctx.Error(http.StatusInternalServerError, wlerrors.New("failed to convert file to FileInfo"))

			return
		}

		childInfos = append(childInfos, fInfo)
	}

	mediaInfos := make([]wlstructs.MediaInfo, 0)

	for _, child := range children {
		var media *media_model.Media

		if child.IsDir() {
			cover, err := cover_model.GetCoverByFolderID(ctx, child.ID()) // This will return the cover media if it exists
			if db.IsNotFound(err) {
				continue
			} else if err != nil {
				// If there was an error retrieving the cover media, log the error and continue
				ctx.Log().Error().Stack().Err(err).Msg("Failed to get cover media for folder")

				continue
			}

			media, err = media_model.GetMediaByContentID(ctx, cover.CoverPhotoID) // This will ensure we have the media object to send back to the client
			if err != nil {
				ctx.Log().Error().Stack().Err(err).Msg("Failed to get media for cover photo")

				continue
			}
		} else {
			media, err = media_model.GetMediaByContentID(ctx, child.GetContentID()) // This will ensure we have the media object to send back to the client
			if err != nil {
				continue
			}
		}

		mediaInfo := reshape.MediaToMediaInfo(media) // This will convert the media object to a MediaInfo object for the response
		mediaInfos = append(mediaInfos, mediaInfo)
	}

	fakeSelfFile := wlstructs.FileInfo{
		ID:           "shared",
		IsDir:        true,
		PortablePath: "SHARED:",
	}

	res := wlstructs.FolderInfoResponse{Children: childInfos, Medias: mediaInfos, Self: fakeSelfFile}

	ctx.JSON(http.StatusOK, res)
}

// CreateTakeout godoc
//
//	@ID	CreateTakeout
//
//	@Security
//	@Security		SessionAuth
//
//	@Summary		Create a zip file
//	@Description	Dispatch a task to create a zip file of the given files, or get the id of a previously created zip file if it already exists
//	@Tags			Files
//	@Param			shareID	query		string						false	"Share ID"
//	@Param			request	body		wlstructs.FilesListParams	true	"File Ids"
//	@Success		200		{object}	wlstructs.TakeoutInfo		"Zip Takeout Info"
//	@Success		202		{object}	wlstructs.TakeoutInfo		"Task Dispatch Info"
//	@Failure		400
//	@Failure		404
//	@Failure		500
//	@Router			/takeout [post]
func CreateTakeout(ctx context_service.RequestContext, takeoutRequest wlstructs.FilesListParams) {
	if len(takeoutRequest.FileIDs) == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Cannot takeout 0 files"))

		return
	}

	files, err := auth.RequireFileAccess(ctx, takeoutRequest.FileIDs, share_model.SharePermissionView, share_model.SharePermissionDownload)
	if err != nil {
		return
	}

	// If we only have 1 file, and it is not a directory, we should have requested to just
	// simply download that file on it's own, not zip it.
	if len(files) == 1 && !files[0].IsDir() {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Single non-directory file should not be zipped"))

		return
	}

	meta := job.ZipMeta{Files: files}

	t, err := ctx.TaskService.DispatchJob(ctx, job.CreateZipTask, meta, nil)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "Failed to dispatch zip task"))

		return
	}

	// Give the task a chance to make progress before we report status:
	//   - <-done    : task ran to completion (cached-zip path returns sync)
	//   - <-result  : task fired its first SetResult, which the zip job does
	//                 when the archive starts
	//   - timeout   : safety net so we never block indefinitely
	done := make(chan struct{})

	go func() { t.Wait(); close(done) }()

	select {
	case <-done:
	case <-t.FirstResultChan():
	case <-time.After(10 * time.Second):
	}

	// The zip job sets the takeout ID once the zip is complete, before it marks the task as successful.
	result := t.GetResult()
	if takeoutID, ok := result["takeoutID"].(string); ok {
		res := wlstructs.TakeoutInfo{TakeoutID: takeoutID, TaskID: t.ID(), Single: false, Filename: result["filename"].(string)}
		ctx.JSON(http.StatusOK, res)
	} else {
		ctx.JSON(http.StatusAccepted, wlstructs.TakeoutInfo{TaskID: t.ID()})
	}
}

// ClearZipCache godoc
//
//	@ID			ClearZipCache
//
//	@Security	SessionAuth[admin]
//	@Security	ApiKeyAuth[admin]
//
//	@Summary	Clear all cached zip files
//	@Tags		Files
//	@Produce	json
//
//	@Success	200
//	@Router		/takeout [delete]
func ClearZipCache(ctx context_service.RequestContext) {
	err := ctx.FileService.DeleteZips(ctx)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "Failed to clear zip cache"))

		return
	}

	ctx.Status(http.StatusOK)
}

// AutocompletePath godoc
//
//	@ID			AutocompletePath
//
//	@Security	SessionAuth
//
//	@Summary	Get path completion suggestions
//	@Tags		Files
//	@Param		searchPath	query		string							true	"Search path"
//	@Param		shareID		query		string							false	"Share ID"
//	@Success	200			{object}	wlstructs.FolderInfoResponse	"Path info"
//	@Failure	400
//	@Failure	500
//	@Router		/files/autocomplete [get]
func AutocompletePath(ctx context_service.RequestContext) {
	searchPath := ctx.Query("searchPath")
	if len(searchPath) == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Missing 'searchPath' query parameter"))

		return
	}

	nameIndex := strings.LastIndex(searchPath, "/") + 1
	parentPath, childName := searchPath[:nameIndex], searchPath[nameIndex:]

	filepath, err := wlfs.ParsePortable(parentPath)
	if err != nil {
		ctx.Error(http.StatusBadRequest, err)

		return
	}

	folder, err := ctx.FileService.GetFileByFilepath(ctx, filepath)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	if _, err = auth.CanUserAccessFile(ctx, ctx.Requester, folder, ctx.Share, share_model.SharePermissionView); err != nil {
		ctx.Error(http.StatusForbidden, err)

		return
	}

	children := folder.GetChildren()

	trashIndex := wlslices.IndexFunc(children, func(f *file_model.WeblensFileImpl) bool {
		return f.ID() == ctx.Requester.TrashID
	})
	if trashIndex >= 0 {
		children = wlslices.Delete(children, trashIndex, trashIndex+1)
	}

	childInfos := make([]wlstructs.FileInfo, 0, len(children))

	if childName == "" {
		// Empty search term: return all children sorted alphabetically
		wlslices.SortFunc(children, func(a, b *file_model.WeblensFileImpl) int {
			return strings.Compare(a.GetPortablePath().Filename(), b.GetPortablePath().Filename())
		})

		for _, child := range children {
			childInfo, err := reshape.WeblensFileToFileInfo(ctx.AppContext, child)
			if err != nil {
				ctx.Error(http.StatusInternalServerError, wlerrors.New("failed to convert file to FileInfo"))

				return
			}

			childInfos = append(childInfos, childInfo)
		}
	} else {
		filenames := make([]string, 0, len(children))
		for _, child := range children {
			filenames = append(filenames, child.GetPortablePath().Filename())
		}

		matches := fuzzy.RankFindFold(childName, filenames)
		wlslices.SortFunc(
			matches, func(a, b fuzzy.Rank) int {
				diff := a.Distance - b.Distance
				if diff == 0 {
					return strings.Compare(a.Target, b.Target)
				}

				return diff
			},
		)

		for _, match := range matches {
			f := children[match.OriginalIndex]

			childInfo, err := reshape.WeblensFileToFileInfo(ctx.AppContext, f)
			if err != nil {
				ctx.Error(http.StatusInternalServerError, wlerrors.New("failed to convert file to FileInfo"))

				return
			}

			childInfos = append(childInfos, childInfo)
		}
	}

	selfInfo, err := reshape.WeblensFileToFileInfo(ctx.AppContext, folder)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.New("failed to convert folder to FileInfo"))

		return
	}

	ret := wlstructs.FolderInfoResponse{Children: childInfos, Self: selfInfo}
	ctx.JSON(http.StatusOK, ret)
}

// RestoreFiles godoc
//
//	@ID			RestoreFiles
//
//	@Security	SessionAuth
//
//	@Summary	Restore files from some time in the past
//	@Tags		Files
//	@Accept		json
//	@Produce	json
//	@Param		request	body		wlstructs.RestoreFilesParams	true	"Restore files request body"
//	@Param		shareID	query		string							false	"Share ID"
//	@Success	200		{object}	wlstructs.RestoreFilesInfo		"Restore files info"
//	@Failure	400
//	@Failure	403
//	@Failure	404
//	@Failure	500
//	@Router		/files/restore [post]
func RestoreFiles(ctx context_service.RequestContext, body wlstructs.RestoreFilesParams) {
	if body.Timestamp == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Missing body parameter 'timestamp'"))

		return
	}

	if len(body.FileIDs) == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("Missing body parameter 'fileIDs'"))

		return
	}

	restoreTime := time.UnixMilli(body.Timestamp)

	// The files that this request creates are not part of the past
	if latest := time.Now().Add(-time.Millisecond); restoreTime.After(latest) {
		restoreTime = latest
	}

	for _, fileID := range body.FileIDs {
		if _, err := auth.CanUserAccessPastFileByID(ctx, fileID, restoreTime); err != nil {
			ctx.Error(http.StatusInternalServerError, err)

			return
		}
	}

	// Resolve destination parent folder. If newParentID is provided and the folder
	// still exists, use it; otherwise fall back to the user's home directory.
	var (
		newParent *file_model.WeblensFileImpl
		err       error
	)

	if body.NewParentID != "" {
		newParent, err = auth.RequireFileAccessOne(ctx, body.NewParentID, share_model.SharePermissionEdit)
		if err != nil {
			return
		}
	} else {
		newParent, err = ctx.FileService.GetFileByID(ctx, ctx.Requester.HomeID)
		if err != nil {
			ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "failed to get user home"))

			return
		}
	}

	if !newParent.IsDir() {
		ctx.Error(http.StatusBadRequest, wlerrors.New("New parent must be a directory"))

		return
	}

	err = restoreFiles(ctx, body.FileIDs, newParent, restoreTime)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "failed to restore files"))

		return
	}

	ctx.JSON(http.StatusOK, wlstructs.RestoreFilesInfo{NewParentID: newParent.ID()})
}

// UpdateFile godoc
//
//	@ID	UpdateFile
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Update a File
//	@Tags		Files
//	@Accept		json
//	@Param		fileID	path	string						true	"File ID"
//	@Param		shareID	query	string						false	"Share ID"
//	@Param		request	body	wlstructs.UpdateFileParams	true	"Update file request body"
//	@Success	200
//	@Failure	400
//	@Failure	403
//	@Failure	404
//	@Failure	409	{object}	wlstructs.WeblensErrorInfo	"The name is already taken"
//	@Failure	500
//	@Router		/files/{fileID} [patch]
func UpdateFile(ctx context_service.RequestContext, updateInfo wlstructs.UpdateFileParams) {
	file := ctx.File

	if file_model.IsFileInTrash(file) {
		ctx.Error(http.StatusForbidden, wlerrors.New("cannot rename file in trash"))

		return
	}

	err := ctx.FileService.RenameFile(ctx, file, updateInfo.NewName)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// MoveFiles godoc
//
//	@ID	MoveFiles
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Move a list of files to a new parent folder
//	@Tags		Files
//	@Param		request	body	wlstructs.MoveFilesParams	true	"Move files request body"
//	@Param		shareID	query	string						false	"Share ID"
//	@Success	200
//	@Failure	400
//	@Failure	403
//	@Failure	404
//	@Failure	500
//	@Router		/files [patch]
func MoveFiles(ctx context_service.RequestContext, filesData wlstructs.MoveFilesParams) {
	newParent, err := auth.RequireFileAccessOne(ctx, filesData.NewParentID, share_model.SharePermissionEdit)
	if err != nil {
		return
	}

	if newParent.IsDir() == false {
		ctx.Error(http.StatusBadRequest, wlerrors.New("New parent is not a directory"))

		return
	}

	if file_model.IsFileInTrash(newParent) {
		if _, err = auth.CanUserAccessFile(ctx, ctx.Requester, newParent, ctx.Share, share_model.SharePermissionDelete); err != nil {
			// If the user does not have permission to delete, return forbidden
			ctx.Error(http.StatusForbidden, err)

			return
		}
	}

	if len(filesData.Files) == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("No file ids provided"))

		return
	}

	perms := []share_model.Permission{share_model.SharePermissionEdit}
	// if the new parent is in the trash, we need to check delete permission as well
	if file_model.IsFileInTrash(newParent) {
		perms = append(perms, share_model.SharePermissionDelete)
	}

	files := make([]*file_model.WeblensFileImpl, 0, len(filesData.Files))

	for _, fileID := range filesData.Files {
		f, err := ctx.FileService.GetFileByID(ctx, fileID)
		if err != nil {
			ctx.Error(http.StatusNotFound, wlerrors.New("Could not find file with id "+fileID))

			return
		}

		if _, err = auth.CanUserAccessFile(ctx, ctx.Requester, f, ctx.Share, perms...); err != nil {
			// If the user does not have permission to delete, return forbidden
			ctx.Error(http.StatusForbidden, err)

			return
		}

		files = append(files, f)
	}

	err = ctx.FileService.MoveFiles(ctx, files, newParent)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	ctx.Status(http.StatusOK)
}

// DeleteFiles godoc
//
//	@ID			DeleteFiles
//
//	@Security	SessionAuth
//
//	@Summary	Delete Files "permanently"
//	@Tags		Files
//	@Param		request			body	wlstructs.FilesListParams	true	"Delete files request body"
//	@Param		ignoreTrash		query	boolean						false	"Delete files even if they are not in the trash"
//	@Param		preserveFolder	query	boolean						false	"Preserve parent folder if it is empty after deletion"
//	@Success	200
//	@Failure	400
//	@Failure	401
//	@Failure	403
//	@Failure	404
//	@Failure	500
//	@Router		/files [delete]
func DeleteFiles(ctx context_service.RequestContext, params wlstructs.FilesListParams) {
	if len(params.FileIDs) == 0 {
		ctx.Error(http.StatusBadRequest, wlerrors.New("No file ids provided"))

		return
	}

	files, err := auth.RequireFileAccess(ctx, params.FileIDs, share_model.SharePermissionDelete)
	if err != nil {
		return
	}

	preserveFolder := ctx.QueryBool("preserveFolder")
	ctx.Log().Debug().Msgf("Preserve folder: %v", preserveFolder)

	if preserveFolder {
		childFiles := []*file_model.WeblensFileImpl{}

		for _, file := range files {
			if file_model.IsFileInTrash(file) && file.GetPortablePath().Filename() != file_model.UserTrashDirName {
				// If the file is in the trash, we can delete it without preserving the folder
				childFiles = append(childFiles, file)
			} else {
				// Otherwise get the children of the file and delete those instead
				children, err := ctx.FileService.GetChildren(ctx, file)
				if err != nil {
					ctx.Error(http.StatusInternalServerError, fmt.Errorf("Failed to get children of file: %w", err))

					return
				}

				childFiles = append(childFiles, children...)
			}
		}

		files = childFiles
	}

	err = ctx.FileService.DeleteFiles(ctx, files...)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, fmt.Errorf("Failed to delete files: %w", err))

		return
	}

	// Clean up tag references for deleted files
	for _, file := range files {
		if tagErr := tag_model.RemoveFileFromAllTags(ctx, file.ID()); tagErr != nil {
			ctx.Log().Error().Err(tagErr).Msgf("Failed to remove file %s from tags", file.ID())
		}
	}

	ctx.Status(http.StatusOK)
}

const uploadIdleTimeout = time.Minute

// NewUploadTask godoc
//
//	@ID	StartUpload
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Begin a new upload task
//	@Tags		Files
//	@Param		request	body		wlstructs.NewUploadParams	true	"New upload request body"
//	@Param		shareID	query		string						false	"Share ID"
//	@Success	201		{object}	wlstructs.NewUploadInfo		"Upload Info"
//	@Failure	400
//	@Failure	401
//	@Failure	404
//	@Failure	500
//	@Router		/upload [post]
func NewUploadTask(ctx context_service.RequestContext, upInfo wlstructs.NewUploadParams) {
	if _, err := auth.RequireFileAccessOne(ctx, upInfo.RootFolderID, share_model.SharePermissionEdit); err != nil {
		return
	}

	meta := job.UploadFilesMeta{
		ChunkStream:   make(chan job.FileChunk),
		Activity:      make(chan struct{}, 1),
		IdleTimeout:   uploadIdleTimeout,
		BytesReceived: map[string]int64{},
		RootFolderID:  upInfo.RootFolderID,
		ChunkSize:     upInfo.ChunkSize,
		User:          ctx.Requester, // The user who is starting the upload
		Share:         ctx.Share,
	}

	t, err := ctx.TaskService.DispatchJob(ctx, job.UploadFilesTask, meta, nil)
	if err != nil {
		ctx.Error(http.StatusInternalServerError, err)

		return
	}

	uploadInfo := wlstructs.NewUploadInfo{UploadID: t.ID()}
	ctx.JSON(http.StatusCreated, uploadInfo)
}

// NewFileUpload godoc
//
//	@ID	AddFilesToUpload
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Add a file to an upload task
//	@Tags		Files
//	@Param		uploadID	path		string						true	"Upload ID"
//	@Param		shareID		query		string						false	"Share ID"
//	@Param		request		body		wlstructs.NewFilesParams	true	"New file params"
//	@Success	201			{object}	wlstructs.FileIDArrayInfo	"FileIds"
//	@Failure	400
//	@Failure	401
//	@Failure	404
//	@Failure	409
//	@Failure	500
//	@Router		/upload/{uploadID} [post]
func NewFileUpload(ctx context_service.RequestContext, params wlstructs.NewFilesParams) {
	uTask, err := requireUpload(ctx)
	if err != nil {
		return
	}

	completed, _ := uTask.Status()
	if completed {
		ctx.Error(http.StatusNotFound, wlerrors.New("Upload task has already completed"))

		return
	}

	parentIDs := make([]string, 0, len(params.NewFiles))
	for _, newFInfo := range params.NewFiles {
		parentIDs = append(parentIDs, newFInfo.ParentFolderID)
	}

	parents, err := auth.RequireFileAccess(ctx, parentIDs, share_model.SharePermissionEdit)
	if err != nil {
		return
	}

	root, err := ctx.FileService.GetFileByID(ctx, uTask.GetMeta().(job.UploadFilesMeta).RootFolderID)
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	for _, parent := range parents {
		if !root.IsParentOf(parent) {
			ctx.Error(http.StatusBadRequest, wlerrors.Errorf("folder [%s] is outside the root folder of the upload", parent.ID()))

			return
		}
	}

	var ids []string

	for i, newFInfo := range params.NewFiles {
		parent := parents[i]

		var newF *file_model.WeblensFileImpl

		if newFInfo.IsDir {
			newF, err = ctx.FileService.CreateFolder(ctx, parent, newFInfo.NewFileName)
		} else {
			newF, err = addFileToUpload(ctx, uTask, parent, newFInfo)
		}

		if err != nil {
			ctx.Error(http.StatusInternalServerError, wlerrors.Wrap(err, "Failed to add new file to upload task"))

			return
		}

		ids = append(ids, newF.ID())
	}

	newInfo := wlstructs.FileIDArrayInfo{FileIDs: ids}
	ctx.JSON(http.StatusCreated, newInfo)
}

// chunkBody is the body of a chunk request. Each read gives the client another IdleTimeout to send more bytes.
type chunkBody struct {
	io.ReadCloser

	conn *http.ResponseController
	meta job.UploadFilesMeta
}

func (b chunkBody) Read(p []byte) (int, error) {
	err := b.conn.SetReadDeadline(time.Now().Add(b.meta.IdleTimeout))
	if err != nil {
		return 0, err
	}

	n, err := b.ReadCloser.Read(p)
	if n != 0 {
		select {
		case b.meta.Activity <- struct{}{}:
		default:
		}
	}

	return n, err
}

// maxChunkRequestSize is well above the 25.6 MB chunks of the web client.
const maxChunkRequestSize = 128 << 20

// HandleUploadChunk godoc
//
//	@ID	UploadFileChunk
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Add a chunk to a file upload
//	@Tags		Files
//	@Param		uploadID		path		string	true	"Upload ID"
//	@Param		fileID			path		string	true	"File ID"
//	@Param		shareID			query		string	false	"Share ID"
//	@Param		Content-Range	header		string	true	"Content range of the chunk"
//	@Param		chunk			formData	file	true	"File chunk"
//	@Success	200
//	@Failure	400
//	@Failure	401
//	@Failure	404
//	@Failure	413
//	@Failure	416
//	@Failure	500
//	@Router		/upload/{uploadID}/file/{fileID} [put]
func HandleUploadChunk(ctx context_service.RequestContext) {
	t, err := requireUpload(ctx)
	if err != nil {
		return
	}

	// if rand.IntN(100) >= 95 {
	// 	ctx.Error(http.StatusBadRequest, errors.New("Fake error"))
	//
	// 	return
	// }
	//

	fileID := ctx.Path("fileID")

	err = t.Manipulate(func(meta task.Metadata) error {
		if _, ok := meta.(job.UploadFilesMeta).BytesReceived[fileID]; !ok {
			return wlerrors.Errorf("file [%s] is not part of upload [%s]", fileID, t.ID())
		}

		return nil
	})
	if err != nil {
		ctx.Error(http.StatusNotFound, err)

		return
	}

	ctx.Req.Body = chunkBody{ctx.Req.Body, http.NewResponseController(ctx.W), t.GetMeta().(job.UploadFilesMeta)}

	chunk, err := readChunk(ctx.W, ctx.Req)

	var tooLarge *http.MaxBytesError
	if wlerrors.As(err, &tooLarge) {
		ctx.Error(http.StatusRequestEntityTooLarge, err)

		return
	}

	if err != nil {
		ctx.Error(http.StatusBadRequest, err)

		return
	}

	start, end, total, err := ctx.ContentRange()
	if err != nil {
		ctx.Error(http.StatusRequestedRangeNotSatisfiable, err)

		return
	}

	// The end of the range is inclusive, except for an empty file, which has the range 0-0/0.
	if want := min(end+1, total) - start; int64(len(chunk)) != want {
		ctx.Error(http.StatusBadRequest, wlerrors.Errorf("chunk is %d bytes long, but its Content-Range has %d", len(chunk), want))

		return
	}

	err = t.Manipulate(
		func(meta task.Metadata) error {
			uploadMeta := meta.(job.UploadFilesMeta)

			received := uploadMeta.BytesReceived[fileID]
			if start > received {
				return wlerrors.Errorf("chunk starts at byte %d, but only %d bytes were received", start, received)
			}

			// A retried chunk can start before the end of the bytes that were received.
			chunk = chunk[min(received-start, int64(len(chunk))):]

			uploadMeta.BytesReceived[fileID] += int64(len(chunk))

			return sendToUpload(t, job.FileChunk{FileID: fileID, Chunk: chunk, Total: total})
		},
	)

	// After an upload succeeds, every file is complete, so the chunk only repeats bytes that were received.
	if _, exitStatus := t.Status(); err != nil && exitStatus != task.TaskSuccess {
		ctx.Error(http.StatusRequestedRangeNotSatisfiable, wlerrors.Wrap(err, "Failed to add chunk to upload task"))

		return
	}

	ctx.Status(http.StatusOK)
}

// GetUploadResult godoc
//
//	@ID	GetUploadResult
//
//	@Security
//	@Security	SessionAuth
//
//	@Summary	Get the result of an upload task. This will block until the upload is complete
//	@Tags		Files
//	@Param		uploadID	path	string	true	"Upload ID"
//	@Success	200
//	@Failure	401
//	@Failure	404
//	@Failure	500
//	@Router		/upload/{uploadID} [get]
func GetUploadResult(ctx context_service.RequestContext) {
	t, err := requireUpload(ctx)
	if err != nil {
		return
	}

	t.Wait()

	if _, exitStatus := t.Status(); exitStatus != task.TaskSuccess {
		ctx.Error(http.StatusInternalServerError, wlerrors.Errorf("upload ended with status [%s]", exitStatus))

		return
	}

	ctx.Status(http.StatusOK)
}

// restoreFiles creates past files and folders, with everything that was in them, below newParent. Its error names those that it cannot create.
func restoreFiles(ctx context_service.RequestContext, fileIDs []string, newParent *file_model.WeblensFileImpl, restoreTime time.Time) error {
	type pastFile struct {
		id     string
		parent *file_model.WeblensFileImpl
	}

	queue := wlslices.Map(fileIDs, func(id string) pastFile { return pastFile{id, newParent} })
	changed := []*file_model.WeblensFileImpl{newParent}

	// The history shows all of them as one event
	eventCtx := history.WithFileEvent(ctx)

	var errs []error

	for i := 0; i < len(queue); i++ {
		past, err := journal.GetPastFileByID(ctx, queue[i].id, restoreTime)
		if err != nil {
			return wlerrors.Wrapf(err, "failed to get past file [%s] at time [%s]", queue[i].id, restoreTime)
		}

		restored, err := restoreFile(eventCtx, ctx.FileService, past, queue[i].parent, restoreTime)
		if wlerrors.Is(err, file_model.ErrFileNotFound) || wlerrors.Is(err, file_model.ErrInvalidFilename) {
			errs = append(errs, wlerrors.Wrap(err, past.GetPortablePath().String()))

			continue
		} else if err != nil {
			return err
		}

		err = moveShare(ctx, ctx.FileService, past.ID(), restored)
		if err != nil {
			return err
		}

		if i < len(fileIDs) {
			changed = append(changed, restored)
		}

		for _, child := range past.GetChildren() {
			queue = append(queue, pastFile{child.ID(), restored})
		}
	}

	// The folders have the size of their files
	for _, file := range changed {
		info, err := reshape.WeblensFileToFileInfo(ctx, file)
		if err != nil {
			return err
		}

		ctx.Notify(ctx, notify.NewFileNotification(ctx, info, websocket.FileUpdatedEvent)...)
	}

	if len(errs) != 0 {
		return wlerrors.WrapStatus(http.StatusNotFound, errors.Join(errs...))
	}

	return nil
}

// restoreFile creates a past file or an empty folder in parent, under a free name.
func restoreFile(ctx context.Context, files file_model.Service, past, parent *file_model.WeblensFileImpl, restoreTime time.Time) (restored *file_model.WeblensFileImpl, err error) {
	contentID := past.GetContentID()

	if !past.IsDir() && past.Size() == 0 && file_model.IsEmptyContentID(contentID) {
		contentID, err = getLaterContent(ctx, files, past.ID(), restoreTime)
		if err != nil {
			return nil, err
		}
	}

	ctx = journal.WithRestoredFile(ctx, past.ID())

	for i, name := 1, past.Name(); ; i++ {
		switch {
		case past.IsDir():
			restored, err = files.CreateFolder(ctx, parent, name)
		case past.Size() == 0 && file_model.IsEmptyContentID(contentID):
			restored, err = files.CreateFile(ctx, parent, name, []byte{})
		default:
			restored, err = files.LinkContent(ctx, parent, name, contentID)
		}

		if !wlerrors.Is(err, file_model.ErrFileAlreadyExists) && !wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
			return restored, err
		}

		name = fmt.Sprintf("%s (%d)", past.Name(), i)
	}
}

// moveShare gives the share of a past file to the restored one, unless the past file is still in use outside of the trash, or somebody else than the owner of the folder made the share.
func moveShare(ctx context.Context, files file_model.Service, pastFileID string, restored *file_model.WeblensFileImpl) error {
	original, err := files.GetFileByID(ctx, pastFileID)
	if err == nil && original.ID() == pastFileID && !file_model.IsFileInTrash(original) {
		return nil
	} else if err != nil && !wlerrors.Is(err, file_model.ErrFileNotFound) {
		return err
	}

	owner, err := file_model.GetFileOwnerName(ctx, restored)
	if err != nil {
		return err
	}

	return share_model.MoveShare(ctx, owner, pastFileID, restored.ID())
}

// getLaterContent returns the ID of the content that a file without content got outside of Weblens after the time, and adds it to the history.
func getLaterContent(ctx context.Context, files file_model.Service, fileID string, time time.Time) (contentID string, err error) {
	live, err := files.GetFileByID(ctx, fileID)
	if err != nil || live.ID() != fileID {
		// Another file can have the path of a deleted one
		return "", wlerrors.Ignore(err, file_model.ErrFileNotFound)
	}

	action, err := history.GetLastActionByFileIDBefore(ctx, fileID, time)
	if err != nil {
		return "", err
	}

	err = journal.RecordContent(ctx, &action, live.GetPortablePath())

	return action.ContentID, err
}

// requireUpload returns the upload in the request path if the requester started it. Otherwise it responds with a 404.
func requireUpload(ctx context_service.RequestContext) (*task.Task, error) {
	uploadID := ctx.Path("uploadID")

	t := ctx.TaskService.GetTask(uploadID)
	if t != nil {
		meta, ok := t.GetMeta().(job.UploadFilesMeta)
		if ok && meta.User.GetUsername() == ctx.Requester.GetUsername() {
			return t, nil
		}
	}

	err := wlerrors.Errorf("no upload exists with id [%s]", uploadID)
	ctx.Error(http.StatusNotFound, err)

	return nil, err
}

// addFileToUpload creates an empty file and gives it to the upload job. It deletes the file if the upload ends first.
func addFileToUpload(ctx context_service.RequestContext, t *task.Task, parent *file_model.WeblensFileImpl, params wlstructs.NewFileParams) (*file_model.WeblensFileImpl, error) {
	// The upload job adds the file to the journal when the file has its content.
	noJournalCtx := ctx.WithValue(file_service.SkipJournalKey, true)

	newF, err := ctx.FileService.CreateFile(noJournalCtx, parent, params.NewFileName)
	if err != nil {
		return nil, err
	}

	err = sendToUpload(t, job.FileChunk{NewFile: newF, Total: params.FileSize})
	if err != nil {
		return nil, errors.Join(err, ctx.FileService.DeleteFiles(noJournalCtx, newF))
	}

	return newF, t.Manipulate(func(meta task.Metadata) error {
		meta.(job.UploadFilesMeta).BytesReceived[newF.ID()] = 0

		return nil
	})
}

var errUploadEnded = wlerrors.Statusf(http.StatusNotFound, "upload has already ended")

// sendToUpload waits until the upload job takes the chunk. It returns errUploadEnded if the upload ends first.
func sendToUpload(t *task.Task, chunk job.FileChunk) error {
	if ended, _ := t.Status(); ended {
		return errUploadEnded
	}

	select {
	case t.GetMeta().(job.UploadFilesMeta).ChunkStream <- chunk:
		return nil
	case <-t.Done():
		return errUploadEnded
	}
}

// readChunk reads the chunk from an upload request, where it is the first part of a multipart form or the whole body.
// It returns a http.MaxBytesError if the request is larger than maxChunkRequestSize.
func readChunk(w http.ResponseWriter, req *http.Request) ([]byte, error) {
	if req.ContentLength > maxChunkRequestSize {
		return nil, &http.MaxBytesError{Limit: maxChunkRequestSize}
	}

	req.Body = http.MaxBytesReader(w, req.Body, maxChunkRequestSize)

	var body io.Reader = req.Body

	form, err := req.MultipartReader()
	if err == nil {
		body, err = form.NextPart()
	}

	if err != nil && !wlerrors.Is(err, http.ErrNotMultipart) {
		return nil, wlerrors.Errorf("failed to read multipart chunk: %w", err)
	}

	// ReadFrom does not reallocate while it has MinRead bytes free.
	var chunk bytes.Buffer
	chunk.Grow(int(req.ContentLength) + bytes.MinRead)

	if _, err = chunk.ReadFrom(body); err != nil {
		return nil, wlerrors.Errorf("failed to read chunk: %w", err)
	}

	return chunk.Bytes(), nil
}

// getChildMedias returns media for the given files keyed by content ID (folders use their cover photo's media).
func getChildMedias(
	ctx context_service.RequestContext,
	children []*file_model.WeblensFileImpl,
) (map[string]*media_model.Media, error) {
	regFileIDs := set.NewN[string](len(children))

	dirIDs := make([]string, 0)

	for _, child := range children {
		if child.IsDir() {
			dirIDs = append(dirIDs, child.ID())
		} else {
			regFileIDs.Add(child.ID())
		}
	}

	medias, err := media_model.GetMediasByFileIDs(ctx, regFileIDs.ToSlice()...)
	if err != nil {
		return nil, err
	}

	mediaMap := mapMediasByContentID(medias)

	if len(dirIDs) > 0 {
		covers, err := cover_model.GetCoversByFolderIDs(ctx, dirIDs...)
		if err != nil {
			ctx.Log().Error().Stack().Err(err).Msg("Failed to get covers for folders")
		} else if len(covers) > 0 {
			coverContentIDs := make([]media_model.ContentID, 0, len(covers))
			for _, c := range covers {
				coverContentIDs = append(coverContentIDs, c.CoverPhotoID)
			}

			coverMedias, err := media_model.GetMediasByContentIDs(ctx, coverContentIDs...)
			if err != nil {
				return nil, err
			}

			for _, coverM := range coverMedias {
				mediaMap[coverM.ContentID] = coverM
			}
		}
	}

	return mediaMap, nil
}

func mapMediasByContentID(medias []*media_model.Media) map[string]*media_model.Media {
	mediaMap := make(map[string]*media_model.Media, len(medias))

	for _, media := range medias {
		mediaMap[string(media.ContentID)] = media
	}

	return mediaMap
}

func sortFileInfos(files []wlstructs.FileInfo, sortBy string, sortDir string, medias map[string]*media_model.Media) {
	wlslices.SortFunc(files, func(f1, f2 wlstructs.FileInfo) int {
		var less int

		switch sortBy {
		case "modified", "updatedAt":
			// When sorting by date, if we have a media associated with the file, we should sort by the media's create date instead of the file's mod time, as this will be more accurate to when the content of the file was last updated.
			f1mod := f1.ModTime
			if f1.HasMedia && medias != nil {
				if media, ok := medias[f1.ContentID]; ok {
					f1mod = media.CreateDate.UnixMilli()
				}
			}

			f2mod := f2.ModTime
			if f2.HasMedia && medias != nil {
				if media, ok := medias[f2.ContentID]; ok {
					f2mod = media.CreateDate.UnixMilli()
				}
			}

			switch {
			case f1mod < f2mod:
				less = -1
			case f1mod > f2mod:
				less = 1
			}
		case "size":
			switch {
			case f1.Size < f2.Size:
				less = -1
			case f1.Size > f2.Size:
				less = 1
			}
		default: // Sort by name (below)
		}

		// If we have not made a decision, it means the two files are equal in the sort order we are trying to perform, and we should sort by file name.
		if less == 0 {
			path1, _ := wlfs.ParsePortable(f1.PortablePath)
			path2, _ := wlfs.ParsePortable(f2.PortablePath)
			less = wlslices.NatSortCompare(path1.Filename(), path2.Filename())
		}

		if sortDir == "desc" {
			less = -less
		}

		return less
	})
}
