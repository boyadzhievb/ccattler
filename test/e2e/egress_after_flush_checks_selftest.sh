#!/usr/bin/env bash
# Self-test of egress_after_flush_checks.sh (M376): the decisions, the reading of the status, the flush on a
# stubbed node, and that the node is restored after a passed, a failed and an interrupted body.
# Needs no cluster.   ./test/e2e/egress_after_flush_checks_selftest.sh
# The stubs below are used by the sourced functions.
# shellcheck disable=SC2317,SC2034
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=egress_after_flush_checks.sh
source "$SCRIPT_DIR/egress_after_flush_checks.sh"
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

STATUS='{"instances":[{"id":"a","service":"whoami","node":"n1","state":"running","ip":"10.100.1.2"},
 {"id":"c","service":"whoami","node":"n2","state":"running","ip":"10.100.2.3"},
 {"id":"d","service":"web","node":"n1","state":"running","ip":"10.100.1.4"}]}'
expect "the whoami of the node" "a 10.100.1.2" "$(egress_check_same_node n1 <<< "$STATUS")"
expect "none on an empty node" "" "$(egress_check_same_node n3 <<< "$STATUS")"
expect "the status without the target" "" "$(egress_check_without a <<< "$STATUS" | grep '"a"')"
expect "the status keeps the others" '"d"' "$(egress_check_without a <<< "$STATUS")"

# reason_of judges a flush result: plugin before/after, own before/after, the agent at the flush.
reason_of() {
  egress_check_flush_reason "plugin=$1 own=$2" "$3"
}
expect "a flush that removed the rules proves" "" "$(reason_of 12/0 0/0 running)"
expect "a restored own rule is fine with a running agent" "" "$(reason_of 12/0 0/3 running)"
expect "only the own rule is enough with a dead agent" "" "$(reason_of 0/0 3/0 dead)"
expect "the plugin's rules left" "did not remove the plugin's rules (3 left)" "$(reason_of 12/3 0/0 running)"
expect "the plugin's rules left, dead agent" "did not remove the plugin's rules" "$(reason_of 12/3 2/0 dead)"
expect "the own rule left with a dead agent" "did not remove the node's own rule (2 left)" "$(reason_of 0/0 2/2 dead)"
expect "no rules of the plugin with a running agent" "no rules of the container plugin" "$(reason_of 0/0 3/3 running)"
expect "no rules before" "not proven" "$(reason_of 0/0 0/0 dead)"
expect "no result" "not proven" "$(egress_check_flush_reason "" dead)"

expect "everything right passes" "" "$(egress_check_source_reason 200 10.100.1.0 10.100.1.0 10.100.1.4 10.100.1.4)"
expect "no way out fails" "outside is not reached" \
  "$(egress_check_source_reason 000 10.100.1.0 10.100.1.0 10.100.1.4 10.100.1.4)"
expect "the container's address on another node fails" "another node saw '10.100.1.4'" \
  "$(egress_check_source_reason 200 10.100.1.4 10.100.1.0 10.100.1.4 10.100.1.4)"
expect "a masqueraded same-node connection fails" "the same node saw '10.100.1.1'" \
  "$(egress_check_source_reason 200 10.100.1.0 10.100.1.0 10.100.1.1 10.100.1.4)"

# The flush on a stubbed node: its rules are in a file that nft flush empties, unless KEEP is set.
WORK_DIRECTORY="$(mktemp -d)"
trap 'rm -r "$WORK_DIRECTORY"' EXIT
RULES="$WORK_DIRECTORY/rules"
sudo() {
  case "$1 ${2:-} ${3:-}" in
    "nft list ruleset") cat "$RULES" ;;
    "nft flush ruleset") [[ -n "${KEEP:-}" ]] || : > "$RULES" ;;
    "iptables -t nat") : ;;
    *) return 1 ;;
  esac
}
printf 'comment "name: \\"cca-net\\" id: \\"a\\""\ntable ip cca_egress {\n' > "$RULES"
expect "the flush counts both kinds of rules" "plugin=1/0 own=1/0" "$(egress_check_flush)"
printf 'table ip cca_egress {\n' > "$RULES"
expect "a flush of the own nftables rule alone proves" "" "$(egress_check_flush_reason "$(egress_check_flush)" dead)"
printf '\t\tcounter packets 0 bytes 0 jump CCA_EGRESS\n' > "$RULES"
expect "a flush of the own iptables rule alone proves" "" "$(egress_check_flush_reason "$(egress_check_flush)" dead)"
printf 'comment "net: cca-net"\n' > "$RULES"
KEEP=1
expect "a flush that removes nothing" "plugin=1/1 own=0/0" "$(egress_check_flush)"
unset KEEP
unset -f sudo

# The reading of the agent on a stubbed node: up needs the line of the current process, not of an earlier one.
systemctl() {
  case "$1" in
    is-active) [[ -n "${ACTIVE:-}" ]] ;;
    show) echo current ;;
  esac
}
sudo() {
  [[ "$*" == *"_SYSTEMD_INVOCATION_ID=current"* ]] && echo "$JOURNAL"
}
# agent_up prints "yes" when the stubbed agent counts as up.
agent_up() {
  egress_check_agent_up && echo yes
}
ACTIVE=1 JOURNAL="Agent worker-1 running (runtime: containerd). Watching for placements."
expect "an agent that says it runs is up" "yes" "$(agent_up)"
JOURNAL="Agent worker-1: capacity 2000m CPU"
expect "a starting agent is not up" "" "$(agent_up)"
ACTIVE="" JOURNAL="Agent worker-1 running (runtime: containerd)."
expect "a stopped agent is not up" "" "$(agent_up)"
unset -f systemctl sudo agent_up

# run_with_body runs the whole check with a stubbed node; the body is "pass", "fail", "interrupt" or
# "stopped", which fails with the agent stopped and the plugin's rules gone. As on a real node, only the restart
# of an agent that is up starts the containers again, with their rules: a started one takes two looks to be up.
run_with_body() {
  local wanted_body="$1"
  : > "$WORK_DIRECTORY/commands"
  rm -f "$WORK_DIRECTORY/no-plugin-rules"
  echo 2 > "$WORK_DIRECTORY/looks-until-up"
  bash -c '
    source "$1/egress_after_flush_checks.sh"
    work="$2" wanted_body="$3"
    EGRESS_CHECK_CLEANUP_TIMEOUT=3 EGRESS_CHECK_POLL_SECONDS=1
    log() { :; }
    fail() { echo "$*" >&2; exit 1; }
    looks() { cat "$work/looks-until-up"; }
    ssh_vm() {
      echo "$2" >> "$work/commands"
      case "$2" in
        *"systemctl start "*) [[ "$(looks)" != stopped ]] || echo 2 > "$work/looks-until-up" ;;
        *"systemctl restart "*)
          if [[ "$(looks)" == 0 ]]; then rm -f "$work/no-plugin-rules"; else echo 2 > "$work/looks-until-up"; fi ;;
        *"grep -q cca-net"*) [[ ! -e "$work/no-plugin-rules" ]] ;;
      esac
    }
    extra_address_check_run_on_node() {
      local left
      left=$(looks)
      [[ "$left" != stopped ]] || return 1
      [[ "$left" == 0 ]] || { echo $((left - 1)) > "$work/looks-until-up"; return 1; }
    }
    fetch_cluster_status() {
      echo "{\"instances\":[{\"id\":\"a\",\"service\":\"whoami\",\"node\":\"n1\",\"state\":\"running\",\"ip\":\"1\"}]}"
    }
    egress_check_body() {
      EGRESS_CHECK_NODE="$1"
      [[ "$wanted_body" != interrupt ]] || { kill -TERM "$$"; sleep 1; }
      [[ "$wanted_body" != stopped ]] || { echo stopped > "$work/looks-until-up"; : > "$work/no-plugin-rules"; }
      [[ "$wanted_body" == pass ]]
    }
    [[ "$wanted_body" != pass ]] || echo 0 > "$work/looks-until-up"
    WORKER1_NODE=n1
    trap egress_after_flush_cleanup_on_exit EXIT   # as the exit handler of cluster_test.sh
    run_egress_after_flush_check
  ' run "$SCRIPT_DIR" "$WORK_DIRECTORY" "$wanted_body" 2>"$WORK_DIRECTORY/errors"
}

# restored prints "yes" when the stubbed node was restarted.
restored() {
  grep -q 'systemctl restart cca-agent' "$WORK_DIRECTORY/commands" && echo yes
}

run_with_body pass; expect "a passed body exits zero" "0" "$?"
expect "a passed body restores the node" "yes" "$(restored)"
run_with_body fail; expect "a failed body fails the check" "1" "$?"
expect "a failed body restores the node" "yes" "$(restored)"
run_with_body interrupt; INTERRUPTED_STATUS=$?
expect "an interrupted run does not pass" "yes" "$([[ $INTERRUPTED_STATUS -ne 0 ]] && echo yes)"
expect "an interrupted run restores the node" "yes" "$(restored)"
run_with_body stopped; expect "a check that ends with the agent stopped fails" "1" "$?"
expect "and its containers are started again" "" \
  "$(cat "$WORK_DIRECTORY/errors"; [[ ! -e "$WORK_DIRECTORY/no-plugin-rules" ]] || echo "rules still gone")"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
