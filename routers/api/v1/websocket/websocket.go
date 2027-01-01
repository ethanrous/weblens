package websocket

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"

	client_model "github.com/ethanrous/weblens/models/client"
	"github.com/ethanrous/weblens/models/job"
	media_model "github.com/ethanrous/weblens/models/media"
	share_model "github.com/ethanrous/weblens/models/share"
	task_model "github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	context_mod "github.com/ethanrous/weblens/modules/wlcontext"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/services/auth"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/jobs"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/ethanrous/weblens/services/reshape"
	tower_service "github.com/ethanrous/weblens/services/tower"
	gorilla "github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

// WsAuthorize represents the authorization message for websocket connections.
type WsAuthorize struct {
	Auth string `json:"auth"`
}

var upgrader = gorilla.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // Non-browser clients don't send Origin
		}

		originURL, err := url.Parse(origin)
		if err != nil {
			return false
		}

		// A page that was opened at the address of this server, also if there is a proxy
		if originURL.Host == r.Host {
			return true
		}

		proxyAddr := config.GetConfig().ProxyAddress
		if proxyAddr == "" {
			// No proxy configured - allow same-host origins.
			// Also allow localhost origins on any port for dev mode
			// where the frontend proxy runs on a different port.
			hostOnly := r.Host
			if h, _, err := net.SplitHostPort(r.Host); err == nil {
				hostOnly = h
			}

			originHost := originURL.Hostname()

			return originHost == hostOnly || isLoopback(originHost) && isLoopback(hostOnly)
		}

		proxyURL, err := url.Parse(proxyAddr)
		if err != nil {
			return false
		}

		return originURL.Scheme == proxyURL.Scheme && originURL.Host == proxyURL.Host
	},
}

// Connect upgrades an HTTP connection to a websocket connection.
func Connect(ctx context_service.RequestContext) {
	conn, err := upgrader.Upgrade(ctx.W, ctx.Req, nil)
	if err != nil {
		ctx.Log().Error().Err(err).Msg("Failed to upgrade connection to websocket")

		return
	}

	login := client_model.Login{Username: ctx.Requester.Username, CredentialID: ctx.CredentialID}

	// Towers authenticate with the token of the owner
	if ctx.Remote.TowerID != "" && ctx.Requester.IsOwner() {
		go wsMain(ctx, ctx.ClientService.RemoteConnect(ctx, conn, &ctx.Remote, login), onWebConnect, wsWebClientSwitchboard)

		return
	}

	client, err := ctx.ClientService.ClientConnect(ctx, conn, ctx.Requester, login)
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msg("Failed to connect client")

		return
	}

	go wsMain(ctx, client, onWebConnect, wsWebClientSwitchboard)
}

// ConnectRestore connects the backup tower that restores this one. Its events go to the setup pages.
func ConnectRestore(ctx context_service.RequestContext) {
	conn, err := upgrader.Upgrade(ctx.W, ctx.Req, nil)
	if err != nil {
		ctx.Log().Error().Err(err).Msg("Failed to upgrade connection to websocket")

		return
	}

	ctx.Remote = tower_model.Instance{TowerID: ctx.Header(tower_service.TowerIDHeader), Role: tower_model.RoleBackup}

	go wsMain(ctx, ctx.ClientService.RemoteConnect(ctx, conn, &ctx.Remote, client_model.Login{}), requireRestore, handleRestoreEvent)
}

// ConnectSetupPage connects the setup page of a tower that waits for a restore. It has no login, so its messages are ignored.
func ConnectSetupPage(ctx context_service.RequestContext) {
	conn, err := upgrader.Upgrade(ctx.W, ctx.Req, nil)
	if err != nil {
		ctx.Log().Error().Err(err).Msg("Failed to upgrade connection to websocket")

		return
	}

	client, err := ctx.ClientService.ClientConnect(ctx, conn, user_model.GetPublicUser(), client_model.Login{})
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msg("Failed to connect setup page")

		return
	}

	go wsMain(ctx, client, requireRestore, func(context_service.RequestContext, []byte, *client_model.WsClient) error { return nil })
}

// isLoopback returns true if the host is a loopback address (localhost, 127.0.0.1, ::1).
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// wsMain handles the messages of a client until the connection ends. An error of onConnect ends it at once.
func wsMain(
	ctx context_service.RequestContext,
	c *client_model.WsClient,
	onConnect func(ctx context_service.RequestContext, c *client_model.WsClient) error,
	onMessage func(ctx context_service.RequestContext, msgBuf []byte, c *client_model.WsClient) error,
) {
	defer wsRecover(ctx, c)
	defer ctx.ClientService.ClientDisconnect(ctx, c) //nolint:errcheck

	err := onConnect(ctx, c)
	if err != nil {
		ctx.Log().Err(err).Msg("Failed to handle web client connect")

		return
	}

	defer context.AfterFunc(ctx, func() {
		err := ctx.ClientService.ClientDisconnect(ctx, c)
		if err != nil {
			ctx.Log().Error().Stack().Err(err).Msg("Failed to disconnect websocket client")
		}
	})()

	for {
		_, buf, err := c.ReadOne()
		if err != nil {
			break
		}

		err = onMessage(ctx, buf, c)
		if err != nil {
			c.Error(err)
		}
	}
}

// getClientTask returns the task with the given ID if the client's user may access it, on their own or through the share.
func getClientTask(ctx context_service.RequestContext, c *client_model.WsClient, taskID string, share *share_model.FileShare) (*task_model.Task, error) {
	t := ctx.TaskService.GetTask(taskID)
	if t == nil || !auth.CanUserAccessTask(ctx, c.GetUser(), t, share) {
		return nil, wlerrors.Errorf("could not find task T[%s]", taskID)
	}

	return t, nil
}

func handleActionSubscribe(msg websocket_mod.WsResponseInfo, ctx context_service.RequestContext, c *client_model.WsClient) error {
	subscription := reshape.GetSubscribeInfo(msg)
	if subscription.SubscriptionID == "" {
		return wlerrors.Errorf("subscribe request missing subscription id")
	}

	var share *share_model.FileShare

	if shareID := share_model.IDFromString(subscription.ShareID); !shareID.IsZero() {
		var err error

		share, err = share_model.GetShareByID(ctx, shareID)
		if err != nil {
			return wlerrors.WithStack(err)
		}
	}

	switch subscription.Type {
	case websocket_mod.FolderSubscribe:
		{
			file, err := ctx.FileService.GetFileByID(ctx, subscription.SubscriptionID)
			if err != nil {
				return wlerrors.WithStack(err)
			}

			if _, err = auth.CanUserAccessFile(ctx, c.GetUser(), file, share, share_model.SharePermissionView); err != nil {
				return err
			}

			err = ctx.ClientService.SubscribeToFile(ctx, c, file)
			if err != nil {
				return wlerrors.WithStack(err)
			}

			fInfo, err := reshape.WeblensFileToFileInfo(ctx, file)
			if err != nil {
				return err
			}

			return c.Send(notify.NewFileNotification(ctx, fInfo, websocket_mod.FileUpdatedEvent)[0])
		}
	case websocket_mod.TaskSubscribe:
		key := subscription.SubscriptionID

		t, err := getClientTask(ctx, c, key, share)
		if err != nil {
			return err
		}

		ctx.Log().Debug().Msgf("Subscribing to task [%s]", key)

		err = ctx.ClientService.SubscribeToTask(ctx, c, t)
		if err != nil {
			return wlerrors.Errorf("could not subscribe to task T[%s]: %w", key, err)
		}

		// A task that already ended sends no more events.
		if _, status := t.Status(); status != task_model.TaskNoStatus {
			ctx.ClientService.Unsubscribe(c, websocket_mod.TaskSubscribe, key, time.Now())

			return c.Send(notify.NewTaskExitNotification(t))
		}
	default:
		return wlerrors.Errorf("unknown subscription type: %s", msg.BroadcastType)
	}

	return nil
}

func handleScanDirectory(ctx context_service.RequestContext, msg websocket_mod.WsResponseInfo, c *client_model.WsClient) error {
	scanInfo := reshape.GetScanInfo(msg)

	var share *share_model.FileShare

	if scanInfo.ShareID != "" {
		var err error

		share, err = share_model.GetShareByID(ctx, share_model.IDFromString(scanInfo.ShareID))
		if err != nil {
			return err
		}
	}

	folder, err := ctx.FileService.GetFileByID(ctx, scanInfo.FileID)
	if err != nil {
		ctx.Log().Error().Stack().Err(err).Msgf("Failed to get file by id: %s", scanInfo.FileID)

		return wlerrors.Errorf("could not find directory to scan: %w", err)
	}

	if _, err = auth.CanUserAccessFile(ctx, c.GetUser(), folder, share, share_model.SharePermissionEdit); err != nil {
		return err
	}

	var (
		jobName string
		meta    task_model.Metadata
	)

	switch {
	case folder.IsDir():
		jobName = job.ScanDirectoryTask
		meta = job.IndexMeta{File: folder, ForceReIndex: true}
	case media_model.ParseExtension(folder.GetPortablePath().Ext()).Displayable:
		jobName = job.IndexFileTask
		meta = job.IndexMeta{File: folder, ForceReIndex: true}
	case media_model.EmbedEligible(folder.GetPortablePath().Ext()):
		jobName = job.ExtractAndEmbedTask
		meta = job.ExtractAndEmbedMeta{File: folder, ForceReIndex: true}
	default:
		return wlerrors.New("file is not displayable or embed-eligible")
	}

	t, err := ctx.TaskService.DispatchJob(ctx, jobName, meta, nil)
	if err != nil {
		return err
	}

	err = ctx.ClientService.SubscribeToTask(ctx, c, t)
	if err != nil {
		return err
	}

	notif := notify.NewTaskNotification(t, websocket_mod.TaskCreatedEvent, jobs.GetScanResult(t))

	return c.Send(notif)
}

func wsWebClientSwitchboard(ctx context_service.RequestContext, msgBuf []byte, c *client_model.WsClient) error {
	defer wsRecover(ctx, c)

	var msg websocket_mod.WsResponseInfo

	err := json.Unmarshal(msgBuf, &msg)
	if err != nil {
		ctx.Log().Error().Msgf("Failed to unmarshal websocket message: %s", string(msgBuf))

		return wlerrors.WithStack(err)
	}

	c.Log().Trace().Func(func(e *zerolog.Event) {
		e.Interface("websocket_msg_content", msg).Msgf("Got [%s/%s] wsmsg from client", msg.Action, msg.BroadcastType)
	})

	switch msg.Action {
	case websocket_mod.ReportError:
		{
			c.Log().Error().Msgf("Web client reported error: %s", msg.Content)

			return nil
		}
	case websocket_mod.ActionSubscribe:
		{
			err = handleActionSubscribe(msg, ctx, c)
			if err != nil {
				return err
			}
		}

	case websocket_mod.ActionUnsubscribe:
		// Browsers only unsubscribe from folders
		ctx.ClientService.Unsubscribe(c, websocket_mod.FolderSubscribe, msg.SubscribeKey, time.Now())

	case websocket_mod.ScanDirectory:
		{
			err = handleScanDirectory(ctx, msg, c)
			if err != nil {
				return err
			}
		}

	case websocket_mod.CancelTask:
		{
			cancelInfo := reshape.GetCancelInfo(msg)

			task, err := getClientTask(ctx, c, cancelInfo.TaskID, nil)
			if err != nil {
				return err
			}

			// Queued before the cancel because a task may flush the queue and unsubscribe its clients as it exits.
			ctx.Notify(ctx, notify.NewTaskNotification(task, websocket_mod.TaskCanceledEvent, nil))

			task.Cancel()

			// A task that is canceled in the queue runs no cleanup
			ctx.ClientService.EndTask(ctx, task)
		}
	case websocket_mod.RefreshTower:
		{
			if !c.GetUser().IsAdmin() {
				return wlerrors.New("only an admin can refresh a tower")
			}

			ctx.ClientService.ReconnectCores()
		}

	case "":
		// Towers authenticate with the token of the owner
		if ctx.Remote.IsBackup() && ctx.Requester.IsOwner() {
			return handleBackupEvent(ctx, msg)
		}
	default:
		{
			c.Error(fmt.Errorf("unknown websocket request type: %s", string(msg.Action)))
		}
	}

	return nil
}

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

// handleRestoreEvent passes an event about the restore of this tower on to the setup pages.
func handleRestoreEvent(ctx context_service.RequestContext, msgBuf []byte, _ *client_model.WsClient) error {
	var msg websocket_mod.WsResponseInfo

	err := json.Unmarshal(msgBuf, &msg)
	if err != nil {
		return wlerrors.WithStack(err)
	}

	if msg.EventTag == websocket_mod.RestoreProgressEvent || msg.EventTag == websocket_mod.RestoreFailedEvent {
		notif := newPageEvent(ctx, msg)
		notif.BroadcastType, notif.SubscribeKey = websocket_mod.UserSubscribe, user_model.PublicUserName
		ctx.Notify(ctx, notif)
	}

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

func onWebConnect(ctx context_service.RequestContext, c *client_model.WsClient) error {
	// The access can end after the request authenticated, but before the client was registered.
	user, _, err := auth.Authenticate(ctx)
	if err != nil {
		return err
	} else if user == nil || user.UserPerms != ctx.Requester.UserPerms {
		return wlerrors.New("permissions changed during connect")
	}

	if !user.IsOwner() || c.GetInstance() != nil {
		return nil
	}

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

// requireRestore runs after the client is registered, because the end of a restore only disconnects those.
func requireRestore(ctx context_service.RequestContext, _ *client_model.WsClient) error {
	local, err := tower_model.GetLocal(ctx)
	if err == nil && local.Role != tower_model.RoleRestore {
		return wlerrors.New("this tower does not wait for a restore")
	}

	return err
}

func wsRecover(ctx context_mod.LoggerContext, c *client_model.WsClient) {
	e := recover()
	if e == nil {
		return
	}

	err, ok := e.(error)
	if !ok {
		err = wlerrors.Errorf("%v", e)
	}

	name := ""
	if u := c.GetUser(); u != nil {
		name = u.GetUsername()
	}

	ctx.Log().Error().Stack().Err(wlerrors.WithStack(err)).Msgf("Websocket connection for user %s panicked: %v", name, err)
}
