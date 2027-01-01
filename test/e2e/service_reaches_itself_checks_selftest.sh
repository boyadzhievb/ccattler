#!/usr/bin/env bash
# Self-test of service_reaches_itself_checks.sh (M384): the reading of the status, the calls against a stubbed
# node and the judgement of their result. Needs no cluster.   ./test/e2e/service_reaches_itself_checks_selftest.sh
# The stubs below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=service_reaches_itself_checks.sh
source "$SCRIPT_DIR/service_reaches_itself_checks.sh"
FAILURES=0
WORK_DIRECTORY="$(mktemp -d)"
trap 'rm -r "$WORK_DIRECTORY"' EXIT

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

# "0" (another service, on n1, with a network there) and "0s" (stopped) sort before the instances the check
# may use.
STATUS='{"networking":[{"service":"whoami","vip":"10.200.0.1","port":80}],
 "instances":[{"id":"0","service":"web","node":"n1","state":"running","ip":"10.100.1.8"},
 {"id":"0s","service":"whoami","node":"n9","state":"stopped","ip":"10.100.9.9"},
 {"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"},
 {"id":"b","service":"whoami","node":"n2","state":"running","ip":"10.100.2.3"},
 {"id":"c","service":"whoami","node":"n3","state":"running","ip":"10.100.3.4"},
 {"id":"p","service":"web","node":"n1","state":"running","ip":"10.100.1.9"}]}'
expect "the running instances of the service" "[a=10.100.1.2 b=10.100.2.3 c=10.100.3.4 ]" \
  "[$(service_itself_check_instances <<< "$STATUS" | tr '\n' ' ')]"
expect "the node of the first one" "n1" "$(service_itself_check_node <<< "$STATUS")"
expect "no node without one" "" "$(service_itself_check_node <<< '{"instances":[]}')"

# The stubbed node: instance "a" and the other service's "0" have a network there. SERVICE_ANSWERS names, call after call, the instance that
# answers the service address ("-" for no answer); LOCAL_ANSWERS lists the own addresses that answer.
log() { :; }
fail() { echo "$*"; exit 1; }
fetch_cluster_status() { echo "$STATUS_NOW"; }
ssh_vm() { eval "$2"; }
bash() { eval "$2"; }
sudo() {
  local namespace="${4#cca-}" url="${*: -1}" calls name
  if [[ "$namespace" == 0 && "$5" == ip ]]; then
    echo "2: eth0    inet 10.100.1.8/24 scope global eth0"
    return
  fi
  [[ "$namespace" == "$NAMESPACE" ]] || { echo "Cannot open network namespace" >&2; return 1; }
  if [[ "$5" == ip ]]; then
    echo "2: eth0    inet 10.100.1.2/24 scope global eth0"
    return
  fi
  if [[ "$url" == "$SERVICE_URL" ]]; then
    echo x >> "$WORK_DIRECTORY/calls"
    calls=$(wc -l < "$WORK_DIRECTORY/calls")
    read -r -a names <<< "$SERVICE_ANSWERS"
    name="${names[$(((calls - 1) % ${#names[@]}))]}"
  else
    local address="${url#http://}"
    [[ " $LOCAL_ANSWERS " == *" ${address%%:*} "* ]] || return 7
    name=a
  fi
  case "$name" in
    a) printf 'Hostname: a\nIP: 127.0.0.1\nIP: 10.100.1.2\n' ;;
    b) printf 'Hostname: b\nIP: 127.0.0.1\nIP: 10.100.2.3\n' ;;
    c) printf 'Hostname: c\nIP: 127.0.0.1\nIP: 10.100.3.4\n' ;;
    *) return 28 ;;
  esac
}

# run_check runs the whole check on n1 and prints what it failed with, nothing when it passed.
run_check() {
  rm -f "$WORK_DIRECTORY/calls"
  ( run_service_reaches_itself_check n1 )
}

SERVICE_URL="http://10.200.0.1:80/"
STATUS_NOW="$STATUS" NAMESPACE=a LOCAL_ANSWERS="127.0.0.1 10.100.1.2" SERVICE_ANSWERS="b c a"
expect "every instance answers" "" "$(run_check)"
run_check >/dev/null; expect "a passed check exits zero" "0" "$?"
expect "it stops when all have answered" "3" "$(wc -l < "$WORK_DIRECTORY/calls")"

SERVICE_ANSWERS="b c -"
MESSAGE=$(run_check)
expect "the calling instance never answers" "instance a (10.100.1.2, the calling one) never answered" "$MESSAGE"
expect "the unanswered calls are counted" "20 of 60 calls to the service address had no answer" "$MESSAGE"
run_check >/dev/null; expect "a failed check exits non-zero" "1" "$?"

SERVICE_ANSWERS="a - b c"
expect "one unanswered call fails" "1 of 4 calls" "$(run_check)"

SERVICE_ANSWERS="a b"
expect "an instance that is never picked is named" "instance c (10.100.3.4) never answered" "$(run_check)"

SERVICE_ANSWERS="a b c" LOCAL_ANSWERS=""
MESSAGE=$(run_check)
expect "no answer on 127.0.0.1" "instance a did not answer itself on 127.0.0.1" "$MESSAGE"
expect "no answer on the own IP" "instance a did not answer itself on 10.100.1.2" "$MESSAGE"
LOCAL_ANSWERS="127.0.0.1 10.100.1.2"

# Another service than whoami, beside it: the check calls the address of the service it takes the instances of.
TWO_SERVICES="${STATUS//'"service":"whoami"'/'"service":"echo"'}"
TWO_SERVICES="${TWO_SERVICES/'10.200.0.1'/10.200.0.2}"
TWO_SERVICES="${TWO_SERVICES/'"networking":['/'"networking":[{"service":"whoami","vip":"10.200.0.1","port":80},'}"
expect "another service is called at its own address" "" \
  "$(STATUS_NOW="$TWO_SERVICES" SERVICE_URL="http://10.200.0.2:80/" SERVICE_ITSELF_CHECK_SERVICE=echo run_check)"

NAMESPACE=none
expect "a client without its namespace proves nothing" "not proven" "$(run_check)"
NAMESPACE=a STATUS_NOW='{"networking":[],"instances":[{"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"}]}'
expect "one instance proves nothing" "not proven: needs two running" "$(run_check)"
expect "a result that did not come fails" "no complete result" "$(service_itself_check_failure_reason a <<< "")"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
