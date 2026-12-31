# services/tower

Setup and reset of a tower, and requests between towers. A tower is a Weblens server.

- Every initialized tower can back up others. "Core" and "backup tower" are only roles in one connection: the backup tower keeps a copy of the core. Two towers can back up each other.
- So the `Role` of a remote says what it is for this tower: `core` if this tower backs it up (`IsCore`), `backup` if it backs up this tower (`IsBackup`). A tower that is both has two documents in `towers` and two websockets. Name the role when you look for a remote (`GetRemote`).
- The local tower has the role `init` or `core`, or `restore` while it waits for a restore, see below. Older versions saved `backup` for a tower that was set up as a backup tower, `GetLocal` returns `core` for it. Report `core`, because older versions only back up a tower that does.
- Only the backup tower knows the address of the other side and opens connections. A core asks for a backup over the websocket that the backup tower opened, see `LaunchBackup`.
- A removed remote keeps its document without address and keys (`RemoveRemote`). The history needs the IDs of all cores, see `models/history/AGENTS.md`.
- The documents of a core are in collections of their own on a backup tower, such as `backup.users` (`backup.Save`), so its users and API keys do not work there. Backup towers of older versions also have copies of the towers of a core in `towers`, one of them is the backup tower itself.
- `getAPIClient` sets the token and the header `Weblens-TowerID`, but not for a core without an ID, which does not know this tower yet.
- `backup.go` copies documents. A new collection is a line in `backupCollections`. Its documents go over the network as Extended JSON of MongoDB, so the `bson` tags of its model are the format.
- The backup asks for the IDs that changed since its last position and then for these documents, and deletes the ones that the core no longer has.
- The first backup after an update of the backup tower compares all documents, because an older version drops fields that it does not know.
- Sessions, takeouts and embeddings are left out of a backup, they are made again. The `backup.*` collections hold documents of other towers.
- A backup does not notice that the database of its core was replaced with an older copy, also by a restore from another backup tower. Add the core again (`AddCore`), then the next backup compares all documents.
- The documents have password hashes and API keys, so a backup needs an API key of the owner of its core. The core refuses another key when the backup registers.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other tower encodes, with `readResponse`.
- The generated client reads every request and response into memory. `stream` sends and receives without that.
- A setup that fails has to leave all accounts as they were and an uninitialized tower, so that it can run again (`Initialize`).
- Only a tower without users sets itself up from the config (`initTower`).
- `ResetTower` ends every session, API key, websocket and connection to a remote. A new kind of login has to end there too. The tower keeps its ID.
- A backup copies the documents, and then each content of the stored history that its restore folder does not have (`services/jobs/backup_core.go`). It asks for content by ID, so it does not matter if a file was moved or deleted. The next backup completes one that failed.
- A file that was changed on the disk of the core has another content than its history. If the backup has the old content, it does not notice the change. If not, each backup downloads the new one and throws it away, because nothing refers to it. It has to be fixed on the core.

## Restore

The backup tower sends its copy of a lost core to a blank tower, which becomes the core. Then it adds the core again and starts a backup. `restore.go` and `services/jobs/restore_core.go` run on the backup tower, `receive_restore.go` and the handlers in `routers/api/v1/backup/rest_restore.go` on the new one.

- The role `restore` means that the tower waits for data. Nobody has a login on it, it connects to no core, and it loads neither the files nor the users.
- The contents come first, into the restore tree. All documents come in one request after that, straight into the collections of the tower. Then `LinkRestoredFiles` creates the files with the file service, as links to the contents. The history already has them, so the journal service gives each file its old ID and writes no entry.
- The local tower is the last write (`tower.ReplaceLocal`). It gives the tower the ID, the keys and the role of the core at once, so a tower that has only a part of the data is never in use.
- Everything before it can be repeated, and each request with the documents starts from the beginning. The route lets in one request after the other (`ThrottleBacklog`).
- A restart without users makes the tower blank again. With users it keeps the role and the code. So `WriteRestoreDBContent` deletes the users last and inserts them first.
- The backup tower opens a websocket to the new tower during the restore, with the code (`connectTarget` in the job). It is the connected core then, so it gets the same events as a core that is backed up, and passes them on to its setup pages.
- The remotes come before the files, because the history leaves out the files of other cores by their IDs.
- What the backup tower sends is not trusted. It can only name the collections of a backup, a content is stored under its real ID, and a path or an ID that leads out of a folder has no absolute path (`modules/wlfs`), so its file is missing after the restore.
- The copies that the core had of other towers are lost, so `ReplaceRemotes` removes their backup positions.
