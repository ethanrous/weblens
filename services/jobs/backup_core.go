// Package jobs implements background job tasks.
package jobs

import (
	"context"
	"errors"
	"slices"
	"time"

	file_model "github.com/ethanrous/weblens/models/file"
	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/set"
	"github.com/ethanrous/weblens/modules/startup"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlstructs"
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

	// Check if the core is reachable
	_, err = tower_service.Ping(ctx, meta.Core)
	if err != nil {
		tsk.Fail(err)

		return
	}

	changes, err := tower_service.BackUpDocuments(tsk.Ctx, meta.Core.TowerID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = backUpFiles(ctx, tsk, meta.Core, changes)
	if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Success()
}

// backUpFiles brings the files on disk in line with the stored history of the core, and reports the finished backup.
func backUpFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance, changes wlstructs.BackupChanges) error {
	remoteDataDir, err := ctx.FileService.InitBackupDirectory(tsk.Ctx, core)
	if err != nil {
		return err
	}

	err = syncFiles(ctx, tsk, core, remoteDataDir, changes)
	if err != nil {
		return err
	}

	_, err = remoteDataDir.LoadStat()
	if err != nil {
		return err
	}

	err = tower_model.SetLastBackup(tsk.Ctx, core.TowerID, time.Now(), remoteDataDir.Size())
	if err != nil {
		return err
	}

	r := tsk.GetResult()
	r["backupSize"] = remoteDataDir.Size()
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

// syncFiles brings the backup on disk in line with the history of the core.
func syncFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance, coreFolder *file_model.WeblensFileImpl, changes wlstructs.BackupChanges) error {
	files, past, changed, errs, err := file_service.GetCoreFiles(ctx, core, coreFolder, changes)
	if err != nil {
		return err
	}

	for _, p := range past {
		err := file_service.RemoveFromBackup(ctx, p)
		if err != nil {
			errs = append(errs, err)
		}
	}

	toCopy := map[string][]history_model.FileState{}
	complete := make([]history_model.FileState, 0, len(files))

	for _, f := range files {
		if !f.Path.IsDir() && f.ContentID == "" && f.Size != 0 {
			tsk.Log().Warn().Msgf("File [%s] is not backed up, the core has no content ID for it", f.Path)

			continue
		}

		placed, err := file_service.PlaceBackup(ctx, f)
		if err != nil {
			errs = append(errs, err)
		} else if placed {
			complete = append(complete, f)
		} else {
			toCopy[f.ContentID] = append(toCopy[f.ContentID], f)
		}
	}

	onlyCopiesLeft := len(errs) == 0

	copyTasks, err := copyFiles(ctx, tsk, core, toCopy)
	if err != nil {
		return err
	}

	for _, copyTask := range copyTasks {
		err = copyTask.ReadError()
		if err != nil {
			errs = append(errs, err)
		}

		copied, _ := copyTask.GetResult()["copied"].([]history_model.FileState)
		complete = append(complete, copied...)
	}

	complete = slices.DeleteFunc(complete, func(f history_model.FileState) bool {
		isLost := !file_service.IsBackedUp(f)
		if isLost {
			errs = append(errs, wlerrors.Errorf("[%s] is not at its place on the backup", f.Path))
		}

		return isLost
	})

	err = file_service.RefreshBackupTree(ctx, coreFolder, changed, complete)
	if err != nil {
		errs = append(errs, err)
	} else if onlyCopiesLeft {
		file_service.SetMissingFiles(ctx, core, slices.DeleteFunc(files, set.New(complete...).Has))
	}

	// The next backup gets the same changes again if this one stops before here
	err = tower_model.SetBackupPosition(tsk.Ctx, core.TowerID, changes.Position)
	if err != nil {
		return err
	}

	if len(errs) == 0 {
		return nil
	}

	for _, err := range errs {
		tsk.Log().Error().Stack().Err(err).Msg("Backup is incomplete")
	}

	return wlerrors.Errorf("%d problems, the first ones are: %w", len(errs), errors.Join(errs[:min(len(errs), 5)]...))
}

// copyFiles runs one copy task for each content ID and waits for all of them.
func copyFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance, filesByContent map[string][]history_model.FileState) ([]*task.Task, error) {
	pool, err := ctx.TaskService.NewTaskPool(tsk)
	if err != nil {
		return nil, err
	}

	tsk.SetChildTaskPool(pool)

	totalBytes := int64(0)
	for _, files := range filesByContent {
		totalBytes += files[0].Size
	}

	tsk.SetResult(task.Result{"totalBytesToCopy": totalBytes, "totalBytesCopied": int64(0)})

	for _, files := range filesByContent {
		_, err = ctx.DispatchJob(job.CopyFileFromCoreTask, job.BackupCoreFileMeta{Core: core, Files: files}, pool)
		if err != nil {
			return nil, err
		}
	}

	pool.SignalAllQueued()
	pool.Wait()

	return pool.GetTasks(), nil
}
