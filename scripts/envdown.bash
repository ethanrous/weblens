#!/bin/bash
set -euo pipefail

# Stop services and clean up environment for development

source ./scripts/lib/all.bash

ignore=""
while [ "${1:-}" != "" ]; do
    case "$1" in
    "--ignore")
        shift
        ignore="$1"
        ;;
    *) ;;
    esac
    shift
done

while IFS=$'\t' read -r mongo_stack compose_file; do
    # A stack whose compose file is gone belongs to a removed worktree
    if [[ -e "$compose_file" ]] && [[ ! "$compose_file" -ef ./docker/mongo.compose.yaml ]]; then
        echo "Skipping teardown of mongo stack: '$mongo_stack' (belongs to $compose_file)"
        continue
    fi
    if [[ "$mongo_stack" == "$ignore" ]]; then
        echo "Skipping teardown of mongo stack: '$mongo_stack' (ignored)"
        continue
    fi
    cleanup_mongo --stack-name "$mongo_stack"
done < <(docker compose ls --all --format json | jq -r '.[] | (.Name | capture("^weblens-(?<stack>.+)-mongo$").stack) + "\t" + .ConfigFiles')

if is_embed_running; then
    stop_embed
elif is_embed_running --containerized false; then
    stop_embed
else
    echo "Embed service is not running."
fi
