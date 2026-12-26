// Package jobs implements background job tasks.
package jobs

import (
	"context"
	"errors"
	"slices"
	"time"

	token_model "github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	history_model "github.com/ethanrous/weblens/models/history"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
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
	"github.com/ethanrous/weblens/services/reshape"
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

	storedActions, err := history_model.GetActionsByTowerID(ctx, meta.Core.TowerID)
	if err != nil {
		tsk.Fail(err)

		return
	}

	backupResponse, err := getBackup(ctx, meta.Core, storedActions)
	if err != nil {
		tsk.Fail(err)

		return
	}

	err = applyBackup(ctx, tsk, meta, storedActions, backupResponse)
	if err != nil {
		tsk.Fail(err)

		return
	}

	tsk.Success()
}

// getBackup asks the core for its data, with only the file actions that are not stored yet.
func getBackup(ctx context_service.AppContext, core tower_model.Instance, storedActions []*history_model.FileAction) (*wlstructs.BackupInfo, error) {
	stored := set.New[history_model.FileActionKey]()
	since := time.UnixMilli(0)

	for _, a := range storedActions {
		stored.Add(a.Key())

		// An interrupted backup can have only some of the actions with the latest time, so the core is asked for all of them again
		if a.Timestamp.After(since) {
			since = a.Timestamp.Add(-time.Millisecond)
		}
	}

	getNew := func(since time.Time) (*wlstructs.BackupInfo, error) {
		backup, err := tower_service.GetBackup(ctx, core, since)
		if err != nil {
			return nil, err
		}

		backup.FileHistory = slices.DeleteFunc(backup.FileHistory, func(info wlstructs.FileActionInfo) bool {
			a := reshape.FileActionInfoToFileAction(info)

			return stored.Has(a.Key())
		})

		return backup, nil
	}

	backup, err := getNew(since)
	if err != nil || backup.ActionCount == 0 || stored.Len()+len(backup.FileHistory) == backup.ActionCount {
		return backup, err
	}

	// Actions have the start time of their event, so those of a long event can be older than the latest stored action
	return getNew(time.UnixMilli(0))
}

// applyBackup stores the new data from the core and brings the files on disk in line with it.
func applyBackup(ctx context_service.AppContext, tsk *task.Task, meta job.BackupMeta, actions []*history_model.FileAction, backupResponse *wlstructs.BackupInfo) error {
	ctx.Log().Trace().Msgf("Got %d users from core", len(backupResponse.Users))
	// Write new the users to db
	for _, userInfo := range backupResponse.Users {
		u := reshape.UserInfoArchiveToUser(userInfo)

		_, err := user_model.GetUserByUsername(tsk.Ctx, u.Username)
		if err == nil {
			continue
		}

		u.CreatedBy = meta.Core.TowerID

		err = user_model.SaveUser(tsk.Ctx, u)
		if err != nil {
			return err
		}
	}

	ctx.Log().Trace().Msgf("Got %d tokens from core", len(backupResponse.Tokens))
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

	ctx.Log().Trace().Msgf("Got %d towers from core", len(backupResponse.Instances))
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

	ctx.Log().Trace().Msgf("Got %d actions from core", len(backupResponse.FileHistory))

	newActions := make([]history_model.FileAction, 0, len(backupResponse.FileHistory))

	for _, info := range backupResponse.FileHistory {
		a := reshape.FileActionInfoToFileAction(info)
		a.TowerID = meta.Core.TowerID
		newActions = append(newActions, a)
	}

	// The core sends the newest action first. If this is interrupted, the next backup continues at the time of the last stored action, so the oldest ones go first
	slices.Reverse(newActions)

	err := history_model.SaveActions(tsk.Ctx, newActions)
	if err != nil {
		return err
	}

	for i := range newActions {
		actions = append(actions, &newActions[i])
	}

	remoteDataDir, err := ctx.FileService.InitBackupDirectory(tsk.Ctx, meta.Core)
	if err != nil {
		return err
	}

	err = syncFiles(ctx, tsk, meta.Core, remoteDataDir, actions)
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
	ctx.Notify(ctx, notif)

	// The core is not subscribed to this task, so it gets the event directly
	err = ctx.ClientService.GetClientByTowerID(meta.Core.TowerID).Send(notif)
	if err != nil {
		tsk.Log().Warn().Stack().Err(err).Msg("Failed to tell the core that its backup is complete")
	}

	return nil
}

// syncFiles brings the backup on disk in line with the history of the core.
func syncFiles(ctx context_service.AppContext, tsk *task.Task, core tower_model.Instance, coreFolder *file_model.WeblensFileImpl, actions []*history_model.FileAction) error {
	files, past, errs := getCoreFiles(ctx, core, actions)

	for _, p := range past {
		err := file_service.RemoveFromBackup(ctx, p)
		if err != nil {
			errs = append(errs, err)
		}
	}

	missing := map[string][]history_model.FileState{}
	complete := make([]history_model.FileState, 0, len(files))

	for _, f := range files {
		placed, err := file_service.PlaceBackup(ctx, f)
		if err != nil {
			errs = append(errs, err)
		} else if placed {
			complete = append(complete, f)
		} else {
			missing[f.ContentID] = append(missing[f.ContentID], f)
		}
	}

	copyTasks, err := copyFiles(ctx, tsk, core, missing)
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

	err = file_service.RefreshBackupTree(ctx, coreFolder, complete)
	if err != nil {
		errs = append(errs, err)
	}

	if len(errs) == 0 {
		return nil
	}

	for _, err := range errs {
		tsk.Log().Error().Stack().Err(err).Msg("Backup is incomplete")
	}

	return wlerrors.Errorf("%d problems, the first ones are: %w", len(errs), errors.Join(errs[:min(len(errs), 5)]...))
}

// getCoreFiles returns the files that the core has and the paths it no longer uses, with their places on the backup, and an error for each action it refuses.
func getCoreFiles(ctx context_service.AppContext, core tower_model.Instance, actions []*history_model.FileAction) ([]history_model.FileState, []history_model.PastPath, []error) {
	var refused []error

	actions = slices.DeleteFunc(actions, func(a *history_model.FileAction) bool {
		// The history of a core can also have cache files
		if a.GetOriginPath().RootName() != file_model.UsersTreeKey {
			return true
		}

		err := file_service.TranslateBackupAction(a, core)
		if err != nil {
			refused = append(refused, err)
		}

		return err != nil
	})

	files, past := history_model.GetFileState(actions)

	files = slices.DeleteFunc(files, func(f history_model.FileState) bool {
		isUnknown := !f.Path.IsDir() && f.ContentID == "" && f.Size != 0
		if isUnknown {
			ctx.Log().Warn().Msgf("File [%s] is not backed up, the core has no content ID for it", f.Path)
		}

		return isUnknown
	})

	return files, past, refused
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
