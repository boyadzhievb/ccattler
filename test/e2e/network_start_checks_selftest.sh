#!/usr/bin/env bash
# Self-test of network_start_checks.sh (M372, M373): the decisions, the reading of the status, the rounds
# and their deadline, the slow sample, the failure report, and that the test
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
    set -euo pipefail
    network_start_check_slow_sample() { :; }
    network_start_check_report() { :; }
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
     fail() { echo "$*"; }; network_start_check_report() { :; }
     network_start_check_fail_unanswered missing running n1 t 10.100.2.3 10.200.0.1 80)"
expect "a network still down is told" "still no answer" "$(answers_with y n running)"
expect "a step that never ends is told" "not over after" "$(answers_with y n pending)"

# A round is up to five connections; whoami answers name the container's address.
REMOTE_ANSWER=$'IP: 127.0.0.1\nIP: 10.100.2.3'
LOCAL_ANSWER=$'IP: 127.0.0.1\nIP: 10.100.1.2'
expect "the answering container is read" "10.100.2.3" "$(network_start_check_answered_ip "$REMOTE_ANSWER")"
expect "no answer names no container" "" "$(network_start_check_answered_ip "")"

# round_of prints the result of rounds and the number of service requests. $1 is a word per service
# request: r remote answers, l local, n none; the last word stays. $2 is the number of rounds.
round_of() {
  local plan requests
  plan=$(mktemp); requests=$(mktemp)
  echo "$1" > "$plan"
  (
    set -euo pipefail
    ssh_vm() {
      [[ "$2" == *10.200.0.1* ]] || { echo "$REMOTE_ANSWER"; return; }
      echo x >> "$requests"
      case "$(next_of "$plan")" in r) echo "$REMOTE_ANSWER" ;; l) echo "$LOCAL_ANSWER" ;; *) return 7 ;; esac
    }
    for ((round = 0; round < $2; round++)); do network_start_check_ask n1 10.100.2.3 10.200.0.1 80; done
    wc -l < "$requests"
  ) | tr '\n' ' '
  rm -f "$plan" "$requests"
}

expect "a round stops at the answer from the other node" "true true 2" "$(round_of 'l r' 1)"
expect "a round stops at a connection without an answer" "true false 2" "$(round_of 'l n r' 1)"
expect "five local answers end a round" "true false 5" "$(round_of l 1)"
expect "five misses, then a hit in a later round" "true false true true 6" "$(round_of 'l l l l l r' 2)"

# restart_with runs the first answers with a real round. Arguments: the plan of round_of, seconds each
# service request takes.
restart_with() {
  local plan slowness="$2"
  plan=$(mktemp)
  echo "$1" > "$plan"
  (
    set -euo pipefail
    NETWORK_START_CHECK_ANSWER_SECONDS=1; NETWORK_START_CHECK_END_SECONDS=1; NETWORK_START_CHECK_POLL_SECONDS=0.1
    NETWORK_START_CHECK_RESTARTED_MS=$(network_start_check_now_ms)
    log() { :; }
    fail() { echo "$*"; exit 1; }
    network_start_check_report() { :; }
    network_start_check_init_runs() { return 1; }
    network_start_check_instance_runs() { true; }
    ssh_vm() {
      [[ "$2" == *10.200.0.1* ]] || { echo "$REMOTE_ANSWER"; return; }
      sleep "$slowness"
      case "$(next_of "$plan")" in r) echo "$REMOTE_ANSWER" ;; l) echo "$LOCAL_ANSWER" ;; *) return 7 ;; esac
    }
    network_start_check_first_answers n1 t 10.100.2.3 10.200.0.1 80 && echo passed
  )
  rm -f "$plan"
}

expect "a hit in a later round passes within the limit" "passed" "$(restart_with 'l l l l l r' 0)"
expect "an answer in time passes" "passed" "$(restart_with r 0)"
expect "a late answer is refused although its round began in time" "came only after" "$(restart_with r 1.2)"
expect "a late answer while the step runs is refused" "came only after" "$(
  NETWORK_START_CHECK_ANSWER_SECONDS=1
  log() { :; }
  fail() { echo "$*"; exit 1; }
  network_start_check_report() { :; }
  network_start_check_init_runs() { true; }
  network_start_check_ask() { sleep 1.2; echo "true true"; }
  network_start_check_answers_while_held n1 t 10.100.2.3 10.200.0.1 80)"

TWO_RUNNING="$STATUS"
ONE_RUNNING='{"instances":[{"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"}]}'

# sample_with runs the slow sample. Arguments: the status, a word per connection as in round_of or u for
# an address of no running instance.
sample_with() {
  local plan status="$1"
  plan=$(mktemp)
  echo "$2" > "$plan"
  (
    set -euo pipefail
    NETWORK_START_CHECK_SAMPLE_PAUSE=0
    log() { echo "$*"; }
    fail() { echo "$*"; exit 1; }
    network_start_check_report() { :; }
    fetch_cluster_status() { echo "$status"; }
    ssh_vm() {
      case "$(next_of "$plan")" in
        r) echo "$REMOTE_ANSWER" ;; l) echo "$LOCAL_ANSWER" ;; u) echo "IP: 10.100.7.7" ;; *) return 7 ;;
      esac
    }
    network_start_check_slow_sample n1 10.200.0.1 80
  )
  rm -f "$plan"
}

expect "two instances answer the slow sample" "reached 2 instances" "$(sample_with "$TWO_RUNNING" 'l l l r')"
expect "always the same instance is refused" "reached 1 of 2" "$(sample_with "$TWO_RUNNING" l)"
expect "no answer at all is refused" "reached 0 of 2" "$(sample_with "$TWO_RUNNING" n)"
expect "an address of no instance does not count" "reached 1 of 2" "$(sample_with "$TWO_RUNNING" 'l u')"
expect "one running instance is not proven" "not proven: whoami has 1" "$(sample_with "$ONE_RUNNING" l)"

# report_with prints the failure report for the data plane $1.
report_with() {
  local answers
  answers=$(mktemp)
  (
    DATAPLANE_TYPE="$1"
    NETWORK_START_CHECK_ANSWERS_FILE="$answers"
    NETWORK_START_CHECK_RESTARTED_MS=$(network_start_check_now_ms)
    fail() { echo "$*"; }
    fetch_cluster_status() { echo "$STATUS"; }
    ssh_vm() {
      case "$2" in
        *curl*) echo "$LOCAL_ANSWER" ;;
        *"nft list table ip cca"*"iptables-save -t nat"*) echo "table ip cca { the rules }" ;;
      esac
    }
    network_start_check_get service n1 http://10.200.0.1:80/ >/dev/null
    network_start_check_fail n1 "why"
  ) 2>&1
  rm -f "$answers"
}

expect "a failure shows who answered" "service 10.100.1.2" "$(report_with nftables)"
expect "a failure shows the rules" "table ip cca { the rules }" "$(report_with nftables)"
expect "a failure shows the instances" "c 10.100.2.3 n2 running" "$(report_with iptables)"
expect "with eBPF the report says so" "rules are in BPF maps" "$(report_with ebpf)"
expect "and the check fails with the reason" "network-before-init FAILED: why" "$(report_with ebpf)"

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
