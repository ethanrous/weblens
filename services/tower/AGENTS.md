# services/tower

Setup and reset of a server, and requests between servers. A tower is a Weblens server. It is a core, or a backup of one or more cores.

- Local and remote are relative: for a backup, its core is a remote. `GetLocal` in `models/tower` has the role of this server.
- Only a backup knows the address of the other side. A core asks for a backup over the websocket that the backup opened, see `LaunchBackup`.
- The documents of a core are in collections of their own on a backup, such as `backup.users` and `backup.towers` (`db.SaveBackup`). So its users and API keys do not work there. Backup servers of older versions also have copies of the servers of a core in `towers`, one of them is the backup server itself.
- `getAPIClient` sets the token and the header `Weblens-TowerID`. Leave out the header with `noTowerIDHeader` as long as the core does not know this tower.
- `backup.go` copies documents. A new collection is a line in `backupCollections`. Its documents go over the network as Extended JSON of MongoDB, so the `bson` tags of its model are the format.
- Sessions, takeouts and embeddings are left out of a backup, they are made again. The `backup.*` collections are left out too, they hold documents of other servers. `TestBackupDocuments` fails for any other collection that `backupCollections` does not list, if it has an index from the start of a core or the test writes to it.
- The core lists the IDs of changed documents in the collections that the backup names, and refuses one that it does not know. The backup asks for the documents in chunks. An ID that comes back without a document is deleted. The backup stores the position for its next request when its files are done too, so an interrupted backup is repeated.
- A backup does not notice that the database of its core was replaced with an older copy. Remove the backup server on the core and the core on the backup server, and add the core again. The next backup then compares all documents.
- Those documents have password hashes and API keys, so a backup needs an API key of the owner of its core. The core refuses another key when the backup registers.
- Core and backup can run different versions, so new response fields have to be optional. The generated Go client ignores fields that it does not know, `scripts/swaggo.bash` takes the check out.
- Decode a response into the `wlstructs` type that the other server encodes, with `readResponse`.
- The generated client reads every response into memory. Download files with `DownloadFileFromCore`, which streams them.
- Setup is a list of steps with an undo in `Initialize`. New setup work is a step of its own. A core starts its services before it creates the owner, a backup starts them last.
- `ResetTower` ends every session, API key and websocket. A new kind of login has to end there too.
- A backup does not replay the actions of the core. `GetCoreFiles` in `services/file` computes the wanted files from the actions in `backup.fileHistory`, and `services/jobs/backup_core.go` changes the disk to match.
- A backup looks only at the files that changed on the core, and at those that the last one could not copy. It takes them away from their place in the file tree, and puts them where the history has them now.
- A backup looks at all files after a start, if the position is lost, if the last one stopped halfway or had another error than a failed copy, if there are more than 10,000 new history entries, and if a file that did not change is in the way. That can also be a file with the same name in another case, because some disks ignore the case. Files that are lost on the disk of the backup server come back after a restart.
- `BACKUP:<tower ID>/` holds the files of a core. The history has the paths on the core, `GetCoreFiles` converts them. A backup server records no history of its own for these files (`SkipJournalKey` in `routers/startup.go`).
