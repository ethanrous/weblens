# services/tower

Setup and reset of a server, and requests between servers. A tower is a Weblens server.

- Every initialized server can back up others. "Core" and "backup server" are only roles in one connection: the backup server keeps a copy of the core. Two servers can back up each other.
- So the `Role` of a remote says what it is for this server: `core` if this server backs it up (`IsCore`), `backup` if it backs up this server (`IsBackup`). A server that is both has two documents in `towers` and two websockets. Name the role when you look for a remote (`GetRemote`).
- The local server has the role `init` or `core`, or one of two roles during a restore, see below. Older versions saved `backup` for a server that was set up as a backup server, `GetLocal` returns `core` for it. Report `core`, because older versions only back up a server that does.
- Only the backup server knows the address of the other side and opens connections. A core asks for a backup over the websocket that the backup server opened, see `LaunchBackup`.
- A removed remote keeps its document without address and keys (`RemoveRemote`). The history needs the IDs of all cores, see `models/history/AGENTS.md`.
- The documents of a core are in collections of their own on a backup server, such as `backup.users` (`backup.Save`), so its users and API keys do not work there. Backup servers of older versions also have copies of the servers of a core in `towers`, one of them is the backup server itself.
- `getAPIClient` sets the token and the header `Weblens-TowerID`, but not for a core without an ID, which does not know this tower yet.
- `backup.go` copies documents. A new collection is a line in `backupCollections`. Its documents go over the network as Extended JSON of MongoDB, so the `bson` tags of its model are the format.
- The backup asks for the IDs that changed since its last position and then for these documents, and deletes the ones that the core no longer has.
- The first backup after an update of the backup server compares all documents, because an older version drops fields that it does not know.
- Sessions, takeouts and embeddings are left out of a backup, they are made again. The `backup.*` collections hold documents of other servers.
- A backup notices a restore of its core, but not that the database was replaced with an older copy in another way. Add the core again (`AddCore`), then the next backup compares all documents.
- The documents have password hashes and API keys, so a backup needs an API key of the owner of its core. The core refuses another key when the backup registers.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other server encodes, with `readResponse`.
- The generated client reads every request and response into memory. `stream` sends and receives without that.
- A setup that fails has to leave no owner and an uninitialized server, so that it can run again (`Initialize`).
- `ResetTower` ends every session, API key, websocket and connection to a remote. A new kind of login has to end there too. The server keeps its ID.
- A backup copies the documents, and then each content of the stored history that its restore folder does not have (`services/jobs/backup_core.go`). It asks for content by ID, so it does not matter if a file was moved or deleted. The next backup completes one that failed.
- A file that was changed on the disk of the core has another content than its history. If the backup has the old content, it does not notice the change. If not, each backup downloads the new one and throws it away, because nothing refers to it. It has to be fixed on the core.

## Restore

The backup server sends its copy of a lost core to a blank server, which becomes the core (`restore.go`). Then it adds the core again and backs it up, so a restore is a backup task with a part before it (`DoBackup`).

- The role `restore` means that the server waits for data. The documents go into the `backup.*` collections, and the contents into the restore tree. Nothing uses them yet, and a restart makes the server blank again.
- Each attempt has a random ID, and `restorePrefix` with this ID is the ID of the core in its rows. So attempts that overlap, also of two backup servers, never touch the documents of each other. The core itself is the last document of an attempt, so an attempt that has it has all of them.
- `AcceptRestore` gives the core of one attempt and the server itself the role `finishRestore`, in one transaction, so only one attempt wins. From here on the server needs nobody else, and a start of it completes the restore with that attempt (`CompleteRestore`). So each step until the role is `core` has to be repeatable.
- The rows of all attempts are deleted at the very end, and by the setup of a server whose restore was given up (`Initialize`). If the server is killed right before that, they stay, and nothing reads them.
- What the backup server sends is not trusted. It can only name the collections of a backup, a content is stored under its real ID, and a path or an ID that leads out of a folder has no absolute path (`modules/wlfs`), so its file is missing after the restore.
- The copies that the core had of other servers are lost, so `AcceptRestore` removes their backup positions.
