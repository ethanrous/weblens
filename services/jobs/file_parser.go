package jobs

import (
	"slices"
	"time"

	"github.com/ethanrous/weblens/models/embedding"
	"github.com/ethanrous/weblens/models/featureflags"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/embed"
	media_service "github.com/ethanrous/weblens/services/media"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	"github.com/rs/zerolog"
)

// IndexDirectory scans a directory and processes all files within it.
func IndexDirectory(t *task.Task) {
	ctx, ok := context_service.FromContext(t.Ctx)
	if !ok {
		t.Fail(wlerrors.New("failed to get context"))

		return
	}

	meta := t.GetMeta().(job.IndexMeta)

	t.SetErrorCleanup(func(_ *task.Task) {
		// Clients are notified of a cancel when it is requested.
		if _, status := t.Status(); status == task.TaskCanceled {
			return
		}

		err := t.ReadError()
		notif := notify.NewTaskNotification(t, websocket.TaskFailedEvent, task.Result{"error": err.Error()})
		ctx.Notify(t.Ctx, notif)
	})

	if file_model.IsFileInTrash(meta.File) {
		// Let any client subscribers know we are done
		notif := notify.NewTaskNotification(t, websocket.DirectoryIndexCompleteEvent, task.Result{"executionTime": t.ExeTime()})
		ctx.Notify(ctx, notif)
		t.Success("Not indexing file in trash")

		return
	}

	// Create a new task pool for the file scans this directory scan will spawn
	pool, err := t.GetTaskPool().GetWorkerPool().NewTaskPool(t)
	if err != nil {
		t.Fail(wlerrors.WithStack(err))

		return
	}

	// Closes the pool if the scan ends early.
	defer pool.SignalAllQueued()

	// Any subscribers to the folder (or parent of the folder) we are indexing should also get updates about this index task.
	ctx.ClientService.FolderSubToTask(ctx, meta.File.ID(), t)

	parent := meta.File.GetParent()
	if parent != nil {
		ctx.ClientService.FolderSubToTask(ctx, parent.ID(), t)
	}

	// Unsubscribe clients from this task when it's done.
	t.SetCleanup(func(tsk *task.Task) {
		// Make sure we finish sending any messages to the client
		// before we close unsubscribe from the task
		ctx.ClientService.Flush(t.Ctx)

		err := ctx.ClientService.UnsubscribeAllByID(t.Ctx, tsk.ID(), websocket.TaskSubscribe)
		if err != nil {
			tsk.Log().Error().Err(err).Msg("Failed to unsubscribe from task")
		}
	})

	t.Log().Debug().Func(func(e *zerolog.Event) {
		e.Msgf("Beginning directory index for [%s] (%s) - force re-index: %t", meta.File.GetPortablePath(), meta.File.ID(), meta.ForceReIndex)
	})

	var alreadyFiles []*file_model.WeblensFileImpl

	var alreadyMedia []*media_model.Media

	start := time.Now()

	flags, err := featureflags.GetFlags(ctx)
	if err != nil {
		t.Fail(wlerrors.WithStack(err))

		return
	}

	t.SetResult(task.Result{
		"filepath": meta.File.GetPortablePath().String(),
		"state":    "Discovering files",
	})

	discoveredFileIDs := set.New[string]()
	discoveredFiles := make(map[string]*file_model.WeblensFileImpl)

	// Find all the files in the directory that need to be indexed.
	err = meta.File.LeafMap(
		ctx,
		ctx.FileService,
		func(mf *file_model.WeblensFileImpl) error {
			// LeafMap also visits directories; they never have media/embeddings, so
			// skip them to avoid inflating the media lookup and force-reindex delete set.
			if mf.IsDir() {
				return nil
			}

			fID := mf.ID()
			discoveredFileIDs.Add(fID)
			discoveredFiles[fID] = mf

			return nil
		},
	)
	if err != nil {
		t.Fail(wlerrors.WithStack(err))

		return
	}

	medias, err := media_model.GetMediasByFileIDs(ctx, discoveredFileIDs.ToSlice()...)
	if err != nil {
		t.Fail(wlerrors.WithStack(err))

		return
	}

	mediaMap := make(map[string]*media_model.Media, len(medias))
	for _, m := range medias {
		mediaMap[m.ContentID] = m
	}

	if meta.ForceReIndex {
		err = clearExistingIndex(ctx, medias, discoveredFileIDs.ToSlice())
		if err != nil {
			t.Fail(err)

			return
		}
	}

	doEmbed := flags.EnableEmbed && !embed.Default().ServiceUnavailable()

	for _, discoFile := range discoveredFiles {
		media := mediaMap[discoFile.GetContentID()]

		err = queueFileIndexIfNeeded(ctx, t, discoFile, media, doEmbed, meta.ForceReIndex, &alreadyFiles, &alreadyMedia, pool)
		if err != nil {
			t.Fail(wlerrors.WithStack(err))

			return
		}
	}

	t.SetResult(task.Result{
		"filepath":                meta.File.GetPortablePath().String(),
		"state":                   "Done discovering files",
		"discoveredFilesDuration": time.Since(start).String(),
	})

	// If the files are already in the media service, we need to update the clients
	// that may be waiting for these files to be processed, but since we won't be
	// adding those via the media service, we need to update the clients now
	if len(alreadyFiles) > 0 {
		updates := make([]websocket.WsResponseInfo, 0, len(alreadyFiles))

		for i := range alreadyFiles {
			mediaInfo := reshape.MediaToMediaInfo(alreadyMedia[i])
			o := notify.FileNotificationOptions{MediaInfo: mediaInfo}

			fInfo, err := reshape.WeblensFileToFileInfo(ctx, alreadyFiles[i])
			if err != nil {
				t.Fail(err)

				return
			}

			updates = append(updates, notify.NewFileNotification(ctx, fInfo, websocket.FileUpdatedEvent, o)...)
		}

		ctx.Notify(ctx, updates...)
	}

	if err != nil {
		t.ReqNoErr(err)
	}

	pool.SignalAllQueued()
	pool.Wait()

	errs := pool.Errors()
	if len(errs) != 0 {
		// Let any client subscribers know we failed
		result := task.Result{
			"failedCount": len(errs),
		}
		t.SetResult(result)

		taskNotif := notify.NewTaskNotification(t, websocket.TaskFailedEvent, result)
		ctx.Notify(ctx, taskNotif)

		poolNotif := notify.NewPoolNotification(pool, websocket.TaskFailedEvent, result)
		ctx.Notify(ctx, poolNotif)

		t.Fail(wlerrors.WithStack(task.ErrChildTaskFailed))

		return
	}

	// Let any client subscribers know we are done
	result := GetScanResult(t)
	t.SetResult(result)

	notif := notify.NewPoolNotification(pool, websocket.DirectoryIndexCompleteEvent, result)
	ctx.Notify(ctx, notif)

	t.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Finished directory scan for %s", meta.File.GetPortablePath()) })

	t.Success()
}

// GetScanResult compiles the result information for a scan task, including progress and file details.
func GetScanResult(t *task.Task) task.Result {
	var tp *task.Pool

	t.Log().Trace().CallerSkipFrame(1).Msgf("Getting scan result for task %s", t.ID())

	if t.GetChildTaskPool() != nil {
		tp = t.GetChildTaskPool().GetRootPool()
	} else if t.GetTaskPool() != nil && t.GetTaskPool().ID() != task.GlobalTaskPoolID { // Global task pool doesn't have meaningful progress info, so we ignore that here
		tp = t.GetTaskPool().GetRootPool()
	}

	var result = task.Result{}

	meta, ok := t.GetMeta().(job.IndexMeta)
	if ok {
		result = task.Result{
			"portablePath": meta.File.GetPortablePath(),
			"fileID":       meta.File.ID(),
		}

		if tp != nil && tp.CreatedInTask() != nil {
			result["taskJobTarget"] = tp.CreatedInTask().GetMeta().(job.IndexMeta).File.GetPortablePath()
		} else if tp == nil {
			result["taskJobTarget"] = meta.File.GetPortablePath()
		}
	}

	if tp != nil {
		status := tp.Status()
		result["percentProgress"] = status.Progress
		result["tasksComplete"] = status.Complete
		result["tasksFailed"] = status.Failed
		result["tasksTotal"] = status.Total
		result["runtime"] = t.ExeTime()

		if tp.CreatedInTask() != nil {
			result["taskJobName"] = tp.CreatedInTask().JobName()
		}
	} else {
		result["taskJobName"] = t.JobName()
	}

	return result
}

func clearExistingIndex(ctx context_service.AppContext, medias []*media_model.Media, fileIDs []string) error {
	// Remove the existing media so we can re-index it fresh
	ctx.Log().Trace().Msgf("Force re-index enabled, removing [%d] existing media", len(medias))

	err := media_model.DeleteMedias(ctx, medias...)
	if err != nil {
		return wlerrors.Errorf("failed to delete existing media for re-index: %w", err)
	}

	// Image embeddings are keyed by media contentID, file-chunk embeddings by fileID.
	// Clear both so a force re-index rebuilds the full semantic index.
	sourceIDs := make([]string, 0, len(medias)+len(fileIDs))
	for _, m := range medias {
		sourceIDs = append(sourceIDs, string(m.ContentID))
	}

	sourceIDs = append(sourceIDs, fileIDs...)

	if err := embedding.DeleteAllForSources(ctx, sourceIDs); err != nil {
		return wlerrors.Errorf("failed to delete existing embeddings for re-index: %w", err)
	}

	for _, m := range medias {
		err = media_service.PurgeCache(ctx, m)
		if err != nil {
			ctx.Log().Warn().Err(err).Msgf("Failed to purge cache for media %s during re-index", m.ContentID)
		}
	}

	return nil
}

func queueFileIndexIfNeeded(ctx context_service.AppContext, t *task.Task, mf *file_model.WeblensFileImpl, media *media_model.Media, doEmbed, forceReIndex bool, alreadyFiles *[]*file_model.WeblensFileImpl, alreadyMedia *[]*media_model.Media, pool *task.Pool) error {
	if mf.IsDir() {
		t.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Skipping file %s, not regular file", mf.GetPortablePath()) })

		return nil
	}

	if file_model.IsFileInTrash(mf) {
		t.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Skipping file %s, file is in trash", mf.GetPortablePath()) })

		return nil
	}

	mt := media_model.ParseExtension(mf.GetPortablePath().Ext())
	if !mt.Displayable {
		// Non-displayable files never run IndexFile, so dispatch text/OCR embedding directly here.
		if doEmbed {
			dispatchEmbedTask(ctx, mf)
		}

		return nil
	}

	if mf.GetContentID() == "" {
		t.Log().Error().Msgf("Skipping file %s, no content id", mf.GetPortablePath())

		return nil
	}

	var mHasEmbedding bool
	if media != nil && doEmbed {
		mHasEmbedding = hasImageEmbedding(ctx, string(media.ContentID))
	}

	if media != nil && !forceReIndex && media.IsSufficentlyProcessed(doEmbed, mHasEmbedding) {
		if !slices.Contains(media.FileIDs, mf.ID()) {
			err := media.AddFileToMedia(ctx, mf.ID())
			if err != nil {
				return err
			}

			*alreadyFiles = append(*alreadyFiles, mf)
			*alreadyMedia = append(*alreadyMedia, media)
		}

		t.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Skipping file %s, already imported", mf.GetPortablePath()) })

		return nil
	}

	fileIndexMeta := job.IndexMeta{
		File:         mf,
		ForceReIndex: forceReIndex,
	}

	newT, err := ctx.DispatchJob(job.IndexFileTask, fileIndexMeta, pool)
	if err != nil {
		return err
	}

	newT.SetCleanup(reportSubscanStatus)

	return nil
}

// dispatchEmbedTask queues a background extract+embed task for the file on an
// independent pool. ExtractAndEmbedFile self-gates flag/size/availability/idempotency.
func dispatchEmbedTask(ctx context_service.AppContext, file *file_model.WeblensFileImpl) {
	if !media_model.EmbedEligible(file.GetPortablePath().Ext()) || embed.Default().ServiceUnavailable() {
		return
	}

	if _, err := ctx.DispatchJob(job.ExtractAndEmbedTask, job.ExtractAndEmbedMeta{File: file}, nil); err != nil {
		ctx.Log().Warn().Err(err).Msgf("Failed to dispatch ExtractAndEmbedTask for %s", file.GetPortablePath())
	}
}

func reportSubscanStatus(tsk *task.Task) {
	// Clients were told that the scan was canceled, so they expect no more progress.
	if scan := tsk.GetTaskPool().CreatedInTask(); scan != nil {
		if _, status := scan.Status(); status == task.TaskCanceled {
			return
		}
	}

	event := websocket.FileScanStartedEvent

	if complete, exitStat := tsk.Status(); complete {
		switch exitStat {
		case task.TaskSuccess:
			event = websocket.FileScanCompleteEvent
		case task.TaskError:
			event = websocket.FileScanFailedEvent
		case task.TaskCanceled:
			event = websocket.FileScanCancelledEvent
		}
	}

	var notif websocket.WsResponseInfo
	if tsk.GetTaskPool().IsGlobal() || tsk.GetTaskPool().CreatedInTask() == nil {
		notif = notify.NewTaskNotification(tsk, event, GetScanResult(tsk))
	} else {
		notif = notify.NewPoolNotification(tsk.GetTaskPool(), event, GetScanResult(tsk))
	}

	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("failed to get context"))

		return
	}

	ctx.Notify(tsk.Ctx, notif)
}

// hasImageEmbedding reports whether an image-kind embedding row exists for the given sourceId (media contentID).
func hasImageEmbedding(ctx context_service.AppContext, sourceID string) bool {
	n, err := embedding.CountForSource(ctx, embedding.KindImage, sourceID)
	if err != nil {
		return false
	}

	return n > 0
}
