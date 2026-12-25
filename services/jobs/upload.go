package jobs

import (
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	job_model "github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/rs/zerolog"
)

// removeIncompleteFiles deletes the files that did not get all of their chunks. Only those that were moved during the upload are in the history.
func removeIncompleteFiles(ctx context_service.AppContext, incomplete map[string]*job_model.FileUploadProgress) error {
	var added, moved []*file_model.WeblensFileImpl

	for _, progress := range incomplete {
		if !isInTree(ctx, progress.File) {
			continue
		}

		_, err := history.GetLastActionByFileIDBefore(ctx, progress.File.ID(), time.Now())
		if err == nil {
			moved = append(moved, progress.File)
		} else if db.IsNotFound(err) {
			added = append(added, progress.File)
		} else {
			return err
		}
	}

	return errors.Join(
		ctx.FileService.DeleteFiles(ctx.WithValue(file_service.SkipJournalKey, true), added...),
		ctx.FileService.DeleteFiles(ctx, moved...),
	)
}

// isInTree returns false for a file that was deleted during the upload. Another file can be at its path.
func isInTree(ctx context_service.AppContext, f *file_model.WeblensFileImpl) bool {
	current, err := ctx.FileService.GetFileByID(ctx, f.ID())

	return err == nil && current == f
}

func uploadCleanup(tsk *task.Task, rootFile *file_model.WeblensFileImpl, topLevels []*file_model.WeblensFileImpl, fileMap map[string]*job_model.FileUploadProgress) error {
	appCtx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		return wlerrors.New("failed to get context")
	}

	err := removeIncompleteFiles(appCtx, fileMap)
	if err != nil {
		tsk.Log().Error().Stack().Err(err).Msgf("Failed to remove the incomplete files of an upload to [%s]", rootFile.GetPortablePath())
	}

	rootFile.Size()

	fInfo, err := reshape.WeblensFileToFileInfo(appCtx, rootFile)
	if err != nil {
		appCtx.Log().Error().Stack().Err(err).Msg("Failed to reshape root file to file info")
	}

	notifs := notify.NewFileNotification(appCtx, fInfo, websocket.FileUpdatedEvent)

	// The scans go to the global pool, so they do not depend on this task.
	for _, tl := range topLevels {
		if !isInTree(appCtx, tl) {
			continue
		}

		fInfo, err := reshape.WeblensFileToFileInfo(appCtx, tl)
		if err != nil {
			appCtx.Log().Error().Stack().Err(err).Msg("Failed to reshape top level to file info")
		}

		notif := notify.NewFileNotification(appCtx, fInfo, websocket.FileUpdatedEvent)
		notifs = append(notifs, notif...)

		if !tl.IsDir() && !media_model.ParseExtension(tl.GetPortablePath().Ext()).Displayable {
			dispatchEmbedTask(appCtx, tl)

			continue
		}

		scanMeta := job_model.IndexMeta{File: tl}

		_, err = appCtx.DispatchJob(scanMeta.JobName(), scanMeta, nil)
		if err != nil {
			tsk.Log().Error().Stack().Err(err).Msg("")
		}
	}

	appCtx.Notify(appCtx, notifs...)

	return nil
}

// HandleFileUploads is the job for reading file chunks coming in from client requests, and writing them out
// to their corresponding files. Intention behind this implementation is to rid the
// client of interacting with any blocking calls to make the upload process as fast as
// possible, hopefully as fast as the slower of the 2 network speeds. This task handles
// everything *after* the client has had its data read into memory, this is the "bottom half"
// of the upload
func HandleFileUploads(tsk *task.Task) {
	appCtx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("failed to get context"))

		return
	}

	meta := tsk.GetMeta().(job.UploadFilesMeta)

	rootFile, err := appCtx.FileService.GetFileByID(appCtx, meta.RootFolderID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	// An upload mostly waits for its client, so another worker takes its place.
	tsk.ReplaceWorker()

	// This map will only be accessed by this task and by this 1 thread,
	// so we do not need any synchronization here
	fileMap := map[string]*job_model.FileUploadProgress{}
	topLevels := []*file_model.WeblensFileImpl{}

	// Cleanup routine. This must be run even if the upload fails
	tsk.SetCleanup(func(tsk *task.Task) {
		err := uploadCleanup(tsk, rootFile, topLevels, fileMap)
		if err != nil {
			tsk.Log().Error().Stack().Err(err).Msg("Failed to run upload cleanup")
		}
	})

	timeoutTicker := time.NewTicker(meta.IdleTimeout)

	ctx := history.WithFileEvent(tsk.Ctx)

	appCtx, ok = context_service.FromContext(ctx)
	if !ok {
		tsk.Fail(wlerrors.New("failed to add file event to context in upload task"))

		return
	}

	// Run until at least one file was added and every file is finished.
WriterLoop:
	for len(topLevels) == 0 || len(fileMap) != 0 {
		timeoutTicker.Reset(meta.IdleTimeout)

		select {
		case <-tsk.Ctx.Done(): // Listen for cancellation
			tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Context done, exiting upload task") })
			tsk.Fail(task.ErrTaskCanceled)

			return
		case <-timeoutTicker.C:
			tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Timeout, exiting upload task") })
			tsk.Fail(task.ErrTaskTimeout)

			return
		case <-meta.Activity: // A chunk is still arriving, so wait again.
		case chunk := <-meta.ChunkStream:
			total := chunk.Total

			if chunk.NewFile != nil {
				tmpFile := chunk.NewFile
				for tmpFile.GetParent() != rootFile {
					tmpFile = tmpFile.GetParent()
				}

				if !slices.ContainsFunc(topLevels, func(tl *file_model.WeblensFileImpl) bool { return tl.ID() == tmpFile.ID() }) {
					topLevels = append(topLevels, tmpFile)
				}

				fileMap[chunk.NewFile.ID()] = &job_model.FileUploadProgress{
					File: chunk.NewFile, BytesWritten: 0, FileSizeTotal: total, Hash: sha256.New(),
				}

				tsk.Log().Trace().Func(func(e *zerolog.Event) {
					e.Msgf("New upload [%s] of size [%d bytes]", chunk.NewFile.GetPortablePath(), total)
				})

				continue WriterLoop
			}

			// The route only queues chunks for files in the upload, so a missing entry is a finished file.
			uploadInfo, ok := fileMap[chunk.FileID]
			if !ok {
				tsk.Log().Warn().Msgf("Ignoring chunk for finished file [%s]", chunk.FileID)

				continue WriterLoop
			}

			if !isInTree(appCtx, uploadInfo.File) {
				tsk.Log().Warn().Msgf("Ignoring the rest of deleted file [%s]", uploadInfo.File.GetPortablePath())
				delete(fileMap, chunk.FileID)

				continue WriterLoop
			}

			if uploadInfo.FileSizeTotal != total {
				tsk.Fail(wlerrors.Errorf("upload size mismatch for file [%s / %s] (%d != %d)", uploadInfo.File.GetPortablePath(), uploadInfo.File.ID(), uploadInfo.FileSizeTotal, total))
			}

			// Write the bytes to the real file
			err = uploadInfo.File.WriteAt(chunk.Chunk, uploadInfo.BytesWritten)
			if err != nil {
				tsk.Fail(err)

				return
			}

			uploadInfo.BytesWritten += int64(len(chunk.Chunk))

			// Add the bytes for this chunk to the Hash
			_, err = uploadInfo.Hash.Write(chunk.Chunk)
			if err != nil {
				tsk.Fail(err)

				return
			}

			// When file is finished writing
			if uploadInfo.BytesWritten >= uploadInfo.FileSizeTotal {
				tsk.Log().Debug().Func(func(e *zerolog.Event) {
					e.Msgf("Finished writing file [%s] with %d bytes", uploadInfo.File.GetPortablePath(), uploadInfo.BytesWritten)
				})

				// Hash file content to get content ID.
				uploadInfo.File.SetContentID(file_model.HashToContentID(uploadInfo.Hash))

				// From here on, the cleanup must not delete the file
				delete(fileMap, chunk.FileID)

				newAction := history.NewCreateAction(appCtx, uploadInfo.File)

				err = history.SaveAction(appCtx, &newAction)
				if err != nil {
					tsk.Fail(err)

					return
				}

				fInfo, err := reshape.WeblensFileToFileInfo(appCtx, uploadInfo.File)
				if err != nil {
					appCtx.Log().Error().Stack().Err(err).Msg("Failed to reshape file to file info")
				}

				notif := notify.NewFileNotification(appCtx, fInfo, websocket.FileCreatedEvent)
				appCtx.Notify(appCtx, notif...)
			}

			tsk.Log().Trace().Func(func(e *zerolog.Event) {
				if uploadInfo.BytesWritten < uploadInfo.FileSizeTotal {
					e.Msgf("%s has not finished uploading yet %d of %d", uploadInfo.File.GetPortablePath(), uploadInfo.BytesWritten, uploadInfo.FileSizeTotal)
				}
			})
		}
	}

	tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Finished writing upload files for %s", rootFile.GetPortablePath()) })
	tsk.Success()
}
