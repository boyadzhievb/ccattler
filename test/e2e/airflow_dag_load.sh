#!/usr/bin/env bash
# airflow_dag_load.sh - M341 DAG-load check for the Airflow workers.
#
# Runs representative DAG activity (stock example DAGs) against the workers of a
# deployed cluster and judges it in this order:
#   1. cleanup: every DAG paused again, no run, task, Celery message or Redis
#      message left (always verified, also after a failure);
#   2. any worker cgroup oom_kill increase fails, even when every run succeeded
#      (an Airflow retry does not hide a kill);
#   3. every triggered DAG run ends in success, with no failed or upstream_failed task;
#   4. each worker reached its declared Celery concurrency, else the load is not valid.
# Prints per worker: memory limit, peak memory, peak working set (memory.current
# minus inactive file cache), OOM kills, average and peak CPU, throttled share of
# CPU periods, most tasks running at once. Prints PASS or FAIL; non-zero exit on FAIL.
#
# Modes: --single (one run per DAG, one after the other: shows which DAGs
# succeed alone) or --waves W --runs R (default 3 x 3, 180 s apart).
# Changes cluster state: unpauses and triggers the DAG set, then pauses it again.
# The workload definition is never touched. Never run it from CI; run it by
# hand on a test cluster (design/TESTING.md). Every `cca exec` is limited by
# `timeout`. The offline judgement test is airflow_dag_load_selftest.sh.
#
# Environment overrides (defaults are the deploy cluster): CTRL_NODE, CTRL_IP,
# VMHERD_DIR, VMHERD_BIN, SSH_USER. HOST_CPU_COMMAND (optional): a command that
# prints the experiment host's first /proc/stat line, for example
# "ssh user@host head -1 /proc/stat"; it is sampled every 5 s and reported.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

WORKER_SERVICE="worker"            # the Celery worker service
SCHEDULER_SERVICE="scheduler"      # the service whose container drives Airflow
DAG_SET="example_bash_operator example_complex example_task_group example_xcom example_dynamic_task_mapping tutorial tutorial_taskflow_api example_branch_operator example_setup_teardown"  # representative stock DAGs
RUN_ID_PREFIX="m341"               # prefix of every run ID this check creates
RUN_ID_BASE=""                     # RUN_ID_PREFIX-mode-timestamp, set in main: one invocation's runs never meet another's
CONCURRENCY_SETTING="AIRFLOW__CELERY__WORKER_CONCURRENCY"  # declares each worker's concurrency
CELERY_APP="airflow.providers.celery.executors.celery_executor.app"  # as in the worker probes
CGROUP_ROOT="/sys/fs/cgroup/ccattler"  # CCattler's per-instance cgroups on a node
DEFAULT_WAVES=3                    # trigger waves
DEFAULT_RUNS_PER_DAG=3             # runs of each DAG per wave
WAVE_GAP_SECONDS=180               # pause between two waves
IDLE_BASELINE_SECONDS=60           # sampling before any DAG activity
IDLE_TAIL_SECONDS=60               # sampling after the DAGs are paused
WORKER_SAMPLE_SECONDS=1            # cgroup sampling period on the worker nodes
TASK_COUNT_SECONDS=5               # period of the running-tasks-per-worker count
HOST_SAMPLE_SECONDS=5              # period of the host CPU sample
PROGRESS_SECONDS=30                # period of the backlog poll
DRAIN_LIMIT_SECONDS=3600           # longest wait for runs and tasks to finish, also in the cleanup
CCA_EXEC_TIMEOUT_SECONDS=180       # limit of every `cca exec` (a hung one stalled run 2.5 for 3 min)
STATUS_TIMEOUT_SECONDS=30          # limit of the status API call
SAMPLER_HARD_LIMIT_SECONDS=7200    # the node sampler ends by itself after this
SAMPLER_STOP_FILE="/tmp/m341-sampler.stop"      # on a node: its existence stops the sampler
SAMPLER_OUTPUT_FILE="/tmp/m341-sampler.tsv"     # on a node: the sampler's samples
OUTPUT_DIRECTORY_PREFIX="airflow-dag-load"
CLEANUP_KEYS=(unpaused_dags active_runs active_task_instances celery_active celery_reserved celery_scheduled redis_queued)

CTRL_NODE="${CTRL_NODE:-cca-deploy-ctrl}"
CTRL_IP="${CTRL_IP:-192.168.124.10}"
VMHERD_DIR="${VMHERD_DIR:-$SCRIPT_DIR/vm-deploy}"
VMHERD_BIN="${VMHERD_BIN:-vmherd}"
SSH_USER="${SSH_USER:-vmherd}"
HOST_CPU_COMMAND="${HOST_CPU_COMMAND:-}"
BAREMETAL=false                    # used by node_ssh.sh: nodes are vmherd VMs
CCA_API="https://${CTRL_IP}:9770"
MODE="waves"                       # single or waves
WAVES="$DEFAULT_WAVES"             # --waves
RUNS_PER_DAG="$DEFAULT_RUNS_PER_DAG"  # --runs
WORKER_FILTER=""                   # --workers: comma-separated instance IDs, empty = every running worker
OUTPUT_DIRECTORY=""                # set from --output-directory, else created below
EVIDENCE_DIRECTORY=""              # $OUTPUT_DIRECTORY/evidence: what judge_dag_load reads
SCHEDULER_INSTANCE=""              # running scheduler instance (drives Airflow)
declare -a WORKER_INSTANCES=() WORKER_NODES=()   # parallel lists: sampled workers and their nodes
BACKGROUND_PIDS=()                 # local monitors to kill on exit
SAMPLED_NODES=()                   # nodes whose sampler may still run
CLEANUP_VERIFIED=false             # true once run_cleanup finished
DAG_LOAD_RESULT=""                 # set by judge_dag_load: PASS or FAIL: <reason>
DAG_LOAD_REPORT=""                 # set by judge_dag_load: one line per worker

# usage prints the command line help.
usage() {
    cat <<'USAGE'
Usage: airflow_dag_load.sh [--single | --waves W --runs R] [--workers ID,ID]
                           [--output-directory DIR] [--help]

Runs representative stock example DAGs on the Airflow workers and checks:
cleanup, no worker OOM kill, every run in success, declared concurrency reached.
--single runs one run per DAG, one after the other (default mode is 3 waves x 3
runs per DAG). Keeps all evidence in DIR. PASS/FAIL summary; non-zero exit on FAIL.
USAGE
}

# log prints a timestamped progress line to stdout.
log() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

# fail prints an error and exits; the EXIT trap still stops samplers and pauses the DAGs.
fail() { printf 'ERROR: %s\n' "$*" >&2; exit 2; }

# shellcheck source=node_ssh.sh
source "$SCRIPT_DIR/node_ssh.sh"
# shellcheck source=local_admin_access.sh
source "$SCRIPT_DIR/local_admin_access.sh"

# ---- judgement (pure: reads the evidence directory only) -----------------------------

# worker_rows prints the workers.tsv rows (instance, node, hostname). Arguments: evidence directory.
worker_rows() { cat "$1/workers.tsv" 2>/dev/null; }

# worker_oom_increase prints how far a worker's oom_kill counter rose during the samples.
# Arguments: evidence directory, instance.
worker_oom_increase() {
    awk -F'\t' 'NR == 1 { first = $8 } $8 > highest { highest = $8 } END { print highest - first }' "$1/samples-$2.tsv"
}

# worker_max_running_tasks prints the most tasks seen running on a worker's hostname.
# Arguments: evidence directory, hostname.
worker_max_running_tasks() {
    awk -F'\t' -v host="$2" '$2 == host && $3 + 0 > highest { highest = $3 + 0 } END { print highest + 0 }' \
        "$1/running-tasks.tsv" 2>/dev/null || echo 0
}

# worker_cgroup_report prints a worker's memory, OOM and CPU figures from its samples.
# Memory is in MiB, CPU in millicores from consecutive usage_usec samples. Arguments: samples file.
worker_cgroup_report() {
    awk -F'\t' '
        NR == 1 { first_epoch = $1; first_usage = $9; first_periods = $10; first_throttled = $11; first_oom = $8 }
        { if ($4 > peak_memory) peak_memory = $4
          if ($3 - $7 > peak_working_set) peak_working_set = $3 - $7
          if ($8 > highest_oom) highest_oom = $8
          limit = $5
          if (NR > 1 && $1 > previous_epoch) {
              cpu = ($9 - previous_usage) / ($1 - previous_epoch) / 1000
              if (cpu > peak_cpu) peak_cpu = cpu }
          previous_epoch = $1; previous_usage = $9; last_periods = $10; last_throttled = $11 }
        END { span = previous_epoch - first_epoch
              average_cpu = (span > 0) ? (previous_usage - first_usage) / span / 1000 : 0
              period_delta = last_periods - first_periods
              throttled = (period_delta > 0) ? 100 * (last_throttled - first_throttled) / period_delta : 0
              printf "limit_mib=%.0f peak_memory_mib=%.0f peak_working_set_mib=%.0f oom_kills=%d cpu_average_m=%.0f cpu_peak_m=%.0f throttled_percent=%.1f",
                  limit / 1048576, peak_memory / 1048576, peak_working_set / 1048576, highest_oom - first_oom,
                  average_cpu, peak_cpu, throttled }' "$1"
}

# build_worker_report prints one line per worker. Arguments: evidence directory.
build_worker_report() {
    local evidence_directory="$1" instance node hostname
    while IFS=$'\t' read -r instance node hostname; do
        [[ -r "$evidence_directory/samples-$instance.tsv" ]] || { echo "$instance node=$node no samples"; continue; }
        echo "$instance node=$node $(worker_cgroup_report "$evidence_directory/samples-$instance.tsv") max_running_tasks=$(worker_max_running_tasks "$evidence_directory" "$hostname")"
    done < <(worker_rows "$evidence_directory")
}

# judge_cleanup fails when a cleanup check is missing or not zero. Prints the reason.
# Arguments: evidence directory, declared concurrency, mode.
judge_cleanup() {
    local cleanup_file="$1/cleanup.txt" key value leftovers=""
    [[ -r "$cleanup_file" ]] || { echo "cleanup not verified: cleanup.txt missing"; return 1; }
    for key in "${CLEANUP_KEYS[@]}"; do
        value=$(awk -v key="$key" '$1 == key { print $2 }' "$cleanup_file")
        [[ -n "$value" ]] || { echo "cleanup not verified: $key missing"; return 1; }
        [[ "$value" == "0" ]] || leftovers+="${leftovers:+, }$key=$value"
    done
    [[ -z "$leftovers" ]] || { echo "cleanup left $leftovers"; return 1; }
}

# judge_oom_kills fails when a worker's oom_kill counter rose or it has no samples.
# Arguments: evidence directory, declared concurrency, mode.
judge_oom_kills() {
    local instance node hostname increase killed=""
    while IFS=$'\t' read -r instance node hostname; do
        [[ -r "$1/samples-$instance.tsv" ]] || { echo "no cgroup samples for $instance"; return 1; }
        increase=$(worker_oom_increase "$1" "$instance")
        [[ "$increase" -le 0 ]] || killed+="${killed:+; }$instance had $increase OOM kills (oom_kill increased during the load)"
    done < <(worker_rows "$1")
    [[ -z "$killed" ]] || { echo "$killed"; return 1; }
}

# judge_run_states fails when a trigger failed, no run was recorded, the number of
# runs differs from expected-runs.txt, a run is not in success, or a run has a failed
# or upstream_failed task. Names DAG, run and tasks.
# Arguments: evidence directory, declared concurrency, mode.
judge_run_states() {
    local problems expected_runs recorded_runs trigger_failures
    if [[ -s "$1/trigger-failures.txt" ]]; then
        trigger_failures=$(awk '{ message = "DAG " $1 " run " $2 " (" $3 ")"; result = result (result == "" ? "" : "; ") message } END { print result }' "$1/trigger-failures.txt")
        echo "trigger failed: $trigger_failures"; return 1
    fi
    [[ -r "$1/run-states.txt" ]] || { echo "no DAG run was recorded"; return 1; }
    problems=$(awk '
        $1 == "RUN" { key = $2 " " $3; state[key] = $4; order[++run_count] = key }
        $1 == "TASK" { key = $2 " " $3; tasks[key] = tasks[key] (tasks[key] == "" ? "" : " ") $4 "=" $5 }
        END { if (run_count == 0) { print "no DAG run was recorded"; exit 1 }
              for (index_number = 1; index_number <= run_count; index_number++) {
                  key = order[index_number]
                  if (state[key] == "success" && tasks[key] == "") continue
                  split(key, parts, " ")
                  message = "DAG " parts[1] " run " parts[2] " ended in " state[key] "; task instances: " (tasks[key] == "" ? "none" : tasks[key])
                  result = result (result == "" ? "" : "; ") message }
              if (result != "") { print result; exit 1 } }' "$1/run-states.txt") || { echo "$problems"; return 1; }
    expected_runs=$(cat "$1/expected-runs.txt" 2>/dev/null)
    [[ "$expected_runs" =~ ^[0-9]+$ ]] || { echo "expected run count not recorded"; return 1; }
    recorded_runs=$(awk '$1 == "RUN" { count++ } END { print count + 0 }' "$1/run-states.txt")
    [[ "$recorded_runs" -eq "$expected_runs" ]] || { echo "$recorded_runs DAG runs recorded, $expected_runs expected"; return 1; }
}

# judge_concurrency fails when a worker never ran as many tasks at once as declared
# (waves mode only). Arguments: evidence directory, declared concurrency, mode.
judge_concurrency() {
    local instance node hostname highest short=""
    [[ "$3" != "single" ]] || return 0
    while IFS=$'\t' read -r instance node hostname; do
        highest=$(worker_max_running_tasks "$1" "$hostname")
        [[ "$highest" -ge "$2" ]] || short+="${short:+; }$instance ran at most $highest tasks at once"
    done < <(worker_rows "$1")
    [[ -z "$short" ]] || { echo "load not valid for concurrency $2: $short"; return 1; }
}

# judge_dag_load sets DAG_LOAD_RESULT (PASS or FAIL: reason, the first failing
# check in the order cleanup, OOM, run state, concurrency) and DAG_LOAD_REPORT.
# Arguments: evidence directory, declared concurrency, mode (single or waves).
judge_dag_load() {
    local judgement failure_reason
    DAG_LOAD_REPORT=$(build_worker_report "$1")
    DAG_LOAD_RESULT="PASS"
    for judgement in judge_cleanup judge_oom_kills judge_run_states judge_concurrency; do
        failure_reason=$("$judgement" "$1" "$2" "$3") && continue
        DAG_LOAD_RESULT="FAIL: $failure_reason"
        return 0
    done
}

# ---- cluster access -------------------------------------------------------------------

# control_plane_cca runs `sudo cca <arguments>` on the control node.
control_plane_cca() { ssh_vm "$CTRL_NODE" "$(local_admin_cca_remote_command "$CCA_API" "$@")"; }

# timed_cca_exec runs `cca exec` on the control node under a remote `timeout`.
# Arguments: instance, command and its arguments.
timed_cca_exec() {
    local instance="$1"; shift
    ssh_vm "$CTRL_NODE" "timeout $CCA_EXEC_TIMEOUT_SECONDS $(local_admin_cca_remote_command "$CCA_API" exec "$instance" -- "$@")"
}

# fetch_status prints the cluster status JSON.
fetch_status() {
    ssh_vm "$CTRL_NODE" "$(local_admin_curl_remote_command -sf --max-time "$STATUS_TIMEOUT_SECONDS" \
        -H "Accept: application/json" "${CCA_API}/api/status")"
}

# airflow_python runs Python code in the scheduler container. Arguments: code, then its argv.
airflow_python() {
    local python_code="$1"; shift
    timed_cca_exec "$SCHEDULER_INSTANCE" python -c "$python_code" "$@"
}

# define_python stores a Python snippet from stdin in the variable named by $1.
define_python() { IFS= read -r -d '' "$1" || true; }

define_python PY_SET_PAUSED <<'PY'
import sys
from airflow.models import DagModel
for dag_id in sys.argv[2].split():
    DagModel.get_dagmodel(dag_id).set_is_paused(is_paused=(sys.argv[1] == 'True'))
    print(dag_id, 'paused' if sys.argv[1] == 'True' else 'unpaused')
PY

define_python PY_TRIGGER <<'PY'
import sys
from airflow.api.common.trigger_dag import trigger_dag
failed = False
for dag_id in sys.argv[2].split():
    try:
        run = trigger_dag(dag_id, run_id=sys.argv[1], replace_microseconds=False)
        print('triggered', dag_id, run.run_id)
    except Exception as error:
        failed = True
        print('failed', dag_id, sys.argv[1], type(error).__name__)
sys.exit(1 if failed else 0)
PY

define_python PY_PROGRESS <<'PY'
from sqlalchemy import func
from airflow.settings import Session
from airflow.models import DagRun, TaskInstance
session = Session()
runs = dict(session.query(DagRun.state, func.count()).group_by(DagRun.state).all())
tasks = dict(session.query(TaskInstance.state, func.count()).group_by(TaskInstance.state).all())
backlog = sum(count for state, count in tasks.items() if state in ('queued', 'scheduled', 'running', 'up_for_retry', 'up_for_reschedule', 'deferred', 'restarting'))
print('active_runs=%d task_backlog=%d' % (runs.get('running', 0) + runs.get('queued', 0), backlog))
PY

define_python PY_RUN_STATES <<'PY'
import sys
from airflow.settings import Session
from airflow.models import DagRun, TaskInstance
session = Session()
for run in session.query(DagRun).filter(DagRun.run_id.like(sys.argv[1] + '%')).order_by(DagRun.dag_id, DagRun.run_id):
    print('RUN', run.dag_id, run.run_id, run.state)
for task in session.query(TaskInstance).filter(TaskInstance.run_id.like(sys.argv[1] + '%'), TaskInstance.state.in_(['failed', 'upstream_failed'])).order_by(TaskInstance.dag_id, TaskInstance.run_id, TaskInstance.task_id):
    print('TASK', task.dag_id, task.run_id, task.task_id, task.state)
PY

define_python PY_RUNNING_PER_HOST <<'PY'
from sqlalchemy import func
from airflow.settings import Session
from airflow.models import TaskInstance
for hostname, count in Session().query(TaskInstance.hostname, func.count()).filter(TaskInstance.state == 'running').group_by(TaskInstance.hostname).all():
    print('HOST', hostname, count)
PY

define_python PY_CLEANUP_DB <<'PY'
from airflow.settings import Session
from airflow.models import DagModel, DagRun, TaskInstance
session = Session()
print('unpaused_dags', session.query(DagModel).filter(DagModel.is_paused.is_(False)).count())
print('active_runs', session.query(DagRun).filter(DagRun.state.in_(['running', 'queued'])).count())
print('active_task_instances', session.query(TaskInstance).filter(TaskInstance.state.in_(['queued', 'scheduled', 'running', 'up_for_retry', 'up_for_reschedule', 'deferred', 'restarting'])).count())
PY

define_python PY_REDIS_QUEUED <<'PY'
import redis
client = redis.Redis(host='redis')
queued = sum(client.llen(key) for key in client.keys('*') if client.type(key) == b'list') + client.hlen('unacked')
print('redis_queued', queued)
PY

# ---- samplers -------------------------------------------------------------------------

define_python SAMPLER_SCRIPT <<'SAMPLER'
cgroup_root=$1; stop_file=$2; interval=$3; shift 3
# stat_value prints the value of one key in a cgroup stat file (0 when absent).
stat_value() { awk -v key="$2" '$1 == key { found = $2 } END { print found + 0 }' "$1"; }
while [ ! -e "$stop_file" ]; do
    now=$(date +%s)
    for instance in "$@"; do
        directory="$cgroup_root/$instance"
        [ -r "$directory/memory.current" ] || continue
        memory_max=$(cat "$directory/memory.max"); [ "$memory_max" = max ] && memory_max=0
        printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$now" "$instance" \
            "$(cat "$directory/memory.current")" "$(cat "$directory/memory.peak" 2>/dev/null || echo 0)" "$memory_max" \
            "$(stat_value "$directory/memory.stat" anon)" "$(stat_value "$directory/memory.stat" inactive_file)" \
            "$(stat_value "$directory/memory.events" oom_kill)" "$(stat_value "$directory/cpu.stat" usage_usec)" \
            "$(stat_value "$directory/cpu.stat" nr_periods)" "$(stat_value "$directory/cpu.stat" nr_throttled)" \
            "$(stat_value "$directory/cpu.stat" throttled_usec)"
    done
    sleep "$interval"
done
SAMPLER

# start_node_sampler starts the cgroup sampler on a node for the given workers.
# Arguments: node, instance names.
start_node_sampler() {
    local node_name="$1"; shift
    SAMPLED_NODES+=("$node_name")
    ssh_vm "$node_name" "rm -f $SAMPLER_STOP_FILE $SAMPLER_OUTPUT_FILE; sudo nohup timeout -s KILL $SAMPLER_HARD_LIMIT_SECONDS bash -c $(printf '%q' "$SAMPLER_SCRIPT") sampler $CGROUP_ROOT $SAMPLER_STOP_FILE $WORKER_SAMPLE_SECONDS $* > $SAMPLER_OUTPUT_FILE 2>/dev/null < /dev/null & true"
}

# stop_node_sampler asks a node's sampler to stop. Arguments: node.
stop_node_sampler() {
    ssh_vm "$1" "touch $SAMPLER_STOP_FILE" >/dev/null 2>&1 || log "WARNING: could not stop the sampler on $1; it ends by itself after ${SAMPLER_HARD_LIMIT_SECONDS} s"
}

# monitor_running_tasks appends "epoch hostname count" every TASK_COUNT_SECONDS. Runs in the background.
monitor_running_tasks() {
    local counts
    while :; do
        if counts=$(airflow_python "$PY_RUNNING_PER_HOST" 2>/dev/null); then
            awk -v epoch="$(date +%s)" '$1 == "HOST" { printf "%s\t%s\t%s\n", epoch, $2, $3 }' <<< "$counts" >> "$EVIDENCE_DIRECTORY/running-tasks.tsv"
        fi
        sleep "$TASK_COUNT_SECONDS"
    done
}

# monitor_host_cpu appends "epoch <first /proc/stat line>" of the experiment host. Runs in the background.
monitor_host_cpu() {
    local -a command_words
    read -r -a command_words <<< "$HOST_CPU_COMMAND"
    while :; do
        printf '%s\t%s\n' "$(date +%s)" "$("${command_words[@]}" 2>/dev/null)" >> "$EVIDENCE_DIRECTORY/host-cpu.tsv"
        sleep "$HOST_SAMPLE_SECONDS"
    done
}

# host_cpu_summary prints the host's average and peak busy percentage between samples.
host_cpu_summary() {
    [[ -s "$EVIDENCE_DIRECTORY/host-cpu.tsv" ]] || { echo "host CPU: not sampled (set HOST_CPU_COMMAND)"; return; }
    awk -F'\t' '{ split($2, f, " "); total = 0; for (i = 2; i <= 9; i++) total += f[i]; idle = f[5] + f[6]
        if (NR > 1 && total > previous_total) { busy = 100 * (1 - (idle - previous_idle) / (total - previous_total)); sum += busy; count++; if (busy > peak) peak = busy }
        previous_total = total; previous_idle = idle }
        END { if (count > 0) printf "host CPU: average busy %.1f%%, peak %.1f%% (%d samples)\n", sum / count, peak, count; else print "host CPU: too few samples" }' \
        "$EVIDENCE_DIRECTORY/host-cpu.tsv"
}

# fetch_node_samples copies a node's sampler output into the evidence directory,
# split per worker instance. Arguments: node.
fetch_node_samples() {
    local node_name="$1" instance
    ssh_vm "$node_name" "cat $SAMPLER_OUTPUT_FILE" > "$EVIDENCE_DIRECTORY/samples-$node_name.raw" 2>/dev/null \
        || log "WARNING: could not read the samples of $node_name"
    for instance in "${WORKER_INSTANCES[@]}"; do
        awk -F'\t' -v instance="$instance" '$2 == instance' "$EVIDENCE_DIRECTORY/samples-$node_name.raw" > "$EVIDENCE_DIRECTORY/samples-$instance.tsv"
        [[ -s "$EVIDENCE_DIRECTORY/samples-$instance.tsv" ]] || rm -f "$EVIDENCE_DIRECTORY/samples-$instance.tsv"
    done
}

# ---- run control ------------------------------------------------------------------------

# wait_until_idle polls until no run is active and no task is backlogged, or the limit passes.
# Arguments: limit in seconds. Non-zero at the limit.
wait_until_idle() {
    local deadline=$((SECONDS + $1)) progress_line
    while [[ $SECONDS -lt $deadline ]]; do
        progress_line=$(airflow_python "$PY_PROGRESS" 2>/dev/null) || progress_line=""
        log "  $progress_line"
        [[ "$progress_line" == "active_runs=0 task_backlog=0" ]] && return 0
        sleep "$PROGRESS_SECONDS"
    done
    return 1
}

# trigger_runs triggers one run ID on the given DAGs and records each failure
# (DAG, run ID, reason) in trigger-failures.txt. Non-zero when any trigger failed.
# Arguments: run ID, space-separated DAG IDs.
trigger_runs() {
    local run_id="$1" dag_ids="$2" trigger_output trigger_status=0 dag_id
    trigger_output=$(airflow_python "$PY_TRIGGER" "$run_id" "$dag_ids") || trigger_status=$?
    awk '$1 == "failed" { printf "%s %s %s\n", $2, $3, $4 }' <<< "$trigger_output" >> "$EVIDENCE_DIRECTORY/trigger-failures.txt"
    if [[ "$trigger_status" -ne 0 && -z "$(awk '$1 == "failed"' <<< "$trigger_output")" ]]; then
        for dag_id in $dag_ids; do echo "$dag_id $run_id cca-exec-failed" >> "$EVIDENCE_DIRECTORY/trigger-failures.txt"; done
    fi
    [[ "$trigger_status" -eq 0 ]]
}

# run_waves triggers WAVES waves of RUNS_PER_DAG runs per DAG, WAVE_GAP_SECONDS apart.
run_waves() {
    local wave run_index
    for wave in $(seq "$WAVES"); do
        for run_index in $(seq 0 $((RUNS_PER_DAG - 1))); do
            trigger_runs "$RUN_ID_BASE-w$wave-r$run_index" "$DAG_SET" || { log "ERROR: a trigger failed; stopping the load"; return 1; }
        done
        [[ "$wave" -eq "$WAVES" ]] || sleep "$WAVE_GAP_SECONDS"
    done
}

# run_single triggers one run per DAG and waits for it to finish before the next.
run_single() {
    local dag_id
    for dag_id in $DAG_SET; do
        trigger_runs "$RUN_ID_BASE-w1-r0" "$dag_id" || { log "ERROR: a trigger failed; stopping the load"; return 1; }
        wait_until_idle "$DRAIN_LIMIT_SECONDS" || log "WARNING: $dag_id still active after ${DRAIN_LIMIT_SECONDS} s"
    done
}

# celery_inspect_count prints the number of tasks Celery reports in one inspect
# command across the sampled workers, or "unreadable" when not every worker replied.
# Arguments: inspect command (active, reserved or scheduled).
celery_inspect_count() {
    local reply
    reply=$(timed_cca_exec "${WORKER_INSTANCES[0]}" celery --app "$CELERY_APP" inspect "$1" --json 2>/dev/null) || { echo unreadable; return; }
    jq -s -r --argjson expected "${#WORKER_INSTANCES[@]}" '
        [.[] | objects] as $replies
        | if ($replies | length) == 0 or any($replies[]; has("error")) or ([$replies[] | keys[]] | length) < $expected then "unreadable"
          else [$replies[] | to_entries[] | .value | arrays | length] | add // 0 end' <<< "$reply" 2>/dev/null || echo unreadable
}

# run_cleanup pauses every DAG, waits for the load to drain and writes cleanup.txt
# with the leftover counts. Always verified; judge_cleanup decides.
run_cleanup() {
    local inspect_command
    log "Cleanup: pausing the DAG set"
    airflow_python "$PY_SET_PAUSED" True "$DAG_SET" > "$EVIDENCE_DIRECTORY/pause.txt" 2>&1 || log "WARNING: pausing the DAGs failed"
    wait_until_idle "$DRAIN_LIMIT_SECONDS" || log "WARNING: runs or tasks still active after ${DRAIN_LIMIT_SECONDS} s"
    {
        airflow_python "$PY_CLEANUP_DB" 2>/dev/null
        for inspect_command in active reserved scheduled; do
            echo "celery_$inspect_command $(celery_inspect_count "$inspect_command")"
        done
        timed_cca_exec "${WORKER_INSTANCES[0]}" python -c "$PY_REDIS_QUEUED" 2>/dev/null
    } > "$EVIDENCE_DIRECTORY/cleanup.txt"
    CLEANUP_VERIFIED=true
}

# stop_background_monitors kills the local monitors and stops the node samplers.
stop_background_monitors() {
    local background_pid node_name
    for background_pid in "${BACKGROUND_PIDS[@]}"; do kill "$background_pid" 2>/dev/null; done
    BACKGROUND_PIDS=()
    for node_name in "${SAMPLED_NODES[@]}"; do stop_node_sampler "$node_name"; done
}

# emergency_cleanup runs on EXIT, INT and TERM: stops the monitors and, when the
# verified cleanup did not run, pauses the DAG set best effort.
emergency_cleanup() {
    stop_background_monitors
    if [[ "$CLEANUP_VERIFIED" != "true" && -n "$SCHEDULER_INSTANCE" ]]; then
        log "Pausing the DAG set after an early exit"
        airflow_python "$PY_SET_PAUSED" True "$DAG_SET" >/dev/null 2>&1 || log "WARNING: could not pause the DAGs; pause them by hand"
    fi
}

# on_interrupt turns INT and TERM into a normal exit so the EXIT trap cleans up.
on_interrupt() { log "Interrupted"; exit 130; }

# discover_workers fills the instance, node and evidence lists from the status API.
discover_workers() {
    local status_json instance node
    status_json=$(fetch_status) || fail "status API unreachable"
    SCHEDULER_INSTANCE=$(jq -r --arg service "$SCHEDULER_SERVICE" '[.instances[]? | select(.service == $service and .state == "running")][0].id // empty' <<< "$status_json")
    [[ -n "$SCHEDULER_INSTANCE" ]] || fail "no running $SCHEDULER_SERVICE instance"
    while read -r instance node; do
        [[ -z "$WORKER_FILTER" || ",$WORKER_FILTER," == *",$instance,"* ]] || continue
        WORKER_INSTANCES+=("$instance"); WORKER_NODES+=("$node")
    done < <(jq -r --arg service "$WORKER_SERVICE" '.instances[]? | select(.service == $service and .state == "running") | "\(.id) \(.node)"' <<< "$status_json")
    [[ "${#WORKER_INSTANCES[@]}" -gt 0 ]] || fail "no running $WORKER_SERVICE instance selected"
}

# record_workers writes workers.tsv (instance, node, hostname) and prints the declared concurrency.
record_workers() {
    local index hostname
    : > "$EVIDENCE_DIRECTORY/workers.tsv"
    for index in "${!WORKER_INSTANCES[@]}"; do
        hostname=$(timed_cca_exec "${WORKER_INSTANCES[$index]}" hostname | tr -d '\r\n') || hostname=""
        [[ -n "$hostname" ]] || fail "cannot read the hostname of ${WORKER_INSTANCES[$index]}"
        printf '%s\t%s\t%s\n' "${WORKER_INSTANCES[$index]}" "${WORKER_NODES[$index]}" "$hostname" >> "$EVIDENCE_DIRECTORY/workers.tsv"
    done
    timed_cca_exec "${WORKER_INSTANCES[0]}" printenv "$CONCURRENCY_SETTING" | tr -d '\r\n'
}

# start_monitors starts the node samplers and the local task and host monitors.
start_monitors() {
    local node_name index node_instances
    : > "$EVIDENCE_DIRECTORY/running-tasks.tsv"
    for node_name in $(printf '%s\n' "${WORKER_NODES[@]}" | sort -u); do
        node_instances=()
        for index in "${!WORKER_INSTANCES[@]}"; do
            [[ "${WORKER_NODES[$index]}" != "$node_name" ]] || node_instances+=("${WORKER_INSTANCES[$index]}")
        done
        start_node_sampler "$node_name" "${node_instances[@]}"
    done
    monitor_running_tasks & BACKGROUND_PIDS+=("$!")
    if [[ -n "$HOST_CPU_COMMAND" ]]; then monitor_host_cpu & BACKGROUND_PIDS+=("$!"); fi
}

# run_load performs the baseline, the load in the chosen mode, the cleanup and the tail.
run_load() {
    log "Baseline: ${IDLE_BASELINE_SECONDS} s idle"; sleep "$IDLE_BASELINE_SECONDS"
    airflow_python "$PY_SET_PAUSED" False "$DAG_SET" > "$EVIDENCE_DIRECTORY/unpause.txt" || fail "unpausing the DAGs failed"
    : > "$EVIDENCE_DIRECTORY/trigger-failures.txt"
    if [[ "$MODE" == "single" ]]; then run_single; else run_waves; fi
    wait_until_idle "$DRAIN_LIMIT_SECONDS" || log "WARNING: load not drained after ${DRAIN_LIMIT_SECONDS} s"
    run_cleanup
    log "Tail: ${IDLE_TAIL_SECONDS} s idle"; sleep "$IDLE_TAIL_SECONDS"
}

# write_expected_runs records how many DAG runs this invocation triggers
# (waves x runs x DAGs, or one per DAG in single mode) for judge_run_states.
write_expected_runs() {
    local dag_count
    dag_count=$(wc -w <<< "$DAG_SET")
    if [[ "$MODE" == "single" ]]; then echo "$dag_count"; else echo $((WAVES * RUNS_PER_DAG * dag_count)); fi > "$EVIDENCE_DIRECTORY/expected-runs.txt"
}

# main parses arguments, runs the load, judges the evidence and prints the summary.
main() {
    local declared_concurrency node_name
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --help|-h) usage; exit 0 ;;
            --single) MODE="single"; shift ;;
            --waves) MODE="waves"; WAVES="${2:?--waves needs a value}"; shift 2 ;;
            --runs) RUNS_PER_DAG="${2:?--runs needs a value}"; shift 2 ;;
            --workers) WORKER_FILTER="${2:?--workers needs a value}"; shift 2 ;;
            --output-directory) OUTPUT_DIRECTORY="${2:?--output-directory needs a value}"; shift 2 ;;
            *) usage >&2; exit 2 ;;
        esac
    done
    command -v jq >/dev/null || fail "jq is required"
    [[ "$WAVES" =~ ^[1-9][0-9]*$ && "$RUNS_PER_DAG" =~ ^[1-9][0-9]*$ ]] || fail "--waves and --runs need positive numbers"
    [[ -n "$OUTPUT_DIRECTORY" ]] || OUTPUT_DIRECTORY="$PWD/${OUTPUT_DIRECTORY_PREFIX}-$(date +%Y%m%d-%H%M%S)"
    EVIDENCE_DIRECTORY="$OUTPUT_DIRECTORY/evidence"
    mkdir -p "$EVIDENCE_DIRECTORY"
    RUN_ID_BASE="$RUN_ID_PREFIX-$MODE-$(date +%Y%m%d%H%M%S)"
    write_expected_runs
    trap emergency_cleanup EXIT
    trap on_interrupt INT TERM
    discover_workers
    declared_concurrency=$(record_workers)
    [[ "$declared_concurrency" =~ ^[0-9]+$ ]] || fail "$CONCURRENCY_SETTING is not declared on ${WORKER_INSTANCES[0]}"
    log "Output directory: $OUTPUT_DIRECTORY; workers: ${WORKER_INSTANCES[*]}; concurrency $declared_concurrency; mode $MODE"
    start_monitors
    run_load
    stop_background_monitors
    for node_name in $(printf '%s\n' "${WORKER_NODES[@]}" | sort -u); do fetch_node_samples "$node_name"; done
    airflow_python "$PY_RUN_STATES" "$RUN_ID_BASE-" > "$EVIDENCE_DIRECTORY/run-states.txt" || log "WARNING: could not read the run states"
    judge_dag_load "$EVIDENCE_DIRECTORY" "$declared_concurrency" "$MODE"
    { echo "$DAG_LOAD_REPORT"; host_cpu_summary; echo "$DAG_LOAD_RESULT"; } | tee "$OUTPUT_DIRECTORY/summary.txt"
    echo "Evidence: $OUTPUT_DIRECTORY"
    [[ "$DAG_LOAD_RESULT" == "PASS" ]]
}

# Run only when executed, so the self-test can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
