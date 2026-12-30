#!/usr/bin/env bash
# An orderly agent restart breaks no new service connection (M379, spec service-traffic, "Agent restarted").
# Sourced by cluster_test.sh in the node-failure group when whoami is deployed; uses its log, fail, ssh_vm,
# scp_to_vm, fetch_cluster_status, control_plane_cca, CTRL_NODE, WORKER1_NODE, WORKER2_NODE, WORKLOADS_DIR and
# the values file it copied. The check is deploy-run:agent-restart-traffic.

# shellcheck source=scale_down_wait.sh
source "$(dirname "${BASH_SOURCE[0]}")/scale_down_wait.sh"

AGENT_RESTART_CHECK_ID="deploy-run:agent-restart-traffic"
AGENT_RESTART_CHECK_SERVICE="agent-restart-traffic"
AGENT_RESTART_CHECK_HOLD_SERVICE="agent-restart-hold"
AGENT_RESTART_CHECK_INIT_COMMAND="sleep 91"   # the init step, as workloads/agent-restart-hold.cca has it
AGENT_RESTART_CHECK_MEASURE_SECONDS=45        # connections are made for this long
AGENT_RESTART_CHECK_PER_SECOND=10             # new connections a second
AGENT_RESTART_CHECK_BEFORE_SECONDS=5          # of the measurement before the restart
AGENT_RESTART_CHECK_TIMEOUT=180               # seconds for an instance or the init step to run, or to be gone
AGENT_RESTART_CHECK_POLL_SECONDS=2            # pause between two looks
AGENT_RESTART_CHECK_DISABLED=""               # the nodes this check has disabled, space-separated
AGENT_RESTART_CHECK_APPLIED=""                # set while the throwaway services may have instances

# agent_restart_check_running_nodes prints the sorted nodes of the running instances of the service $1, space
# separated, from the status JSON on standard input.
agent_restart_check_running_nodes() {
    jq -r --arg service "$1" \
        '[.instances[]? | select(.service == $service and .state == "running") | .node] | sort | join(" ")'
}

# agent_restart_check_address prints "<address> <port>" of the test service's address; nothing without one.
agent_restart_check_address() {
    jq -r --arg service "$AGENT_RESTART_CHECK_SERVICE" \
        '[.networking[]? | select(.service == $service)] | .[0] // empty | "\(.vip) \(.port)"'
}

# agent_restart_check_hammer runs on a node: it makes $3 new connections a second to the URL $1 for $2 seconds,
# each with 2 s, and prints "attempts=<n> failed=<n>".
agent_restart_check_hammer() {
    local url="$1" seconds="$2" per_second="$3" results pause attempt
    results=$(mktemp) || return 1
    # shellcheck disable=SC2064 # the file of this run
    trap "rm -f '$results'" EXIT
    pause=$(awk -v rate="$per_second" 'BEGIN { print 1 / rate }')
    for ((attempt = 0; attempt < seconds * per_second; attempt++)); do
        { curl -s -o /dev/null --connect-timeout 2 --max-time 2 "$url" && echo ok || echo failed; } >> "$results" &
        sleep "$pause"
    done
    wait
    echo "attempts=$(grep -c . "$results") failed=$(grep -c failed "$results")"
}

# agent_restart_check_failure_reason judges one measurement, or prints nothing when it passed. Pure.
# Arguments: the hammer's line, the init step ran at the restart (true/false), it ran again during the
# measurement (true/false).
agent_restart_check_failure_reason() {
    local line="$1" held_before="$2" held_during="$3" attempts failed wanted
    wanted=$((AGENT_RESTART_CHECK_MEASURE_SECONDS * AGENT_RESTART_CHECK_PER_SECOND))
    if [[ ! "$line" =~ ^attempts=([0-9]+)\ failed=([0-9]+)$ ]]; then
        echo "not proven: the connections were not counted: '${line:-<no output>}'"
        return
    fi
    attempts="${BASH_REMATCH[1]}" failed="${BASH_REMATCH[2]}"
    if [[ "$failed" -gt 0 ]]; then
        echo "$failed of $attempts new connections failed"
    elif [[ "$attempts" -lt "$wanted" ]]; then
        echo "not proven: $attempts connections were made, want $wanted"
    elif [[ "$held_before" != "true" ]]; then
        echo "not proven: the init step did not run when the agent was restarted"
    elif [[ "$held_during" != "true" ]]; then
        echo "not proven: the init step did not run during the measurement after the restart"
    fi
}

# agent_restart_check_init_runs succeeds when the init step's process on worker-1 is at most $1 seconds old.
agent_restart_check_init_runs() {
    local process_age
    process_age=$(ssh_vm "$WORKER1_NODE" \
        "pid=\$(pgrep -n -xf '$AGENT_RESTART_CHECK_INIT_COMMAND') && ps -o etimes= -p \$pid") || return 1
    process_age="${process_age//[[:space:]]/}"
    [[ "$process_age" =~ ^[0-9]+$ && "$process_age" -le "$1" ]]
}

# agent_restart_check_disable allows no new placement on the nodes and remembers them.
agent_restart_check_disable() {
    local node_name
    for node_name in "$@"; do
        AGENT_RESTART_CHECK_DISABLED+="$node_name "
        control_plane_cca disable-node "$node_name" >/dev/null \
            || fail "$AGENT_RESTART_CHECK_ID FAILED: cca disable-node $node_name"
    done
}

# agent_restart_check_enable enables every node the check disabled.
agent_restart_check_enable() {
    local node_name
    for node_name in $AGENT_RESTART_CHECK_DISABLED; do
        control_plane_cca enable-node "$node_name" >/dev/null \
            || fail "$AGENT_RESTART_CHECK_ID FAILED: cca enable-node $node_name"
    done
    AGENT_RESTART_CHECK_DISABLED=""
}

# agent_restart_check_apply applies the throwaway configuration of the service $1.
agent_restart_check_apply() {
    AGENT_RESTART_CHECK_APPLIED=true
    scp_to_vm "$CTRL_NODE" "$WORKLOADS_DIR/$1.cca" "/tmp/$1.cca" \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: cannot copy the configuration of $1"
    ssh_vm "$CTRL_NODE" "sudo /usr/local/bin/cca apply --values /tmp/e2e-values.ccv /tmp/$1.cca" >/dev/null \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: cannot apply $1"
}

# agent_restart_check_wait_nodes waits up to $2 seconds, with at least one look, until the running instances of
# the test service are on exactly the nodes $1 (sorted, space-separated); else the check is not proven.
agent_restart_check_wait_nodes() {
    local wanted="$1" deadline=$((SECONDS + $2)) status_json nodes=""
    while true; do
        if status_json=$(fetch_cluster_status); then
            nodes=$(agent_restart_check_running_nodes "$AGENT_RESTART_CHECK_SERVICE" <<< "$status_json")
            [[ "$nodes" != "$wanted" ]] || return 0
        fi
        [[ $SECONDS -lt $deadline ]] || break
        sleep "$AGENT_RESTART_CHECK_POLL_SECONDS"
    done
    fail "$AGENT_RESTART_CHECK_ID FAILED: not proven: needs running instances on '$wanted'," \
        "they run on '${nodes:-<none>}'"
}

# agent_restart_check_place puts one instance of the test service on each worker and the init step's service on
# worker-1, choosing each node by disabling the others (which stops nothing there, M370); it ends with all nodes
# enabled, both instances running and the init step under way.
agent_restart_check_place() {
    local both deadline
    both=$(printf '%s\n' "$WORKER1_NODE" "$WORKER2_NODE" | sort | paste -sd ' ')
    agent_restart_check_disable "$CTRL_NODE" "$WORKER2_NODE"
    agent_restart_check_apply "$AGENT_RESTART_CHECK_SERVICE"
    agent_restart_check_wait_nodes "$WORKER1_NODE" "$AGENT_RESTART_CHECK_TIMEOUT"
    agent_restart_check_enable
    agent_restart_check_disable "$CTRL_NODE" "$WORKER1_NODE"
    control_plane_cca scale "$AGENT_RESTART_CHECK_SERVICE" 2 >/dev/null \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: cannot scale $AGENT_RESTART_CHECK_SERVICE to 2"
    agent_restart_check_wait_nodes "$both" "$AGENT_RESTART_CHECK_TIMEOUT"
    agent_restart_check_enable
    agent_restart_check_disable "$CTRL_NODE" "$WORKER2_NODE"
    agent_restart_check_apply "$AGENT_RESTART_CHECK_HOLD_SERVICE"
    deadline=$((SECONDS + AGENT_RESTART_CHECK_TIMEOUT))
    until agent_restart_check_init_runs "$AGENT_RESTART_CHECK_TIMEOUT"; do
        [[ $SECONDS -lt $deadline ]] || fail "$AGENT_RESTART_CHECK_ID FAILED: not proven: no init step on $WORKER1_NODE"
        sleep "$AGENT_RESTART_CHECK_POLL_SECONDS"
    done
    agent_restart_check_enable
    agent_restart_check_wait_nodes "$both" 0   # still so, with every node enabled, before the measurement
}

# agent_restart_check_measure makes the connections from the control node, restarts worker-1's agent while they
# run and fails on the judgement. $1 is the service's URL, $2 the file that receives the hammer's line.
agent_restart_check_measure() {
    local url="$1" result_file="$2" script hammer_pid held_before=false held_during=false restarted line reason
    script="$(declare -f agent_restart_check_hammer)
agent_restart_check_hammer $url $AGENT_RESTART_CHECK_MEASURE_SECONDS $AGENT_RESTART_CHECK_PER_SECOND"
    script=$(base64 -w0 <<< "$script")
    ssh_vm "$CTRL_NODE" "bash -c \"\$(echo $script | base64 -d)\"" > "$result_file" &
    hammer_pid=$!
    sleep "$AGENT_RESTART_CHECK_BEFORE_SECONDS"
    agent_restart_check_init_runs "$AGENT_RESTART_CHECK_TIMEOUT" && held_before=true
    restarted=$SECONDS
    ssh_vm "$WORKER1_NODE" "sudo systemctl restart cca-agent" \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: agent restart on $WORKER1_NODE"
    while [[ "$held_during" != "true" && $((SECONDS - restarted)) -lt $AGENT_RESTART_CHECK_MEASURE_SECONDS ]]; do
        agent_restart_check_init_runs $((SECONDS - restarted + 1)) && held_during=true
        sleep "$AGENT_RESTART_CHECK_POLL_SECONDS"
    done
    wait "$hammer_pid" || true
    line=$(tail -n 1 "$result_file")
    reason=$(agent_restart_check_failure_reason "$line" "$held_before" "$held_during")
    [[ -z "$reason" ]] || fail "$AGENT_RESTART_CHECK_ID FAILED: $reason"
    log "  restart of $WORKER1_NODE's agent with an init step running: $line"
}

# agent_restart_check_body places the services and measures the restart.
agent_restart_check_body() {
    local status_json address port
    agent_restart_check_place
    status_json=$(fetch_cluster_status) || fail "$AGENT_RESTART_CHECK_ID FAILED: no cluster status"
    read -r address port <<< "$(agent_restart_check_address <<< "$status_json")"
    [[ -n "$address" && -n "$port" ]] || fail "$AGENT_RESTART_CHECK_ID FAILED: the test service has no address"
    ssh_vm "$CTRL_NODE" "curl -sf -o /dev/null --connect-timeout 2 --max-time 4 http://$address:$port/" \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: not proven: $address:$port does not answer before the restart"
    agent_restart_check_measure "http://$address:$port/" "$1"
}

# agent_restart_check_remove enables the nodes, scales both services to 0 and waits until they have no instance.
agent_restart_check_remove() {
    local service_name
    agent_restart_check_enable
    [[ -n "$AGENT_RESTART_CHECK_APPLIED" ]] || return 0
    for service_name in "$AGENT_RESTART_CHECK_SERVICE" "$AGENT_RESTART_CHECK_HOLD_SERVICE"; do
        control_plane_cca scale "$service_name" 0 >/dev/null || log "  cannot scale $service_name to 0"
    done
    scale_down_wait "$AGENT_RESTART_CHECK_TIMEOUT" "$AGENT_RESTART_CHECK_POLL_SECONDS" stopped \
        "$AGENT_RESTART_CHECK_SERVICE" "$AGENT_RESTART_CHECK_HOLD_SERVICE" \
        || fail "$AGENT_RESTART_CHECK_ID FAILED: the test services still have instances"
    AGENT_RESTART_CHECK_APPLIED=""
}

# agent_restart_traffic_cleanup_on_exit undoes an interrupted check; cluster_test.sh's exit handler calls it.
agent_restart_traffic_cleanup_on_exit() {
    [[ -z "$AGENT_RESTART_CHECK_DISABLED$AGENT_RESTART_CHECK_APPLIED" ]] || agent_restart_check_remove
}

# run_agent_restart_traffic_check runs the body in a subshell and removes what it made on every way out of it.
# The subshell changes copies of the two variables, so both count as set until the removal ends.
run_agent_restart_traffic_check() {
    log "Validating that an agent restart breaks no new connection ($AGENT_RESTART_CHECK_ID)..."
    local body_status=0 result_file
    result_file=$(mktemp)
    AGENT_RESTART_CHECK_APPLIED=true
    AGENT_RESTART_CHECK_DISABLED="$CTRL_NODE $WORKER1_NODE $WORKER2_NODE "
    ( AGENT_RESTART_CHECK_DISABLED=""; agent_restart_check_body "$result_file" ) || body_status=$?
    rm -f "$result_file"
    agent_restart_check_remove
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($AGENT_RESTART_CHECK_ID): no new connection failed during an agent restart"
}
