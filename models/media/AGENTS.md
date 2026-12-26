# models/media

Media rows (photos, videos and documents with a preview), the registry of media types, and the names of cache files. `services/media` imports files and makes thumbnails.

- A row belongs to a content, not to a file. `ContentID` is the key, and `FileIDs` has every file with that content.
- `SaveMedia` replaces the whole row. To change the file list use `AddFileToMedia` and `RemoveFileFromMedia`. `AddFile` and `RemoveFile` do not write to the database.
- `MediaTypeJSON` in `media_type.go` has the types. The frontend has its own list of the displayable ones, `mediaTypes` in `weblens-vue/weblens-nuxt/types/weblensMedia.ts`. Change both.
- `ParseExtension` is case-sensitive, so list every spelling of an extension, like `jpg` and `JPG`.
- `IsDisplayable` decides if a file gets a media row and thumbnails. `IsEmbeddable` and `SupportsImgRecog` control semantic search, see `services/embed/AGENTS.md`.
- A `Duration` of 0 marks a still image. The timeline shows only those, and the import of a video without a duration fails.
- `FmtCacheFileName` and `ParseCacheFileName` belong together. The parser has to accept every name that the other one makes.
- Videos only have a low-res cache file, the video itself is the high-res version. Multi-page media have one high-res file for each page and one thumbnail of the first page.
- An `agno.Image` holds memory of the Rust library, so close it. `Resize` consumes the image, so continue with the one that it returns.
- Video code calls `ffmpeg` and `ffprobe`, so its tests need them installed.
