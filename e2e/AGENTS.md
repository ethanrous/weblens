# e2e

Go integration tests. They start real servers inside of the test process and call them through the generated client.

- Use these tests for behavior of the whole API, and for two servers that work together. Test other backend logic in its own package, that is faster.
- Call the API with the generated client in `api/`, never with HTTP requests of your own. If the client lacks a parameter, add it to the Swagger annotation of the route and run `just swag`.
- `setupTestServer` starts a server with its own database, files and port. Do that once for each `Test...` function, and add cases with `t.Run` to an existing function where possible.
- Get a picture with `uploadTestImage`. The import of a large photo takes seconds in CI.
- `setup.ctx` is the `AppContext` of the running server. Use its services and the models to prepare data and to check results.
- `setup.token` is only set with the role `core` and `GenerateAdminAPIToken: true`.
- The `config.Provider` for `setupTestServer` is merged over the defaults, and booleans that it leaves out become false. So the query cache and the automatic backup are off.
- The test name is the name of the database, with the role of the config at the end. MongoDB allows 63 characters and no dots.
- Do not use `t.Parallel()`. The root folders of `wlfs` belong to the process. With two servers, `USERS`, `RESTORE` and `CACHES` are the folders of the one that started last. Call `useFilesOf` before a server creates or sends files.
- `newBlankServer` is for a restore. It links the backup of the core into its restore tree, because the servers of a test share that folder.
- `newCoreAndBackup`, `addCore` and `launchBackupAndWait` are for backups, `openSockets` is for websockets.
- The servers write their logs to `_build/logs/e2e-test-backends/`.
- Run with `just test-server ./e2e/... -run TestName`. All tests of the package together have two minutes.
