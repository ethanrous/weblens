# services/tower

Setup and reset of a server, and requests between servers. A tower is a Weblens server. It is a core, or a backup of one or more cores.

- Local and remote are relative: for a backup, its core is a remote. `GetLocal` in `models/tower` has the role of this server.
- Only a backup knows the address of the other side. A core asks for a backup over the websocket that the backup opened, see `LaunchBackup`.
- On a backup, towers that came from a core have the tower ID of the core in `CreatedBy`. Users and API keys of a core are in `backup.users` and `backup.tokens` (`db.SaveBackup`), they do not work on the backup.
- `getAPIClient` sets the token and the header `Weblens-TowerID`. Leave out the header with `noTowerIDHeader` as long as the core does not know this tower.
- `backup.go` copies documents. A new collection is a line in `backupCollections`, a field in `wlstructs.BackupDocuments`, and its two conversions in `services/reshape`. Add it to `TestBackupKeepsEveryField` too, which fails if a field of the model does not arrive.
- The core lists the IDs of changed documents in the collections that the backup names, and refuses one that it does not know. The backup asks for the documents in chunks. An ID that comes back without a document is deleted. The backup stores the position for its next request last, so an interrupted backup is repeated.
- A backup does not notice that the database of its core was replaced with an older copy. Remove the backup server on the core and the core on the backup server, and add the core again. The next backup then compares all documents.
- Those documents have password hashes and API keys, so a backup needs an API key of the owner of its core. The core refuses another key when the backup registers.
- `GET /tower/backup` has the file history and the known servers. Its users are only for backup servers of older versions.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other server encodes, with `readResponse`.
- The generated client reads every response into memory. Download files with `DownloadFileFromCore`, which streams them.
- Setup is a list of steps with an undo in `Initialize`. New setup work is a step of its own. A core starts its services before it creates the owner, a backup starts them last.
- `ResetTower` ends every session, API key and websocket. A new kind of login has to end there too.
- A backup does not replay the actions of the core. `services/jobs/backup_core.go` stores the new actions, computes the wanted files with `history.GetFileState`, and changes the disk to match.
- It stores the actions oldest first, so that an interrupted backup continues where it stopped.
- `BACKUP:<tower ID>/` holds the files of a core. `TranslateBackupAction` converts the paths. A backup server records no history of its own for these files (`SkipJournalKey` in `routers/startup.go`).
