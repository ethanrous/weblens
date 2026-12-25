# services/tower

Setup and reset of a server, and requests between servers. A tower is a Weblens server. It is a core, or a backup of one or more cores.

- Local and remote are relative: for a backup, its core is a remote. `GetLocal` in `models/tower` has the role of this server.
- Only a backup knows the address of the other side. A core asks for a backup over the websocket that the backup opened, see `LaunchBackup`.
- A backup stores the data of a core in the same collections as its own data. Users and file actions have the tower ID of the core in `TowerID`, towers have it in `CreatedBy`.
- The users of a core have no account on the backup, and can have the same names as its accounts. Queries in `models/usermodel` use `localAccounts` to leave them out.
- `getAPIClient` sets the token and the header `Weblens-TowerID`. Leave out the header with `noTowerIDHeader` as long as the core does not know this tower.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other server encodes, as `GetBackup` does.
- The generated client reads every response into memory. Download files with `DownloadFileFromCore`, which streams them.
- Setup is a list of steps with an undo in `Initialize`. New setup work is a step of its own. A core starts its services before it creates the owner, a backup starts them last.
- `ResetTower` ends every session, API key and websocket. A new kind of login has to end there too.
- A backup does not replay the actions of the core. `services/jobs/backup_core.go` stores the new actions, computes the wanted files with `history.GetFileState`, and changes the disk to match.
- It stores the actions oldest first, so that an interrupted backup continues where it stopped.
- `BACKUP:<tower ID>/` holds the files of a core. `TranslateBackupAction` converts the paths. A backup server records no history of its own for these files (`SkipJournalKey` in `routers/startup.go`).
