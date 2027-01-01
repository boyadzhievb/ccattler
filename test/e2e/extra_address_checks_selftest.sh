#!/usr/bin/env bash
# Self-test of extra_address_checks.sh (M375): the decisions, the reading of the status and of an answer on
# an open connection, and that the address is removed after a passed, a failed and an interrupted body.
# Needs no cluster.   ./test/e2e/extra_address_checks_selftest.sh
# The stubs below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=extra_address_checks.sh
source "$SCRIPT_DIR/extra_address_checks.sh"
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

STATUS='{"networking":[{"service":"whoami","vip":"10.200.0.1","port":80}],
 "instances":[{"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"},
 {"id":"c","service":"whoami","node":"n2","state":"running","ip":"10.100.2.3"},
 {"id":"p","service":"web","node":"n1","state":"pending"}]}'
expect "the remote backend" "10.100.2.3" "$(extra_address_check_remote n1 <<< "$STATUS")"
expect "no backend elsewhere" "" "$(extra_address_check_remote n1 <<< "${STATUS//n2/n1}")"
# The node of the stub runs what it is sent; "ip" there knows the network namespaces of NAMESPACES ("id=ip").
ssh_vm() { eval "$2"; }
sudo() {
  local namespace="${4#cca-}" entry
  for entry in $NAMESPACES; do
    [[ "${entry%=*}" != "$namespace" ]] || { echo "2: eth0    inet ${entry#*=}/24 scope global eth0"; return 0; }
  done
  echo "Cannot open network namespace" >&2
  return 1
}
bash() { eval "$2"; }
OUTDATED="${STATUS/'"instances":['/'"instances":[{"id":"0","service":"web","node":"n1","state":"running","ip":"10.100.1.20"},'}"
NAMESPACES="a=10.100.1.2"
expect "a running container of the node" "a" "$(extra_address_check_local n1 <<< "$STATUS")"
expect "no container on an empty node" "" "$(extra_address_check_local n3 <<< "$STATUS")"
expect "not one the status calls running without its container" "a" "$(extra_address_check_local n1 <<< "$OUTDATED")"
NAMESPACES="0=10.100.1.200 a=10.100.1.2"
expect "not one that has another address by now" "a" "$(extra_address_check_local n1 <<< "$OUTDATED")"
NAMESPACES=""
expect "none when no container exists" "" "$(extra_address_check_local n1 <<< "$OUTDATED")"
unset -f ssh_vm sudo bash
expect "the service address" "10.200.0.1 80" "$(extra_address_check_vip whoami <<< "$STATUS")"

BRIDGE='7: cca0    inet 10.100.3.1/24 brd 10.100.3.255 scope global cca0\       valid_lft forever'
expect "the tunnel address of the subnet" "10.100.3.0" "$(extra_address_check_tunnel_address "$BRIDGE")"
expect "no bridge, no address" "" "$(extra_address_check_tunnel_address "")"

ANSWER=$'Hostname: c\nIP: 10.100.2.3\nRemoteAddr: 10.100.3.0:51234\nGET / HTTP/1.1'
expect "the client of an answer" "10.100.3.0" "$(extra_address_check_client "$ANSWER")"
expect "the wanted client passes" "" "$(extra_address_check_failure_reason x 10.100.3.0 "$ANSWER")"
expect "another client fails" "want 10.100.4.0" "$(extra_address_check_failure_reason x 10.100.4.0 "$ANSWER")"
expect "no answer fails" "x: no answer" "$(extra_address_check_failure_reason x 10.100.3.0 "")"

WORK_DIRECTORY="$(mktemp -d)"
trap 'rm -r "$WORK_DIRECTORY"' EXIT
printf 'HTTP/1.1 200 OK\r\nContent-Length: 6\r\n\r\nfirst\nHTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\nsecond\n' \
  > "$WORK_DIRECTORY/answers"
exec {ANSWERS}< "$WORK_DIRECTORY/answers"
expect "the first answer of a connection" "first" "$(extra_address_check_answer "$ANSWERS")"
expect "the next answer of the same one" "second" "$(extra_address_check_answer "$ANSWERS")"
extra_address_check_answer "$ANSWERS" >/dev/null; expect "a closed connection has none" "1" "$?"
exec {ANSWERS}<&-

COMMANDS_FILE="$WORK_DIRECTORY/commands"
# run_with_body runs the whole check with a stubbed node that keeps its address in a file; the body is
# "pass", "fail" or "interrupt" (the run is terminated while the address is there).
run_with_body() {
  local wanted_body="$1"
  : > "$COMMANDS_FILE"
  rm -f "$WORK_DIRECTORY/present"
  bash -c '
    source "$1/extra_address_checks.sh"
    commands="$2" present="$3" wanted_body="$4"
    log() { :; }
    fail() { echo "$*" >&2; exit 1; }
    ssh_vm() {
      echo "$2" >> "$commands"
      case "$2" in
        *"addr del"*) rm -f "$present" ;;
        *"show dev lo"*) if [[ -e "$present" ]]; then echo "1: lo inet 192.0.2.77/32 scope global lo"; fi ;;
      esac
    }
    extra_address_check_body() {
      touch "$present"
      [[ "$wanted_body" != interrupt ]] || { kill -TERM "$$"; sleep 1; }
      [[ "$wanted_body" == pass ]]
    }
    WORKER1_NODE=n1
    trap extra_node_address_cleanup_on_exit EXIT   # as the exit handler of cluster_test.sh
    run_extra_node_address_check
  ' run "$SCRIPT_DIR" "$COMMANDS_FILE" "$WORK_DIRECTORY/present" "$wanted_body" 2>/dev/null
}

# address_left prints "left" when the stubbed node still has the address.
address_left() {
  [[ ! -e "$WORK_DIRECTORY/present" ]] || echo left
}

run_with_body pass; expect "a passed body exits zero" "0" "$?"
expect "a passed body leaves no address" "" "$(address_left)"
run_with_body fail; expect "a failed body fails the check" "1" "$?"
expect "a failed body leaves no address" "" "$(address_left)"
run_with_body interrupt; INTERRUPTED_STATUS=$?
expect "an interrupted run does not pass" "yes" "$([[ $INTERRUPTED_STATUS -ne 0 ]] && echo yes)"
expect "an interrupted run leaves no address" "" "$(address_left)"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
