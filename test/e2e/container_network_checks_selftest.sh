#!/usr/bin/env bash
# Self-test of the judgements of container_network_checks.sh (M360): which instances are chosen and when a node's network
# namespaces and addresses match its containers. Needs no cluster.   ./test/e2e/container_network_checks_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=container_network_checks.sh
source "$SCRIPT_DIR/container_network_checks.sh"
FAILURES=0

# expect compares a result. Arguments: description, wanted output, got output.
expect() {
    if [[ "$2" == "$3" ]]; then echo "PASS  $1"; return; fi
    echo "FAIL  $1: want '$2', got '$3'"; FAILURES=$((FAILURES + 1))
}

# inventory judges the given lines and prints "tidy" or the verdict.
inventory() {
    local verdict
    if verdict=$(printf '%s\n' "$@" | network_inventory_verdict); then echo tidy; else echo "$verdict"; fi
}

expect "one namespace and address per container" tidy \
    "$(inventory "container a" "container b" "namespace b" "namespace a" "address a" "address b")"
expect "a namespace without a container" "containers (<) and namespaces (>) differ: > b " \
    "$(inventory "container a" "namespace a" "namespace b" "address a")"
expect "a second address of one container" "containers (<) and addresses (>) differ: > a " \
    "$(inventory "container a" "namespace a" "address a" "address a")"
expect "a container without an address" "containers (<) and addresses (>) differ: < a " \
    "$(inventory "container a" "namespace a")"
expect "a reservation destroyed by a power cut is named, not failed" tidy \
    "$(inventory "container a" "namespace a" "address a" "address unreadable 10.1.0.7" 2>/dev/null)"
expect "a destroyed reservation does not hide a leftover" "containers (<) and addresses (>) differ: > b " \
    "$(inventory "container a" "namespace a" "address a" "address b" "address unreadable 10.1.0.7" 2>/dev/null)"
expect "nothing read is not tidy" "no container with a network was read" "$(inventory)"

# targets prints what is chosen from the instances, each "service id node state".
targets() {
    printf '%s\n' "$@" | jq -Rn '{instances: [inputs | split(" ") | {service: .[0], id: .[1], node: .[2], state: .[3]}]}' \
        | network_crash_targets "db cache" "web"
}

expect "a stateful and a stateless instance of one node" "n2 cache cache-0 web w2" \
    "$(targets "db db-0 n1 running" "cache cache-0 n2 running" "web w2 n2 running")"
expect "an instance that does not run is not chosen" "" "$(targets "db db-0 n1 running" "web w1 n1 pending")"

[[ $FAILURES -eq 0 ]] || { echo "$FAILURES case(s) failed"; exit 1; }
