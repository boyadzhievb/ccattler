#!/usr/bin/env bash
# Self-test for the decision logic of volume_recreation_checks.sh (M336 task 3.5):
# a stateful redis keeps its instance ID, so recreation is proven by a changed
# runtime identity. Needs no cluster.   ./test/e2e/volume_recreation_checks_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=volume_recreation_checks.sh
source "$SCRIPT_DIR/volume_recreation_checks.sh"
FAILURES=0

# expect_reason runs the decision with the given arguments and compares the
# failure reason with a wanted text (empty for pass). Arguments: description,
# wanted text, then the twelve arguments of volume_check_recreation_failure_reason.
expect_reason() {
  local description="$1" wanted="$2"; shift 2
  local reason
  reason=$(volume_check_recreation_failure_reason "$@")
  if [[ -z "$wanted" && -z "$reason" ]] || [[ -n "$wanted" && "$reason" == *"$wanted"* ]]; then
    echo "PASS  $description"
  else
    echo "FAIL  $description: got '$reason', want '${wanted:-<pass>}'"
    FAILURES=$((FAILURES + 1))
  fi
}

# Argument order: old id, new id, old identity, new identity, record state,
# record instance, record node, instance node, host path, bind source, marker written, marker read.
GOOD=(redis-0 redis-0 "2026-12-20T10:00:00Z|100" "2026-12-20T10:05:00Z|200" attached redis-0 node-a node-a /var/lib/cca/volumes/redisdata /var/lib/cca/volumes/redisdata m1 m1)

# with_arg prints the GOOD arguments with argument number $1 (1-based) replaced by $2.
with_arg() {
  local position="$1" value="$2" index
  for index in "${!GOOD[@]}"; do
    if [[ $((index + 1)) -eq "$position" ]]; then printf '%s\0' "$value"; else printf '%s\0' "${GOOD[$index]}"; fi
  done
}

# expect_change runs the decision with one argument changed.
expect_change() {
  local description="$1" wanted="$2" position="$3" value="$4"
  local -a arguments=()
  mapfile -d '' arguments < <(with_arg "$position" "$value")
  expect_reason "$description" "$wanted" "${arguments[@]}"
}

expect_reason "same ID and a new runtime identity pass" "" "${GOOD[@]}"
expect_change "same runtime identity fails (old container observed)" "not recreated" 4 "2026-12-20T10:00:00Z|100"
expect_change "missing runtime identity fails" "not recreated" 4 ""
expect_change "a different instance ID fails" "instance ID changed" 2 "redis-1"
expect_change "volume not attached fails" "want attached" 5 "available"
expect_change "volume naming another instance fails" "want attached naming redis-0" 6 "redis-1"
expect_change "volume recorded on another node fails" "recorded on node-b" 7 "node-b"
expect_change "missing bind mount fails" "binds '<none>'" 10 ""
expect_change "wrong bind source fails" "binds '/tmp/x'" 10 "/tmp/x"
expect_change "missing host path fails" "host path is '<none>'" 9 ""
expect_change "marker not read back fails" "does not read the marker" 12 ""
expect_change "other marker content fails" "does not read the marker" 12 "m2"
expect_change "no marker written fails" "does not read the marker" 11 ""

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
