package jobs

import (
	"io"

	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_service "github.com/ethanrous/weblens/services/file"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// CopyFileFromCore copies a content of a core to its restore folder on the backup, or from there to a new server. Content that is lost is not an error.
func CopyFileFromCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.BackupCoreFileMeta)

	var err error
	if meta.RestoreTo.Address != "" {
		err = tower_service.SendContent(tsk.Ctx, meta.Core, meta.RestoreTo, meta.Content.ID)
	} else {
		err = file_service.StoreContent(meta.Core.TowerID, meta.Content.ID, func(dest io.Writer) error {
			return tower_service.DownloadContentFromCore(tsk.Ctx, meta.Core, meta.Content.ID, dest)
		})
	}

	if wlerrors.Ignore(err, file_model.ErrFileNotFound) != nil {
		tsk.Fail(err)

		return
	}

	tsk.GetTaskPool().CreatedInTask().AtomicSetResult(func(result task.Result) task.Result {
		copied, _ := result["totalBytesCopied"].(int64)
		result["totalBytesCopied"] = copied + meta.Content.Size

		return result
	})

	tsk.Success()
}
