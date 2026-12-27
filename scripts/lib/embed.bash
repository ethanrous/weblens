#!/bin/bash

is_embed_running() {
    pgrep -f "embed.*main.py" >/dev/null
}
export -f is_embed_running

launch_embed() {
    local log="$WEBLENS_ROOT/_build/logs/embed.log"
    mkdir -p "$WEBLENS_CACHE_PATH" "$(dirname "$log")"

    # The model is public, but Hugging Face refuses the download with an expired login
    HF_HUB_DISABLE_IMPLICIT_TOKEN=1 uv run --directory "$WEBLENS_ROOT/embed" main.py >"$log" 2>&1 &

    echo "The embed sidecar is loading, see $log"
}
export -f launch_embed

stop_embed() {
    pkill -f "embed.*main.py" || true
}
export -f stop_embed
