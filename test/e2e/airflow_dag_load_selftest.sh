#!/usr/bin/env bash
# Self-test for the judgement of airflow_dag_load.sh (M341). Needs no cluster: it
# feeds recorded-sample evidence directories to judge_dag_load. Cases: a passing
# load, an OOM kill while every run succeeded, a failed run without OOM, concurrency
# not reached, cleanup left over (alone and ahead of an OOM kill), cleanup not verified.
#   ./test/e2e/airflow_dag_load_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=airflow_dag_load.sh
source "$SCRIPT_DIR/airflow_dag_load.sh"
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

# expect_contains checks that a text contains a fragment and counts failures.
expect_contains() {
  local description="$1" text="$2" fragment="$3"
  if [[ "$text" != *"$fragment"* ]]; then
    echo "FAIL  $description: '$text' does not contain '$fragment'"
    FAILURES=$((FAILURES + 1))
  else
    echo "PASS  $description"
  fi
}

# write_worker_samples writes three one-second cgroup samples of a worker whose
# last oom_kill counter is $3. Columns: epoch instance memory_current memory_peak
# memory_max anon inactive_file oom_kill usage_usec nr_periods nr_throttled throttled_usec.
# Arguments: evidence directory, instance name, final oom_kill count.
write_worker_samples() {
  printf '%s\n' \
    "1000	$2	1000000000	1100000000	2550136832	600000000	100000000	0	0	0	0	0" \
    "1001	$2	2000000000	2100000000	2550136832	700000000	150000000	0	500000	10	1	50000" \
    "1002	$2	1500000000	2100000000	2550136832	650000000	100000000	$3	1500000	20	2	90000" \
    > "$1/samples-$2.tsv"
}

# write_evidence writes a passing evidence directory: two workers with 4 tasks
# running at once, every run in success, a clean cleanup. Arguments: directory.
write_evidence() {
  local directory="$1"
  mkdir -p "$directory"
  printf '%s\n' "worker-aaa	node-1	host-aaa" "worker-bbb	node-2	host-bbb" > "$directory/workers.tsv"
  write_worker_samples "$directory" worker-aaa 0
  write_worker_samples "$directory" worker-bbb 0
  printf '%s\n' "1000	host-aaa	1" "1005	host-aaa	4" "1005	host-bbb	4" "1010	host-bbb	2" > "$directory/running-tasks.tsv"
  printf '%s\n' "RUN example_complex m341-w1-r0 success" "RUN tutorial m341-w1-r0 success" > "$directory/run-states.txt"
  echo 2 > "$directory/expected-runs.txt"
  printf '%s\n' "unpaused_dags 0" "active_runs 0" "active_task_instances 0" "celery_active 0" \
    "celery_reserved 0" "celery_scheduled 0" "redis_queued 0" > "$directory/cleanup.txt"
}

write_evidence "$FIXTURE_DIRECTORY/pass"
judge_dag_load "$FIXTURE_DIRECTORY/pass" 4 waves
expect_equal "a clean load that reaches concurrency 4 passes" "$DAG_LOAD_RESULT" "PASS"
expect_contains "the report lists worker-aaa with its measurements" "$DAG_LOAD_REPORT" \
  "worker-aaa node=node-1 limit_mib=2432 peak_memory_mib=2003 peak_working_set_mib=1764 oom_kills=0 cpu_average_m=750 cpu_peak_m=1000 throttled_percent=10.0 max_running_tasks=4"

write_evidence "$FIXTURE_DIRECTORY/oom"
write_worker_samples "$FIXTURE_DIRECTORY/oom" worker-bbb 3
judge_dag_load "$FIXTURE_DIRECTORY/oom" 4 waves
expect_equal "an OOM kill fails although every run succeeded" "$DAG_LOAD_RESULT" "FAIL: worker-bbb had 3 OOM kills (oom_kill increased during the load)"

write_evidence "$FIXTURE_DIRECTORY/failed"
printf '%s\n' "RUN example_complex m341-w1-r0 success" "RUN tutorial m341-w2-r1 failed" \
  "TASK tutorial m341-w2-r1 print_date failed" "TASK tutorial m341-w2-r1 templated upstream_failed" > "$FIXTURE_DIRECTORY/failed/run-states.txt"
judge_dag_load "$FIXTURE_DIRECTORY/failed" 4 waves
expect_equal "a failed run without OOM fails and names DAG, run and tasks" "$DAG_LOAD_RESULT" \
  "FAIL: DAG tutorial run m341-w2-r1 ended in failed; task instances: print_date=failed templated=upstream_failed"

write_evidence "$FIXTURE_DIRECTORY/light"
printf '%s\n' "1005	host-aaa	4" "1005	host-bbb	3" > "$FIXTURE_DIRECTORY/light/running-tasks.tsv"
judge_dag_load "$FIXTURE_DIRECTORY/light" 4 waves
expect_equal "concurrency not reached fails and names the worker" "$DAG_LOAD_RESULT" \
  "FAIL: load not valid for concurrency 4: worker-bbb ran at most 3 tasks at once"
judge_dag_load "$FIXTURE_DIRECTORY/light" 4 single
expect_equal "single mode does not require the concurrency" "$DAG_LOAD_RESULT" "PASS"

write_evidence "$FIXTURE_DIRECTORY/leftover"
sed -i 's/^redis_queued 0$/redis_queued 2/' "$FIXTURE_DIRECTORY/leftover/cleanup.txt"
judge_dag_load "$FIXTURE_DIRECTORY/leftover" 4 waves
expect_equal "cleanup left over fails and names the check" "$DAG_LOAD_RESULT" "FAIL: cleanup left redis_queued=2"

write_evidence "$FIXTURE_DIRECTORY/leftover-and-oom"
sed -i 's/^unpaused_dags 0$/unpaused_dags 1/' "$FIXTURE_DIRECTORY/leftover-and-oom/cleanup.txt"
write_worker_samples "$FIXTURE_DIRECTORY/leftover-and-oom" worker-aaa 2
judge_dag_load "$FIXTURE_DIRECTORY/leftover-and-oom" 4 waves
expect_equal "cleanup is judged before the OOM kills" "$DAG_LOAD_RESULT" "FAIL: cleanup left unpaused_dags=1"

write_evidence "$FIXTURE_DIRECTORY/unverified"
sed -i '/^redis_queued /d' "$FIXTURE_DIRECTORY/unverified/cleanup.txt"
judge_dag_load "$FIXTURE_DIRECTORY/unverified" 4 waves
expect_equal "a missing cleanup check fails, never passes" "$DAG_LOAD_RESULT" "FAIL: cleanup not verified: redis_queued missing"

write_evidence "$FIXTURE_DIRECTORY/no-runs"
: > "$FIXTURE_DIRECTORY/no-runs/run-states.txt"
judge_dag_load "$FIXTURE_DIRECTORY/no-runs" 4 waves
expect_equal "no recorded run fails, never passes" "$DAG_LOAD_RESULT" "FAIL: no DAG run was recorded"

write_evidence "$FIXTURE_DIRECTORY/fewer-runs"
echo 4 > "$FIXTURE_DIRECTORY/fewer-runs/expected-runs.txt"
judge_dag_load "$FIXTURE_DIRECTORY/fewer-runs" 4 waves
expect_equal "fewer runs than triggered fails" "$DAG_LOAD_RESULT" "FAIL: 2 DAG runs recorded, 4 expected"

write_evidence "$FIXTURE_DIRECTORY/no-expectation"
rm "$FIXTURE_DIRECTORY/no-expectation/expected-runs.txt"
judge_dag_load "$FIXTURE_DIRECTORY/no-expectation" 4 waves
expect_equal "an unknown expected run count fails, never passes" "$DAG_LOAD_RESULT" "FAIL: expected run count not recorded"

write_evidence "$FIXTURE_DIRECTORY/trigger-failed"
echo "tutorial m341-waves-20261220120000-w1-r0 DagRunAlreadyExists" > "$FIXTURE_DIRECTORY/trigger-failed/trigger-failures.txt"
judge_dag_load "$FIXTURE_DIRECTORY/trigger-failed" 4 waves
expect_equal "a failed trigger fails and names DAG and run ID" "$DAG_LOAD_RESULT" \
  "FAIL: trigger failed: DAG tutorial run m341-waves-20261220120000-w1-r0 (DagRunAlreadyExists)"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
