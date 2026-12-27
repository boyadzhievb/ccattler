#!/usr/bin/env bash
# Self-test of network_start_checks.sh (M372): the decisions, the reading of the status, and that the test
# service is removed after a failed and a passed body. Needs no cluster.
#   ./test/e2e/network_start_checks_selftest.sh
# The stubs and the limits below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=network_start_checks.sh
source "$SCRIPT_DIR/network_start_checks.sh"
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

expect "both answers are none missing" "" "$(network_start_check_missing_answer true true)"
expect "no direct answer is named" "own address" "$(network_start_check_missing_answer false true)"
expect "no service answer is named" "service address" "$(network_start_check_missing_answer true false)"
expect "answers while held pass" "" "$(network_start_check_second_failure_reason true true true true)"
expect "a step not begun is not a network failure" "did not begin" \
  "$(network_start_check_second_failure_reason false false false false)"
expect "an ended init step is not proven" "ended before" \
  "$(network_start_check_second_failure_reason true false false false)"
expect "answers gone while held are lost" "lost while" "$(network_start_check_second_failure_reason true true true false)"

STATUS='{"networking":[{"service":"whoami","vip":"10.200.0.1","port":80}],
 "instances":[{"id":"t","service":"network-start-check","node":"n1","state":"pending","status_reason":"init:0/1 sleep 75"},
 {"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"},
 {"id":"c","service":"whoami","node":"n2","state":"running","ip":"10.100.2.3"}]}'
expect "the holder" "t n1" "$(network_start_check_holder <<< "$STATUS")"
expect "no holder once it runs" "" "$(network_start_check_holder <<< "${STATUS//pending/running}")"
expect "no holder while it waits for the network" "" \
  "$(network_start_check_holder <<< "${STATUS//init:0\/1 sleep 75/waiting for the node\'s network: x}")"
expect "the backend is on another node" "c 10.100.2.3" "$(network_start_check_remote_backend n1 <<< "$STATUS")"
expect "no backend elsewhere" "" "$(network_start_check_remote_backend n1 <<< "${STATUS//n2/n1}")"
expect "the service address" "10.200.0.1 80" "$(network_start_check_address <<< "$STATUS")"

ANSWER=$'Hostname: c\nIP: 127.0.0.1\nIP: 10.100.2.3'
network_start_check_names_ip 10.100.2.3 "$ANSWER"; expect "the answer names the container" "0" "$?"
network_start_check_names_ip 10.100.2.30 "$ANSWER"; expect "another address is not named" "1" "$?"

# init_runs_with tells whether the init step counts as running, with a process of the given age in seconds.
init_runs_with() {
  local pretended_age="$1"
  (
    fetch_cluster_status() { echo "$STATUS"; }
    ssh_vm() { echo "  $pretended_age"; }
    network_start_check_init_runs n1 t 10 && echo yes || echo no
  )
}
expect "a process of the new agent counts" "yes" "$(init_runs_with 4)"
expect "a process from before the restart does not" "no" "$(init_runs_with 40)"
expect "no process does not" "no" "$(init_runs_with '')"

# next_of prints the next word of the plan in the file $1; the last word stays.
next_of() {
  local words
  read -r -a words < "$1"
  [[ "${#words[@]}" -le 1 ]] || echo "${words[*]:1}" > "$1"
  echo "${words[0]}"
}

# answers_with runs the two questions after a restart. Arguments: whether the init step runs at each look
# (y/n), whether the network answers at each question (y/n), the instance's state after a missed answer.
answers_with() {
  local init_plan network_plan instance_state="$3"
  init_plan=$(mktemp); network_plan=$(mktemp)
  echo "$1" > "$init_plan"; echo "$2" > "$network_plan"
  (
    NETWORK_START_CHECK_ANSWER_SECONDS=1; NETWORK_START_CHECK_BEGIN_SECONDS=1
    NETWORK_START_CHECK_END_SECONDS=1; NETWORK_START_CHECK_POLL_SECONDS=0.2
    log() { :; }
    fail() { echo "$*"; exit 1; }
    ssh_vm() { :; }
    fetch_cluster_status() { echo "{\"instances\":[{\"id\":\"t\",\"state\":\"$instance_state\"}]}"; }
    network_start_check_init_runs() { [[ "$(next_of "$init_plan")" == "y" ]]; }
    network_start_check_ask() {
      if [[ "$(next_of "$network_plan")" == "y" ]]; then echo "true true"; else echo "false false"; fi
    }
    network_start_check_answers n1 t 10.100.2.3 10.200.0.1 80 && echo passed
  )
  rm -f "$init_plan" "$network_plan"
}

expect "answers, then answers while held" "passed" "$(answers_with y y pending)"
expect "a step that begins later is waited for" "passed" "$(answers_with 'n n y' y pending)"
expect "a step that never begins" "did not begin" "$(answers_with n y pending)"
expect "a step that ends before the second answer" "ended before" "$(answers_with 'y y n' y pending)"
expect "a network lost while the step runs" "lost while" "$(answers_with y 'y n' pending)"
expect "no answer in time fails, whether the step ran or not" "did not answer within" "$(answers_with n n running)"
expect "and says the step was not running" "was not running then" "$(answers_with n n running)"
expect "and says the step was running" "was running then" "$(answers_with y n running)"
expect "an answer after the step's end is told" "after the init step ended: both answers came" \
  "$(network_start_check_instance_runs() { true; }; network_start_check_ask() { echo "true true"; }
     fail() { echo "$*"; }
     network_start_check_fail_unanswered missing running n1 t 10.100.2.3 10.200.0.1 80)"
expect "a network still down is told" "still no answer" "$(answers_with y n running)"
expect "a step that never ends is told" "not over after" "$(answers_with y n pending)"

# run_with_body runs the whole check with stubs and a body that ends with the status; the commands sent
# go to COMMANDS_FILE.
COMMANDS_FILE="$(mktemp)"
trap 'rm -f "$COMMANDS_FILE"' EXIT
run_with_body() {
  local wanted_status="$1"
  : > "$COMMANDS_FILE"
  (
    log() { :; }
    fail() { exit 1; }
    fetch_cluster_status() { echo '{"instances":[]}'; }
    control_plane_cca() { echo "$*" >> "$COMMANDS_FILE"; }
    network_start_check_body() { return "$wanted_status"; }
    run_network_start_check
  )
}

run_with_body 1; FAILED_STATUS=$?
expect "a failed body fails the check" "1" "$FAILED_STATUS"
expect "a failed body still removes the service" "scale network-start-check 0" "$(cat "$COMMANDS_FILE")"
run_with_body 0; PASSED_STATUS=$?
expect "a passed body exits zero" "0" "$PASSED_STATUS"
expect "a passed body removes the service" "scale network-start-check 0" "$(cat "$COMMANDS_FILE")"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
