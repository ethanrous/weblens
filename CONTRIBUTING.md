# Want to contribute?

Weblens aims to eventually be feature-full and rock-solid stable, but it is still early in development (the term "beta" may be pushing it), so it is likely to have bugs or missing features. Bug reports, feature suggestions, and pull requests are all welcome and encouraged here on GitHub 

## Development Setup


### Dependencies:
Currently development is best tested on MacOS using homebrew:
```bash
brew install just go go-air golangci-lint
brew install node pnpm uv
brew install gh jq
brew install --cask docker
```
However, we're not doing anything particularly special for setup here, though, so I bet this would work just fine on a Linux machine as well. Development on Windows is not currently supported, but I also believe it should work fine with WSL.

Once you have everything installed, you can run the dev environment with:
```bash
just dev
```

The first run downloads the image processing library and the MongoDB image, installs the dependencies and builds the web app, this can take a couple of minutes. MongoDB runs in a container, everything else runs on your machine. The web app is on `http://core.localhost:3000`, and the API on port 8080. Both follow your changes to the code.

The first run also downloads the model for semantic search, about 2 GB. Everything else works without it, and `_build/logs/embed.log` shows when it is ready. Turn semantic search on with "Enable Embedding" in Settings > Developer. With `--no-embed`, the server runs without it.

Run `just` to list all commands, and `just dev --help` for the options of the server.

### Two servers from one checkout
Each `--namespace` is a server with its own files, database and ports. The default is `core`. To test a backup, for example, run these in two terminals, the second one when the first server runs:
```bash
just dev --namespace core
just dev --namespace backup --no-embed
```
Both print the addresses of their web app and their API, which are the same at every start. Use the printed address in the browser, because all ports of `localhost` share one login.

1. Open the web app of `core`, set it up as a core server, sign in and upload a file.
2. Create an API key in the account settings.
3. Open the web app of `backup` and set it up as a backup server. It needs the API key, and the address of the API of the core: `http://localhost:8080`.
4. Sign in, open the core on the "Backup" page, and click "Backup Now".
5. The content of the file is now in `_build/fs/backup/data/.restore/`.

To start over with an empty server, use a new name. Or stop the server, remove its database with `docker rm -f weblens-<name>-mongo-mongo`, and delete `_build/fs/<name>` and `_build/db/<name>-mongo`. In a linked worktree, `just dev` adds an ID to the name, and prints it.

The servers share the embed sidecar, which finds thumbnails only for the server that started it. So image search works on the first server.

### Building / Testing
Once you have made changes, and are ready to build and run the test suite, you can run:
```bash
just test
```
This will run all the tests for the repo, frontend and backend. If they pass: Congrats! You are ready to start contributing!

If any of what is described above is not working as expected, please give it another read through, and if there is still an issue, please leave a note on the [issues page](https://github.com/ethanrous/weblens/issues)

⚠️ **Note** that scripts must be run from the repo root, you cannot be in the scripts directory or anywhere else

### Debugging
TDB
