package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	job_model "github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	slices_mod "github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/rs/zerolog"
)

func removeTopLevels(t *task.Task, topLevels []*file_model.WeblensFileImpl) error {
	for _, tl := range topLevels {
		t.Log().Debug().Msgf("Top level to remove: %s", tl.GetPortablePath())
	}

	appCtx, ok := context_service.FromContext(t.Ctx)
	if !ok {
		return wlerrors.New("failed to get context")
	}

	ctx := context.WithoutCancel(t.Ctx)

	err := appCtx.FileService.DeleteFiles(ctx, topLevels...)
	if err != nil {
		return err
	}

	return nil
}

func uploadCleanup(tsk *task.Task, rootFile *file_model.WeblensFileImpl, topLevels []*file_model.WeblensFileImpl, fileMap map[string]*job_model.FileUploadProgress, timeout bool) error {
	appCtx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		return wlerrors.New("failed to get context")
	}

	for _, f := range fileMap {
		tsk.Log().Debug().Func(func(e *zerolog.Event) {
			e.Msgf("Cleaning up file [%+v]", *f)
		})
	}
	// e.Msgf("Upload fileMap has %d remaining - and chunk stream has %d remaining", len(fileMap), len(meta.ChunkStream))

	select {
	case <-tsk.Ctx.Done():
		if err := removeTopLevels(tsk, topLevels); err != nil {
			return wlerrors.Errorf("Failed to remove top level files during cleanup: %w", err)
		}

		return nil
	default:
	}

	rootFile.Size()

	fInfo, err := reshape.WeblensFileToFileInfo(appCtx, rootFile)
	if err != nil {
		appCtx.Log().Error().Stack().Err(err).Msg("Failed to reshape root file to file info")
	}

	notifs := notify.NewFileNotification(appCtx, fInfo, websocket.FileUpdatedEvent)

	// Do not report that this task pool was created by this task, we want to detach
	// and allow these scans to take place independently
	newTp, err := tsk.GetTaskPool().GetWorkerPool().NewTaskPool(false, nil)
	if err != nil {
		return err
	}

	for _, tl := range topLevels {
		fInfo, err := reshape.WeblensFileToFileInfo(appCtx, tl)
		if err != nil {
			appCtx.Log().Error().Stack().Err(err).Msg("Failed to reshape top level to file info")
		}

		notif := notify.NewFileNotification(appCtx, fInfo, websocket.FileUpdatedEvent)
		notifs = append(notifs, notif...)

		if tl.IsDir() {
			if !timeout {
				scanMeta := job_model.IndexMeta{
					File: tl,
				}

				_, err = appCtx.DispatchJob(job_model.ScanDirectoryTask, scanMeta, newTp)
				if err != nil {
					tsk.Log().Error().Stack().Err(err).Msg("")

					continue
				}
			}
		} else if !timeout {
			mt := media_model.ParseExtension(tl.GetPortablePath().Ext())
			if mt.Displayable {
				scanMeta := job_model.IndexMeta{
					File: tl,
				}

				_, err = appCtx.DispatchJob(job_model.IndexFileTask, scanMeta, newTp)
				if err != nil {
					tsk.Log().Error().Stack().Err(err).Msg("")

					continue
				}
			} else {
				dispatchEmbedTask(appCtx, tl)
			}
		}
	}

	appCtx.Notify(appCtx, notifs...)
	newTp.SignalAllQueued()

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

	// This map will only be accessed by this task and by this 1 thread,
	// so we do not need any synchronization here
	fileMap := map[string]*job_model.FileUploadProgress{}
	usingFiles := []string{}
	topLevels := []*file_model.WeblensFileImpl{}
	timeout := false

	// Cleanup routine. This must be run even if the upload fails
	tsk.SetCleanup(func(tsk *task.Task) {
		err := uploadCleanup(tsk, rootFile, topLevels, fileMap, timeout)
		if err != nil {
			tsk.Log().Error().Stack().Err(err).Msg("Failed to run upload cleanup")
		}
	})

	timeoutTicker := time.NewTicker(time.Minute)

	ctx := history.WithFileEvent(tsk.Ctx)

	appCtx, ok = context_service.FromContext(ctx)
	if !ok {
		tsk.Fail(wlerrors.New("failed to add file event to context in upload task"))

		return
	}

	// Run until at least one file was added, every file is finished, and no chunks are waiting.
WriterLoop:
	for len(topLevels) == 0 || len(fileMap) != 0 || len(meta.ChunkStream) != 0 {
		timeoutTicker.Reset(time.Minute)

		select {
		case <-tsk.Ctx.Done(): // Listen for cancellation
			tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Context done, exiting upload task") })
			tsk.Fail(task.ErrTaskCanceled)

			return
		case <-timeoutTicker.C:
			tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Timeout, exiting upload task") })
			tsk.Fail(task.ErrTaskTimeout)

			timeout = true

			return
		case chunk := <-meta.ChunkStream:
			bottom, top, total := chunk.Start, chunk.End, chunk.Total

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

				slices_mod.InsertFunc(
					usingFiles, chunk.NewFile.ID(),
					func(a, b string) int { return strings.Compare(string(a), string(b)) },
				)

				tsk.Log().Trace().Func(func(e *zerolog.Event) {
					e.Msgf("New upload [%s] of size [%d bytes]", chunk.NewFile.GetPortablePath(), total)
				})

				continue WriterLoop
			}

			// A total of -1 indicates that the upload for the specific file has had
			// an error or been canceled, and should be removed.
			if total == -1 {
				delete(fileMap, chunk.FileID)

				continue
			}

			// The route only queues chunks for files in the upload, so a missing entry is a finished file.
			uploadInfo, ok := fileMap[chunk.FileID]
			if !ok {
				tsk.Log().Warn().Msgf("Ignoring chunk for finished file [%s]", chunk.FileID)

				continue WriterLoop
			}

			if uploadInfo.FileSizeTotal != total {
				tsk.Fail(wlerrors.Errorf("upload size mismatch for file [%s / %s] (%d != %d)", uploadInfo.File.GetPortablePath(), uploadInfo.File.ID(), uploadInfo.FileSizeTotal, total))
			}

			// Add the new bytes to the counter for the file-size of this file.
			// If we upload content in range e.g. 0-1 bytes, that includes 2 bytes,
			// but top - bottom (1 - 0) is 1, so we add 1 to match
			uploadInfo.BytesWritten += (top - bottom) + 1

			// Write the bytes to the real file
			err = uploadInfo.File.WriteAt(chunk.Chunk, bottom)
			if err != nil {
				tsk.Fail(err)

				return
			}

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
				uploadInfo.File.SetContentID(base64.URLEncoding.EncodeToString(uploadInfo.Hash.Sum(nil))[:20])

				if uploadInfo.File.GetContentID() == "" {
					tsk.Fail(wlerrors.Errorf("failed to generate contentID for file upload [%s]", uploadInfo.File.GetPortablePath()))
				}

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

				// Remove the file from our local map
				i, e := slices.BinarySearchFunc(
					usingFiles, chunk.FileID,
					func(a, b string) int { return strings.Compare(a, b) },
				)
				if e {
					usingFiles = slices.Delete(usingFiles, i, i+1)
				}

				delete(fileMap, chunk.FileID)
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
