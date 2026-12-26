# models/file

`WeblensFileImpl`, a file or folder of the tree in memory, and the interface of the file service.

- To change files, use the file service (`services/file`). `AddChild`, `RemoveChild`, `SetParent` and `SetPathRecursive` only change the memory.
- Lock order: `fileLock` (`WithLock`), then `childLock`, then `updateLock`.
- `WithLock` is not reentrant. `RenameChild` and the load of a folder take the same lock. Do not load or lock another file while you hold it.
- Set the new path before `AddChild` and `SetParent`. Both refuse a file whose path is not directly in the folder.
- `GetChildren` and `RecursiveMap` only see what is in memory. `GetChildren` of the file service and `LeafMap` load folders first.
- The size of a folder is the sum of its children in memory. A size of -1 is not loaded yet.
- `LoadStat` does not read the size of a file again if it is already above 0. It returns -1 if the size did not change.
- A content ID is the start of the SHA-256 of the content, see `HashToContentID`. A file without content has no ID or the one of empty content, so check with `IsEmptyContentID`.
- `GenerateContentID` returns the stored ID if there is one. To hash what is on disk, call it on a new file that has only a path, as `hasContent` in `services/file/backup.go` does.
- A past file (`IsPastFile`) describes an old state. Its size and time come from the history, not from the disk.
- Return `ErrFileAlreadyExists` and `ErrDirectoryAlreadyExists` for a taken name. They carry the status 409, so routes need no check of their own.
- `NewWeblensFile` with `MemOnly: true` makes a file for tests that need no disk.
