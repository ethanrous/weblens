package notify

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	client_model "github.com/ethanrous/weblens/models/client"
	websocket_model "github.com/ethanrous/weblens/models/client"
	"github.com/ethanrous/weblens/models/task"
	tower_model "github.com/ethanrous/weblens/models/tower"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	slices_mod "github.com/ethanrous/weblens/modules/wlslices"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

const notificationChanCapacity = 1000

// ClientManager manages websocket client connections and their subscriptions to various resources.
type ClientManager struct {
	webClientMap    map[string]*websocket_model.WsClient
	remoteClientMap map[string]*websocket_model.WsClient
	clientMu        sync.RWMutex

	// Key: remote tower ID, value: channel to skip waiting and attempt immediate update
	remoteUpdateNotifyMap map[string]chan struct{}
	remoteUpdateMu        sync.RWMutex

	cores   map[string]*websocket_model.WsClient
	coresMu sync.RWMutex

	// subs holds when each client subscribed to a file or a task
	subs   map[websocket_mod.Subscription]map[*websocket_model.WsClient]time.Time
	subsMu sync.Mutex

	notificationChan chan websocket_mod.WsResponseInfo

	ctx context.Context
}

// NewClientManager creates and initializes a new ClientManager with a background notification worker.
func NewClientManager(ctx context.Context) *ClientManager {
	cm := &ClientManager{
		webClientMap:          map[string]*websocket_model.WsClient{},
		remoteClientMap:       map[string]*websocket_model.WsClient{},
		cores:                 map[string]*websocket_model.WsClient{},
		remoteUpdateNotifyMap: map[string]chan struct{}{},

		subs: map[websocket_mod.Subscription]map[*websocket_model.WsClient]time.Time{},

		notificationChan: make(chan websocket_mod.WsResponseInfo, notificationChanCapacity),

		ctx: ctx,
	}

	go cm.notificationWorker(ctx)

	return cm
}

// ClientConnect establishes a new websocket connection for a user and registers the client with the manager.
func (cm *ClientManager) ClientConnect(ctx context.Context, conn *websocket.Conn, user *user_model.User, login client_model.Login) (*websocket_model.WsClient, error) {
	if user == nil {
		return nil, wlerrors.New("user is nil")
	}

	newClient := websocket_model.NewClient(ctx, conn, user)
	newClient.Login = login

	cm.clientMu.Lock()
	cm.webClientMap[newClient.GetClientID()] = newClient
	cm.clientMu.Unlock()

	wlog.FromContext(ctx).Debug().Msgf("Client [%s] connected", user.Username)

	return newClient, nil
}

// RemoteConnect establishes a websocket connection for a remote instance and notifies all clients of the connection.
func (cm *ClientManager) RemoteConnect(ctx context.Context, conn *websocket.Conn, remote *tower_model.Instance, login client_model.Login) *websocket_model.WsClient {
	newClient := websocket_model.NewClient(ctx, conn, remote)
	newClient.Login = login

	cm.clientMu.Lock()
	cm.remoteClientMap[remote.TowerID] = newClient
	cm.clientMu.Unlock()

	notif := NewSystemNotification(websocket_mod.RemoteConnectionChangedEvent, websocket_mod.WsData{"towerID": remote.TowerID, "online": true})
	cm.Notify(ctx, notif)

	return newClient
}

// ClientDisconnect removes a client from all subscriptions and disconnects them from the manager.
func (cm *ClientManager) ClientDisconnect(ctx context.Context, c *websocket_model.WsClient) error {
	if !c.Active.CompareAndSwap(true, false) {
		wlog.FromContext(ctx).Warn().Msgf("Client [%s] is already disconnected", c.GetClientID())

		return nil
	}

	// This comes first, because it ends a stalled write, which can block the queue of notifications.
	closeErr := c.Disconnect()

	cm.subsMu.Lock()
	maps.DeleteFunc(cm.subs, func(_ websocket_mod.Subscription, clients map[*websocket_model.WsClient]time.Time) bool {
		delete(clients, c)

		return len(clients) == 0
	})
	cm.subsMu.Unlock()

	err := cm.removeClient(ctx, c)
	if err != nil {
		return wlerrors.Errorf("failed to remove client [%s]: %w", c.GetClientID(), err)
	}

	return closeErr
}

// DisconnectUser disconnects every client that authenticated as the given user.
func (cm *ClientManager) DisconnectUser(ctx context.Context, username string) {
	cm.disconnectLogins(ctx, func(l client_model.Login) bool { return l.Username == username })
}

// DisconnectCredential disconnects every client that authenticated with the given session or API key.
func (cm *ClientManager) DisconnectCredential(ctx context.Context, credentialID string) {
	cm.disconnectLogins(ctx, func(l client_model.Login) bool { return l.CredentialID == credentialID })
}

// DisconnectAll disconnects all connected clients from the manager.
func (cm *ClientManager) DisconnectAll(ctx context.Context) error {
	for _, c := range cm.GetAllClients() {
		_ = cm.ClientDisconnect(ctx, c)
	}

	return nil
}

// Notify queues one or more websocket messages to be sent to clients by the notification worker.
func (cm *ClientManager) Notify(ctx context.Context, msg ...websocket_mod.WsResponseInfo) {
	for _, m := range msg {
		// If the manager has already stopped or the caller's context is done, don't
		// queue into a worker that will never process the message; drop it and
		// unblock any waiter deterministically.
		if cm.ctx.Err() != nil || ctx.Err() != nil {
			wlog.FromContext(ctx).Warn().Msgf("Context done, dropping websocket message: %s", m.EventTag)

			if m.Sent != nil {
				close(m.Sent)
			}

			continue
		}

		select {
		case cm.notificationChan <- m:
		case <-ctx.Done():
			wlog.FromContext(ctx).Error().Stack().Err(wlerrors.WithStack(ctx.Err())).Msgf("Context done, not sending websocket message: %s", m.EventTag)

			// Unblock any caller waiting on delivery; the message was dropped.
			if m.Sent != nil {
				close(m.Sent)
			}

			continue
		case <-cm.ctx.Done():
			wlog.FromContext(ctx).Warn().Msgf("Client manager stopped, dropping websocket message: %s", m.EventTag)

			if m.Sent != nil {
				close(m.Sent)
			}

			continue
		}
	}
}

// Flush loads a no-op message into the notification channel as a sort of "tracer round", and then waits for the notification worker to process it.
// This is useful to ensure that all pending notifications are sent before a task forces all clients to unsubscribe, etc.
func (cm *ClientManager) Flush(ctx context.Context) {
	if ctx.Err() != nil {
		wlog.FromContext(ctx).Error().Stack().Err(wlerrors.WithStack(ctx.Err())).Msg("Context is done, not flushing notifications")

		return
	}

	done := make(chan struct{})

	select {
	case cm.notificationChan <- websocket_mod.WsResponseInfo{EventTag: websocket_mod.FlushEvent, Sent: done}:
	case <-ctx.Done():
		wlog.FromContext(ctx).Error().Stack().Err(wlerrors.WithStack(ctx.Err())).Msg("Context done, not flushing notifications")

		return
	case <-cm.ctx.Done():
		wlog.FromContext(ctx).Warn().Msg("Client manager stopped, not flushing notifications")

		return
	}

	select {
	case <-done:
		wlog.FromContext(ctx).Trace().Msg("Flushed notifications")
	case <-time.After(5 * time.Second):
		wlog.FromContext(ctx).Warn().Msg("Flush timed out")
	}
}

// GetClientByUsername returns the websocket client for the specified username, or nil if not found.
func (cm *ClientManager) GetClientByUsername(username string) *websocket_model.WsClient {
	cm.clientMu.RLock()
	defer cm.clientMu.RUnlock()

	// FIXME: This is O(n) and should be better
	for _, c := range cm.webClientMap {
		if c.GetUser().GetUsername() == username {
			return c
		}
	}

	return nil
}

// GetClientByTowerID returns the websocket client for the specified tower ID, or nil if not found.
func (cm *ClientManager) GetClientByTowerID(towerID string) *websocket_model.WsClient {
	cm.clientMu.RLock()
	defer cm.clientMu.RUnlock()

	return cm.remoteClientMap[towerID]
}

// GetCoreByTowerID returns the core websocket client for the specified tower ID, or nil if not found.
func (cm *ClientManager) GetCoreByTowerID(towerID string) *websocket_model.WsClient {
	cm.coresMu.RLock()
	defer cm.coresMu.RUnlock()

	return cm.cores[towerID]
}

// GetAllClients returns a slice of all connected web and remote clients.
func (cm *ClientManager) GetAllClients() []*websocket_model.WsClient {
	cm.clientMu.RLock()
	defer cm.clientMu.RUnlock()

	return append(slices.Collect(maps.Values(cm.webClientMap)), slices.Collect(maps.Values(cm.remoteClientMap))...)
}

// GetConnectedAdmins returns a slice of all connected clients that have admin privileges.
func (cm *ClientManager) GetConnectedAdmins() []*websocket_model.WsClient {
	clients := cm.GetAllClients()
	admins := slices_mod.Filter(
		clients, func(c *websocket_model.WsClient) bool {
			return c.GetUser().IsAdmin()
		},
	)

	return admins
}

// GetSubscribers returns a copy of the list of clients subscribed to the specified subscription type and key.
func (cm *ClientManager) GetSubscribers(ctx context.Context, st websocket_mod.SubscriptionType, key string) (clients []*websocket_model.WsClient) {
	switch st {
	case websocket_mod.FolderSubscribe, websocket_mod.TaskSubscribe:
		{
			cm.subsMu.Lock()
			clients = slices.Collect(maps.Keys(cm.subs[websocket_mod.Subscription{Type: st, SubscriptionID: key}]))
			cm.subsMu.Unlock()
		}
	case websocket_mod.UserSubscribe:
		{
			cm.clientMu.Lock()
			allClients := slices.Collect(maps.Values(cm.webClientMap))
			cm.clientMu.Unlock()

			clients = slices_mod.Filter(
				allClients, func(c *websocket_model.WsClient) bool {
					return c.GetUser().GetUsername() == key
				},
			)
		}
	default:
		err := wlerrors.Errorf("Unknown subscriber type: [%s]", st)
		wlog.FromContext(ctx).Error().Stack().Err(err).Msgf("Failed to get subscribers for key [%s]", key)
	}

	return clients
}

// SubscribeToFile subscribes a client to receive notifications for changes to a specific file.
func (cm *ClientManager) SubscribeToFile(ctx context.Context, c *client_model.WsClient, file IDer) error {
	if file == nil {
		return wlerrors.New("file is nil")
	}

	if c == nil {
		return wlerrors.New("client is nil")
	}

	sub := websocket_mod.Subscription{Type: websocket_mod.FolderSubscribe, SubscriptionID: file.ID()}
	cm.addSubscription(ctx, sub, c)

	return nil
}

// SubscribeToTask subscribes a client to receive notifications for a specific task.
func (cm *ClientManager) SubscribeToTask(ctx context.Context, c *client_model.WsClient, task IDer) error {
	if task == nil {
		return wlerrors.New("task is nil")
	}

	if c == nil {
		return wlerrors.New("client is nil")
	}

	sub := websocket_mod.Subscription{Type: websocket_mod.TaskSubscribe, SubscriptionID: task.ID()}

	cm.addSubscription(ctx, sub, c)

	// notif := NewTaskNotification(task, websocket_mod.TaskCreatedEvent, task.GetMeta().FormatToResult())

	// err := c.Send(notif)
	// if err != nil {
	// 	return err
	// }

	return nil
}

// Unsubscribe ends a client's subscription if it started before the given time, and returns whether it did.
func (cm *ClientManager) Unsubscribe(client *websocket_model.WsClient, st websocket_mod.SubscriptionType, key string, before time.Time) bool {
	cm.subsMu.Lock()
	defer cm.subsMu.Unlock()

	clients := cm.subs[websocket_mod.Subscription{Type: st, SubscriptionID: key}]

	when, ok := clients[client]
	if !ok || !when.Before(before) {
		return false
	}

	delete(clients, client)

	return true
}

// FolderSubToTask subscribes all clients watching a folder to a task associated with that folder.
func (cm *ClientManager) FolderSubToTask(ctx context.Context, folderID string, task IDer) {
	subs := cm.GetSubscribers(ctx, websocket_mod.FolderSubscribe, folderID)

	for _, s := range subs {
		err := cm.SubscribeToTask(ctx, s, task)
		if err != nil {
			wlog.FromContext(ctx).Error().Stack().Err(err).Msg("")
		}
	}
}

// UnsubscribeAllByID unsubscribes all clients from a subscription, by its ID. Useful to unsub all from a task when it completes or is canceled, for example.
func (cm *ClientManager) UnsubscribeAllByID(subID string, subscriptionType websocket_mod.SubscriptionType) {
	cm.subsMu.Lock()
	defer cm.subsMu.Unlock()

	delete(cm.subs, websocket_mod.Subscription{Type: subscriptionType, SubscriptionID: subID})
}

// EndTask tells the followers of an ended task how it ended, and ends their subscriptions. Newer subscriptions belong to the next task with the same ID.
func (cm *ClientManager) EndTask(ctx context.Context, t *task.Task) {
	for _, c := range cm.GetSubscribers(ctx, websocket_mod.TaskSubscribe, t.ID()) {
		if !cm.Unsubscribe(c, websocket_mod.TaskSubscribe, t.ID(), t.GetFinishTime()) {
			continue
		}

		// The queue of Notify can be held up by one slow client.
		err := c.Send(NewTaskExitNotification(t))
		if err != nil {
			wlog.FromContext(ctx).Error().Stack().Err(err).Msgf("Failed to send the end of task [%s]", t.ID())
		}
	}
}

// Send broadcasts a websocket message to all clients subscribed to the message's subscription key.
func (cm *ClientManager) Send(ctx context.Context, msg websocket_mod.WsResponseInfo) {
	defer wsRecover(ctx)

	if msg.SubscribeKey == "" {
		wlog.FromContext(ctx).Error().Stack().Err(wlerrors.New("trying to broadcast on empty key")).Msg("Failed to send websocket message")

		return
	}

	var clients []*websocket_model.WsClient

	if msg.BroadcastType == websocket_mod.SystemSubscribe {
		clients = cm.GetAllClients()
	} else {
		clients = cm.GetSubscribers(ctx, msg.BroadcastType, msg.SubscribeKey)
	}

	if len(clients) != 0 {
		wlog.FromContext(ctx).Trace().Str("websocket_event", string(msg.EventTag)).Msgf("Sending [%s] websocket message to %d client(s)", msg.EventTag, len(clients))

		for _, c := range clients {
			err := c.Send(msg)
			if err != nil {
				wlog.FromContext(ctx).Error().Stack().Err(err).Msg("")
			}
		}
	} else {
		wlog.FromContext(ctx).Trace().Func(func(e *zerolog.Event) {
			e.Msgf("No subscribers to [%s]. Trying to send [%s]", msg.SubscribeKey, msg.EventTag)
		})

		return
	}
}

// ListenForTowerUpdate returns a notification channel for the specified tower to signal when an immediate update is needed.
func (cm *ClientManager) ListenForTowerUpdate(tower tower_model.Instance) (notifyChan chan struct{}) {
	cm.remoteUpdateMu.Lock()
	defer cm.remoteUpdateMu.Unlock()

	var ok bool
	if notifyChan, ok = cm.remoteUpdateNotifyMap[tower.TowerID]; !ok {
		notifyChan = make(chan struct{})
		cm.remoteUpdateNotifyMap[tower.TowerID] = notifyChan
	}

	return
}

// PushTowerUpdate signals to the specified tower's update listener that an immediate update is needed.
func (cm *ClientManager) PushTowerUpdate(tower tower_model.Instance) bool {
	cm.remoteUpdateMu.Lock()
	defer cm.remoteUpdateMu.Unlock()

	var ok bool

	var notifyChan chan struct{}

	if notifyChan, ok = cm.remoteUpdateNotifyMap[tower.TowerID]; !ok {
		notifyChan = make(chan struct{})
		cm.remoteUpdateNotifyMap[tower.TowerID] = notifyChan
	}

	select {
	case notifyChan <- struct{}{}:
		return true
	default:
		wlog.GlobalLogger().Trace().Msgf("Update notify channel for tower [%s] is full, skipping push", tower.TowerID)

		return false
	}
}

// addSubscription subscribes a client, or renews the time of its subscription.
func (cm *ClientManager) addSubscription(ctx context.Context, sub websocket_mod.Subscription, client *websocket_model.WsClient) {
	cm.subsMu.Lock()
	defer cm.subsMu.Unlock()

	if !client.Active.Load() {
		wlog.FromContext(ctx).Debug().Msgf("Skipping subscription [%s] for inactive client [%s]", sub.SubscriptionID, client.GetClientID())

		return
	}

	if cm.subs[sub] == nil {
		cm.subs[sub] = map[*websocket_model.WsClient]time.Time{}
	}

	cm.subs[sub][client] = time.Now()

	wlog.FromContext(ctx).Trace().Msgf("Added %s [%s] for client [%s]", sub.Type, sub.SubscriptionID, client.GetClientID())
}

func (cm *ClientManager) disconnectLogins(ctx context.Context, match func(client_model.Login) bool) {
	for _, c := range cm.GetAllClients() {
		if match(c.Login) {
			_ = cm.ClientDisconnect(ctx, c)
		}
	}
}

func (cm *ClientManager) removeClient(ctx context.Context, client *websocket_model.WsClient) error {
	if client.GetUser() != nil {
		cm.clientMu.Lock()
		delete(cm.webClientMap, client.GetClientID())
		cm.clientMu.Unlock()

		wlog.FromContext(ctx).Debug().Msgf("Client [%s] disconnected", client.GetUser().GetUsername())
	} else if remote := client.GetInstance(); remote != nil {
		cm.clientMu.Lock()
		// A tower that reconnected already has a newer client
		isCurrent := cm.remoteClientMap[remote.TowerID] == client
		if isCurrent {
			delete(cm.remoteClientMap, remote.TowerID)
		}
		cm.clientMu.Unlock()

		if !isCurrent {
			return nil
		}

		notif := NewSystemNotification(websocket_mod.RemoteConnectionChangedEvent, websocket_mod.WsData{"towerID": remote.TowerID, "online": false})

		cm.Notify(ctx, notif)
	} else {
		return wlerrors.New("client is not a remote or a user")
	}

	return nil
}

func (cm *ClientManager) notificationWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			wlog.FromContext(ctx).Debug().Msg("Notification worker stopped")

			// Drain queued messages, unblocking any caller waiting on delivery.
			for {
				select {
				case msg := <-cm.notificationChan:
					if msg.Sent != nil {
						close(msg.Sent)
					}
				default:
					return
				}
			}
		case msg := <-cm.notificationChan:
			if msg.EventTag == "" {
				wlog.FromContext(ctx).Error().Msg("Received empty event tag in notification worker")

				continue
			} else if msg.EventTag == websocket_mod.FlushEvent {
				wlog.FromContext(ctx).Trace().Msg("Received flush event, closing sent channel")
			} else {
				cm.Send(ctx, msg)
			}

			if msg.Sent != nil {
				close(msg.Sent)
			}
		}
	}
}

func wsRecover(ctx context.Context) {
	e := recover()
	if e == nil {
		return
	}

	err, ok := e.(error)
	if !ok {
		err = wlerrors.Errorf("%v", e)
	}

	wlog.FromContext(ctx).Error().Stack().Err(err).Msg("Websocket send panicked")
}

// IDer is an interface for types that have an ID method returning a string.
type IDer interface {
	ID() string
}
