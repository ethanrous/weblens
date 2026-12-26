# modules/wlfs

Portable paths. A `Filepath` is the alias of a root folder and the path below it, such as `USERS:name/photos/`. It means the same file on every server.

- Only code that works on paths belongs here. Disk operations are in `services/file/file_system.go`.
- Build paths with the methods (`Child`, `Dir`, `AsFile`, `ReplacePrefix`) and `ParsePortable`, never by cutting or replacing strings.
- Use `String()` for errors, responses and logs. `ToAbsolute()` is only for calls that open or change something on the disk.
- The path of a folder ends with `/`. `IsDir` only looks at that, not at the disk.
- Use `AsFile()` before a disk call if the entry can be a file or a symlink. With the slash at the end, the system follows a symlink and refuses a file.
- A `Filepath` can be compared and used as a map key, but `a/` and `a` are different keys.
- `IsParentOf` is true for the path itself, and false for a root. To find direct children, compare `path.Dir()`.
- `ToAbsolute()` returns an empty string if the alias is not registered. `loadFs` in `services/file` registers `USERS` only on a core and `BACKUP` only on a backup.
- The aliases and the fixed folders, such as `ThumbsDirPath`, are in `models/file/file_model_util.go`.
