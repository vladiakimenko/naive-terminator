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

case "$mode" in
    direct)
        ;;

    upstream|relay)
        : "${UPSTREAM_TARGET:?UPSTREAM_TARGET is required in ${mode} mode}"

        /usr/local/bin/fixed-connector &
        pids+=("$!")
        ;;

    *)
        echo "MODE must be direct, upstream or relay" >&2
        exit 1
        ;;
esac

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
