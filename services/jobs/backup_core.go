// Package jobs implements background job tasks.
package jobs

import (
	"context"
	"errors"
	"sync"
	"time"

	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/notify"
	tower_service "github.com/ethanrous/weblens/services/tower"
)

func init() {
	startup.RegisterHook(func(ctx context.Context, cp config.Provider) error {
		local, err := tower_model.GetLocal(ctx)
		if err != nil || !cp.DoAutomaticBackup || local.Role != tower_model.RoleCore {
			return err
		}

		go BackupD(context_mod.ToZ(ctx), cp.BackupInterval)

		return nil
	})
}

// BackupD runs the backup daemon that periodically backs up all connected core servers.
func BackupD(ctx context_mod.Z, interval time.Duration) {
	for {
		remotes, err := tower_model.GetRemotes(ctx)
		if err != nil {
			return
		}

		for _, remote := range remotes {
			if !remote.IsCore() {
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
	withEvents(tsk, tsk.GetMeta().(job.BackupMeta).Core, func(ctx context_service.AppContext, core tower_model.Instance) error {
		err := tower_service.BackUpDocuments(ctx, core)
		if err != nil {
			return err
		}

		return backUpFiles(ctx, tsk, core)
	})

	tsk.Success()
}

// maxMissingFiles is the number of paths in an event, because servers refuse large events.
const maxMissingFiles = 1000

// RestoreCore sends the backup of a core to a new server, which becomes the core, and goes on with the backups of it.
func RestoreCore(tsk *task.Task) {
	meta := tsk.GetMeta().(job.RestoreCoreMeta)

	withEvents(tsk, meta.Core, func(ctx context_service.AppContext, core tower_model.Instance) error {
		missing, err := tower_service.SendBackup(ctx, core, meta.Target, func(contents []history_model.Content) error {
			return copyContents(ctx, tsk, job.BackupCoreFileMeta{Core: core, RestoreTo: meta.Target}, contents)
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

// taskEvents has the events of each task that copies the data of a core.
var taskEvents = map[string]struct{ progress, complete, failed websocket_mod.WsEvent }{
	job.BackupTask:      {websocket_mod.BackupProgressEvent, websocket_mod.BackupCompleteEvent, websocket_mod.BackupFailedEvent},
	job.RestoreCoreTask: {websocket_mod.RestoreProgressEvent, websocket_mod.RestoreCompleteEvent, websocket_mod.RestoreFailedEvent},
}

// withEvents runs a part of a task that copies the data of a core, and sends its progress and its result. An error ends the task.
func withEvents(tsk *task.Task, core tower_model.Instance, run func(ctx context_service.AppContext, core tower_model.Instance) error) {
	ctx, ok := context_service.FromContext(tsk.Ctx)
	if !ok {
		tsk.Fail(wlerrors.New("Failed to cast context to FilerContext"))

		return
	}

	core, err := tower_model.GetRemote(ctx, core.TowerID, tower_model.RoleCore)
	if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Log().Info().Msgf("Starting [%s] of [%s] with address [%s]", tsk.JobName(), core.Name, core.Address)

	tsk.SetResult(task.Result{
		"coreID": core.TowerID,
	})

	tsk.SetErrorCleanup(
		func(errTsk *task.Task) {
			errCtx, _ := context_service.FromContext(errTsk.Ctx)
			notifyBackup(errCtx, core, NewStateNotification(errTsk))
		},
	)

	stopProgress := sendProgress(ctx, tsk, core)
	defer stopProgress()

	err = run(ctx, core)
	if err != nil {
		tsk.Fail(err)

		return
	}

	stopProgress()
	notifyBackup(ctx, core, notify.NewTaskNotification(tsk, taskEvents[tsk.JobName()].complete, tsk.GetResults()))
}

// sendProgress sends the state of a backup at once and then every second. It sends nothing after stop returns.
func sendProgress(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance) (stop func()) {
	running, cancel := context.WithCancel(ctx)
	sender := sync.WaitGroup{}

	sender.Go(func() {
		for running.Err() == nil {
			notifyBackup(ctx, core, NewStateNotification(tsk))

			select {
			case <-running.Done():
			case <-time.After(time.Second):
			}
		}
	})

	return func() {
		cancel()
		sender.Wait()
	}
}

// NewStateNotification creates the websocket notification about a backup or a restore that runs or failed.
func NewStateNotification(tsk *task.Task) websocket_mod.WsResponseInfo {
	result := tsk.GetResults()

	err := tsk.ReadError()
	if err == nil {
		return notify.NewTaskNotification(tsk, taskEvents[tsk.JobName()].progress, result)
	}

	result["error"] = err.Error()

	return notify.NewTaskNotification(tsk, taskEvents[tsk.JobName()].failed, result)
}

// notifyBackup sends an event of a backup to the owner of this server, and to the core, which passes it on to its owner.
func notifyBackup(ctx context_service.AppContext, core tower_model.Instance, notif websocket_mod.WsResponseInfo) {
	NotifyOwner(ctx, notif)

	notif.BroadcastType, notif.SubscribeKey = websocket_mod.TowerSubscribe, core.TowerID
	ctx.Notify(ctx, notif)
}

// NotifyOwner sends an event of a backup to all web clients of the owner.
func NotifyOwner(ctx context_service.AppContext, notif websocket_mod.WsResponseInfo) {
	owner, err := user_model.GetServerOwner(ctx)
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msgf("Failed to send [%s] to the owner", notif.EventTag)

		return
	}

	notif.BroadcastType, notif.SubscribeKey = websocket_mod.UserSubscribe, owner.Username
	ctx.Notify(ctx, notif)
}

// backUpFiles copies the contents of a core that this server does not have, and stores the time and the size of the backup.
func backUpFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance) error {
	contents, err := history_model.GetBackupContents(ctx, core.TowerID)
	if err != nil {
		return err
	}

	stored, err := ctx.FileService.GetFileSizes(tower_service.ContentFolder(core.TowerID))
	if err != nil {
		return err
	}

	isMissing := func(c history_model.Content) bool {
		size, ok := stored[c.ID]

		return !ok || size < c.Size
	}

	err = copyContents(ctx, tsk, job.BackupCoreFileMeta{Core: core}, wlslices.Filter(contents, isMissing))
	if err != nil {
		return err
	}

	stored, err = ctx.FileService.GetFileSizes(tower_service.ContentFolder(core.TowerID))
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

	err = tower_model.SetLastBackup(ctx, core, time.Now(), backupSize)
	if err != nil {
		return err
	}

	tsk.SetResult(task.Result{"backupSize": backupSize})

	return nil
}

func totalSize(contents []history_model.Content) int64 {
	return wlslices.Reduce(contents, func(c history_model.Content, sum int64) int64 { return sum + c.Size }, 0)
}

// copyContents runs one copy task for each content and waits for all of them. One that fails does not stop the others.
func copyContents(ctx context_service.AppContext, tsk *task.Task, meta job.BackupCoreFileMeta, contents []history_model.Content) error {
	pool, err := ctx.TaskService.NewTaskPool(tsk)
	if err != nil {
		return err
	}

	tsk.SetResult(task.Result{"totalBytesToCopy": totalSize(contents), "totalBytesCopied": int64(0)})

	for _, meta.Content = range contents {
		_, err = ctx.DispatchJob(job.CopyFileFromCoreTask, meta, pool)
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
