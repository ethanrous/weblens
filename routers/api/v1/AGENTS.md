# routers/api/v1

The REST API. `api.go` has the route table, each subdirectory has the handlers of one domain. The middleware and the guards (`RequireSignIn`, `RequireAdmin`, `RequireOwner`) are in `routers/router/middleware.go`.

- `Use` only applies to the routes after it. Add new routes below `r.Use(router.LimitBody)`.
- `RequireRestoreCode` is for the routes that a backup tower calls on a blank tower. There is no login there, and their bodies are large, so they are above `LimitBody` and have no read timeout.
- The guards of a `Group` come after its function, as the last arguments.
- A middleware that can stop a request has the type `func(router.Handler) router.Handler`. After a plain `func(ctxservice.RequestContext)` the next handler always runs.
- For a file ID in the path (`{fileID}` or `{folderID}`), use the guard `RequireFilePermissions`. It also handles shares and the `timestamp` of a past file, and the handler reads the file from `ctx.File`.
- For file IDs in the body or the query, call `auth.RequireFileAccess`, `RequireFileAccessOne` or `RequireAnyFileAccess`. They send the error response, so the handler only returns. The `auth.CanUserAccess...` functions do not send one.
- Without a login `ctx.Requester` is the `PUBLIC` user, and it is nil while the server is not set up. Check `ctx.IsLoggedIn`.
- The share of a request comes from the query parameter `shareID` and is in `ctx.Share`. A route that works in a share needs that parameter in its Swagger annotation.
- `ctx.Error(status, err)` uses the status of `err` if it has one, and the given status otherwise. Return after it. See `modules/wlerrors/AGENTS.md` for the text that the client gets.
- A handler with a JSON body takes it as its second argument, and `api.go` registers it with `router.WithBody`. A body that cannot be parsed gets a 400 there, before the handler runs.
- `ctx.Path` returns an empty string for a parameter that is not a valid file name.
- `ctx.QueryInt` refuses values above 32 bits. Read times in milliseconds with `ctxservice.TimestampFromCtx` or `strconv.ParseInt`.
- `restoreFiles` makes new files with new IDs, and moves only their shares (`moveShare`). The cover of a folder and the tags stay with the past file.
- Response types are in `modules/wlstructs`, and `services/reshape` makes them from the models.
- A websocket keeps the permissions of its login. A handler that ends or changes them calls `ClientService.DisconnectUser` or `DisconnectCredential`.
- A server has exactly one owner. `refuseOwner` guards the routes that change a user.
- Each handler has complete Swagger annotations: parameters, body and all responses. Run `just swag` after a change and commit `api/` and `docs/`, CI compares them.
