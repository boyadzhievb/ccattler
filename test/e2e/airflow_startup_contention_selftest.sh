#!/usr/bin/env bash
# Self-test for the boot-time measurement of airflow_startup_contention.sh (M336).
# Needs no cluster: it feeds fixture Gunicorn logs to measure_worker_boot_seconds
# and judge_attempt.   ./test/e2e/airflow_startup_contention_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=airflow_startup_contention.sh
source "$SCRIPT_DIR/airflow_startup_contention.sh"
FAILURES=0
FIXTURE_DIRECTORY=$(mktemp -d)
trap 'rm -rf "$FIXTURE_DIRECTORY"' EXIT

# expect_equal compares an actual value with the expected one and counts failures.
expect_equal() {
  local description="$1" actual="$2" expected="$3"
  if [[ "$actual" != "$expected" ]]; then
    echo "FAIL  $description: got '$actual', want '$expected'"
    FAILURES=$((FAILURES + 1))
  else
    echo "PASS  $description"
  fi
}

# write_log writes a fixture log: a previous run, then the measured run's start
# line at start_time and EXPECTED_WORKER_COUNT worker lines, the last at last_boot_time.
# Arguments: file, start time (HH:MM:SS), last boot time (HH:MM:SS).
write_log() {
  cat > "$1" <<LOG
[2026-12-20 16:00:00 +0000] [7] [INFO] Starting gunicorn 21.2.0
[2026-12-20 16:00:05 +0000] [9] [INFO] Booting worker with pid: 9
[2026-12-20 16:00:06 +0000] [10] [INFO] Booting worker with pid: 10
[2026-12-20 $2 +0000] [12] [INFO] Starting gunicorn 21.2.0
[2026-12-20 16:30:50 +0000] [20] [INFO] Booting worker with pid: 20
[2026-12-20 $3 +0000] [21] [INFO] Booting worker with pid: 21
LOG
}

EXPECTED_WORKER_COUNT=2
write_log "$FIXTURE_DIRECTORY/ok.log" 16:30:45 16:31:23
expect_equal "38 s from the sample lines" "$(measure_worker_boot_seconds "$FIXTURE_DIRECTORY/ok.log")" "38"

printf '%s\n' "[2026-12-20 16:30:50 +0000] [20] [INFO] Booting worker with pid: 20" > "$FIXTURE_DIRECTORY/nostart.log"
expect_equal "missing start line fails" "$(measure_worker_boot_seconds "$FIXTURE_DIRECTORY/nostart.log"; echo "rc=$?")" "rc=1"

printf '%s\n' "[2026-12-20 16:30:45 +0000] [12] [INFO] Starting gunicorn 21.2.0" > "$FIXTURE_DIRECTORY/noboot.log"
expect_equal "missing worker lines fail" "$(measure_worker_boot_seconds "$FIXTURE_DIRECTORY/noboot.log"; echo "rc=$?")" "rc=1"

write_log "$FIXTURE_DIRECTORY/negative.log" 16:31:30 16:31:23
expect_equal "negative result fails" "$(measure_worker_boot_seconds "$FIXTURE_DIRECTORY/negative.log"; echo "rc=$?")" "rc=1"

write_log "$FIXTURE_DIRECTORY/slow.log" 16:30:00 16:31:01
slow_seconds=$(measure_worker_boot_seconds "$FIXTURE_DIRECTORY/slow.log")
judge_attempt ready 10 "$slow_seconds"
expect_equal "61 s is over the limit" "$slow_seconds / $ATTEMPT_RESULT" "61 / FAIL: workers took 61s, limit ${MAX_WORKER_BOOT_SECONDS}s"

judge_attempt ready 10 38
expect_equal "38 s passes" "$ATTEMPT_RESULT" "PASS"
judge_attempt ready 10 ""
expect_equal "unmeasured boot fails, never passes" "${ATTEMPT_RESULT%%:*}" "FAIL"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
