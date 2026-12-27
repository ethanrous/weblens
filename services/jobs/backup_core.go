// Package jobs implements background job tasks.
package jobs

import (
	"context"
	"errors"
	"time"

	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

func init() {
	startup.RegisterHook(func(ctx context.Context, cp config.Provider) error {
		if !cp.DoAutomaticBackup {
			return nil
		}

		go BackupD(context_mod.ToZ(ctx), cp.BackupInterval)

		return nil
	})
}

// BackupD runs the backup daemon that periodically backs up all connected core servers.
func BackupD(ctx context_mod.Z, interval time.Duration) {
	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msg("Failed to get local instance for backup service")

		return
	}

	if local.Role != tower_model.RoleBackup {
		return
	}

	for {
		remotes, err := tower_model.GetRemotes(ctx)
		if err != nil {
			return
		}

		for _, remote := range remotes {
			if remote.Role != tower_model.RoleCore {
				continue
			} else if remote.Address == "" {
				ctx.Log().Error().Stack().Err(wlerrors.Errorf("remote \"%s\" [%s] has no address", remote.Name, remote.TowerID)).Msgf("Skipping backup for remote \"%s\"", remote.Name)

				continue
			}

			_, err := BackupOne(ctx, remote)
			if err != nil {
				ctx.Log().Error().Stack().Err(err).Msg("")
			}
		}

		now := time.Now()
		sleepFor := now.Truncate(interval).Add(interval).Sub(now)

		select {
		case <-time.Tick(sleepFor):
		case <-ctx.Done():
			ctx.Log().Debug().Msg("BackupD exiting")

			return
		}
	}
}

// BackupOne initiates a backup task for a single core server.
func BackupOne(ctx context.Context, core tower_model.Instance) (*task.Task, error) {
	meta := job.BackupMeta{
		Core: core,
	}

	appCtx, ok := context_service.FromContext(ctx)
	if !ok {
		return nil, wlerrors.New("Failed to cast context to AppContext")
	}

	return appCtx.DispatchJob(job.BackupTask, meta, nil)
}

// DoBackup executes the backup task for a core server, downloading all changed data and metadata.
func DoBackup(tsk *task.Task) {
	meta := tsk.GetMeta().(job.BackupMeta)

	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("Failed to cast context to FilerContext"))

		return
	}

	if meta.Core.Role != tower_model.RoleCore || (meta.Core.GetReportedRole() != "" && meta.Core.GetReportedRole() != tower_model.RoleCore) {
		tsk.Fail(wlerrors.Errorf("Remote role is [%s -- %s], expected core", meta.Core.Role, meta.Core.GetReportedRole()))
	}

	tsk.Log().Info().Msgf("Starting backup of [%s] with address [%s]", meta.Core.Name, meta.Core.Address)

	notif := notify.NewTaskNotification(tsk, websocket_mod.BackupStartedEvent, task.Result{"coreID": meta.Core.TowerID})
	ctx.Notify(ctx, notif)

	tsk.SetResult(task.Result{
		"coreID": meta.Core.TowerID,
	})

	tsk.OnResult(
		func(r task.Result) {
			notif := notify.NewTaskNotification(
				tsk,
				websocket_mod.BackupProgressEvent,
				r,
			)
			ctx.Notify(ctx, notif)
		},
	)

	tsk.SetErrorCleanup(
		func(errTsk *task.Task) {
			err := errTsk.ReadError()
			notif := notify.NewTaskNotification(tsk, websocket_mod.BackupFailedEvent, task.Result{"coreID": meta.Core.TowerID, "error": err.Error()})
			ctx.Notify(errTsk.Ctx, notif)
		},
	)

	local, err := tower_model.GetLocal(tsk.Ctx)
	if err != nil {
		tsk.Fail(err)
	}

	if local.Role != tower_model.RoleBackup {
		tsk.Fail(tower_model.ErrTowerNotBackup)

		return
	}

	err = tower_service.BackUpDocuments(tsk.Ctx, meta.Core.TowerID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = backUpFiles(ctx, tsk, meta.Core)
	if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Success()
}

// backUpFiles copies the contents of a core that this server does not have, and reports the finished backup.
func backUpFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance) error {
	contents, err := history_model.GetBackupContents(ctx, core.TowerID)
	if err != nil {
		return err
	}

	stored, err := file_service.GetStoredContents(core.TowerID)
	if err != nil {
		return err
	}

	isMissing := func(c history_model.Content) bool {
		size, ok := stored[c.ID]

		return !ok || size < c.Size
	}

	err = copyContents(ctx, tsk, core, wlslices.Filter(contents, isMissing))
	if err != nil {
		return err
	}

	stored, err = file_service.GetStoredContents(core.TowerID)
	if err != nil {
		return err
	}

	lost := wlslices.Filter(contents, isMissing)
	if len(lost) != 0 {
		tsk.Log().Warn().Msgf("The core no longer has %d contents of its file history, one of them is [%s]", len(lost), lost[0].ID)
	}

	backupSize := int64(0)
	for _, size := range stored {
		backupSize += size
	}

	err = tower_model.SetLastBackup(ctx, core.TowerID, time.Now(), backupSize)
	if err != nil {
		return err
	}

	r := tsk.GetResult()
	r["backupSize"] = backupSize
	r["totalTime"] = tsk.ExeTime()
	r["complete"] = true

	notif := notify.NewTaskNotification(
		tsk,
		websocket_mod.BackupCompleteEvent,
		r,
	)
	ctx.Notify(ctx, notif)

	// The core is not subscribed to this task, so it gets the event directly
	err = ctx.ClientService.GetClientByTowerID(core.TowerID).Send(notif)
	if err != nil {
		tsk.Log().Warn().Stack().Err(err).Msg("Failed to tell the core that its backup is complete")
	}

	return nil
}

func totalSize(contents []history_model.Content) int64 {
	return wlslices.Reduce(contents, func(c history_model.Content, sum int64) int64 { return sum + c.Size }, 0)
}

// copyContents runs one copy task for each content and waits for all of them. One that fails does not stop the others.
func copyContents(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance, contents []history_model.Content) error {
	pool, err := ctx.TaskService.NewTaskPool(tsk)
	if err != nil {
		return err
	}

	tsk.SetResult(task.Result{"totalBytesToCopy": totalSize(contents), "totalBytesCopied": int64(0)})

	for _, content := range contents {
		_, err = ctx.DispatchJob(job.CopyFileFromCoreTask, job.BackupCoreFileMeta{Core: core, Content: content}, pool)
		if err != nil {
			return err
		}
	}

	pool.SignalAllQueued()
	pool.Wait()

	errs := wlslices.FilterMap(pool.GetTasks(), func(t *task.Task) (error, bool) { return t.ReadError(), t.ReadError() != nil })
	if len(errs) != 0 {
		return wlerrors.Errorf("%d contents were not copied, the first errors are: %w", len(errs), errors.Join(errs[:min(len(errs), 5)]...))
	}

	return nil
}
