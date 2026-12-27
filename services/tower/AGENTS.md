# services/tower

Setup and reset of a server, and requests between servers. A tower is a Weblens server.

- Every initialized server can back up others. "Core" and "backup server" are only roles in one connection: the backup server keeps a copy of the core. Two servers can back up each other.
- So the `Role` of a remote says what it is for this server: `core` if this server backs it up (`IsCore`), `backup` if it backs up this server (`IsBackup`). A server that is both has two documents in `towers` and two websockets. Name the role when you look for a remote (`GetRemote`).
- The local server only has the roles `init` and `core`. Older versions saved `backup` for a backup server, `GetLocal` returns `core` for it. Report `core`, because older versions only back up a server that does.
- Only the backup server knows the address of the other side and opens connections. A core asks for a backup over the websocket that the backup server opened, see `LaunchBackup`.
- A removed remote keeps its document without address and keys (`RemoveRemote`). The history needs the IDs of all cores, see `models/history/AGENTS.md`.
- The documents of a core are in collections of their own on a backup server, such as `backup.users` (`db.SaveBackup`), so its users and API keys do not work there. Backup servers of older versions also have copies of the servers of a core in `towers`, one of them is the backup server itself.
- `getAPIClient` sets the token and the header `Weblens-TowerID`, but not for a core without an ID, which does not know this tower yet.
- `backup.go` copies documents. A new collection is a line in `backupCollections`. Its documents go over the network as Extended JSON of MongoDB, so the `bson` tags of its model are the format.
- The backup asks for the IDs that changed since its last position and then for these documents, and deletes the ones that the core no longer has.
- The first backup after an update of the backup server compares all documents, because an older version drops fields that it does not know.
- Sessions, takeouts and embeddings are left out of a backup, they are made again. The `backup.*` collections hold documents of other servers.
- A backup does not notice that the database of its core was replaced with an older copy. Add the core again (`AddCore`), then the next backup compares all documents.
- The documents have password hashes and API keys, so a backup needs an API key of the owner of its core. The core refuses another key when the backup registers.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other server encodes, with `readResponse`.
- The generated client reads every response into memory. Download content with `DownloadContentFromCore`, which streams it.
- Setup is a list of steps with an undo in `Initialize`. New setup work is a step of its own. The setup of a backup server also adds its first core, and starts the services last.
- `ResetTower` ends every session, API key, websocket and connection to a remote. A new kind of login has to end there too. The server keeps its ID.
- A backup copies the documents, and then each content of the stored history that its restore folder does not have (`services/jobs/backup_core.go`). It asks for content by ID, so it does not matter if a file was moved or deleted. The next backup completes one that failed.
- A file that was changed on the disk of the core has another content than its history. If the backup has the old content, it does not notice the change. If not, each backup downloads the new one and throws it away, because nothing refers to it. It has to be fixed on the core.
