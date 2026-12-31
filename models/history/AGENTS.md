# models/history

The file history: one `FileAction` for each change of a file. `services/journal` builds past files from it, and new queries still belong here.

- `fileHistory` has the history of this server. Queries never return an action of a core. Backup servers of older versions saved them there, so select actions with `openHistory`, which adds the filter. It also skips the actions of removed cores.
- The actions of the cores that this server backs up are in `backup.fileHistory`. Only `GetBackupContents` reads them.
- Make actions with the `New...Action` functions and save the ones of one change together with `SaveActions`. The functions need the value `towerID` in the context, and panic without it.
- A new file gets its ID and its action from `journal.RecordNewFile`. It makes a `fileRestore` if the context has the original (`journal.WithRestoredFile`), and none on a tower that waits for a restore, because its history has all files already.
- The actions of one change share the event ID, the time and the user of the `FileEvent` in the context. `db.WithTransaction` adds an event. Outside of a transaction call `WithFileEvent(ctx)` first, or each action gets its own event and no user.
- Actions of one event have the same timestamp, and their IDs have the order in which they were made. Sort with `newestFirst`, and pass the actions to `SaveActions` in order.
- `GetActionsPage` sorts by the ID instead, which has an index. Do not add one for the timestamp: MongoDB then uses it for the history of a folder too, and reads the whole history.
- A move, rename or delete of a folder records one action for each loaded file and folder in it.
- The delete action has the content that the file had last. The older actions can have the content from before a change on the disk.
- The newest action on a path decides if a file is there. A move leaves its origin path, and `IsCreateIsh` is also true for a move.
- Only moves have an origin and a destination path. Read paths with `GetOriginPath` and `GetDestinationPath`, they fall back to `Filepath`.
- `IncludeChildren` and a `Depth` of 1 mean direct children, not the whole tree below a folder.
- `NewRestoreAction` gives the file a new ID. Call it before the file is added to the file service.
- An upload saves its create action when it ends. Actions that were recorded before have no content ID, `FillContent` adds it.
- `GetBackupContents` returns every content ID in the history of a core, also of deleted files. `GetActionsByContentID` leads from a content ID to the files of this server.
