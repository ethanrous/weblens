package jobs

import (
	"io"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// CopyFileFromCore puts files with the same content at their place on the backup, and downloads the content if the backup does not have it.
func CopyFileFromCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.BackupCoreFileMeta)

	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("Failed to cast context to FilerContext"))

		return
	}

	file := meta.Files[0]
	filename := file.Path.Filename()

	tsk.SetErrorCleanup(func(tsk *task.Task) {
		failNotif := notify.NewTaskNotification(tsk, websocket_mod.CopyFileFailedEvent, task.Result{"filename": filename, "coreID": meta.Core.TowerID})
		ctx.Notify(ctx, failNotif)
	})

	ctx.Notify(ctx,
		notify.NewPoolNotification(
			tsk.GetTaskPool(),
			websocket_mod.CopyFileStartedEvent,
			task.Result{"filename": filename, "coreID": meta.Core.TowerID, "timestamp": time.Now().UnixMilli()},
		),
	)

	err := file_service.CopyToBackup(ctx, meta.Files, func(fileID string, dest io.Writer) error {
		return tower_service.DownloadFileFromCore(ctx, meta.Core, fileID, dest)
	})
	if wlerrors.Is(err, file_model.ErrFileNotFound) {
		tsk.Log().Warn().Msgf("Skipping [%s], it is in the history of the core but no longer on the core", file.Path)
		tsk.SetResult(task.Result{"skipped": true})
	} else if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.GetTaskPool().CreatedInTask().AtomicSetResult(func(result task.Result) task.Result {
		copied, _ := result["totalBytesCopied"].(int64)
		result["totalBytesCopied"] = copied + file.Size

		return result
	})

	tsk.Success()
}
