#!/usr/bin/env bash
# Self-test of the judgements of exclusive_volume_checks.sh and exclusive_volume_watch.py (M358): what counts as an
# overlap, as missing evidence and as an unclean shutdown. Needs no cluster.   ./test/e2e/exclusive_volume_checks_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=exclusive_volume_checks.sh
source "$SCRIPT_DIR/exclusive_volume_checks.sh"
WORK=$(mktemp -d); trap 'rm -r "$WORK"' EXIT
FAILURES=0
DATA='[["/v/data","/v/data","1:1"]]'     # mounts of a container on the volume /v/data
OTHER='[["/v/other","/v/other","1:2"]]'  # mounts of a container on another directory

# report prints one case's result. Arguments: description, wanted text (empty for pass), output, whether it passed (0/1).
report() {
  if [[ -z "$2" && "$4" == 0 ]] || [[ -n "$2" && "$4" != 0 && "$3" == *"$2"* ]]; then echo "PASS  $1"; return; fi
  echo "FAIL  $1: want '${2:-<pass>}', exit $4, got: $3"; FAILURES=$((FAILURES + 1))
}

# event and beat print one record: a start with its mounts, an exit, and a task list with its running containers.
event() { echo "{\"event\":\"$1\",\"t\":$2,\"c\":\"$3\",\"mounts\":${4:-null}}"; }
beat() { echo "{\"event\":\"running\",\"t\":$1,\"ended\":$1.1,\"containers\":[${2:-}]}"; }

# expect_judgement judges the records of node a ($WORK/a) and node b (default: only signs of life). Arguments:
# description, wanted text (empty for pass), further SPEC members (optional, starting with a comma).
expect_judgement() {
  local output status=0
  [[ -s "$WORK/b" ]] || { beat 0; beat 50; beat 100; } > "$WORK/b"
  output=$(cd "$WORK" && echo "{\"volumes\":{\"data\":\"/v/data\"},\"until\":{\"a\":100,\"b\":100}${3:-}}" \
    | python3 "$SCRIPT_DIR/exclusive_volume_watch.py" judge - a b 2>&1) || status=$?
  report "$1" "$2" "$output" "$status"
  rm -f "$WORK/b"
}

{ beat 0; event start 10 n/one "$DATA"; beat 20 "[\"n/one\",$DATA]"; event exit 30 n/one; event start 31 n/two "$DATA"
  beat 50 "[\"n/two\",$DATA]"; beat 100 "[\"n/two\",$DATA]"; } > "$WORK/a"
expect_judgement "one after the other passes" ""
expect_judgement "fewer runs than the test made fails" "BLIND: 2 container runs" ',"runs":{"/v/data":3}'
expect_judgement "the overlap made on purpose missing fails" "BLIND: the two containers" ',"control":"/v/control"'

{ beat 0; event start 10 n/one "$DATA"; event start 29 n/two "$DATA"; event exit 30 n/one; beat 50 "[\"n/two\",$DATA]"
  beat 100 "[\"n/two\",$DATA]"; } > "$WORK/a"
expect_judgement "started one second before the old one ended fails" "OVERLAP: volume data"

{ beat 0 "[\"n/old\",$DATA]"; event start 10 n/two "$DATA"; beat 50 "[\"n/old\",$DATA],[\"n/two\",$DATA]"
  beat 100 "[\"n/old\",$DATA],[\"n/two\",$DATA]"; } > "$WORK/a"
expect_judgement "a container from before the watch counts" "OVERLAP: volume data"

{ beat 0; event start 10 n/one "$DATA"; event start 12 k8s.io/x '[["/link","/v/data","1:1"]]'; event exit 13 n/one
  event exit 14 k8s.io/x; beat 50; beat 100; } > "$WORK/a"
expect_judgement "another namespace through a symlink fails" "OVERLAP: volume data"

{ beat 0; event start 10 n/one "$DATA"; event start 12 n/x '[["/mnt/again","/mnt/again","1:1"]]'; event exit 13 n/one
  event exit 14 n/x; beat 50; beat 100; } > "$WORK/a"
expect_judgement "the same directory under another path fails" "OVERLAP: volume data"

{ beat 0; event start 10 n/one "$DATA"; event start 12 n/x "$OTHER"; beat 50 "[\"n/one\",$DATA],[\"n/x\",$OTHER]"
  beat 100 "[\"n/one\",$DATA],[\"n/x\",$OTHER]"; } > "$WORK/a"
expect_judgement "another directory passes" ""
{ beat 0; event start 60 n/two "$DATA"; beat 61 "[\"n/two\",$DATA]"; beat 100 "[\"n/two\",$DATA]"; } > "$WORK/b"
expect_judgement "running on two machines fails" "OVERLAP: volume data"

{ beat 0; event start 10 n/one "$DATA"; beat 20 "[\"n/one\",$DATA]"; beat 50; beat 80; beat 100; } > "$WORK/a"
expect_judgement "an end that was not recorded fails" "INCOMPLETE: a: the end of n/one"
{ beat 0; beat 20; beat 95; } > "$WORK/a"
expect_judgement "a pause without signs of life fails" "INCOMPLETE: a: nothing recorded"
{ beat 0; beat 20; } > "$WORK/a"
expect_judgement "a watcher that ended early fails" "INCOMPLETE: a: the records end"
{ beat 0; beat 50; echo '{"event":"stream_lost","t":60}'; beat 100; } > "$WORK/a"
expect_judgement "a broken event stream fails" "INCOMPLETE: a: containerd's event stream"
{ beat 0; event start 10 n/one; event exit 11 n/one; beat 50; beat 100; } > "$WORK/a"
expect_judgement "unreadable mounts fail" "INCOMPLETE: a: the mounts of n/one"

# expect_verdict compares database_start_verdict for a log. Arguments: description, wanted verdict, log.
expect_verdict() {
  local verdict; verdict=$(database_start_verdict <<< "$3")
  if [[ "$verdict" == "$2" ]]; then echo "PASS  $1"; else echo "FAIL  $1: got $verdict, want $2"; FAILURES=$((FAILURES + 1)); fi
}
READY="LOG:  database system is ready to accept connections"
CLEAN="LOG:  database system was shut down at 2026-12-25 16:34:57 UTC"
CRASH="LOG:  database system was interrupted; last known up at 2026-12-25 16:34:57 UTC
LOG:  database system was not properly shut down; automatic recovery in progress"
expect_verdict "a shut down database is clean" clean "$CLEAN
$READY"
expect_verdict "a killed database is unclean" unclean "$CRASH
$READY"
expect_verdict "the last start counts, clean" clean "$CRASH
$READY
$CLEAN
$READY"
expect_verdict "the last start counts, unclean" unclean "$CLEAN
$READY
$CRASH
$READY"
expect_verdict "not ready yet is unknown" unknown "$CLEAN"
# The image's first start, as in Deploy Testbed run 52383911814: a temporary server first, then the database.
FIRST="The files belonging to this database system will be owned by user \"postgres\"."
COMPLETE="PostgreSQL init process complete; ready for start up."
expect_verdict "the temporary server of the first start does not count" unknown "$FIRST
$CLEAN
$READY"
expect_verdict "an initialised database that is not up yet is unknown" unknown "$FIRST
$CLEAN
$READY
$COMPLETE
$CLEAN"
expect_verdict "the first start is clean once the database itself is ready" clean "$FIRST
$CLEAN
$READY
$COMPLETE
$CLEAN
$READY"
expect_verdict "a start without a finding is unknown" unknown "$READY"
expect_verdict "an empty log is unknown" unknown ""

[[ $FAILURES -eq 0 ]] || { echo "$FAILURES case(s) failed"; exit 1; }
