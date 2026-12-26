# routers/api/v1/websocket

Both ends of the websocket. `websocket.go` handles messages from browsers and from the backups of this server. `core.go` is the connection from a backup to its core. `services/notify` keeps the clients and their subscriptions.

- Actions and events are declared in `modules/websocket/event.go`, and again in the frontend in `types/websocket.ts`. A new event also needs a case in `api/websocketHandlers.ts` there.
- The route only checks the login. Each message that names a file or a task checks the access itself, with the share from its `shareID`. Use `auth.CanUserAccessFile` and `getClientTask`.
- Each message runs in its own goroutine, so two messages of a client can overtake each other. Folder subscriptions compare the `SentTime` of the messages. Task subscriptions use the time of the server, because they end with their task.
- Send events with `ctx.Notify` and the functions in `services/notify/caster.go`. They go to all subscribers. Use `c.Send` only to answer the client that asked.
- `Notify` only puts a message in a queue. Call `ClientService.Flush` before you unsubscribe clients from a task, or they miss its last events. One client that does not read can hold up the queue for 10 seconds, longer than `Flush` waits. `ClientService.EndTask` does not use the queue.
- A client can subscribe to a task that has already ended. It gets no more events, so it gets `NewTaskExitNotification` at once.
- `NewFileNotification` reaches the subscribers of the file and of its parent. Set `PreMoveParentID` to also reach those of the old folder.
- A handler returns an error to send it to the client as an `error` event.
- Lock order in `ClientManager`: the subscription lock of the client (`SubLock`), then the lock of the subscription map.
