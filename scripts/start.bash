#!/bin/bash
set -euo pipefail

source ./scripts/lib/all.bash

usage="Usage: just dev [options]
    --namespace <name>      Name of the server. Each one has its own files, database and ports (default: core)
    --weblens-port <port>   Port of the API, the port of the web app is 5080 lower
    --no-embed              Run without the embed sidecar and semantic search
    --static                Build the web app and serve it on the API port, without reload on changes
    --leaks                 Like --static, and capture memory snapshots with 'leaks' (macOS only)
    --skip-build            Run the last build, with --static or --leaks
    --trace                 Log everything, with the database queries
    --local-agno <path>     Build libagno.a from this agno checkout. The same as WEBLENS_LOCAL_AGNO"

devel_weblens_locally() {
    export VITE_PROXY_PORT="$WEBLENS_PORT"
    export VITE_PORT="$web_port"
    # The editor and the linters read .nuxt
    [[ "$namespace" == core ]] || export NUXT_BUILD_DIR=".cache/nuxt-$namespace"

    pnpm --dir "$WEBLENS_ROOT/weblens-vue/weblens-nuxt" dev &
    air
}

leaks_weblens() {
    local graph_dir="$WEBLENS_ROOT/_build/leaks"
    mkdir -p "$graph_dir"

    # lite mode records allocation stacks in memory so snapshots include them
    MallocStackLogging=lite "$WEBLENS_DEBUG_BIN" &

    local server_pid=$!
    trap 'printf "\nWaiting for Weblens to exit...\n"; wait "$server_pid" || true; exit 0' INT TERM

    sleep 2
    printf "\nWeblens running under MallocStackLogging (pid %s)\n" "$server_pid"
    printf "Press \e[34mENTER\e[0m to capture a memgraph snapshot, \e[34mCtrl-C\e[0m to stop\n"

    local graph_file
    while read -r; do
        if ! kill -0 "$server_pid" 2>/dev/null; then
            printf "Weblens has exited\n"
            break
        fi

        graph_file="$graph_dir/weblens-$(date +%Y%m%d-%H%M%S).memgraph"
        leaks "$server_pid" --outputGraph="$graph_file" >/dev/null || true
        printf "Saved \e[34m%s\e[0m\n" "$graph_file"
    done

    wait "$server_pid" || true
}

namespace=core
weblens_port=""

use_embed=true
static=false
use_leaks=false
skip_build=false

while [ "${1:-}" != "" ]; do
    case "$1" in
    "--namespace")
        shift
        namespace="$1"
        ;;
    "--weblens-port")
        shift
        weblens_port="$1"
        ;;
    "--no-embed")
        use_embed=false
        ;;
    "--static")
        static=true
        ;;
    "--leaks")
        static=true
        use_leaks=true
        ;;
    "--trace")
        export WEBLENS_LOG_LEVEL=trace
        ;;
    "--skip-build")
        skip_build=true
        ;;
    "--local-agno")
        shift
        export WEBLENS_LOCAL_AGNO="$1"
        ;;
    "-h" | "--help")
        echo "$usage"
        exit 0
        ;;
    *)
        echo "Unknown argument: $1"
        echo "$usage"
        exit 1
        ;;
    esac
    shift
done

if [[ ! "$namespace" =~ ^[a-z0-9]+(-[a-z0-9]+)*$ || "$namespace" == test* ]]; then
    echo "Invalid namespace '$namespace'. Use lowercase letters, digits and hyphens. Names that start with 'test' belong to the tests."
    exit 1
fi

set_stack "$namespace" 27017
default_port=8080
if [[ "$stack_name" != core ]]; then
    mongo_port=0
    # The same at every start, a backup server stores the address of its core
    default_port=$((20000 + $(cksum <<<"$stack_name" | cut -d ' ' -f 1) % 5000))
fi

export WEBLENS_DEBUG_BIN="$WEBLENS_ROOT/_build/bin/weblens_debug-$namespace"
export WEBLENS_PORT="${weblens_port:-$default_port}"
export WEBLENS_EMBED_URI="http://127.0.0.1:5500"
export WEBLENS_DATA_PATH="$WEBLENS_ROOT/_build/fs/$stack_name/data"
export WEBLENS_CACHE_PATH="$WEBLENS_ROOT/_build/fs/$stack_name/cache"
export WEBLENS_UI_PATH=./weblens-vue/weblens-nuxt/.output/public
export WEBLENS_STATIC_CONTENT_PATH="$WEBLENS_ROOT/public"
export WEBLENS_LOG_LEVEL="${WEBLENS_LOG_LEVEL:-debug}"
export WEBLENS_LOG_FORMAT="${WEBLENS_LOG_FORMAT:-dev}"
export WEBLENS_DO_CACHE="${WEBLENS_DO_CACHE:-true}"
export WEBLENS_DO_PROFILING="${WEBLENS_DO_PROFILING:-true}"
export WEBLENS_JWT_SECRET="DEV"

export AGNO_LOG_LEVEL=warn
export AGNO_LOG_FORMAT=human

export GO_BUILD_TAGS="pdfium"

setup_agno

if is_mongo_running --stack-name "$stack_name"; then
    echo "MongoDB is already running."
else
    show_as_subtask "Launching mongo" --color green -- launch_mongo --stack-name "$stack_name" --mongo-port "$mongo_port"
fi
WEBLENS_MONGODB_URI="mongodb://127.0.0.1:$(get_mongo_port "$stack_name")/?directConnection=true"
export WEBLENS_MONGODB_URI

if [[ "$use_embed" == false ]]; then
    # Nothing listens there, so the server treats the sidecar as unavailable
    WEBLENS_EMBED_URI="http://127.0.0.1:1"
elif is_embed_running; then
    echo "Embed service is already running."
else
    show_as_subtask "Launching embed service" --color orange -- launch_embed
fi

web_port=$WEBLENS_PORT
if [[ "$static" == false ]]; then
    web_port=$((WEBLENS_PORT - 5080))
    build_frontend true
elif [[ "$skip_build" == false ]]; then
    build_frontend false
    build_weblens_binary
fi

printf "Running Weblens [%s]: web app on \e[34mhttp://%s.localhost:%s\e[0m, API on \e[34mhttp://localhost:%s\e[0m\n" \
    "$stack_name" "$stack_name" "$web_port" "$WEBLENS_PORT"

if [[ "$use_leaks" == true ]]; then
    leaks_weblens
elif [[ "$static" == true ]]; then
    exec "$WEBLENS_DEBUG_BIN"
else
    devel_weblens_locally
fi
