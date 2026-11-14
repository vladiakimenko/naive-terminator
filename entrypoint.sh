#!/usr/bin/env bash

set -Eeuo pipefail

mode="${MODE:-direct}"
pids=()

cleanup() {
    for pid in "${pids[@]}"; do
        kill "$pid" 2>/dev/null || true
    done

    for pid in "${pids[@]}"; do
        wait "$pid" 2>/dev/null || true
    done
}

trap cleanup EXIT
trap 'exit 0' INT TERM

if [[ "$mode" == "upstream" ]]; then
    : "${UPSTREAM_TARGET:?UPSTREAM_TARGET is required in upstream mode}"

    /usr/local/bin/fixed-connector &
    pids+=("$!")
elif [[ "$mode" != "direct" ]]; then
    echo "TERMINATOR_MODE must be direct or upstream" >&2
    exit 1
fi

/usr/bin/caddy run \
    --config /config/Caddyfile \
    --adapter caddyfile &
pids+=("$!")

set +e
wait -n "${pids[@]}"
status=$?
set -e

# An unexpected child exit should make Docker restart the container.
if [[ "$status" -eq 0 ]]; then
    status=1
fi

exit "$status"
