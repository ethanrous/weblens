# services/jobs

The handlers of the background jobs. The rules here are also about the task system that runs them, `models/task`.

- A new job needs a name in `models/job/jobs.go`, a metadata type in `models/job/tasks_meta.go`, a handler here, and a line with its priority in `RegisterJobs`.
- `MetaString` is the identity of a task. While a task with the same string is unfinished, `DispatchJob` returns that one. So the string needs everything that makes the job different. `Unique: true` turns this off, then every dispatch makes a new task.
- Leave the user out of `MetaString` if the result does not depend on them, as `ZipMeta` does. Users who request the same work then share one task, and all of them may follow and cancel it (`IsRequestedBy`).
- With a nil pool, a task goes to the global pool and does not depend on the context of its caller. A task in another pool is canceled with that context.
- `Fail` and `ReqNoErr` leave the handler with a panic. Do not call them in a goroutine that the handler starts.
- `Cancel` sets the status and cancels `tsk.Ctx`, but the handler keeps running. Pass `tsk.Ctx` on, or check it in loops.
- Register cleanups at the start of the handler, a cleanup that comes after the end of the task never runs. `SetErrorCleanup` also runs for a canceled task.
- In a cleanup use `tsk.Ctx`, it cannot be canceled there. A context that the handler derived from it before is canceled when the task fails, and `Notify` drops messages for a canceled context.
- Child tasks: `NewTaskPool(tsk)`, `defer pool.SignalAllQueued()`, dispatch into the pool, `SignalAllQueued`, `Wait`, then check `pool.Errors()`. Without the signal, `Wait` does not return. It also returns when the task is canceled.
- A handler that waits for something other than a pool calls `tsk.ReplaceWorker()` first, so that it does not block a worker. `NewTaskPool` does that itself.
- The next task with the same `MetaString` has the same ID, but it can belong to other users. So a zip calls `ClientService.EndTask` in its cleanup, which ends the subscriptions. Otherwise its followers would get the messages of the next zip.
- Finished tasks stay in the task map. Check `Status()` of what `GetTasks` and `GetTasksByJobName` return.
- `SetResult` merges keys into the result. The frontend reads them in `weblens-vue/weblens-nuxt/api/websocketHandlers.ts`.
- `models/task/test_helpers.go` has tasks, pools and contexts for tests.
