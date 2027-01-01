# services/file

The file service: every change to a file goes through it, because it has to reach the disk, the tree in memory and the file history.

- Disk operations are in `file_system.go` (`touch`, `mkdir`, `rename`, `remove`, `exists`, `isTaken`, `getChildFilepaths`). Add new ones there, with a `wlfs.Filepath` as parameter.
- Errors of the `os` package contain the absolute path. Return them with the portable one, as `touch` does.
- `exists` follows symlinks. Use `isTaken` to find out if a name is free, it also sees a broken symlink.
- Create files and folders with `CreateFile`, `CreateFolder` and `LinkContent`, which makes a file with a content that the tower already has. Their common part `createIn` locks the parent, so a load of the folder sees the new file on disk and in memory, or not at all.
- Pick a free name with `MakeUniqueChildName` while you hold the lock of the folder, and keep the lock until the name is used. A caller outside of this package has no lock: it creates the file, and tries the next name if that one is taken, as `restoreFile` in the REST handler does.
- Load folders before you take a lock. `loadOneDirectory` takes the lock of the folder that it loads.
- Only files in memory get a history entry. `RecursiveEnsureChildrenLoaded` loads everything below a folder.
- `GetChildren` adds files that were put on the disk outside of Weblens to the history. `GetFileByFilepath` skips files without a history entry.
- The callback of a transaction can run twice, see `models/AGENTS.md`. `DeleteFiles` removes files from the disk and the tree only after its transaction.
- The content ID in memory comes from the history, so a file that was changed on the disk still has its old one. `DeleteFiles` corrects it when it links the file into the `RESTORE` tree (`keepContent`), and saves the right one with the delete.
- `DeleteFiles` only removes what it kept (`keptFiles`). What arrives or changes after that goes to the `RESTORE` tree under the ID of the deleted file or folder.
- `SkipJournalKey` in the context turns off history entries. Any bool does that, also `false`.
- Deleted content stays in the `RESTORE` tree as a hard link. The name is the content ID. A restored file is a link to it, so an edit in place changes both. When a file with the first content is deleted, it takes the name, and the other one gets a UUID behind it. The content of a core that this tower backs up is below a folder with the tower ID of the core.
- Of the `CACHES` tree, only the zips are in memory. `GetMediaCacheByFilename` returns a file without a parent. `DeleteCacheFile` handles both.
- Only the files in `USERS` have a history, an owner and events. For files of the other trees, `CreateFile`, `CreateFolder`, `LinkContent`, `WriteContent`, `DeleteFiles` and `GetChildren` only change the disk and the memory, and `RenameFile` and `MoveFiles` return an error. A folder in `RESTORE` can be loaded without a history. `CACHES` is not loaded that way, because it has every thumbnail, and zips that a crash left incomplete.
- Of the files of a core, a backup tower has only the content, no names or folders (`CopyFileFromCore` in `services/jobs`).
- `WriteContent` is for a content that arrives over the network. It writes under a temporary name, and the file gets its own name only if it has the wanted content ID. So the name of a content is always right, also after a crash, and several downloads can run at the same time.
- `GetFileByContentID` finds any content of this tower. Deleted content is in the `RESTORE` tree, the content of other files only at their path in the `USERS` tree. It reads the content if several files have it, because one of them can be changed on the disk.
- `keepContent` puts deleted content into the `RESTORE` tree on the disk only, so do not rely on the files that are in memory there.
- The methods know nothing about restores, backups or cores. Their callers do: the handler `restoreFiles` for past files of a user, `LinkRestoredFiles` in `services/tower` for a whole tower.
- `journal.RecordNewFile` decides if a new file gets a history entry, which one, and its ID. A method here has no check of its own for that.
- Tests: `newIntegrationTestContext` gives a file service with a database, temporary folders and a user. `reloadFileService` acts like a restart. These tests are in the package `file` itself.
