# services/file

The file service: every change to a file goes through it, because it has to reach the disk, the tree in memory and the file history.

- Disk operations are in `file_system.go` (`touch`, `mkdir`, `rename`, `remove`, `exists`, `isTaken`, `getChildFilepaths`). Add new ones there, with a `wlfs.Filepath` as parameter.
- Errors of the `os` package contain the absolute path. Return them with the portable one, as `touch` does.
- `exists` follows symlinks. Use `isTaken` to find out if a name is free, it also sees a broken symlink.
- Create files and folders with `CreateFile` and `CreateFolder`. Their common part `createIn` locks the parent, so a load of the folder sees the new file on disk and in memory, or not at all.
- Pick a free name with `MakeUniqueChildName` while you hold the lock of the folder, and keep the lock until the name is used.
- Load folders before you take a lock. `loadOneDirectory` takes the lock of the folder that it loads.
- Only files in memory get a history entry. `RecursiveEnsureChildrenLoaded` loads everything below a folder.
- `GetChildren` adds files that were put on the disk outside of Weblens to the history. `GetFileByFilepath` skips files without a history entry.
- The callback of a transaction can run twice, see `models/AGENTS.md`. `DeleteFiles` removes files from the disk and the tree only after its transaction.
- `SkipJournalKey` in the context turns off history entries. Any bool does that, also `false`.
- Deleted content stays in the `RESTORE` tree as a hard link. The name is the content ID, on a backup server below a folder with the tower ID of the core.
- Of the `CACHES` tree, only the zips are in memory. `GetMediaCacheByFilename` returns a file without a parent. `DeleteCacheFile` handles both.
- `RefreshBackupTree` makes the `BACKUP` tree from the stored history, after a backup and at the start. Its folders are never loaded from the disk. The next backup finds the old places of changed files in this tree.
- `backup.go` has the disk operations of a backup. `services/jobs/backup_core.go` decides what to do with them.
- Tests: `newIntegrationTestContext` gives a file service with a database, temporary folders and a user. `reloadFileService` acts like a restart. These tests are in the package `file` itself.
