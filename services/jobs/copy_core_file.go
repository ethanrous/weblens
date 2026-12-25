package jobs

import (
	"io"
	"os"
	"time"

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

	copied, err := file_service.CopyToBackup(ctx, meta.Files, func(fileID string, current os.FileInfo, dest io.Writer) (time.Time, error) {
		return tower_service.DownloadFileFromCore(ctx, meta.Core, fileID, current, dest)
	})
	tsk.SetResult(task.Result{"copied": copied})

	if err != nil {
		tsk.Fail(err)

		return
	} else if len(copied) != len(meta.Files) {
		tsk.Log().Warn().Msgf("Skipping %d files like [%s], they are in the history of the core but no longer on the core", len(meta.Files)-len(copied), file.Path)
	}

	tsk.GetTaskPool().CreatedInTask().AtomicSetResult(func(result task.Result) task.Result {
		copied, _ := result["totalBytesCopied"].(int64)
		result["totalBytesCopied"] = copied + file.Size

		return result
	})

	tsk.Success()
}
