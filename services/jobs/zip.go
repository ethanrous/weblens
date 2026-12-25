package jobs

import (
	"archive/zip"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	takeout_model "github.com/ethanrous/weblens/models/takeout"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	slices_mod "github.com/ethanrous/weblens/modules/wlslices"
	"github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/saracen/fastzip"
)

// ErrEmptyZip error reporting that a zip file is empty
var ErrEmptyZip = wlerrors.New("zip file is empty")

// CreateZip creates a zip archive from the files specified in the task metadata.
func CreateZip(tsk *task.Task) {
	ctx, ok := ctxservice.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("context is not a RequestContext"))

		return
	}

	zipMeta := tsk.GetMeta().(job.ZipMeta)

	if len(zipMeta.Files) == 0 {
		tsk.ReqNoErr(ErrEmptyZip)
	}

	filesInfoMap := map[string]os.FileInfo{}
	topLevelFileIDs := []string{}

	slices_mod.Map(
		zipMeta.Files,
		func(topLevelFile *file_model.WeblensFileImpl) error {
			topLevelFileIDs = append(topLevelFileIDs, topLevelFile.ID())

			if topLevelFile.IsDir() {
				tsk.ReqNoErr(ctx.FileService.RecursiveEnsureChildrenLoaded(ctx, topLevelFile))
			}

			return topLevelFile.RecursiveMap(
				func(f *file_model.WeblensFileImpl) error {
					fAbs := f.GetPortablePath().ToAbsolute()

					stat, err := os.Stat(fAbs)
					if err != nil {
						tsk.ReqNoErr(err)
					}

					filesInfoMap[fAbs] = stat

					return nil
				},
			)
		},
	)

	slices.Sort(topLevelFileIDs)

	selectionHash := cryptography.HashString(strings.Join(topLevelFileIDs, ""))

	var contents strings.Builder

	for _, path := range slices.Sorted(maps.Keys(filesInfoMap)) {
		stat := filesInfoMap[path]
		fmt.Fprintln(&contents, path, stat.Size(), stat.ModTime().UnixNano())
	}

	// The second hash covers the path, size and modified time of every file, so changed content gets a new zip.
	zipName := selectionHash + cryptography.HashString(contents.String()) + ".weblens.zip"

	filename := zipName
	if len(zipMeta.Files) == 1 {
		filename = strings.TrimSuffix(zipMeta.Files[0].Name(), ".zip") + ".zip"
	}

	ctx = ctx.WithValue(file_service.SkipJournalKey, true)

	zipFile, err := ctx.FileService.GetZip(ctx, zipName)
	if err == nil {
		tsk.SetResult(task.Result{"takeoutID": zipFile.ID(), "filename": filename})
		// Let any client subscribers know we are done
		notif := notify.NewTaskNotification(tsk, websocket.ZipCompleteEvent, tsk.GetResults())
		ctx.Notify(ctx, notif)
		tsk.Success()

		return
	}

	zipFile, err = ctx.FileService.NewZip(ctx, zipName, zipMeta.Requester)
	if err != nil {
		tsk.Fail(err)

		return
	}

	// An incomplete zip left in the file tree is served as the finished takeout on the next request.
	tsk.SetErrorCleanup(func(_ *task.Task) {
		if err := ctx.FileService.DeleteCacheFile(ctx, zipFile); err != nil {
			ctx.Log().Error().Stack().Err(err).Msgf("Failed to delete incomplete zip [%s]", zipFile.GetPortablePath())
		}
	})

	notif := notify.NewTaskNotification(tsk, websocket.TaskCreatedEvent, task.Result{"totalFiles": len(filesInfoMap)})
	ctx.Notify(ctx, notif)

	zw, err := zipFile.Writer()
	if err != nil {
		tsk.Fail(err)

		return
	}

	defer zw.Close() //nolint:errcheck

	a, err := fastzip.NewArchiver(
		zw, zipMeta.Files[0].GetParent().GetPortablePath().ToAbsolute(),
		fastzip.WithStageDirectory(zipFile.GetParent().GetPortablePath().ToAbsolute()),
		fastzip.WithArchiverBufferSize(1024*1024*1024),
		fastzip.WithArchiverMethod(zip.Store),
	)
	if err != nil {
		tsk.Fail(err)

		return
	}

	archiveErr := make(chan error, 1)

	// Shove archive to child thread so we can send updates with main thread
	go func() {
		archiveErr <- errors.Join(a.Archive(tsk.Ctx, filesInfoMap), a.Close())
	}()

	bytesTotal := slices_mod.Reduce(
		zipMeta.Files, func(file *file_model.WeblensFileImpl, acc int64) int64 {
			num := file.Size()

			return acc + num
		}, 0,
	)

	var (
		prevBytes   int64 = -1
		sinceUpdate int64
	)

	totalFiles := len(filesInfoMap)

	const updateInterval = 500 * time.Millisecond

	ticker := time.NewTicker(updateInterval)
	defer ticker.Stop()

	tsk.OnResult(func(result task.Result) {
		notif := notify.NewTaskNotification(tsk, websocket.ZipProgressEvent, result)
		ctx.Notify(ctx, notif)
	})

	// Update client over websocket until entire archive has been written, or an error is thrown
	for archiving := true; archiving; {
		sinceUpdate++

		bytes, entries := a.Written()
		if bytes != prevBytes {
			byteDiff := bytes - prevBytes
			timeNs := int64(updateInterval) * sinceUpdate

			tsk.SetResult(task.Result{
				"completedFiles": int(entries), "totalFiles": totalFiles,
				"bytesSoFar": bytes,
				"bytesTotal": bytesTotal,
				"speedBytes": int((float64(byteDiff) / float64(timeNs)) * float64(time.Second)),
			})

			prevBytes = bytes
			sinceUpdate = 0
		}

		select {
		case err := <-archiveErr:
			tsk.ReqNoErr(err)

			// Clients subscribe after the first update, so completion waits for the next tick.
			<-ticker.C

			archiving = false
		case <-ticker.C:
		}
	}

	// The new zip has no takeout record yet, so only older zips of the same selection are deleted.
	if err := ctx.FileService.DeleteZipsWithPrefix(ctx, selectionHash); err != nil {
		ctx.Log().Error().Stack().Err(err).Msg("Failed to delete older zips")
	}

	tsk.ReqNoErr(takeout_model.SaveZip(ctx, takeout_model.NewZip(topLevelFileIDs, zipFile.ID())))

	tsk.ClearOnResult()

	tsk.SetResult(task.Result{
		"takeoutID":      zipFile.ID(),
		"filename":       filename,
		"completedFiles": totalFiles,
		"bytesSoFar":     bytesTotal,
	})

	notif = notify.NewTaskNotification(tsk, websocket.ZipCompleteEvent, tsk.GetResults())
	ctx.Notify(ctx, notif)

	tsk.Success()
}
