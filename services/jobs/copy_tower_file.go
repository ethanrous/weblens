package jobs

import (
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/modules/wlerrors"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// CopyFileToTower copies a content of a core from its backup to a new tower. Content that the backup does not have is not an error.
func CopyFileToTower(tsk *task.Task) {
	meta := tsk.GetMeta().(job.RestoreCoreFileMeta)

	err := tower_service.SendContent(tsk.Ctx, meta.Core, meta.Target, meta.Content.ID)
	if wlerrors.Ignore(err, file_model.ErrFileNotFound) != nil {
		tsk.Fail(err)

		return
	}

	addCopiedBytes(tsk, meta.Content.Size)
	tsk.Success()
}
