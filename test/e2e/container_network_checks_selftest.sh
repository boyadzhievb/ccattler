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
    "$(inventory "container a" "container b" "namespace b" "namespace a" "address a 10.1.0.2" "address b 10.1.0.3")"
expect "a namespace without a container" "containers (<) and namespaces (>) differ: > b " \
    "$(inventory "container a" "namespace a" "namespace b" "address a 10.1.0.2")"
expect "a second address of one container" "containers (<) and addresses (>) differ: > a " \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address a 10.1.0.3" "placed a")"
expect "a container without an address" "containers (<) and addresses (>) differ: < a " \
    "$(inventory "container a" "namespace a")"
expect "a placed instance without a container keeps its address" tidy \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address p 10.1.0.3" "placed a" "placed p")"
expect "a placed instance with two addresses" "containers (<) and addresses (>) differ: > p " \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address p 10.1.0.3" "address p 10.1.0.4" "placed p")"
expect "an address of an instance that is not placed" "containers (<) and addresses (>) differ: > g " \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address g 10.1.0.3" "placed a")"
expect "a reservation destroyed by a power cut is named, not failed" tidy \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address unreadable 10.1.0.7" 2>/dev/null)"
expect "a destroyed reservation does not hide a leftover" "containers (<) and addresses (>) differ: > b " \
    "$(inventory "container a" "namespace a" "address a 10.1.0.2" "address b 10.1.0.3" \
        "address unreadable 10.1.0.7" 2>/dev/null)"
expect "nothing read is not tidy" "no container with a network was read" "$(inventory)"

# address prints the instance's addresses in the inventory lines. Arguments: id, lines.
address() {
    local instance_id="$1"; shift
    printf '%s\n' "$@" | network_crash_address "$instance_id"
}

expect "the address of an instance" "10.1.0.2" "$(address a "address b 10.1.0.3" "address a 10.1.0.2" "container a")"
expect "another address is another answer" "10.1.0.9" "$(address a "address a 10.1.0.9")"
expect "no address" "" "$(address a "container a")"

# targets prints what is chosen from the instances, each "service id node state".
targets() {
    printf '%s\n' "$@" | jq -Rn '{instances: [inputs | split(" ") | {service: .[0], id: .[1], node: .[2], state: .[3]}]}' \
        | network_crash_targets "db cache" "web"
}

expect "a stateful and a stateless instance of one node" "n2 cache cache-0 web w2" \
    "$(targets "db db-0 n1 running" "cache cache-0 n2 running" "web w2 n2 running")"
expect "an instance that does not run is not chosen" "" "$(targets "db db-0 n1 running" "web w1 n1 pending")"

expect "the MAC of an interface" "02:42:0a:64:01:05" "$(echo '2: eth0@if7: <UP> mtu 1500 state UP \    link/ether 02:42:0a:64:01:05 brd ff:ff:ff:ff:ff:ff link-netnsid 0' | network_crash_mac)"
expect "no interface, no MAC" "" "$(echo 'Device "eth0" does not exist.' | network_crash_mac)"

# answered prints whether the output of a connect is an answer.
answered() {
    if printf '%s\n' "$@" | network_crash_answered; then echo answered; else echo silent; fi
}

expect "a refused connect is an answer" answered \
    "$(answered "bash: connect: Connection refused" "bash: /dev/tcp/10.1.0.2/1: Connection refused" "exit 1")"
expect "an accepted connect is an answer" answered "$(answered "exit 0")"
expect "a timeout is no answer" silent "$(answered "exit 124")"
expect "no route is no answer" silent "$(answered "bash: connect: No route to host" "exit 1")"
expect "a failed ssh is no answer" silent "$(answered "")"

# answers runs the wait against a stand-in for ssh_vm that gives the output, and notes the commands.
# shellcheck disable=SC2317 # the stand-ins are called by network_crash_answers
answers() {
    (
        ssh_vm() { echo "$1: $2" >&2; echo "$STAND_IN"; }
        sleep() { :; }
        # shellcheck disable=SC2034 # read by network_crash_answers
        NETWORK_CRASH_ANSWER_LIMIT=0
        network_crash_answers node-1 "$1" 10.1.0.2 && echo answered || echo silent
    )
}

expect "an address that answers" answered "$(STAND_IN="exit 0" answers "" 2>/dev/null)"
expect "an address that does not answer in time" silent "$(STAND_IN="exit 124" answers "" 2>/dev/null)"
expect "a connect from a container is made in its namespace" 1 \
    "$(STAND_IN="exit 0" answers web-a 2>&1 >/dev/null | grep -c 'ip netns exec cca-web-a .*/dev/tcp/10.1.0.2/1')"
expect "the observer is a third container" "c" \
    "$(printf '%s\n' "container a" "namespace c" "container b" "container c" | network_crash_observer a b)"

[[ $FAILURES -eq 0 ]] || { echo "$FAILURES case(s) failed"; exit 1; }
