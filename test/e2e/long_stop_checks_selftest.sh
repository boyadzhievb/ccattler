#!/usr/bin/env bash
# Self-test of long_stop_checks.sh (M381): the judgement, the reading of the status, the whole run on a stubbed
# cluster that holds the node up or not, and that nothing is left after a passed, failed and interrupted body.
# Needs no cluster.   ./test/e2e/long_stop_checks_selftest.sh
# The stubs below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=long_stop_checks.sh
source "$SCRIPT_DIR/long_stop_checks.sh"
FAILURES=0

# expect compares a text with a wanted part of it, empty for no text.
expect() {
  local description="$1" wanted="$2" got="$3"
  if [[ -z "$wanted" && -z "$got" ]] || [[ -n "$wanted" && "$got" == *"$wanted"* ]]; then
    echo "PASS  $description"
  else
    echo "FAIL  $description: got '$got', want '${wanted:-<nothing>}'"
    FAILURES=$((FAILURES + 1))
  fi
}

# verdict judges a look at the witness on node w1, with the limit 45.
verdict() { long_stop_check_verdict "$1" "$2" w1 "$3" "$4" 45; }
expect "running beside the old container passes" "pass" "$(verdict running w1 alive 12)"
expect "pending before the limit is open" "" "$(verdict pending w1 alive 44)"
expect "pending at the limit fails" "is 'pending' after 45 s" "$(verdict pending w1 alive 45)"
expect "the old container gone proves nothing" "not proven" "$(verdict running w1 gone 12)"
expect "gone before the limit proves nothing" "not proven" "$(verdict pending w1 gone 3)"
expect "an unknown process is open before the limit" "" "$(verdict running w1 "" 3)"
expect "an unknown process at the limit proves nothing" "not proven" "$(verdict running w1 "" 45)"
expect "no witness placed proves nothing" "not proven" "$(verdict "" "" alive 45)"
expect "a witness elsewhere proves nothing" "not proven" "$(verdict running w2 alive 45)"

STATUS='{"instances":[{"id":"b","service":"long-stop-witness","node":"w1","state":"pending"},
 {"id":"a","service":"long-stop-witness","node":"w1","state":"stopped"},
 {"id":"c","service":"long-stop-check","state":"pending"}]}'
expect "the instance that is not stopped" "b pending w1" \
  "$(long_stop_check_instance long-stop-witness <<< "$STATUS")"
expect "an instance without a node" "c pending -" "$(long_stop_check_instance long-stop-check <<< "$STATUS")"
expect "no instance" "" "$(long_stop_check_instance other <<< "$STATUS")"

WORK_DIRECTORY="$(mktemp -d)"
trap 'rm -r "${WORK_DIRECTORY:?}"' EXIT

# run_check runs the whole check on a stubbed cluster. $1 is the scenario: "free" starts the witness at once, "held"
# only after the old process is gone, "quick" ends the old process with its stop, "deaf" never logs the signal,
# "interrupt" terminates the run while the stop is under way. What was done is in the commands file.
run_check() {
  : > "$WORK_DIRECTORY/commands"
  rm -f "${WORK_DIRECTORY:?}/process" "${WORK_DIRECTORY:?}/scaled" "${WORK_DIRECTORY:?}/witness"
  bash -c '
    source "$1/long_stop_checks.sh"
    work="$2" scenario="$3"
    CTRL_NODE=c1 WORKER1_NODE=w1 WORKER2_NODE=w2 WORKLOADS_DIR=/none
    LONG_STOP_CHECK_LIMIT=1 LONG_STOP_CHECK_TIMEOUT=2 LONG_STOP_CHECK_POLL_SECONDS=0.1
    log() { :; }
    fail() { echo "$*" >&2; exit 1; }
    scp_to_vm() { :; }
    control_plane_cca() {
      echo "$*" >> "$work/commands"
      case "$*" in
        "scale long-stop-check 0") touch "$work/scaled"; [[ "$scenario" != quick ]] || rm -f "${work:?}/process" ;;
        "scale long-stop-witness 1") touch "$work/witness" ;;
        "scale long-stop-witness 0") rm -f "${work:?}/witness" ;;
      esac
    }
    ssh_vm() {
      case "$2" in
        *"cca apply"*) touch "$work/process" ;;
        pgrep*) [[ -e "$work/process" ]] && echo alive || echo gone ;;
        *pkill*) echo pkill >> "$work/commands"; rm -f "${work:?}/process" ;;
        *grep*) [[ "$scenario" != interrupt ]] || { kill -TERM "$$"; sleep 1; exit 1; }; [[ "$scenario" != deaf ]] ;;
      esac
    }
    fetch_cluster_status() {
      local instances="" state=pending
      [[ "$scenario" == held && -e "$work/process" ]] || state=running
      [[ -e "$work/scaled" && ! -e "$work/process" ]] \
        || instances="{\"id\":\"a\",\"service\":\"long-stop-check\",\"node\":\"w1\",\"state\":\"running\"}"
      [[ ! -e "$work/witness" ]] || instances+="${instances:+,}{\"id\":\"b\",\"service\":\"long-stop-witness\","
      [[ ! -e "$work/witness" ]] || instances+="\"node\":\"w1\",\"state\":\"$state\"}"
      echo "{\"instances\":[$instances]}"
    }
    trap long_stop_cleanup_on_exit EXIT   # as the exit handler of cluster_test.sh
    run_long_stop_check
  ' run "$SCRIPT_DIR" "$WORK_DIRECTORY" "$1" 2> "$WORK_DIRECTORY/errors"
}

# cleaned prints "clean" when both services were scaled to 0, every node enabled and the process killed.
cleaned() {
  local wanted
  for wanted in "scale long-stop-check 0" "scale long-stop-witness 0" "enable-node c1" "enable-node w2" pkill; do
    grep -qxF "$wanted" "$WORK_DIRECTORY/commands" || return 0
  done
  [[ -e "$WORK_DIRECTORY/process" || -e "$WORK_DIRECTORY/witness" ]] || echo clean
}

run_check free; expect "a node that goes on passes" "0" "$?"
expect "a passed run leaves nothing" "clean" "$(cleaned)"
run_check held; expect "a held node fails" "1" "$?"
expect "a held node is named" "is 'pending'" "$(cat "$WORK_DIRECTORY/errors")"
expect "a failed run leaves nothing" "clean" "$(cleaned)"
run_check quick; expect "a stop that ends at once does not pass" "1" "$?"
expect "it is not proven" "not proven" "$(cat "$WORK_DIRECTORY/errors")"
run_check deaf; expect "no sign of the stop does not pass" "1" "$?"
expect "it is not proven either" "did not begin" "$(cat "$WORK_DIRECTORY/errors")"
expect "that run leaves nothing" "clean" "$(cleaned)"
run_check interrupt; INTERRUPTED_STATUS=$?
expect "an interrupted run does not pass" "yes" "$([[ $INTERRUPTED_STATUS -ne 0 ]] && echo yes)"
expect "an interrupted run leaves nothing" "clean" "$(cleaned)"

# The never-started container check.
unstarted() { unstarted_check_verdict "$1" "$2" w1 "$3" "$4" 15 "$5"; }
expect "running with the container gone passes" "pass" "$(unstarted running w1 gone 9 none)"
expect "a container that is there is open before the limit" "" "$(unstarted running w1 there 14 none)"
expect "a container that stays fails" "is still there 15 s" "$(unstarted running w1 held 15 none)"
expect "a pending witness fails at the limit" "is 'pending'" "$(unstarted pending w1 gone 15 none)"
expect "a waiting witness names the container" "while the never-started" "$(unstarted pending w1 held 15 none)"
expect "a late witness fails" "only 16 s after" "$(unstarted running w1 gone 16 none)"
expect "a refused start fails at once" "refused by the start lock" "$(unstarted running w1 gone 3 "lock is held")"
expect "an unread journal is open before the limit" "" "$(unstarted running w1 gone 9 "")"
expect "an unread journal proves nothing" "not proven" "$(unstarted running w1 gone 15 "")"
expect "an unknown container proves nothing" "not proven" "$(unstarted running w1 "" 15 none)"
expect "no witness placed proves nothing either" "not proven" "$(unstarted "" "" gone 15 none)"

# The pattern meets the message of the runtime's lock, for both start locks.
refusal_in() { grep -cE "$UNSTARTED_CHECK_REFUSAL" <<< "$1"; }
for lock in container-start.lock instance-start-web-0; do
  expect "a held $lock is seen" "1" "$(refusal_in "network lock /run/ccattler/$lock is held: context deadline")"
done
expect "another lock is not" "0" "$(refusal_in "network lock /run/ccattler/network.lock is held: deadline")"

# run_unstarted runs the whole check on a stubbed cluster. $1 is the scenario: "free" removes the container when the
# agent starts; "held" keeps it, its stop under way, and the witness waits; "refused" removes it but logs a refused
# start; "unseen" shows no stop; "missed" never catches the start; "interrupt" terminates the run with the agent
# stopped.
run_unstarted() {
  : > "$WORK_DIRECTORY/commands"
  rm -f "${WORK_DIRECTORY:?}/container" "${WORK_DIRECTORY:?}/agent-up" "${WORK_DIRECTORY:?}/witness"
  rm -f "${WORK_DIRECTORY:?}/wanted"
  bash -c '
    source "$1/long_stop_checks.sh"
    work="$2" scenario="$3"
    CTRL_NODE=c1 WORKER1_NODE=w1 WORKER2_NODE=w2 WORKLOADS_DIR=/none
    UNSTARTED_CHECK_LIMIT=3 UNSTARTED_CHECK_STOP_SEEN_LIMIT=1 LONG_STOP_CHECK_TIMEOUT=2 LONG_STOP_CHECK_POLL_SECONDS=0.1
    UNSTARTED_CHECK_SETTLE_SECONDS=0 UNSTARTED_CHECK_ATTEMPTS=2
    log() { :; }
    fail() { echo "$*" >&2; exit 1; }
    scp_to_vm() { :; }
    control_plane_cca() {
      echo "$*" >> "$work/commands"
      case "$*" in
        "scale unstarted-check 1") touch "$work/container" "$work/wanted" "$work/agent-up" ;;
        "scale unstarted-check 0") rm -f "${work:?}/wanted" ;;
        "scale unstarted-witness 1") touch "$work/witness" ;;
        "scale unstarted-witness 0") rm -f "${work:?}/witness" ;;
      esac
    }
    ssh_vm() {
      case "$2" in
        *base64*)
          rm -f "${work:?}/agent-up"
          [[ "$scenario" != interrupt ]] || { kill -TERM "$$"; sleep 1; exit 1; }
          if [[ "$scenario" == missed ]]; then echo RUNNING; else printf "CREATED\nmarked\n"; fi ;;
        *"systemctl start"*)
          echo agent-start >> "$work/commands"; touch "$work/agent-up"
          [[ "$scenario" == held || "$scenario" == unseen || -e "$work/wanted" ]] || rm -f "${work:?}/container" ;;
        *"tasks kill"*) rm -f "${work:?}/container" ;;
        "! sudo"*) [[ ! -e "$work/container" ]] ;;
        *flock*)
          if [[ ! -e "$work/container" ]]; then echo gone
          elif [[ "$scenario" == held ]]; then echo held
          else echo there; fi ;;
        *journalctl*)
          [[ "$scenario" == refused ]] && echo "network lock container-start.lock is held" || echo none ;;
        *"tasks ls"*) echo "unstarted-check-a 1 RUNNING" ;;
      esac
    }
    fetch_cluster_status() {
      local instances="" state=pending
      [[ "$scenario" == held && -e "$work/container" ]] || state=running
      [[ ! -e "$work/wanted" ]] \
        || instances="{\"id\":\"a\",\"service\":\"unstarted-check\",\"node\":\"w1\",\"state\":\"running\"}"
      [[ ! -e "$work/witness" ]] || instances+="${instances:+,}{\"id\":\"b\",\"service\":\"unstarted-witness\","
      [[ ! -e "$work/witness" ]] || instances+="\"node\":\"w1\",\"state\":\"$state\"}"
      echo "{\"instances\":[$instances]}"
    }
    trap long_stop_cleanup_on_exit EXIT
    run_unstarted_check
  ' run "$SCRIPT_DIR" "$WORK_DIRECTORY" "$1" 2> "$WORK_DIRECTORY/errors"
}

# removed prints "clean" when the agent runs, both services were scaled to 0, every node enabled and nothing left.
removed() {
  local wanted
  for wanted in "scale unstarted-check 0" "scale unstarted-witness 0" "enable-node c1" "enable-node w2"; do
    grep -qxF "$wanted" "$WORK_DIRECTORY/commands" || return 0
  done
  [[ ! -e "$WORK_DIRECTORY/agent-up" || -e "$WORK_DIRECTORY/container" || -e "$WORK_DIRECTORY/witness" ]] \
    || echo clean
}

run_unstarted free; expect "a node that removes it at once passes" "0" "$?"
expect "a passed run leaves nothing behind" "clean" "$(removed)"
run_unstarted held; expect "a node that waits fails" "1" "$?"
expect "the waiting witness is named" "is 'pending'" "$(cat "$WORK_DIRECTORY/errors")"
expect "the failed run leaves nothing behind" "clean" "$(removed)"
run_unstarted refused; expect "a refused start does not pass" "1" "$?"
expect "the refusal is named" "refused by the start lock" "$(cat "$WORK_DIRECTORY/errors")"
expect "the refused run leaves nothing behind" "clean" "$(removed)"
run_unstarted unseen; expect "a stop never seen does not pass" "1" "$?"
expect "the unseen stop is not proven" "not proven: no stop" "$(cat "$WORK_DIRECTORY/errors")"
expect "the unseen run leaves nothing behind" "clean" "$(removed)"
run_unstarted missed; expect "a start never caught does not pass" "1" "$?"
expect "the missed start is not proven" "not proven" "$(cat "$WORK_DIRECTORY/errors")"
expect "the missed run leaves nothing behind" "clean" "$(removed)"
run_unstarted interrupt; UNSTARTED_STATUS=$?
expect "an interrupted never-started run does not pass" "yes" "$([[ $UNSTARTED_STATUS -ne 0 ]] && echo yes)"
expect "it leaves nothing behind" "clean" "$(removed)"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
