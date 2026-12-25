// Package jobs implements background job tasks.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	token_model "github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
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
	"github.com/ethanrous/weblens/modules/wlfs"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/rs/zerolog"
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

	// Find most recent action timestamp
	latestTime := time.UnixMilli(0)

	latestAction, err := history_model.GetLatestActionByTowerID(ctx, meta.Core.TowerID)
	if err != nil && !db.IsNotFound(err) {
		tsk.Fail(err)
	} else if err == nil {
		latestTime = latestAction.Timestamp
	}

	tsk.Log().Trace().Msgf("Backup latest action was at [%s]", latestTime)

	backupResponse, err := tower_service.GetBackup(ctx, meta.Core, latestTime)
	if err != nil {
		tsk.Fail(err)

		return
	}

	ctx.Log().Debug().Func(func(e *zerolog.Event) {
		res, _ := json.Marshal(backupResponse)
		e.Msgf("Received backup response from core [%s]: %s",
			meta.Core.Name,
			res,
		)
	})

	tsk.SetTimeout(time.Now().Add(5 * time.Minute))

	err = db.WithTransaction(ctx, func(txCtx context.Context) error {
		appCtx, ok := context_service.FromContext(txCtx)
		if !ok {
			return wlerrors.New("Failed to cast context to AppContext")
		}

		appCtx.Log().Trace().Msgf("Got %d users from core", len(backupResponse.Users))
		// Write new the users to db
		for _, userInfo := range backupResponse.Users {
			u := reshape.UserInfoArchiveToUser(userInfo)

			_, err = user_model.GetUserByUsername(tsk.Ctx, u.Username)
			if err == nil {
				continue
			}

			u.CreatedBy = meta.Core.TowerID

			err = user_model.SaveUser(tsk.Ctx, u)
			if err != nil {
				return err
			}
		}

		appCtx.Log().Trace().Msgf("Got %d tokens from core", len(backupResponse.Tokens))
		// Write new keys to db
		for _, key := range backupResponse.Tokens {
			token, err := reshape.TokenInfoToToken(tsk.Ctx, key)
			if err != nil {
				return err
			}

			// Check if token already exists
			_, err = token_model.GetTokenByID(tsk.Ctx, token.ID)
			if err != nil {
				if wlerrors.Is(err, token_model.ErrTokenNotFound) {
					continue
				}

				return err
			}

			err = token_model.SaveToken(tsk.Ctx, token)
			if err != nil {
				return err
			}
		}

		appCtx.Log().Trace().Msgf("Got %d towers from core", len(backupResponse.Instances))
		// Write new towers to db
		for _, serverInfo := range backupResponse.Instances {
			// Check if we already have this tower
			_, err := tower_model.GetBackupTowerByID(tsk.Ctx, serverInfo.ID, meta.Core.TowerID)
			if err == nil {
				continue
			} else if !db.IsNotFound(err) {
				return err
			}

			instance := reshape.TowerInfoToTower(serverInfo)
			instance.CreatedBy = meta.Core.TowerID

			err = tower_model.SaveTower(tsk.Ctx, instance)
			if err != nil {
				return err
			}
		}

		appCtx.Log().Trace().Msgf("Got %d actions from core", len(backupResponse.FileHistory))

		actions := make([]history_model.FileAction, 0, len(backupResponse.FileHistory))

		for _, action := range backupResponse.FileHistory {
			newAction := reshape.FileActionInfoToFileAction(action)
			newAction.TowerID = meta.Core.TowerID
			actions = append(actions, newAction)
		}

		// Sort lifetimes so that files created or moved most recently are updated last.
		// This is to make sure parent directories are created before their children
		slices.SortFunc(actions, history_model.ActionSorter)

		remoteDataDir, err := appCtx.FileService.InitBackupDirectory(tsk.Ctx, meta.Core)
		if err != nil {
			return err
		}

		// Create a task pool to keep track of copy file tasks,
		// and set it as a child of the main backup task (this task)
		pool, err := appCtx.TaskService.NewTaskPool(true, tsk)
		if err != nil {
			return err
		}

		tsk.SetChildTaskPool(pool)

		var errs []error
		for _, a := range actions {
			errs = append(errs, handleFileAction(appCtx, a, meta.Core))
		}

		// The next backup does not get stored actions again, so they are stored after they are applied, and the oldest first
		err = history.SaveActions(tsk.Ctx, actions)
		if err != nil {
			return err
		}

		// The copy tasks run at the same time, so they cannot share the session of the transaction
		errs = append(errs, copyMissingFiles(ctx, meta.Core, tsk, pool))

		tsk.Log().Debug().Func(func(e *zerolog.Event) { e.Msgf("Waiting for %d copy file tasks", pool.Status().Total) })

		// Wait for all copy file tasks to finish
		pool.SignalAllQueued()
		pool.Wait(true, tsk)

		if len(pool.Errors()) != 0 {
			errs = append(errs, wlerrors.Errorf("%d of %d backup file copies have failed", len(pool.Errors()), pool.Status().Total))
		}

		err = errors.Join(errs...)
		if err != nil {
			return err
		}

		_, err = remoteDataDir.LoadStat()
		if err != nil {
			return err
		}

		err = tower_model.SetLastBackup(tsk.Ctx, meta.Core.TowerID, time.Now(), remoteDataDir.Size())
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
		appCtx.Notify(ctx, notif)

		// The core is not subscribed to this task, so it gets the event directly
		err = appCtx.ClientService.GetClientByTowerID(meta.Core.TowerID).Send(notif)
		if err != nil {
			tsk.Log().Warn().Stack().Err(err).Msg("Failed to tell the core that its backup is complete")
		}

		return nil
	})
	if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Success()
}

// handleFileAction repeats an action of the core on the files that are already on the backup.
func handleFileAction(ctx context_service.AppContext, a history_model.FileAction, core tower_model.Instance) error {
	originPath, err := file_service.TranslateBackupPath(ctx, a.GetOriginPath(), core)
	if err != nil {
		return err
	}

	backupFilePath, err := file_service.TranslateBackupPath(ctx, a.GetDestinationPath(), core)
	if err != nil {
		return err
	}

	ctx.Log().Trace().Msgf("Handling backup action [%s] for file [%s]", a.ActionType, backupFilePath)

	switch a.ActionType {
	case history_model.FileMove:
		return file_service.MoveBackup(ctx, originPath, backupFilePath)
	case history_model.FileDelete:
		return file_service.DiscardBackup(ctx, originPath)
	}

	if backupFilePath.IsDir() {
		_, err = file_service.EnsureBackupFolder(ctx, backupFilePath, a.FileID)
	}

	return err
}

// copyMissingFiles restores every file and folder that is in the stored history of the core, but not on the backup.
func copyMissingFiles(ctx context_service.AppContext, core tower_model.Instance, callingTask *task.Task, pool *task.Pool) error {
	lifetimes, err := history_model.GetLifetimes(ctx, history_model.GetLifetimesOptions{ActiveOnly: true, TowerID: core.TowerID})
	if err != nil {
		return err
	}

	actions := make([]history_model.FileAction, 0, len(lifetimes))

	for _, lt := range lifetimes {
		a := lt.Actions[len(lt.Actions)-1]
		a.ContentID = lt.Actions[0].ContentID
		actions = append(actions, a)
	}

	// Parent directories sort before their children
	slices.SortFunc(actions, func(a, b history_model.FileAction) int {
		return strings.Compare(a.GetDestinationPath().RelPath, b.GetDestinationPath().RelPath)
	})

	errs := make([]error, 0, len(actions))
	for _, a := range actions {
		errs = append(errs, copyIfMissing(ctx, a, core, callingTask, pool))
	}

	return errors.Join(errs...)
}

func copyIfMissing(ctx context_service.AppContext, a history_model.FileAction, core tower_model.Instance, callingTask *task.Task, pool *task.Pool) error {
	backupFilePath, err := file_service.TranslateBackupPath(ctx, a.GetDestinationPath(), core)
	if err != nil {
		return err
	}

	if backupFilePath.IsDir() {
		_, err = file_service.EnsureBackupFolder(ctx, backupFilePath, a.FileID)

		return err
	}

	if file_service.HasBackup(ctx, backupFilePath, a.Size, a.ContentID, core.TowerID) {
		return nil
	}

	return copyFileFromCore(ctx, a, backupFilePath, core, callingTask, pool)
}

func copyFileFromCore(ctx context_service.AppContext, a history_model.FileAction, backupFilePath wlfs.Filepath, core tower_model.Instance, callingTask *task.Task, pool *task.Pool) error {
	// If the action has no contentID, it means the file was created but has no content
	if a.ContentID == "" {
		ctx.Log().Trace().Msgf("File %s has no contentID", a.GetRelevantPath())

		return nil
	}

	parent, err := file_service.EnsureBackupFolder(ctx, backupFilePath.Dir(), "")
	if err != nil {
		return err
	}

	file := file_model.NewWeblensFile(file_model.NewFileOptions{Path: backupFilePath, FileID: a.FileID, ContentID: a.ContentID})

	err = file.SetParent(parent)
	if err != nil {
		return err
	}

	ctx.Log().Trace().Func(func(e *zerolog.Event) { e.Msgf("Queuing copy file task for %s", backupFilePath) })

	// Spawn subtask to copy the file from the core server
	copyFileMeta := job.BackupCoreFileMeta{
		File:       file,
		Core:       core,
		CoreFileID: a.FileID,
		Filename:   file.GetPortablePath().Filename(),
	}

	// Launch the copy file task in the provided pool to copy the file from the core server
	tsk, err := ctx.DispatchJob(job.CopyFileFromCoreTask, copyFileMeta, pool)
	if err != nil {
		return err
	}

	callingTask.AtomicSetResult(func(currentResult task.Result) task.Result {
		currentBytesToCopyI, ok := currentResult["totalBytesToCopy"]

		var currentBytesToCopy int64
		if !ok {
			currentBytesToCopy = 0
		} else {
			currentBytesToCopy = currentBytesToCopyI.(int64)
		}

		currentResult["totalBytesToCopy"] = currentBytesToCopy + a.Size

		return currentResult
	})

	tsk.SetCleanup(func(tsk *task.Task) {
		// Zero if the copy failed
		bytesCopied, _ := tsk.GetResult()["bytesCopied"].(int64)

		// Extend the timeout of the main backup task every time a file copy finishes to make sure it doesn't timeout while waiting for large files to copy
		callingTask.SetTimeout(time.Now().Add(time.Minute))

		callingTask.AtomicSetResult(func(currentResult task.Result) task.Result {
			currentBytesCopiedI, ok := currentResult["totalBytesCopied"]

			var currentBytesCopied int64
			if !ok {
				currentBytesCopied = 0
			} else {
				currentBytesCopied = currentBytesCopiedI.(int64)
			}

			currentResult["totalBytesCopied"] = currentBytesCopied + bytesCopied

			return currentResult
		})
	})

	return nil
}
