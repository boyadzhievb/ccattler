#!/usr/bin/env bash
# A disabled node stays disabled after its agent restarts (M370, spec node-administration, scenario
# "Agent restart"). Sourced by cluster_test.sh in the node-failure group when whoami is deployed; uses
# its log, fail, ssh_vm, fetch_cluster_status, control_plane_cca, WORKER1_NODE and
# WHOAMI_EXPECTED_INSTANCE_IDS. The check is deploy-run:disabled-node-after-agent-restart.

NODE_STATE_CHECK_ID="deploy-run:disabled-node-after-agent-restart"
NODE_STATE_CHECK_EXTRA_INSTANCES=2   # whoami instances added after the restart, to be placed somewhere
NODE_STATE_CHECK_SETTLE_SECONDS=60   # longer than the agent's start and the 30 s lease timeout
NODE_STATE_CHECK_TIMEOUT=180         # seconds for the added instances to run
NODE_STATE_CHECK_POLL_SECONDS=3      # pause between status reads

# node_state_check_instances prints the sorted IDs of the running whoami instances on the node,
# space-separated, from the status JSON on standard input.
node_state_check_instances() {
    jq -r --arg node "$1" \
        '[.instances[]? | select(.service == "whoami" and .node == $node and .state == "running") | .id] | sort | join(" ")'
}

# node_state_check_node prints "<state> <administrative state or ->" of the node from the status JSON.
node_state_check_node() {
    jq -r --arg node "$1" '.nodes[]? | select(.id == $node) | "\(.state) \(.administrative_state // "-")"'
}

# node_state_check_failure_reason prints why the node was not kept out of use, or nothing. Pure.
# Arguments: instances on the node before the restart, after it, the node's state, its administrative state.
node_state_check_failure_reason() {
    local before="$1" after="$2" state="$3" decision="$4"
    if [[ "$decision" != "disabled" ]]; then
        echo "the node's administrative state is '${decision:-<none>}', want disabled"
    elif [[ "$state" != "alive" ]]; then
        echo "the node is '${state:-<none>}', want alive"
    elif [[ "$before" != "$after" ]]; then
        echo "the node ran '${before:-<nothing>}' before the restart and '${after:-<nothing>}' after it"
    fi
}

# node_state_check_body restarts the disabled node's agent, asks for more instances and fails when
# one is placed there, one is gone from there, or the node is no longer disabled.
node_state_check_body() {
    local node_name="$1" before="$2" wanted_count="$3" status_json running_count=0 state decision reason
    ssh_vm "$node_name" "sudo systemctl restart cca-agent" || fail "$NODE_STATE_CHECK_ID FAILED: agent restart on $node_name"
    control_plane_cca scale whoami "$wanted_count" >/dev/null || fail "$NODE_STATE_CHECK_ID FAILED: cca scale whoami"
    sleep "$NODE_STATE_CHECK_SETTLE_SECONDS"
    local deadline=$((SECONDS + NODE_STATE_CHECK_TIMEOUT))
    while [[ $SECONDS -lt $deadline ]]; do
        status_json=$(fetch_cluster_status) || status_json=""
        running_count=$(jq '[.instances[]? | select(.service == "whoami" and .state == "running")] | length' \
            <<< "${status_json:-{\}}" 2>/dev/null || echo 0)
        [[ "$running_count" -ge "$wanted_count" ]] && break
        sleep "$NODE_STATE_CHECK_POLL_SECONDS"
    done
    [[ "$running_count" -ge "$wanted_count" ]] \
        || fail "$NODE_STATE_CHECK_ID FAILED: $running_count of $wanted_count whoami instances run"
    read -r state decision <<< "$(node_state_check_node "$node_name" <<< "$status_json")"
    reason=$(node_state_check_failure_reason "$before" "$(node_state_check_instances "$node_name" <<< "$status_json")" \
        "$state" "$decision")
    [[ -z "$reason" ]] || fail "$NODE_STATE_CHECK_ID FAILED: $reason"
}

# run_node_state_check disables worker 1, runs the body in a subshell and enables the node again on
# every way out of it, also a failed one.
run_node_state_check() {
    log "Validating that a disabled node stays disabled after its agent restarts ($NODE_STATE_CHECK_ID)..."
    local node_name="$WORKER1_NODE" status_json before current_count body_status=0
    status_json=$(fetch_cluster_status) || fail "$NODE_STATE_CHECK_ID FAILED: no cluster status"
    before=$(node_state_check_instances "$node_name" <<< "$status_json")
    current_count=$(jq '[.instances[]? | select(.service == "whoami" and .state != "stopped")] | length' <<< "$status_json")

    control_plane_cca disable-node "$node_name" >/dev/null || fail "$NODE_STATE_CHECK_ID FAILED: cca disable-node $node_name"
    ( node_state_check_body "$node_name" "$before" $((current_count + NODE_STATE_CHECK_EXTRA_INSTANCES)) ) || body_status=$?
    control_plane_cca enable-node "$node_name" >/dev/null || fail "$NODE_STATE_CHECK_ID FAILED: cca enable-node $node_name"
    control_plane_cca scale whoami "$current_count" >/dev/null || fail "$NODE_STATE_CHECK_ID FAILED: cca scale whoami back"
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    WHOAMI_EXPECTED_INSTANCE_IDS=$((WHOAMI_EXPECTED_INSTANCE_IDS + NODE_STATE_CHECK_EXTRA_INSTANCES))
    log "PASS ($NODE_STATE_CHECK_ID): $node_name stayed disabled, kept '${before:-nothing}' and got no new instance"
}
