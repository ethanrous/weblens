# scripts

Bash scripts for development, tests and builds. Most recipes in the `justfile` call one of them, and pass their arguments on.

- Run them from the root of the repo. They take the current directory as `WEBLENS_ROOT`.
- Shared functions are in `lib/`, and `source ./scripts/lib/all.bash` loads all of them. Look there first: `show_as_subtask`, `dockerc`, `launch_mongo`, `setup_agno`, `build_frontend`, `build_weblens_binary`.
- The scripts run on macOS and Linux. macOS has bash 3.2 and another `sed`, so expand arrays that can be empty as in `test-weblens.bash`, and use `portable_sed`.
- The version of agno is only in `go.mod`, read it with `agno_version`. `setup_agno` downloads that release. To build a local checkout, set `WEBLENS_LOCAL_AGNO` to its path. For a Docker image, use `gogogadgetdocker.bash --local-agno <path>`.
- `set_stack` gives each linked worktree its own MongoDB container on a free port. Get the port with `get_mongo_port`.
- `start.bash` uses the name of the stack for everything that a server has of its own: files, database, host name, and the port, which is a hash of the name. Only the stack `core`, the default in the main checkout, has the ports 8080, 3000 and 27017.
- Each namespace has its own binary. `core` uses the Nuxt folder `.nuxt`, which the editor and the linters read, the others have their own.
- `test-weblens.bash` passes `-run` to `go test` and takes everything else as packages. It keeps the MongoDB container and the frontend build of the last run, `--no-lazy` makes new ones.
- `swaggo.bash` deletes and regenerates the Go client in `api/`. It needs `swag` and `openapi-generator-cli`.
- `start.bash` overwrites the `WEBLENS_` variables for paths, ports, MongoDB and the sidecar. The log level, the log format, the query cache and the profiler keep the values of your shell.
- Everything that the scripts build or log goes to `_build/`.
