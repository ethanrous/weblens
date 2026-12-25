package jobs

import (
	"io"
	"os"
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
	"github.com/rs/zerolog"
)

// CopyFileFromCore downloads a file from a core server during a backup operation.
func CopyFileFromCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.BackupCoreFileMeta)

	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("Failed to cast context to FilerContext"))

		return
	}

	tsk.SetErrorCleanup(func(tsk *task.Task) {
		failNotif := notify.NewTaskNotification(tsk, websocket_mod.CopyFileFailedEvent, task.Result{"filename": meta.Filename, "coreID": meta.Core.TowerID})
		ctx.Notify(ctx, failNotif)
	})

	filename := meta.Filename
	if filename == "" {
		filename = meta.File.GetPortablePath().Filename()
	}

	if meta.File.GetContentID() == "" {
		tsk.Fail(wlerrors.WithStack(file_model.ErrNoContentID))

		return
	}

	ctx.Notify(ctx,
		notify.NewPoolNotification(
			tsk.GetTaskPool(),
			websocket_mod.CopyFileStartedEvent,
			task.Result{"filename": filename, "coreID": meta.Core.TowerID, "timestamp": time.Now().UnixMilli()},
		),
	)

	tsk.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Copying file from core [%s]", meta.File.GetPortablePath().Filename()) })

	restoreFile, err := file_service.EnsureBackupRestoreFile(ctx, meta.File.GetContentID(), meta.Core.TowerID, func(dest io.Writer) error {
		return tower_service.DownloadFileFromCore(ctx, meta.Core, meta.CoreFileID, dest)
	})
	if wlerrors.Is(err, file_model.ErrFileNotFound) {
		tsk.Log().Warn().Msgf("Skipping file [%s], it is in the history of the core but no longer on the core", meta.File.GetPortablePath())
		tsk.Success()

		return
	} else if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Log().Trace().Func(func(e *zerolog.Event) {
		e.Msgf("Copy file is linking %s -> %s", restoreFile.GetPortablePath().ToAbsolute(), meta.File.GetPortablePath().ToAbsolute())
	})

	err = file_service.DiscardBackup(ctx, meta.File.GetPortablePath())
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = os.Link(restoreFile.GetPortablePath().ToAbsolute(), meta.File.GetPortablePath().ToAbsolute())
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = ctx.FileService.AddFile(tsk.Ctx, meta.File)
	if err != nil {
		_ = os.Remove(meta.File.GetPortablePath().ToAbsolute())

		tsk.Fail(err)

		return
	}

	tsk.SetResult(task.Result{
		"bytesCopied": restoreFile.Size(),
	})
	tsk.Success()
}
