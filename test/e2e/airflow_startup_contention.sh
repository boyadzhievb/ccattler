#!/usr/bin/env bash
# airflow_startup_contention.sh - M336 contention check for the Airflow webserver.
#
# Restarts the webserver three times on the deploy cluster. Each time it puts a
# bounded CPU load on the node that receives the new instance (node idle CPU
# must stay at or below 25%), then measures how long Gunicorn needs from the
# master's "Starting gunicorn" log line to its last initial worker booting. Per start it
# requires:
#   - node idle CPU at or below 25% (else the start is "load too light");
#   - workers booted within 60 s of the master's start;
#   - the new instance never exits (restart count 0, no crash-loop state);
#   - its endpoint appears on the webserver's VIP port.
# Prints PASS or FAIL and exits non-zero on FAIL. For EVERY start, pass or fail,
# the webserver logs (plus --previous after an exit), the idle samples and the
# timings are kept in the output directory.
#
# LIMITATION: guest-level load is not physical-host CPU steal, which was present
# in the original failure (run 50639280033). The 500m baseline passed all three
# starts at 0.2% idle, so a pass does NOT prove 500m is sufficient under host
# contention. This is a regression check, not a proof of sufficiency.
#
# Only `cca rollout restart webserver` changes cluster state: no other workload
# is restarted and no limit or setting is changed. The load processes are
# bounded twice (a hard time limit of their own on the node, and a trap on
# EXIT/INT/TERM that kills them). Never run it from CI; run it by hand against
# a deployed cluster (design/TESTING.md). Uses vmherd ssh as cluster_test.sh does.
#
# Environment overrides (defaults are the deploy cluster): CTRL_NODE, CTRL_IP,
# VMHERD_DIR, VMHERD_BIN, SSH_USER.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

STARTUP_ATTEMPTS=3                 # webserver restarts that make one result
MAX_NODE_IDLE_PERCENT=25           # the load must keep the node's average idle at or below this
MAX_WORKER_BOOT_SECONDS=60         # workers must boot within this after the master's process start
EXPECTED_WORKER_COUNT="${EXPECTED_WORKER_COUNT:-2}"  # AIRFLOW__WEBSERVER__WORKERS in airflow.cca
READY_DEADLINE_SECONDS=720         # M335's ENDPOINT_READY_DEADLINE_SECONDS: longest wait per start
LOAD_HARD_LIMIT_SECONDS=900        # the load processes kill themselves after this, trap or not
SAMPLE_PAUSE_SECONDS=5             # pause between two status polls / idle samples
SERVICE_NAME="webserver"           # the only service this check restarts
LOAD_PID_FILE="/tmp/airflow-contention-load.pids"  # on the node: PIDs of the load processes
OUTPUT_DIRECTORY_PREFIX="airflow-startup-contention"

CTRL_NODE="${CTRL_NODE:-cca-deploy-ctrl}"
CTRL_IP="${CTRL_IP:-192.168.124.10}"
VMHERD_DIR="${VMHERD_DIR:-$SCRIPT_DIR/vm-deploy}"
VMHERD_BIN="${VMHERD_BIN:-vmherd}"
SSH_USER="${SSH_USER:-vmherd}"
BAREMETAL=false
CCA_API="https://${CTRL_IP}:9770"
OUTPUT_DIRECTORY=""                # set from --output-directory, else created below
LOAD_NODES=()                      # nodes that may still run load processes (cleanup list)
ATTEMPT_RESULT=""                  # set by run_one_attempt: PASS or FAIL: <reason>
ATTEMPT_SUMMARY=""                 # set by run_one_attempt: boot time, idle, one line

# usage prints the command line help.
usage() {
    cat <<'USAGE'
Usage: airflow_startup_contention.sh [--output-directory DIR] [--help]

Restarts the Airflow webserver 3 times under bounded CPU load on the deploy
cluster and checks the contended start: node idle <= 25%, workers booted
within 60 s of the Gunicorn master's start, no exit, endpoint ready.
Keeps logs, idle samples and timings of every start in DIR (default:
a new directory under the current one). PASS/FAIL summary; non-zero exit on FAIL.

Limitation: VM-level contention is not equivalent to physical-host CPU steal;
passing shows guest-level contention tolerance, not a reproduction of the
original host-level contention.
USAGE
}

# log prints a timestamped progress line to stdout.
log() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

# fail prints an error and exits; the EXIT trap still stops any load.
fail() { printf 'ERROR: %s\n' "$*" >&2; exit 2; }

# shellcheck source=node_ssh.sh
source "$SCRIPT_DIR/node_ssh.sh"
# shellcheck source=local_admin_access.sh
source "$SCRIPT_DIR/local_admin_access.sh"

# control_plane_cca runs `sudo cca <arguments>` on the control node.
control_plane_cca() { ssh_vm "$CTRL_NODE" "$(local_admin_cca_remote_command "$CCA_API" "$@")"; }

# control_plane_api_curl runs curl against the control node's own API replica.
control_plane_api_curl() { ssh_vm "$CTRL_NODE" "$(local_admin_curl_remote_command "$@")"; }

# fetch_status prints the cluster status JSON.
fetch_status() {
    control_plane_api_curl -sf -H "Accept: application/json" "${CCA_API}/api/status"
}

# stop_load_on_node kills the load processes recorded in the node's PID file.
# Arguments: node name. Safe to call repeatedly.
stop_load_on_node() {
    local node_name="$1"
    # shellcheck disable=SC2016 # expanded on the node
    ssh_vm "$node_name" "if [ -f $LOAD_PID_FILE ]; then xargs -r kill < $LOAD_PID_FILE 2>/dev/null; rm -f $LOAD_PID_FILE; fi; true" \
        >/dev/null 2>&1 || log "WARNING: could not stop the load on $node_name; it ends by itself after ${LOAD_HARD_LIMIT_SECONDS} s"
}

# stop_all_load stops the load on every node that may have it. Runs on EXIT, INT and TERM.
stop_all_load() {
    local node_name
    for node_name in "${LOAD_NODES[@]}"; do stop_load_on_node "$node_name"; done
    LOAD_NODES=()
}

# on_interrupt turns INT and TERM into a normal exit so the EXIT trap cleans up.
on_interrupt() { log "Interrupted; stopping the load"; exit 130; }

# start_load_on_node starts one busy-loop process per vCPU on the node, each
# with its own hard time limit, and records their PIDs. Arguments: node name.
start_load_on_node() {
    local node_name="$1"
    LOAD_NODES+=("$node_name")
    ssh_vm "$node_name" "rm -f $LOAD_PID_FILE; for cpu_index in \$(seq \$(nproc)); do \
nohup timeout -s KILL $LOAD_HARD_LIMIT_SECONDS sh -c 'while :; do :; done' >/dev/null 2>&1 </dev/null & \
echo \$! >> $LOAD_PID_FILE; done; true" || return 1
}

# read_cpu_line prints the node's aggregate /proc/stat line. Arguments: node name.
read_cpu_line() { ssh_vm "$1" "head -1 /proc/stat"; }

# idle_percent_between prints the idle percentage (idle + iowait) between two
# /proc/stat "cpu" lines, to one decimal. Arguments: first line, last line.
idle_percent_between() {
    local first_line="$1" last_line="$2"
    awk -v first="$first_line" -v last="$last_line" 'BEGIN {
        split(first, a, " "); split(last, b, " ")
        for (i = 2; i <= 9; i++) { totalDelta += b[i] - a[i] }
        idleDelta = (b[5] - a[5]) + (b[6] - a[6])
        if (totalDelta <= 0) { print "100.0"; exit }
        printf "%.1f\n", 100 * idleDelta / totalDelta }'
}

# webserver_instance_ids prints the ids of all webserver instances, one per line.
webserver_instance_ids() {
    jq -r --arg service "$SERVICE_NAME" '.instances[]? | select(.service == $service) | .id' <<< "$1" | sort
}

# find_new_instance polls until a webserver instance outside the old id list is
# placed on a node. Prints "<id> <node>"; non-zero at the deadline.
# Arguments: file with the old ids.
find_new_instance() {
    local old_ids_file="$1" deadline=$((SECONDS + READY_DEADLINE_SECONDS)) status_json found
    while [[ $SECONDS -lt $deadline ]]; do
        if status_json=$(fetch_status 2>/dev/null); then
            found=$(jq -r --arg service "$SERVICE_NAME" --rawfile old "$old_ids_file" '
                ($old | split("\n")) as $oldIds
                | [.instances[]? | select(.service == $service and (.node // "") != ""
                    and (.id as $id | $oldIds | index($id) | not))] | first // empty
                | "\(.id) \(.node)"' <<< "$status_json")
            [[ -n "$found" ]] && { echo "$found"; return 0; }
        fi
        sleep "$SAMPLE_PAUSE_SECONDS"
    done
    return 1
}

# wait_for_start_outcome samples the node's CPU and polls the status until the
# new instance's endpoint is ready, the instance exits, or the deadline passes.
# Prints "ready", "exited" or "timeout"; writes samples to the given file.
# Arguments: instance id, node name, samples file.
wait_for_start_outcome() {
    local instance_id="$1" node_name="$2" samples_file="$3"
    local deadline=$((SECONDS + READY_DEADLINE_SECONDS)) status_json instance_state
    while [[ $SECONDS -lt $deadline ]]; do
        printf '%s\t%s\n' "$(date +%s)" "$(read_cpu_line "$node_name")" >> "$samples_file"
        if status_json=$(fetch_status 2>/dev/null); then
            jq -e --arg id "$instance_id" '.endpoints[]? | select(.instance_id == $id)' <<< "$status_json" >/dev/null \
                && { echo ready; return 0; }
            instance_state=$(jq -r --arg id "$instance_id" '.instances[]? | select(.id == $id) | "\(.state) \(.restarts // "0")"' \
                <<< "$status_json")
            case "$instance_state" in
                crash-loop-backoff*|failed*|stopped*|*" "[1-9]*) echo exited; return 0 ;;
            esac
        fi
        sleep "$SAMPLE_PAUSE_SECONDS"
    done
    echo timeout
}

# log_line_epoch prints the epoch seconds of a Gunicorn log line's bracketed
# timestamp, e.g. "[2026-12-20 16:30:45 +0000] [12] [INFO] ...". Non-zero when unreadable.
# Arguments: log line.
log_line_epoch() {
    local timestamp_text
    timestamp_text=$(sed -nE 's/^.*\[([0-9]{4}-[0-9-]+ [0-9:]+ [+-][0-9]+)\].*$/\1/p' <<< "$1")
    [[ -n "$timestamp_text" ]] || return 1
    date -d "$timestamp_text" +%s
}

# measure_worker_boot_seconds prints the seconds from the "Starting gunicorn"
# line of the measured run (the last one in the log) to the EXPECTED_WORKER_COUNT-th
# "Booting worker" line after it, both read from the same retained log and clock.
# Non-zero (no output) when either line is missing or the result is negative.
# Arguments: log file (already saved).
measure_worker_boot_seconds() {
    local log_file="$1" boundary_lines start_line boot_line start_epoch boot_epoch boot_seconds
    boundary_lines=$(awk -v count="$EXPECTED_WORKER_COUNT" '
        /Starting gunicorn/ { start = $0; boots = 0; boot = ""; next }
        /Booting worker/ && start != "" { boots++; if (boots == count) boot = $0 }
        END { if (start != "" && boot != "") { print start; print boot } }' "$log_file") || return 1
    start_line=$(sed -n 1p <<< "$boundary_lines")
    boot_line=$(sed -n 2p <<< "$boundary_lines")
    [[ -n "$start_line" && -n "$boot_line" ]] || return 1
    start_epoch=$(log_line_epoch "$start_line") || return 1
    boot_epoch=$(log_line_epoch "$boot_line") || return 1
    boot_seconds=$((boot_epoch - start_epoch))
    [[ "$boot_seconds" -ge 0 ]] || return 1
    echo "$boot_seconds"
}

# save_attempt_logs stores the instance's logs (and --previous after an exit).
# Arguments: instance id, attempt directory, outcome.
save_attempt_logs() {
    local instance_id="$1" attempt_directory="$2" outcome="$3"
    control_plane_cca logs "$SERVICE_NAME" --instance "$instance_id" --timestamps \
        > "$attempt_directory/webserver.log" 2>&1 || echo "(cca logs failed)" >> "$attempt_directory/webserver.log"
    if [[ "$outcome" == "exited" ]]; then
        control_plane_cca logs "$SERVICE_NAME" --instance "$instance_id" --timestamps --previous \
            > "$attempt_directory/webserver-previous.log" 2>&1 || echo "(cca logs --previous failed)" >> "$attempt_directory/webserver-previous.log"
    fi
}

# judge_attempt sets ATTEMPT_RESULT and ATTEMPT_SUMMARY from the measurements.
# Arguments: outcome, idle percent, boot seconds ("" if unmeasured).
judge_attempt() {
    local outcome="$1" idle_percent="$2" boot_seconds="$3"
    ATTEMPT_SUMMARY="boot=${boot_seconds:-n/a}s (limit ${MAX_WORKER_BOOT_SECONDS}s) idle=${idle_percent}% (max ${MAX_NODE_IDLE_PERCENT}%) outcome=$outcome"
    if [[ "$outcome" != "ready" ]]; then ATTEMPT_RESULT="FAIL: instance $outcome"
    elif awk -v idle="$idle_percent" -v max="$MAX_NODE_IDLE_PERCENT" 'BEGIN { exit !(idle > max) }'; then
        ATTEMPT_RESULT="FAIL: load too light (idle ${idle_percent}% above ${MAX_NODE_IDLE_PERCENT}%), start not valid"
    elif [[ -z "$boot_seconds" ]]; then ATTEMPT_RESULT="FAIL: boot time not measurable (master or worker log lines missing)"
    elif [[ "$boot_seconds" -gt "$MAX_WORKER_BOOT_SECONDS" ]]; then
        ATTEMPT_RESULT="FAIL: workers took ${boot_seconds}s, limit ${MAX_WORKER_BOOT_SECONDS}s"
    else ATTEMPT_RESULT="PASS"; fi
}

# run_one_attempt restarts the webserver under load and records everything in
# the attempt directory. Sets ATTEMPT_RESULT and ATTEMPT_SUMMARY. Arguments: attempt number.
run_one_attempt() {
    local attempt_number="$1"
    local attempt_directory="$OUTPUT_DIRECTORY/attempt-$attempt_number"
    local instance_id node_name outcome idle_percent="n/a" boot_seconds="" status_json
    mkdir -p "$attempt_directory"
    status_json=$(fetch_status) || { ATTEMPT_RESULT="FAIL: status API unreachable"; ATTEMPT_SUMMARY="-"; return; }
    webserver_instance_ids "$status_json" > "$attempt_directory/old-instance-ids.txt"
    log "Attempt $attempt_number: cca rollout restart $SERVICE_NAME"
    control_plane_cca rollout restart "$SERVICE_NAME" > "$attempt_directory/rollout.txt" 2>&1 \
        || { ATTEMPT_RESULT="FAIL: rollout restart failed"; ATTEMPT_SUMMARY="-"; return; }
    read -r instance_id node_name < <(find_new_instance "$attempt_directory/old-instance-ids.txt") \
        || { ATTEMPT_RESULT="FAIL: no new instance placed in ${READY_DEADLINE_SECONDS}s"; ATTEMPT_SUMMARY="-"; return; }
    log "Attempt $attempt_number: new instance $instance_id on $node_name; starting load"
    start_load_on_node "$node_name" || { ATTEMPT_RESULT="FAIL: load did not start"; ATTEMPT_SUMMARY="-"; return; }
    outcome=$(wait_for_start_outcome "$instance_id" "$node_name" "$attempt_directory/idle-samples.tsv")
    printf '%s\t%s\n' "$(date +%s)" "$(read_cpu_line "$node_name")" >> "$attempt_directory/idle-samples.tsv"
    stop_load_on_node "$node_name"
    save_attempt_logs "$instance_id" "$attempt_directory" "$outcome"
    idle_percent=$(idle_percent_between "$(head -n 1 "$attempt_directory/idle-samples.tsv" | cut -f2)" \
        "$(tail -n 1 "$attempt_directory/idle-samples.tsv" | cut -f2)")
    boot_seconds=$(measure_worker_boot_seconds "$attempt_directory/webserver.log") || boot_seconds=""
    judge_attempt "$outcome" "$idle_percent" "$boot_seconds"
    printf 'instance=%s node=%s %s\nresult=%s\n' "$instance_id" "$node_name" "$ATTEMPT_SUMMARY" "$ATTEMPT_RESULT" \
        > "$attempt_directory/timings.txt"
}

# main parses arguments, runs all attempts and prints the PASS/FAIL summary.
main() {
    local attempt_number overall="PASS"
    declare -a summary_lines=()
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --help|-h) usage; exit 0 ;;
            --output-directory) OUTPUT_DIRECTORY="${2:?--output-directory needs a value}"; shift 2 ;;
            *) usage >&2; exit 2 ;;
        esac
    done
    command -v jq >/dev/null || fail "jq is required"
    [[ -n "$OUTPUT_DIRECTORY" ]] || OUTPUT_DIRECTORY="$PWD/${OUTPUT_DIRECTORY_PREFIX}-$(date +%Y%m%d-%H%M%S)"
    mkdir -p "$OUTPUT_DIRECTORY"
    trap stop_all_load EXIT
    trap on_interrupt INT TERM
    log "Output directory: $OUTPUT_DIRECTORY"
    for attempt_number in $(seq "$STARTUP_ATTEMPTS"); do
        run_one_attempt "$attempt_number"
        summary_lines+=("attempt $attempt_number: $ATTEMPT_RESULT  $ATTEMPT_SUMMARY")
        [[ "$ATTEMPT_RESULT" == "PASS" ]] || overall="FAIL"
    done
    printf '%s\n' "${summary_lines[@]}" | tee "$OUTPUT_DIRECTORY/summary.txt"
    echo "$overall (guest-level contention only; not equivalent to host CPU steal). Evidence: $OUTPUT_DIRECTORY"
    [[ "$overall" == "PASS" ]]
}

# Run only when executed, so the self-test can source the functions.
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
