#!/usr/bin/env bash
# Self-test of agent_restart_traffic_checks.sh (M379): the judgement, the reading of the status, the connection
# counter, and that nodes are enabled and services removed after a passed, failed and interrupted body.
# Needs no cluster.   ./test/e2e/agent_restart_traffic_checks_selftest.sh
# The stubs below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=agent_restart_traffic_checks.sh
source "$SCRIPT_DIR/agent_restart_traffic_checks.sh"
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

STATUS='{"networking":[{"service":"agent-restart-traffic","vip":"10.200.0.9","port":80}],
 "instances":[{"id":"b","service":"agent-restart-traffic","node":"w2","state":"running"},
 {"id":"a","service":"agent-restart-traffic","node":"w1","state":"running"},
 {"id":"c","service":"agent-restart-traffic","node":"c1","state":"pending"},
 {"id":"d","service":"whoami","node":"c1","state":"running"}]}'
expect "the nodes of the running instances" "w1 w2" \
  "$(agent_restart_check_running_nodes agent-restart-traffic <<< "$STATUS")"
expect "no running instance" "" "$(agent_restart_check_running_nodes other <<< "$STATUS")"
expect "the service address" "10.200.0.9 80" "$(agent_restart_check_address <<< "$STATUS")"

ALL="attempts=450 failed=0"
expect "a clean measurement passes" "" "$(agent_restart_check_failure_reason "$ALL" true true)"
expect "one failed connection fails" "1 of 450" \
  "$(agent_restart_check_failure_reason "attempts=450 failed=1" true true)"
expect "a failure counts also when the step did not run" "3 of 450" \
  "$(agent_restart_check_failure_reason "attempts=450 failed=3" false false)"
expect "too few connections prove nothing" "not proven" \
  "$(agent_restart_check_failure_reason "attempts=12 failed=0" true true)"
expect "no output proves nothing" "not proven" "$(agent_restart_check_failure_reason "" true true)"
expect "no init step at the restart" "not proven" "$(agent_restart_check_failure_reason "$ALL" false true)"
expect "no init step after the restart" "not proven" "$(agent_restart_check_failure_reason "$ALL" true false)"

# The wait for one instance on each worker.
status_on() {
  local node instances=""
  for node in "$@"; do instances+="{\"service\":\"agent-restart-traffic\",\"node\":\"$node\",\"state\":\"running\"},"; done
  echo "{\"instances\":[${instances%,}]}"
}
# wait_nodes prints what the wait for "w1 w2" says when the instances run on the given nodes.
wait_nodes() {
  ( fetch_cluster_status() { status_on "${NODES[@]}"; }; fail() { echo "$*"; exit 1; }
    NODES=("$@"); agent_restart_check_wait_nodes "w1 w2" 0 )
}
expect "one instance on each worker" "" "$(wait_nodes w2 w1)"
expect "none on one worker is not proven" "not proven" "$(wait_nodes w1)"
expect "both on one worker are not proven" "they run on 'w1 w1'" "$(wait_nodes w1 w1)"

# The counter with a stubbed curl that fails every third request.
COUNTER_FILE=$(mktemp)
curl() { echo x >> "$COUNTER_FILE"; (( $(grep -c . "$COUNTER_FILE") % 3 != 0 )); }
expect "the counter counts attempts and failures" "attempts=6 failed=" \
  "$(agent_restart_check_hammer http://x 1 6)"
unset -f curl
rm -f "$COUNTER_FILE"

# ssh_vm of the age check answers with AGE.
ssh_vm() { [[ -n "$AGE" ]] && echo "  $AGE"; }
WORKER1_NODE=w1
AGE=5; expect "a young init process runs" "0" "$(agent_restart_check_init_runs 10; echo $?)"
AGE=50; expect "an older one is from before the restart" "1" "$(agent_restart_check_init_runs 10; echo $?)"
AGE=""; expect "no process" "1" "$(agent_restart_check_init_runs 10; echo $?)"
unset -f ssh_vm

WORK_DIRECTORY="$(mktemp -d)"
trap 'rm -r "$WORK_DIRECTORY"' EXIT
COMMANDS_FILE="$WORK_DIRECTORY/commands"
# run_with_body runs the whole check with a stubbed control plane; the body disables a node and applies, then
# is "pass", "fail" or "interrupt" (the run is terminated while the body runs).
run_with_body() {
  local wanted_body="$1"
  : > "$COMMANDS_FILE"
  bash -c '
    source "$1/agent_restart_traffic_checks.sh"
    commands="$2" wanted_body="$3"
    CTRL_NODE=c1 WORKER1_NODE=w1 WORKER2_NODE=w2
    log() { :; }
    fail() { echo "$*" >&2; exit 1; }
    control_plane_cca() { echo "$*" >> "$commands"; }
    fetch_cluster_status() { echo "{\"instances\":[]}"; }
    agent_restart_check_body() {
      agent_restart_check_disable c1
      AGENT_RESTART_CHECK_APPLIED=true
      [[ "$wanted_body" != interrupt ]] || { kill -TERM "$$"; sleep 1; }
      [[ "$wanted_body" == pass ]]
    }
    trap agent_restart_traffic_cleanup_on_exit EXIT   # as the exit handler of cluster_test.sh
    run_agent_restart_traffic_check
  ' run "$SCRIPT_DIR" "$COMMANDS_FILE" "$wanted_body" 2>/dev/null
}

# cleaned prints "clean" when both services were scaled to 0 and every node enabled.
cleaned() {
  local wanted
  for wanted in "scale agent-restart-traffic 0" "scale agent-restart-hold 0" "enable-node c1" "enable-node w1" \
      "enable-node w2"; do
    grep -qxF "$wanted" "$COMMANDS_FILE" || return 0
  done
  echo clean
}

run_with_body pass; expect "a passed body exits zero" "0" "$?"
expect "a passed body leaves nothing" "clean" "$(cleaned)"
run_with_body fail; expect "a failed body fails the check" "1" "$?"
expect "a failed body leaves nothing" "clean" "$(cleaned)"
run_with_body interrupt; INTERRUPTED_STATUS=$?
expect "an interrupted run does not pass" "yes" "$([[ $INTERRUPTED_STATUS -ne 0 ]] && echo yes)"
expect "an interrupted run leaves nothing" "clean" "$(cleaned)"

# The wait for a scaled-down service (scale_down_wait.sh): it succeeds with no instance left, and not otherwise.
# waits prints the result of the wait for the services a and b when the status is $2 (empty: the request fails);
# $1 is the state that does not count.
waits() {
  ( fetch_cluster_status() { [[ -n "$ANSWER" ]] && echo "$ANSWER"; }
    ANSWER="$2"; scale_down_wait 0 0 "$1" a b; echo "$?" )
}
LEFT='{"instances":[{"service":"b","state":"stopped"},{"service":"c","state":"running"}]}'
expect "no instance left" "0" "$(waits stopped '{"instances":[]}')"
expect "stopped and other services do not count" "0" "$(waits stopped "$LEFT")"
expect "a stopped instance counts when no state is ignored" "1" "$(waits "" "$LEFT")"
expect "an instance left ends at the time limit" "1" "$(waits stopped '{"instances":[{"service":"a","state":"pending"}]}')"
expect "a failed status request is not zero" "1" "$(waits stopped "")"
expect "an unreadable status is not zero" "1" "$(waits stopped "not json" 2>/dev/null)"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
