# services/embed

The Go client of the embedding sidecar (`embed/`). This file describes the whole pipeline of semantic search.

- The job `ExtractAndEmbedTask` (`services/jobs/embed.go`) sends files to the sidecar and stores the vectors with `models/embedding`. `SearchFiles` (`routers/api/v1/file/rest_files_search.go`) reads them.
- The job itself checks the feature flag `embed.processing_enabled`, the file type, the size limit and if the sidecar is available, so callers only dispatch it. Every way to index a file does that: `IndexFile`, `queueFileIndexIfNeeded`, `uploadCleanup`, and a scan of a single file by route or websocket. In jobs, use `dispatchEmbedTask`.
- It runs in the global pool with the lowest priority, so a folder scan does not wait for it. For files with a media row it comes after the import (`IndexFile`), because it reads the thumbnails.
- `media.EmbedEligible` covers every type of the pipeline. `media.TextEmbedEligible` leaves out photos: they are embedded as images, and OCR on them gives junk.
- Listing a folder starts a scan if one of its files has no media row or, while the pipeline is on, no embedding, see `formatRespondFolderInfo`.
- Rows of the kind `image` have the content ID of the media as `SourceID`, one row for each page. Single images use the low-res cache file, multi-page media the high-res ones.
- Rows of the kind `file_chunk` have the file ID as `SourceID`, one row for each piece of text. `PruneTrailingChunks` removes the rest when a file gets shorter.
- `ChunkIndex` starts at 0, `Page` at 1.
- A second run skips what has a row for the same model. With "Re-Index Folder" (`forceReindex`), `ScanFileTsk` first clears the rows and the cache files of each file that it rebuilds. `IndexDirectory` clears the `file_chunk` rows of all files, because documents do not go through `ScanFileTsk`.
- A forced run keeps the media row and its other file IDs, because files in other folders can have the same content.
- `EncodeQueryText` returns two vectors: the first one is for `file_chunk` rows, the second one for `image` rows.
- Scores of the two kinds are not comparable. `embedding.ScoreHits` drops the noise and brings them to one scale.
- A search leaves out the content part, without an error, for a regex, with `includeContent=false`, with the flag off, or when the sidecar does not answer.
- After a connection error the client is marked as unavailable, and all calls fail at once. A ticker asks `/health` every 30 seconds and clears the mark. `GET /info` reports it as `embedAvailable`.
- `ErrExtractionFailed` means that the sidecar could not read the file, so the old rows stay. No chunks and no error mean that the file has no text.
