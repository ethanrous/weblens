# routers/api/v1/websocket

Both ends of the websocket. `websocket.go` has the connections of browsers and of backup servers, and the messages of browsers. `backup.go` has the events of a backup of this server. `core.go` has the connections to the cores that this server backs up. `restore.go` has the two connections of a tower that waits for a restore. `services/notify` keeps the clients and their subscriptions.

- Actions and events are declared in `modules/websocket/event.go`, and again in the frontend in `types/websocket.ts`. A new event also needs a case in `api/websocketHandlers.ts` there.
- The route only checks the login (`RequireSocketAccess`). Each message that names a file or a task checks the access itself, with the share from its `shareID`. Use `auth.CanUserAccessFile` and `getClientTask`.
- The messages of a client are handled in order, so a slow handler delays its next message.
- A client has at most one subscription to a file or a task. Subscribing again renews its time, which `EndTask` compares with the end of the task.
- Send events with `ctx.Notify` and the functions in `services/notify/caster.go`. They go to all subscribers. Use `c.Send` only to answer the client that asked.
- `Notify` only puts a message in a queue. Call `ClientService.Flush` before you unsubscribe clients from a task, or they miss its last events. One client that does not read can hold up the queue for 10 seconds, longer than `Flush` waits. `ClientService.EndTask` does not use the queue.
- A client can subscribe to a task that has already ended. It gets no more events, so it gets `NewTaskExitNotification` at once.
- `NewFileNotification` reaches the subscribers of the file and of its parent. Set `PreMoveParentID` to also reach those of the old folder.
- `ConnectToCores` opens the connections to the cores and runs once in each server. After a change of the cores, call `ClientService.ReconnectCores`. It ends all of these connections, and connects to the cores in the database.
- A handshake that was already on its way still arrives at the core, and is closed then. So a core can see several connections of a backup server for a short time, in any order. `services/notify` keeps all that are open, and uses the newest one.
- All web clients of the owner get the events of a backup, without a subscription (`ClientService.NotifyOwner`). The backup server also sends them to the core (`TowerSubscribe`), which passes on the fields that its own owner needs (`handleBackupEvent`).
- While a tower waits for a restore, nobody has a login. `RequireSocketAccess` lets in the backup tower with the code, and its setup pages without one. The messages of a setup page are ignored, and the end of the restore closes both kinds.
- A handler returns an error to send it to the client as an `error` event.
