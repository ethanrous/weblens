# modules/config

Settings from environment variables, read once at the start. Settings that change while the server runs are in `models/featureflags`.

- All variables start with `WEBLENS_`. They can also come from a `.env` file in the working directory, or from the file in `WEBLENS_ENV_PATH`. A variable that is already set wins.
- A new setting needs a field in `Provider`, a default in `getDefaultConfig`, a variable in `getEnvOverride`, and a line in `Merge`.
- `Merge` skips fields that it does not list. It takes most booleans over even if they are false, so an override without them turns them off.
- The server logs the whole `Provider` at the start. A field with a secret needs the tag `json:"-"`.
- A boolean variable is only true for the exact value `true`.
- `WEBLENS_UI_PATH`, `WEBLENS_DATA_PATH` and `WEBLENS_CACHE_PATH` can start with `.`, which stands for the repo. Otherwise the data and cache paths have to be absolute.
- `WEBLENS_INIT_ROLE` (`core` or `backup`) sets up a new server without the setup page. The address and the token of the core for a backup have no variable, tests set them in the `Provider`.
- `WEBLENS_EMBED_URI` is the address of the embedding sidecar, `http://weblens-embed:5500` by default. `WEBLENS_HDIR_URI` is a deprecated name for it.
- `WEBLENS_EMBED_MAX_FILE_SIZE` is in bytes, 50 MiB by default. Larger files are not embedded.
- `WEBLENS_JWT_SECRET` is read in `modules/cryptography`. Without it, sessions end when the server restarts.
