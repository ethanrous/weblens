package jobs

import (
	"context"

	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

// maxMissingFiles is the number of paths in an event, because towers refuse large events.
const maxMissingFiles = 1000

// RestoreCore sends the backup of a core to a new tower, which becomes the core, and goes on with the backups of it.
func RestoreCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.RestoreCoreMeta)

	withEvents(tsk, meta.Core, func(ctx context_service.AppContext, core tower_model.Instance) error {
		connectTarget(ctx, tsk, meta.Target)
		// The new tower was not connected for the first event
		notifyBackup(ctx, core, notify.NewBackupStateNotification(tsk, false))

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

// connectTarget opens a websocket to the new tower until the task ends. It gets the events of the restore as the core does for a backup, and the restore also works without it.
func connectTarget(ctx context_service.AppContext, tsk *task.Task, target tower_model.Instance) {
	client, err := tower_service.Dial(ctx, target, "/api/v1/ws/restore")
	if err != nil {
		tsk.Log().Warn().Err(err).Msgf("The server at [%s] does not show the progress of its restore", target.Address)

		return
	}

	disconnect := func() { _ = ctx.ClientService.ClientDisconnect(context.WithoutCancel(ctx), client) }

	tsk.SetCleanup(func(t *task.Task) {
		ctx.ClientService.Flush(t.Ctx)
		disconnect()
	})

	go func() {
		defer disconnect()

		for err == nil {
			_, _, err = client.ReadOne()
		}
	}()
}
