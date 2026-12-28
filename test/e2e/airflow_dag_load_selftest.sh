#!/usr/bin/env bash
# Self-test for the judgement of airflow_dag_load.sh (M341). Needs no cluster: it
# feeds recorded-sample evidence directories to judge_dag_load. Cases: a passing
# load, an OOM kill while every run succeeded, a failed run without OOM, concurrency
# not reached, cleanup left over (alone and ahead of an OOM kill), cleanup not verified.
# Also: worker names from real status records sampled by the real sampler, --workers,
# the overlap of task times, the load driver's trigger decision and slice (with
# python3, no Airflow), the slice loop, and the arguments.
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

# write_task_times writes a worker's task times: $3 tasks that all overlap from
# 1005 to 1015 s. Arguments: evidence directory, hostname, number of tasks.
write_task_times() {
  local task_number
  for ((task_number = 0; task_number < $3; task_number++)); do
    printf '%s\t%s\t%s\n' "$2" $((1001 + task_number)) $((1015 + task_number)) >> "$1/task-times.tsv"
  done
}

# write_evidence writes a passing evidence directory: two workers with 4 tasks
# running at once, every run in success, a clean cleanup. Arguments: directory.
write_evidence() {
  local directory="$1"
  mkdir -p "$directory"
  printf '%s\n' "worker-aaa	node-1	host-aaa" "worker-bbb	node-2	host-bbb" > "$directory/workers.tsv"
  write_worker_samples "$directory" worker-aaa 0
  write_worker_samples "$directory" worker-bbb 0
  : > "$directory/task-times.tsv"
  write_task_times "$directory" host-aaa 4
  write_task_times "$directory" host-bbb 4
  printf '%s\n' "RUN example_complex m341-w1-r0 success" "RUN tutorial m341-w1-r0 success" > "$directory/run-states.txt"
  echo 2 > "$directory/expected-runs.txt"
  printf '%s\n' "unpaused_dags 0" "active_runs 0" "active_task_instances 0" "celery_active 0" \
    "celery_reserved 0" "celery_scheduled 0" "redis_queued 0" > "$directory/cleanup.txt"
}

write_evidence "$FIXTURE_DIRECTORY/pass"
judge_dag_load "$FIXTURE_DIRECTORY/pass" 4 load
expect_equal "a clean load that reaches concurrency 4 passes" "$DAG_LOAD_RESULT" "PASS"
expect_contains "the report lists worker-aaa with its measurements" "$DAG_LOAD_REPORT" \
  "worker-aaa node=node-1 limit_mib=2432 peak_memory_mib=2003 peak_working_set_mib=1764 oom_kills=0 cpu_average_m=750 cpu_peak_m=1000 throttled_percent=10.0 max_running_tasks=4 all_slots_busy_seconds=11"

write_evidence "$FIXTURE_DIRECTORY/oom"
write_worker_samples "$FIXTURE_DIRECTORY/oom" worker-bbb 3
judge_dag_load "$FIXTURE_DIRECTORY/oom" 4 load
expect_equal "an OOM kill fails although every run succeeded" "$DAG_LOAD_RESULT" "FAIL: worker-bbb had 3 OOM kills (oom_kill increased during the load)"

write_evidence "$FIXTURE_DIRECTORY/failed"
printf '%s\n' "RUN example_complex m341-w1-r0 success" "RUN tutorial m341-w2-r1 failed" \
  "TASK tutorial m341-w2-r1 print_date failed" "TASK tutorial m341-w2-r1 templated upstream_failed" > "$FIXTURE_DIRECTORY/failed/run-states.txt"
judge_dag_load "$FIXTURE_DIRECTORY/failed" 4 load
expect_equal "a failed run without OOM fails and names DAG, run and tasks" "$DAG_LOAD_RESULT" \
  "FAIL: DAG tutorial run m341-w2-r1 ended in failed; task instances: print_date=failed templated=upstream_failed"

write_evidence "$FIXTURE_DIRECTORY/light"
: > "$FIXTURE_DIRECTORY/light/task-times.tsv"
write_task_times "$FIXTURE_DIRECTORY/light" host-aaa 4
write_task_times "$FIXTURE_DIRECTORY/light" host-bbb 3
judge_dag_load "$FIXTURE_DIRECTORY/light" 4 load
expect_equal "concurrency not reached fails and names the worker" "$DAG_LOAD_RESULT" \
  "FAIL: load not valid for concurrency 4: worker-bbb ran at most 3 tasks at once"
judge_dag_load "$FIXTURE_DIRECTORY/light" 4 single
expect_equal "single mode does not require the concurrency" "$DAG_LOAD_RESULT" "PASS"

write_evidence "$FIXTURE_DIRECTORY/leftover"
sed -i 's/^redis_queued 0$/redis_queued 2/' "$FIXTURE_DIRECTORY/leftover/cleanup.txt"
judge_dag_load "$FIXTURE_DIRECTORY/leftover" 4 load
expect_equal "cleanup left over fails and names the check" "$DAG_LOAD_RESULT" "FAIL: cleanup left redis_queued=2"

write_evidence "$FIXTURE_DIRECTORY/leftover-and-oom"
sed -i 's/^unpaused_dags 0$/unpaused_dags 1/' "$FIXTURE_DIRECTORY/leftover-and-oom/cleanup.txt"
write_worker_samples "$FIXTURE_DIRECTORY/leftover-and-oom" worker-aaa 2
judge_dag_load "$FIXTURE_DIRECTORY/leftover-and-oom" 4 load
expect_equal "cleanup is judged before the OOM kills" "$DAG_LOAD_RESULT" "FAIL: cleanup left unpaused_dags=1"

write_evidence "$FIXTURE_DIRECTORY/unverified"
sed -i '/^redis_queued /d' "$FIXTURE_DIRECTORY/unverified/cleanup.txt"
judge_dag_load "$FIXTURE_DIRECTORY/unverified" 4 load
expect_equal "a missing cleanup check fails, never passes" "$DAG_LOAD_RESULT" "FAIL: cleanup not verified: redis_queued missing"

write_evidence "$FIXTURE_DIRECTORY/no-runs"
: > "$FIXTURE_DIRECTORY/no-runs/run-states.txt"
judge_dag_load "$FIXTURE_DIRECTORY/no-runs" 4 load
expect_equal "no recorded run fails, never passes" "$DAG_LOAD_RESULT" "FAIL: no DAG run was recorded"

write_evidence "$FIXTURE_DIRECTORY/fewer-runs"
echo 4 > "$FIXTURE_DIRECTORY/fewer-runs/expected-runs.txt"
judge_dag_load "$FIXTURE_DIRECTORY/fewer-runs" 4 load
expect_equal "fewer runs than triggered fails" "$DAG_LOAD_RESULT" "FAIL: 2 DAG runs recorded, 4 expected"

write_evidence "$FIXTURE_DIRECTORY/no-expectation"
rm "$FIXTURE_DIRECTORY/no-expectation/expected-runs.txt"
judge_dag_load "$FIXTURE_DIRECTORY/no-expectation" 4 load
expect_equal "an unknown expected run count fails, never passes" "$DAG_LOAD_RESULT" "FAIL: expected run count not recorded"

write_evidence "$FIXTURE_DIRECTORY/trigger-failed"
echo "tutorial m341-waves-20261220120000-w1-r0 DagRunAlreadyExists" > "$FIXTURE_DIRECTORY/trigger-failed/trigger-failures.txt"
judge_dag_load "$FIXTURE_DIRECTORY/trigger-failed" 4 load
expect_equal "a failed trigger fails and names DAG and run ID" "$DAG_LOAD_RESULT" \
  "FAIL: trigger failed: DAG tutorial run m341-waves-20261220120000-w1-r0 (DagRunAlreadyExists)"

# ---- worker names from the status API (finding V3) ---------------------------------

# The two worker elements of .instances[] are real /api/status records of cca-iso
# (M341 2.2); the scheduler and the stopped worker are made up in the same shape.
STATUS_FIXTURE="$FIXTURE_DIRECTORY/status.json"
cat > "$STATUS_FIXTURE" <<'JSON'
{"instances":[
{"id":"15f44ea3ab","service":"worker","state":"running","node":"cca-iso-worker-1","ip":"10.71.186.25","health":"healthy","cpu":"2","memory":"738648064","init_phase":"complete","startup":"succeeded","liveness":"healthy","status_reason":"running","created_at":"2026-12-20T17:50:59Z"},
{"id":"c486d629ff","service":"worker","state":"running","node":"cca-iso-worker-2","ip":"10.71.223.12","health":"healthy","cpu":"996","memory":"801226752","init_phase":"complete","startup":"succeeded","liveness":"healthy","status_reason":"running","created_at":"2026-12-21T09:48:25Z"},
{"id":"0a1b2c3d4e","service":"scheduler","state":"running","node":"cca-iso-worker-2"},
{"id":"ffffffffff","service":"worker","state":"pending","node":"cca-iso-worker-1"}
]}
JSON

# fetch_status replaces the status API call with the recorded records.
fetch_status() { cat "$STATUS_FIXTURE"; }

# discover_with prints what discover_workers selects for a --workers filter, or its
# error. Argument: filter.
discover_with() {
  (WORKER_FILTER="$1"; WORKER_INSTANCES=(); WORKER_NODES=(); discover_workers
   echo "scheduler=$SCHEDULER_INSTANCE workers=${WORKER_INSTANCES[*]} nodes=${WORKER_NODES[*]}") 2>&1
}

expect_equal "the workers and the scheduler are named <service>-<id>" "$(discover_with "")" \
  "scheduler=scheduler-0a1b2c3d4e workers=worker-15f44ea3ab worker-c486d629ff nodes=cca-iso-worker-1 cca-iso-worker-2"
expect_equal "--workers accepts the name cca get instances prints" "$(discover_with worker-c486d629ff)" \
  "scheduler=scheduler-0a1b2c3d4e workers=worker-c486d629ff nodes=cca-iso-worker-2"
expect_contains "a --workers name that matches nothing fails and is named" \
  "$(discover_with worker-15f44ea3ab,worker-0000000000)" "ERROR: --workers matches no running worker instance: worker-0000000000"
expect_contains "a short ID in --workers is not silently ignored" "$(discover_with 15f44ea3ab)" \
  "ERROR: --workers matches no running worker instance: 15f44ea3ab"

# The real sampler runs once over a fake cgroup tree laid out as on the node, with the
# names taken from the status records, and its samples go through to the judgement.
CGROUP_FIXTURE="$FIXTURE_DIRECTORY/cgroup/worker-15f44ea3ab"
mkdir -p "$CGROUP_FIXTURE"
echo 1048576000 > "$CGROUP_FIXTURE/memory.current"
echo 1153433600 > "$CGROUP_FIXTURE/memory.peak"
echo 1610612736 > "$CGROUP_FIXTURE/memory.max"
printf '%s\n' "anon 600000000" "inactive_file 104857600" > "$CGROUP_FIXTURE/memory.stat"
echo "oom_kill 0" > "$CGROUP_FIXTURE/memory.events"
printf '%s\n' "usage_usec 500000" "nr_periods 10" "nr_throttled 1" "throttled_usec 5" > "$CGROUP_FIXTURE/cpu.stat"

WORKER_FILTER=""; WORKER_INSTANCES=(); WORKER_NODES=()
discover_workers
(
  # sleep ends the sampler after its first round.
  # shellcheck disable=SC2154,SC2317  # stop_file is set by SAMPLER_SCRIPT, which calls sleep
  sleep() { touch "$stop_file"; }
  export -f sleep
  timeout 10 bash -c "$SAMPLER_SCRIPT" sampler "$FIXTURE_DIRECTORY/cgroup" "$FIXTURE_DIRECTORY/sampler.stop" 1 \
    "${WORKER_INSTANCES[@]}"
) > "$FIXTURE_DIRECTORY/sampler.tsv"
EVIDENCE_DIRECTORY="$FIXTURE_DIRECTORY/sampled"
mkdir -p "$EVIDENCE_DIRECTORY"
# ssh_vm replaces the node access: it returns the sampler output.
ssh_vm() { cat "$FIXTURE_DIRECTORY/sampler.tsv"; }
fetch_node_samples cca-iso-worker-1
printf '%s\t%s\t%s\n' "${WORKER_INSTANCES[0]}" "${WORKER_NODES[0]}" "${WORKER_INSTANCES[0]}" > "$EVIDENCE_DIRECTORY/workers.tsv"
expect_equal "the sampler's samples of a status-record worker reach the OOM judgement" \
  "$(judge_oom_kills "$EVIDENCE_DIRECTORY" 4 load && echo judged)" "judged"
expect_contains "the report has the sampled worker's memory" "$(build_worker_report "$EVIDENCE_DIRECTORY" 4)" \
  "worker-15f44ea3ab node=cca-iso-worker-1 limit_mib=1536 peak_memory_mib=1100 peak_working_set_mib=900"

# ---- overlap of task times -----------------------------------------------------------

# A task that ends at the moment another starts does not overlap it.
TIMES_FIXTURE="$FIXTURE_DIRECTORY/task-times.tsv"
printf '%s\t%s\t%s\n' host-aaa 10 20 host-aaa 20 30 host-bbb 0 100 > "$TIMES_FIXTURE"
expect_equal "back-to-back tasks do not overlap" "$(worker_task_overlap "$TIMES_FIXTURE" host-aaa 2)" "1 0"
printf '%s\t%s\t%s\n' host-aaa 10.5 30 host-aaa 12 20.5 host-aaa 25 40 host-aaa 26 28 > "$TIMES_FIXTURE"
expect_equal "the largest overlap and the time with 2 slots busy" \
  "$(worker_task_overlap "$TIMES_FIXTURE" host-aaa 2)" "3 14"
expect_equal "a host without tasks has no overlap" "$(worker_task_overlap "$TIMES_FIXTURE" host-zzz 2)" "0 0"

for missing in empty absent; do
  write_evidence "$FIXTURE_DIRECTORY/times-$missing"
  if [[ "$missing" == empty ]]; then : > "$FIXTURE_DIRECTORY/times-$missing/task-times.tsv"
  else rm "$FIXTURE_DIRECTORY/times-$missing/task-times.tsv"; fi
  judge_dag_load "$FIXTURE_DIRECTORY/times-$missing" 4 load
  expect_equal "$missing task times fail the concurrency judgement" "$DAG_LOAD_RESULT" \
    "FAIL: load not valid for concurrency 4: no task times recorded"
done

write_evidence "$FIXTURE_DIRECTORY/slice-failed"
echo "slice from pass 2: exit status 124" > "$FIXTURE_DIRECTORY/slice-failed/load-failures.txt"
judge_dag_load "$FIXTURE_DIRECTORY/slice-failed" 4 load
expect_equal "a failed load slice fails the check" "$DAG_LOAD_RESULT" \
  "FAIL: load driver failed: slice from pass 2: exit status 124"

# ---- the load driver's decision (pure) -----------------------------------------------

# decide prints the driver's decision. Arguments: passes triggered, tasks
# scheduled, queued or running, unfinished passes, slots, seconds of load left.
decide() {
  python3 -c "$PY_PASS_DECISION
print(load_pass_decision($1, $2, $3, $4, $5))"
}

expect_equal "pass 1 is always triggered" "$(decide 0 None None 8 -5)" "trigger"
expect_equal "fewer tasks than twice the slots triggers" "$(decide 1 15 1 8 100)" "trigger"
expect_equal "twice the slots waits" "$(decide 1 16 1 8 100)" "wait"
expect_equal "two unfinished passes still trigger" "$(decide 2 0 2 8 100)" "trigger"
expect_equal "three unfinished passes wait" "$(decide 3 0 3 8 100)" "wait"
expect_equal "after the load time nothing is triggered" "$(decide 1 0 0 8 0)" "stop"
expect_equal "unreadable progress neither triggers nor ends the load" "$(decide 1 None None 8 100)" "wait"
expect_equal "unreadable progress after the load time stops" "$(decide 1 None None 8 -5)" "stop"

# ---- the load driver's slice ---------------------------------------------------------

# slice_with runs the driver's slice on a simulated clock (8 slots, 60 s slice)
# with scripted progress replies. A trigger prints the pass log it finds.
# Arguments: first pass, seconds of load left, failing run ID, replies (Python list).
slice_with() {
  local pass_log="$FIXTURE_DIRECTORY/slice.passes"
  rm -f "$pass_log"
  python3 -c "$PY_PASS_DECISION$PY_LOAD_SLICE
now = [0.0]
replies = $4
def read_progress():
    reply = replies.pop(0) if replies else (99, 1)
    if reply is None:
        raise RuntimeError('unreadable')
    return reply
def trigger_pass(run_id):
    logged = [line.split()[-1] for line in open('$pass_log')]
    print('trigger', run_id, 'logged', logged[-1])
    return [('tutorial', 'Boom')] if run_id == '$3' else []
def advance(seconds):
    now[0] += seconds
sys.exit(run_slice('$pass_log', 'base', $1, 8, $2, 60, 0.0, read_progress, trigger_pass, lambda: now[0], advance))
" 2>&1
  echo "status=$?"
}

expect_equal "a first slice triggers pass 1 and names each pass before triggering it" \
  "$(slice_with 1 500 none "[(0, 1)]" | tr '\n' ';')" \
  "LOAD pass 1;trigger base-p1 logged 1;LOAD pass 2;trigger base-p2 logged 2;LOAD end next=3 state=more;status=0;"
expect_equal "a later slice continues the numbering and ends at the load time" \
  "$(slice_with 4 5 none "[(0, 0)]" | tr '\n' ';')" \
  "LOAD pass 4;trigger base-p4 logged 4;LOAD end next=5 state=over;status=0;"
expect_equal "a slice after the load time triggers nothing" "$(slice_with 4 -1 none "[(0, 0)]" | tr '\n' ';')" \
  "LOAD end next=4 state=over;status=0;"
expect_equal "a failed trigger ends the slice as failed" "$(slice_with 2 500 base-p2 "[(0, 1)]" | tr '\n' ';')" \
  "LOAD pass 2;trigger base-p2 logged 2;LOAD failed tutorial base-p2 Boom;status=1;"
expect_contains "a slice without one readable poll fails" \
  "$(slice_with 2 500 none "[None] * 100" | tr '\n' ';')" "LOAD error no readable progress;status=1;"
expect_contains "one unreadable poll is only waited out" \
  "$(slice_with 2 500 none "[None, (0, 1)]" | tr '\n' ';')" "LOAD pass 2;trigger base-p2 logged 2;LOAD end next=3"
expect_equal "the whole driver is valid Python" \
  "$(python3 -c 'import sys; compile(sys.argv[1], "driver", "exec"); print("ok")' "$PY_LOAD_DRIVER" 2>&1)" "ok"

# ---- the slice loop ------------------------------------------------------------------

# load_with runs run_timed_load on a simulated clock (2 min load, 8 slots). Each
# slice takes the next scripted reply "status|output" (lines split by ;), and the
# pass log in the container reads $2 ("unreadable" = cannot be read). Prints the
# result, the first pass and seconds left given to each slice, the expected runs
# and the recorded failures. Arguments: case name, pass log, slice replies.
load_with() {
  (
    case_name="$1"; container_log="$2"; shift 2
    EVIDENCE_DIRECTORY="$FIXTURE_DIRECTORY/load-$case_name"
    mkdir -p "$EVIDENCE_DIRECTORY"
    printf '%s\n' "$@" > "$EVIDENCE_DIRECTORY/replies"
    : > "$EVIDENCE_DIRECTORY/slices"; : > "$EVIDENCE_DIRECTORY/trigger-failures.txt"
    : > "$EVIDENCE_DIRECTORY/load-failures.txt"
    unset SECONDS # then it is a plain variable: the real time a slice takes does not move the simulated clock
    LOAD_MINUTES=2; RUN_ID_BASE="base"; SCHEDULER_INSTANCE="scheduler-x"; SECONDS=0
    # sleep advances the script's clock instead of waiting.
    sleep() { SECONDS=$((SECONDS + $1)); }
    # log keeps the progress lines out of the result. It runs in the loop's own
    # shell after each slice, so it is where the slice's 60 s pass on the clock.
    log() { SECONDS=$((SECONDS + 60)); }
    # airflow_python replays one slice. Arguments: code, run ID base, DAGs, first pass, slots, seconds left.
    airflow_python() {
      local reply
      echo "$4@$6" >> "$EVIDENCE_DIRECTORY/slices"
      reply=$(head -n 1 "$EVIDENCE_DIRECTORY/replies"); sed -i 1d "$EVIDENCE_DIRECTORY/replies"
      tr ';' '\n' <<< "${reply#*|}"
      return "${reply%%|*}"
    }
    # timed_cca_exec replays the pass log of the scheduler container.
    timed_cca_exec() {
      [[ "$container_log" != unreadable ]] || return 1
      tr ';' '\n' <<< "$container_log"
    }
    run_timed_load 8 && status=ok || status=failed
    echo "$status slices=$(tr '\n' ' ' < "$EVIDENCE_DIRECTORY/slices")expected=$(cat "$EVIDENCE_DIRECTORY/expected-runs.txt" 2>/dev/null || echo unknown) failures=$(cat "$EVIDENCE_DIRECTORY/trigger-failures.txt" "$EVIDENCE_DIRECTORY/load-failures.txt")"
  )
}

FIRST_SLICE="0|LOAD pass 1;a log line;LOAD pass 2;LOAD end next=3 state=more"
expect_equal "slices continue the pass numbering until the load time is over" \
  "$(load_with ok unreadable "$FIRST_SLICE" "0|LOAD pass 3;LOAD end next=4 state=over")" \
  "ok slices=1@120 3@60 expected=27 failures="
expect_equal "a cut-off slice fails, counts its attempted passes and is not repeated" \
  "$(load_with cut "LOAD pass 1;LOAD pass 2;LOAD pass 3" "$FIRST_SLICE" "124|" "$FIRST_SLICE")" \
  "failed slices=1@120 3@60 expected=27 failures=slice from pass 3: exit status 124"
expect_equal "a reply without its end line fails" \
  "$(load_with unread "LOAD pass 1" "0|LOAD pass 1")" \
  "failed slices=1@120 expected=9 failures=slice from pass 1: unreadable reply"
expect_equal "a reply that skips a pass number fails" \
  "$(load_with skip "LOAD pass 2" "0|LOAD pass 2;LOAD end next=3 state=over")" \
  "failed slices=1@120 expected=18 failures=slice from pass 1: unreadable reply"
expect_equal "a failed trigger is recorded with DAG and run ID" \
  "$(load_with trigger "LOAD pass 1;LOAD failed tutorial base-p1 Boom" "1|LOAD pass 1;LOAD failed tutorial base-p1 Boom")" \
  "failed slices=1@120 expected=9 failures=tutorial base-p1 Boom"
expect_equal "an unreadable pass log leaves the expected count unknown" \
  "$(load_with lost unreadable "124|")" \
  "failed slices=1@120 expected=unknown failures=slice from pass 1: exit status 124"
expect_equal "the summary names the load time and the passes" "$(LOAD_MINUTES=15 LOAD_PASSES=3 load_summary load)" \
  "load: 15 min, 3 passes"

# The node sampler must outlive the load time plus both drain limits.
LOAD_MINUTES=15
# ssh_vm records the remote command instead of running it.
ssh_vm() { echo "$2" > "$FIXTURE_DIRECTORY/sampler-command"; }
start_node_sampler node-1 worker-aaa
expect_contains "the sampler's hard limit grows with the load time" "$(cat "$FIXTURE_DIRECTORY/sampler-command")" \
  "timeout -s KILL 9900 "

expect_contains "the usage names --load-minutes" "$(usage)" "--load-minutes N"
expect_equal "the usage no longer names --waves or --runs" "$(usage | grep -c -e '--waves' -e '--runs')" "0"
for invalid_minutes in 0 -3 1.5 abc; do
  expect_contains "--load-minutes $invalid_minutes is refused" \
    "$(VMHERD_BIN=false bash "$SCRIPT_DIR/airflow_dag_load.sh" --load-minutes "$invalid_minutes" 2>&1)" \
    "--load-minutes needs a positive whole number"
done

# ---- samples of several workers and nodes (finding V4) -----------------------------

# fetch_from fills a fresh evidence directory the way main does, one node after the
# other. Each node's raw output holds only the samples of its own workers; a worker
# without samples is left out. Arguments: case name, workers with samples (space
# separated, "name:oom_kills"), then "name@node" for every sampled worker.
fetch_from() {
  local case_name="$1" sampled="$2" placement entry name node
  shift 2
  EVIDENCE_DIRECTORY="$FIXTURE_DIRECTORY/$case_name"
  mkdir -p "$EVIDENCE_DIRECTORY/raw"
  WORKER_INSTANCES=(); WORKER_NODES=()
  : > "$EVIDENCE_DIRECTORY/workers.tsv"
  for placement in "$@"; do
    name="${placement%@*}"; node="${placement#*@}"
    WORKER_INSTANCES+=("$name"); WORKER_NODES+=("$node")
    printf '%s\t%s\t%s\n' "$name" "$node" "$name" >> "$EVIDENCE_DIRECTORY/workers.tsv"
    : >> "$EVIDENCE_DIRECTORY/raw/$node"
    for entry in $sampled; do
      [[ "${entry%:*}" == "$name" ]] || continue
      write_worker_samples "$EVIDENCE_DIRECTORY/raw" "$name" "${entry#*:}"
      cat "$EVIDENCE_DIRECTORY/raw/samples-$name.tsv" >> "$EVIDENCE_DIRECTORY/raw/$node"
    done
  done
  # ssh_vm returns the node's recorded sampler output. Arguments: node, command.
  ssh_vm() { cat "$EVIDENCE_DIRECTORY/raw/$1"; }
  for node in $(printf '%s\n' "${WORKER_NODES[@]}" | sort -u); do fetch_node_samples "$node"; done
}

# sample_rows prints "<rows> <instances>" of a worker's fetched sample file.
# Argument: instance.
sample_rows() {
  awk -F'\t' '!seen[$2]++ { names = names " " $2 } END { print NR + 0 names }' \
    "$EVIDENCE_DIRECTORY/samples-$1.tsv" 2>/dev/null || echo missing
}

fetch_from two-nodes "worker-aaa:1 worker-bbb:2" worker-aaa@node-1 worker-bbb@node-2
expect_equal "two nodes: the first node's worker keeps its own samples" "$(sample_rows worker-aaa)" "3 worker-aaa"
expect_equal "two nodes: the second node's worker has its own samples" "$(sample_rows worker-bbb)" "3 worker-bbb"
expect_equal "two nodes: the OOM judgement covers both workers" "$(judge_oom_kills "$EVIDENCE_DIRECTORY")" \
  "worker-aaa had 1 OOM kills (oom_kill increased during the load); worker-bbb had 2 OOM kills (oom_kill increased during the load)"
two_node_report=$(build_worker_report "$EVIDENCE_DIRECTORY" 4)
expect_contains "two nodes: the report measures worker-aaa" "$two_node_report" "worker-aaa node=node-1 limit_mib=2432"
expect_contains "two nodes: the report measures worker-bbb" "$two_node_report" "worker-bbb node=node-2 limit_mib=2432"

fetch_from one-node "worker-aaa:0 worker-bbb:0" worker-aaa@node-1 worker-bbb@node-1
expect_equal "one node: each of its workers gets only its own rows" \
  "$(sample_rows worker-aaa); $(sample_rows worker-bbb)" "3 worker-aaa; 3 worker-bbb"

fetch_from silent-node "worker-aaa:0" worker-aaa@node-1 worker-bbb@node-2
expect_equal "a silent node: the other node's worker keeps its samples" "$(sample_rows worker-aaa)" "3 worker-aaa"
expect_equal "a silent node: its worker fails the judgement" "$(judge_oom_kills "$EVIDENCE_DIRECTORY")" \
  "no cgroup samples for worker-bbb"

[[ "$FAILURES" -eq 0 ]] || { echo "$FAILURES failure(s)"; exit 1; }
echo "all passed"
