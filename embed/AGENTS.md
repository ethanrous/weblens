# embed

Flask sidecar that turns images, search texts and documents into vectors. `README.md` has the endpoints and the setup, `services/embed/AGENTS.md` the pipeline around it.

- Images come as `CACHES:` paths, which `WEBLENS_CACHE_PATH` resolves. Documents come as absolute paths, so the sidecar needs the data folder at the same path as the server, see `docker/example.compose.yaml`.
- The Go client treats 422 and 404 from `/extract-and-embed` as an unreadable file, and every other error as a failed task. In `extract.py`, parse inside of `_open_document`, which turns parse errors into the `ExtractionError` behind the 422.
- A new text type needs its extension in `_PLAINTEXT_EXTS` (`extract.py`) and an entry with `IsEmbeddable` in `models/media/media_type.go`.
- These values belong to the model and change together: `MODEL_ID` in `main.py` and `preload.py`, `EMBEDDING_DIM` in `main.py`, `EmbeddingDim` in `models/embedding/init.go`, `currentModelName` in `services/jobs/embed.go`, and `kindFloor` in `models/embedding/score.go`.
- The server does not change an existing `embeddings_vector` index. Delete it by hand when the size of the vectors changes.
- `uv run pytest test_extract.py` needs no model. `test_encode.py` imports `main.py`, which loads it. `EMBED_TEST_LIVE=1` turns on the endpoint test in `test_extract.py`.
- `just dev` starts the sidecar on the host, not in a container. The log is `_build/logs/embed.log`. All dev servers share it, but it resolves `CACHES:` paths only for the server that started it.
