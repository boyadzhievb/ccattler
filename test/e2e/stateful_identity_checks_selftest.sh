#!/usr/bin/env bash
# Self-test of the judgements of stateful_identity_checks.sh (M356): what counts as waiting for a node and as back.
# Needs no cluster.   ./test/e2e/stateful_identity_checks_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=stateful_identity_checks.sh
source "$SCRIPT_DIR/stateful_identity_checks.sh"
FAILURES=0
SERVICES="metadata-db redis"

# expect compares a result. Arguments: description, wanted output, got output.
expect() {
    if [[ "$2" == "$3" ]]; then echo "PASS  $1"; return; fi
    echo "FAIL  $1: want '$2', got '$3'"; FAILURES=$((FAILURES + 1))
}

# instance prints one instance of the status. Arguments: id, service, state, node, reason.
instance() {
    jq -cn --arg id "$1" --arg service "$2" --arg state "$3" --arg node "$4" --arg reason "${5:-}" \
        '{id: $id, service: $service, state: $state, node: $node, status_reason: $reason}'
}

# status prints an /api/status of the given instances.
status() {
    printf '%s\n' "$@" | jq -cs '{instances: .}'
}

# judge runs a verdict on the status and prints "ok" or what it says. Arguments: status, verdict function, arguments.
judge() {
    local input="$1" verdict
    shift
    if verdict=$("$@" <<< "$input"); then echo ok; else echo "$verdict"; fi
}

BEFORE=$'metadata-db-0 worker-1\nredis-0 worker-2'
WAITING="waiting for node worker-1, which is unreachable and may still run it"
DB_RUNS=$(instance metadata-db-0 metadata-db running worker-1)
DB_WAITS=$(instance metadata-db-0 metadata-db failed worker-1 "$WAITING")
REDIS=$(instance redis-0 redis running worker-2)
OTHER=$(instance ab12 whoami running worker-1)

expect "the snapshot leaves out other services and stopped instances" "$BEFORE" \
    "$(status "$REDIS" "$DB_RUNS" "$OTHER" "$(instance 9f9f redis stopped worker-1)" | stateful_identity_snapshot "$SERVICES")"
expect "waiting under its name" ok \
    "$(judge "$(status "$DB_WAITS" "$REDIS")" stateful_identity_down_verdict "$SERVICES" "$BEFORE" worker-1)"
expect "still shown running" "metadata-db-0 is running: " \
    "$(judge "$(status "$DB_RUNS" "$REDIS")" stateful_identity_down_verdict "$SERVICES" "$BEFORE" worker-1)"
expect "replaced by a random ID" \
    "instances were 'metadata-db-0 worker-1, redis-0 worker-2', are 'c0de worker-2, redis-0 worker-2'" \
    "$(judge "$(status "$(instance c0de metadata-db running worker-2)" "$REDIS")" \
        stateful_identity_down_verdict "$SERVICES" "$BEFORE" worker-1)"
expect "back under its name" ok \
    "$(judge "$(status "$DB_RUNS" "$REDIS")" stateful_identity_back_verdict "$SERVICES" "$BEFORE")"
expect "not running yet" "metadata-db-0 is failed" \
    "$(judge "$(status "$DB_WAITS" "$REDIS")" stateful_identity_back_verdict "$SERVICES" "$BEFORE")"
expect "back on another node" \
    "instances were 'metadata-db-0 worker-1, redis-0 worker-2', are 'metadata-db-0 worker-2, redis-0 worker-2'" \
    "$(judge "$(status "$(instance metadata-db-0 metadata-db running worker-2)" "$REDIS")" \
        stateful_identity_back_verdict "$SERVICES" "$BEFORE")"

[[ $FAILURES -eq 0 ]] || { echo "$FAILURES failed"; exit 1; }
echo "all passed"
