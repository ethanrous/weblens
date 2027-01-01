// Package notify provides websocket notification services for broadcasting events to connected clients.
package notify

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/task"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlstructs"
)

// Jobber is an interface representing a job or task with an ID and job name.
type Jobber interface {
	ID() string
	JobName() string
	GetStartTime() time.Time
}

// NewTaskNotification creates a websocket notification for a task event with the given result.
func NewTaskNotification(task Jobber, event websocket_mod.WsEvent, result task.Result) websocket_mod.WsResponseInfo {
	msg := websocket_mod.WsResponseInfo{
		EventTag:        event,
		SubscribeKey:    task.ID(),
		Content:         result.ToMap(),
		TaskType:        task.JobName(),
		TaskStartTime:   task.GetStartTime().UnixMilli(),
		BroadcastType:   websocket_mod.TaskSubscribe,
		ConstructedTime: time.Now().UnixMilli(),
	}

	return msg
}

var taskExitEvents = map[task.ExitStatus]websocket_mod.WsEvent{
	task.TaskSuccess:  websocket_mod.TaskCompleteEvent,
	task.TaskError:    websocket_mod.TaskFailedEvent,
	task.TaskCanceled: websocket_mod.TaskCanceledEvent,
}

// NewTaskExitNotification creates the websocket notification that tells how a finished task ended, with its results.
func NewTaskExitNotification(t *task.Task) websocket_mod.WsResponseInfo {
	_, status := t.Status()

	return NewTaskNotification(t, taskExitEvents[status], t.GetResults())
}

// backupEvents has the events of each task that copies the data of a core.
var backupEvents = map[string]struct{ progress, complete, failed websocket_mod.WsEvent }{
	job.BackupTask:      {websocket_mod.BackupProgressEvent, websocket_mod.BackupCompleteEvent, websocket_mod.BackupFailedEvent},
	job.RestoreCoreTask: {websocket_mod.RestoreProgressEvent, websocket_mod.RestoreCompleteEvent, websocket_mod.RestoreFailedEvent},
}

// NewBackupStateNotification creates the websocket notification about a backup or a restore that runs, failed or is complete, with its results.
func NewBackupStateNotification(t *task.Task, isComplete bool) websocket_mod.WsResponseInfo {
	event, result := backupEvents[t.JobName()].progress, t.GetResults()

	err := t.ReadError()
	if err != nil {
		event, result["error"] = backupEvents[t.JobName()].failed, err.Error()
	} else if isComplete {
		event = backupEvents[t.JobName()].complete
	}

	return NewTaskNotification(t, event, result)
}

// NewPoolNotification creates a websocket notification for a task pool event with the given result.
func NewPoolNotification(pool *task.Pool, event websocket_mod.WsEvent, result task.Result) websocket_mod.WsResponseInfo {
	if pool.IsGlobal() {
		wlog.GlobalLogger().Warn().Msg("Not pushing update on global pool")

		return websocket_mod.WsResponseInfo{}
	}

	parentTask := pool.CreatedInTask()

	msg := websocket_mod.WsResponseInfo{
		EventTag:        event,
		SubscribeKey:    parentTask.ID(),
		Content:         result.ToMap(),
		TaskType:        parentTask.JobName(),
		BroadcastType:   websocket_mod.TaskSubscribe,
		ConstructedTime: time.Now().UnixMilli(),
	}

	return msg
}

// NewSystemNotification creates a websocket notification for a system-wide event with the given data.
func NewSystemNotification(event websocket_mod.WsEvent, data websocket_mod.WsData) websocket_mod.WsResponseInfo {
	msg := websocket_mod.WsResponseInfo{
		SubscribeKey:    websocket_mod.SystemSubscriberKey,
		EventTag:        event,
		Content:         data,
		BroadcastType:   websocket_mod.SystemSubscribe,
		ConstructedTime: time.Now().UnixMilli(),
	}

	return msg
}

// NewFileNotification creates websocket notifications for a file event, including notifications for the file,
// its parent folder, and optionally a pre-move parent if the file was moved.
func NewFileNotification(
	ctx context.Context,
	fileInfo wlstructs.FileInfo,
	event websocket_mod.WsEvent,
	options ...FileNotificationOptions,
) []websocket_mod.WsResponseInfo {
	if fileInfo.ID == "" {
		err := wlerrors.Errorf("File ID is empty")
		wlog.FromContext(ctx).Error().Stack().Err(err).Msg("Failed to create new file notification")

		return []websocket_mod.WsResponseInfo{}
	}

	o := consolidateFileOptions(options...)

	notifs := []websocket_mod.WsResponseInfo{}

	addNotif := func(subscribeKey string, content websocket_mod.WsData) {
		notifs = append(notifs, websocket_mod.WsResponseInfo{
			EventTag:        event,
			SubscribeKey:    subscribeKey,
			Content:         content,
			BroadcastType:   websocket_mod.FolderSubscribe,
			ConstructedTime: time.Now().UnixMilli(),
		})
	}

	// Subscribers of the old folder may not have access to the new one. This comes first, so a client that sees both keeps the file.
	if o.PreMoveParentID != "" {
		addNotif(o.PreMoveParentID, websocket_mod.WsData{"fileInfo": wlstructs.FileInfo{ID: fileInfo.ID}})
	}

	content := websocket_mod.WsData{"fileInfo": fileInfo}
	if o.MediaInfo.ContentID != "" {
		content["mediaData"] = options[0].MediaInfo
	}

	addNotif(fileInfo.ID, content)

	if fileInfo.ParentID != "" {
		addNotif(fileInfo.ParentID, content)
	}

	return notifs
}
