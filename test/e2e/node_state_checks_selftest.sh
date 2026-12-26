#!/usr/bin/env bash
# Self-test of node_state_checks.sh (M370): the decision, and that the node is enabled again after a
# failed and a passed body. Needs no cluster.   ./test/e2e/node_state_checks_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=node_state_checks.sh
source "$SCRIPT_DIR/node_state_checks.sh"
FAILURES=0

# expect compares a text with a wanted part of it, empty for no text.
expect() {
  local description="$1" wanted="$2" got="$3"
  if [[ -z "$wanted" && -z "$got" ]] || [[ -n "$wanted" && "$got" == *"$wanted"* ]]; then
    echo "PASS  $description"
  else
    echo "FAIL  $description: got '$got', want '${wanted:-<pass>}'"
    FAILURES=$((FAILURES + 1))
  fi
}

expect "kept and disabled passes" "" "$(node_state_check_failure_reason "a b" "a b" alive disabled)"
expect "an empty node passes" "" "$(node_state_check_failure_reason "" "" alive disabled)"
expect "a re-enabled node fails" "want disabled" "$(node_state_check_failure_reason "a" "a" alive -)"
expect "a silent node fails" "want alive" "$(node_state_check_failure_reason "a" "a" unreachable disabled)"
expect "a new instance fails" "after it" "$(node_state_check_failure_reason "a" "a c" alive disabled)"
expect "a lost instance fails" "after it" "$(node_state_check_failure_reason "a b" "a" alive disabled)"

STATUS='{"nodes":[{"id":"n1","state":"alive","administrative_state":"disabled"},{"id":"n2","state":"alive"}],
 "instances":[{"id":"b","service":"whoami","node":"n1","state":"running"},{"id":"a","service":"whoami","node":"n1","state":"running"},
 {"id":"c","service":"whoami","node":"n2","state":"running"},{"id":"d","service":"whoami","node":"n1","state":"pending"}]}'
expect "instances of the node" "a b" "$(node_state_check_instances n1 <<< "$STATUS")"
expect "state of a disabled node" "alive disabled" "$(node_state_check_node n1 <<< "$STATUS")"
expect "state of an available node" "alive -" "$(node_state_check_node n2 <<< "$STATUS")"

# run_with_body runs the whole check with stubs and a body that ends with the status; the commands sent
# go to COMMANDS_FILE.
COMMANDS_FILE="$(mktemp)"
trap 'rm -f "$COMMANDS_FILE"' EXIT
run_with_body() {
  local wanted_status="$1"   # not body_status: the check has a local of that name
  : > "$COMMANDS_FILE"
  (
    WORKER1_NODE=n1
    WHOAMI_EXPECTED_INSTANCE_IDS=0
    log() { :; }
    fail() { exit 1; }
    fetch_cluster_status() { echo "$STATUS"; }
    control_plane_cca() { echo "$*" >> "$COMMANDS_FILE"; }
    node_state_check_body() { return "$wanted_status"; }
    run_node_state_check
  )
}

run_with_body 1; FAILED_STATUS=$?
expect "a failed body fails the check" "1" "$FAILED_STATUS"
expect "a failed body still enables the node" "enable-node n1" "$(cat "$COMMANDS_FILE")"
run_with_body 0; PASSED_STATUS=$?
expect "a passed body exits zero" "0" "$PASSED_STATUS"
expect "a passed body enables the node" "enable-node n1" "$(cat "$COMMANDS_FILE")"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
