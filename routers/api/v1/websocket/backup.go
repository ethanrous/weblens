package websocket

import (
	"slices"
	"time"

	client_model "github.com/ethanrous/weblens/models/client"
	"github.com/ethanrous/weblens/models/job"
	task_model "github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/notify"
)

// handleBackupEvent passes an event about a backup of this server on to the owner, and stores the time of a finished backup.
func handleBackupEvent(ctx context_service.RequestContext, msg websocket_mod.WsResponseInfo) error {
	switch msg.EventTag {
	case websocket_mod.BackupProgressEvent, websocket_mod.BackupFailedEvent:
	case websocket_mod.BackupCompleteEvent:
		err := recordBackup(ctx, msg)
		if err != nil {
			return err
		}
	default:
		return nil
	}

	ctx.ClientService.NotifyOwner(ctx, newPageEvent(ctx, msg))

	return nil
}

// newPageEvent returns an event of a backup tower with only the fields that the pages of this tower show.
func newPageEvent(ctx context_service.RequestContext, msg websocket_mod.WsResponseInfo) websocket_mod.WsResponseInfo {
	return websocket_mod.WsResponseInfo{
		EventTag: msg.EventTag,
		Content: websocket_mod.WsData{
			"backupServerID":   ctx.Remote.TowerID,
			"totalBytesCopied": msg.Content["totalBytesCopied"],
			"totalBytesToCopy": msg.Content["totalBytesToCopy"],
			"error":            msg.Content["error"],
		},
		// The clock of the backup server can be different
		TaskStartTime: time.Now().UnixMilli() - (msg.ConstructedTime - msg.TaskStartTime),
	}
}

// recordBackup stores the time of a finished backup on both the backup tower that made it and the local core.
func recordBackup(ctx context_service.RequestContext, msg websocket_mod.WsResponseInfo) error {
	backupSize, _ := msg.Content["backupSize"].(float64)

	local, err := tower_model.GetLocal(ctx)
	if err != nil {
		return err
	}

	for _, tower := range []tower_model.Instance{ctx.Remote, local} {
		err := tower_model.SetLastBackup(ctx, tower, time.Now(), int64(backupSize))
		if err != nil {
			return err
		}
	}

	return nil
}

// sendBackupStates sends the state of the backups and restores that this tower runs to a page of the owner.
func sendBackupStates(ctx context_service.RequestContext, c *client_model.WsClient) error {
	backupTasks := ctx.TaskService.GetTasksByJobName(job.BackupTask)
	backupTasks = append(backupTasks, ctx.TaskService.GetTasksByJobName(job.RestoreCoreTask)...)

	// The web client shows the last state that it gets of the restores of a core
	slices.SortFunc(backupTasks, func(a, b *task_model.Task) int { return a.GetStartTime().Compare(b.GetStartTime()) })

	for _, backupTask := range backupTasks {
		_, status := backupTask.Status()
		isComplete := status == task_model.TaskSuccess

		// Finished tasks stay in the task map. The owner sees the result of a complete backup in the list of towers.
		if isComplete && backupTask.JobName() == job.BackupTask || len(backupTask.GetResults()) == 0 {
			continue
		}

		err := c.Send(notify.NewBackupStateNotification(backupTask, isComplete))
		if err != nil {
			return err
		}
	}

	return nil
}
