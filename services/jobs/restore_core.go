package jobs

import (
	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// maxMissingFiles is the number of paths in an event, because towers refuse large events.
const maxMissingFiles = 1000

// RestoreCore sends the backup of a core to a new tower, which becomes the core, and goes on with the backups of it.
func RestoreCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.RestoreCoreMeta)

	withEvents(tsk, meta.Core, func(ctx context_service.AppContext, core tower_model.Instance) error {
		missing, err := tower_service.SendBackup(ctx, core, meta.Target, func(contents []history_model.Content) error {
			return copyContents(ctx, tsk, contents, func(c history_model.Content) task.Metadata {
				return job.RestoreCoreFileMeta{Core: core, Target: meta.Target, Content: c}
			})
		})
		if err != nil {
			return err
		}

		tsk.SetResult(task.Result{"missingFiles": missing[:min(len(missing), maxMissingFiles)]})

		_, err = tower_service.AddCore(ctx, meta.Target.Address, core.OutgoingKey)

		return err
	})

	_, err := BackupOne(tsk.Ctx, meta.Core)
	tsk.ReqNoErr(err)
	tsk.Success()
}
