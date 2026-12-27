#!/usr/bin/env bash
# A node's network does not wait for its agent's first pass over the instances (M372, spec node-network,
# scenario "Connection to another node"). Sourced by cluster_test.sh in the node-failure group when whoami
# is deployed; uses its log, fail, ssh_vm, scp_to_vm, fetch_cluster_status, control_plane_cca, CTRL_NODE
# and WORKLOADS_DIR, and the values file it copied. The check is deploy-run:network-before-init.

NETWORK_START_CHECK_ID="deploy-run:network-before-init"
NETWORK_START_CHECK_SERVICE="network-start-check"
NETWORK_START_CHECK_INIT_COMMAND="sleep 75"   # the init step, as workloads/network-start-check.cca has it
NETWORK_START_CHECK_ANSWER_SECONDS=15         # from the agent's restart to the answers from another node
NETWORK_START_CHECK_INIT_TIMEOUT=180          # seconds until the init step first runs
NETWORK_START_CHECK_BEGIN_SECONDS=120         # after the answers, until the restarted agent's init step runs
NETWORK_START_CHECK_END_SECONDS=180           # without answers, until the instance runs, its init step over
NETWORK_START_CHECK_REMOVAL_TIMEOUT=180       # seconds until the scaled-down instance is gone
NETWORK_START_CHECK_POLL_SECONDS=1            # pause between two attempts

# network_start_check_holder prints "<instance> <node>" of the test service's instance whose init step runs,
# as the status JSON on standard input shows it; nothing without one.
network_start_check_holder() {
    jq -r --arg service "$NETWORK_START_CHECK_SERVICE" \
        '[.instances[]? | select(.service == $service and .state != "running" and .state != "stopped"
            and ((.status_reason // "") | startswith("init:")))] | .[0] // empty | "\(.id) \(.node)"'
}

# network_start_check_remote_backend prints "<instance> <ip>" of a running whoami instance on a node other
# than $1; nothing without one.
network_start_check_remote_backend() {
    jq -r --arg node "$1" \
        '[.instances[]? | select(.service == "whoami" and .state == "running" and .node != $node and (.ip // "") != "")]
            | sort_by(.id) | .[0] // empty | "\(.id) \(.ip)"'
}

# network_start_check_address prints "<address> <port>" of the whoami service address; nothing without one.
network_start_check_address() {
    jq -r '[.networking[]? | select(.service == "whoami")] | .[0] // empty | "\(.vip) \(.port)"'
}

# network_start_check_names_ip succeeds when a whoami answer comes from the container with the address $1.
network_start_check_names_ip() {
    grep -qxF "IP: $1" <<< "$2"
}

# network_start_check_missing_answer prints which answer is missing, or nothing. Pure.
# Arguments: the direct answer came (true/false), the service address answered from there.
network_start_check_missing_answer() {
    if [[ "$1" != "true" ]]; then
        echo "the container on another node did not answer by its own address"
    elif [[ "$2" != "true" ]]; then
        echo "the service address did not answer from the container on another node"
    fi
}

# network_start_check_second_failure_reason judges the answers asked for while the init step runs. Pure.
# Arguments: the init step began (true/false), it still ran after the answers, the direct answer came, the
# service address answered.
network_start_check_second_failure_reason() {
    local begun="$1" still_running="$2" missing
    missing=$(network_start_check_missing_answer "$3" "$4")
    if [[ "$begun" != "true" ]]; then
        echo "not proven: the init step did not begin within ${NETWORK_START_CHECK_BEGIN_SECONDS} s"
    elif [[ "$still_running" != "true" ]]; then
        echo "not proven: the init step ended before the second answer"
    elif [[ -n "$missing" ]]; then
        echo "the network was lost while the init step ran: $missing"
    fi
}

# network_start_check_init_runs succeeds when the status shows the instance's init step and its process on
# the node was started after the restart, $3 seconds ago: the status alone may be from before the restart.
network_start_check_init_runs() {
    local node_name="$1" instance_id="$2" restart_age="$3" status_json holder process_age
    status_json=$(fetch_cluster_status) || return 1
    holder=$(network_start_check_holder <<< "$status_json")
    [[ "$holder" == "$instance_id $node_name" ]] || return 1
    process_age=$(ssh_vm "$node_name" "pid=\$(pgrep -n -xf '$NETWORK_START_CHECK_INIT_COMMAND') && ps -o etimes= -p \$pid") \
        || return 1
    process_age="${process_age//[[:space:]]/}"
    [[ "$process_age" =~ ^[0-9]+$ && "$process_age" -le "$restart_age" ]]
}

# network_start_check_ask asks from the node $1 and prints "<direct> <through>", true or false each.
# The other arguments: remote IP, service address, port.
network_start_check_ask() {
    local node_name="$1" remote_ip="$2" address="$3" port="$4" answer direct=false through=false
    local curl_options="curl -sf --connect-timeout 1 --max-time 2"
    answer=$(ssh_vm "$node_name" "$curl_options http://$remote_ip:80/") || answer=""
    network_start_check_names_ip "$remote_ip" "$answer" && direct=true
    answer=$(ssh_vm "$node_name" "$curl_options http://$address:$port/") || answer=""
    network_start_check_names_ip "$remote_ip" "$answer" && through=true
    echo "$direct $through"
}

# network_start_check_instance_runs succeeds when the instance $1 is running, so its init step is over.
network_start_check_instance_runs() {
    local status_json
    status_json=$(fetch_cluster_status) || return 1
    jq -e --arg id "$1" 'any(.instances[]?; .id == $id and .state == "running")' <<< "$status_json" >/dev/null
}

# network_start_check_fail_unanswered fails the check when the network did not answer in time: the limit is
# strict (user decision 2026-12-27), also while an init step runs and when the network answers later. It waits
# for the step's end and asks again only so the message tells "waited for the init step" from "network down".
# Arguments: what was missing, whether the init step ran then, node, instance, remote IP, address, port.
network_start_check_fail_unanswered() {
    local missing="$1" init_then="$2" node_name="$3" instance_id="$4" later direct through ended=true
    local deadline=$((SECONDS + NETWORK_START_CHECK_END_SECONDS))
    until network_start_check_instance_runs "$instance_id"; do
        if [[ $SECONDS -ge $deadline ]]; then ended=false; break; fi
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    deadline=$((SECONDS + NETWORK_START_CHECK_ANSWER_SECONDS))   # the network may only come up now
    while true; do
        read -r direct through <<< "$(network_start_check_ask "$node_name" "$5" "$6" "$7")"
        later=$(network_start_check_missing_answer "$direct" "$through")
        [[ -n "$later" && $SECONDS -lt $deadline ]] || break
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    later="${later:+still no answer: $later}"
    local when="after the init step ended"
    [[ "$ended" == "true" ]] || when="with the init step not over after ${NETWORK_START_CHECK_END_SECONDS} s"
    fail "$NETWORK_START_CHECK_ID FAILED: the network did not answer within ${NETWORK_START_CHECK_ANSWER_SECONDS} s" \
        "of the agent restart on $node_name ($missing; the init step was $init_then then);" \
        "$when: ${later:-both answers came}"
}

# network_start_check_first_answers asks until both answers come, within the limit from the restart at $1.
# The init step need not run yet. The other arguments: node, instance, remote IP, service address, port.
network_start_check_first_answers() {
    local restarted="$1" node_name="$2" instance_id="$3" direct through missing init_then
    local deadline=$((restarted + NETWORK_START_CHECK_ANSWER_SECONDS))
    while true; do
        init_then="not running"
        network_start_check_init_runs "$node_name" "$instance_id" $((SECONDS - restarted)) && init_then="running"
        read -r direct through <<< "$(network_start_check_ask "$node_name" "$4" "$5" "$6")"
        missing=$(network_start_check_missing_answer "$direct" "$through")
        [[ -z "$missing" ]] && break
        [[ $SECONDS -lt $deadline ]] || network_start_check_fail_unanswered "$missing" "$init_then" "${@:2}"
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    log "  $node_name reached $4 directly and through $5:$6, $((SECONDS - restarted)) s after the restart"
}

# network_start_check_answers_while_held waits for the restarted agent's init step and asks again while it
# runs. The arguments are those of network_start_check_first_answers.
network_start_check_answers_while_held() {
    local restarted="$1" node_name="$2" instance_id="$3" direct=false through=false
    local begun=false still_running=false reason
    local deadline=$((SECONDS + NETWORK_START_CHECK_BEGIN_SECONDS))
    while true; do
        if network_start_check_init_runs "$node_name" "$instance_id" $((SECONDS - restarted)); then
            begun=true
            break
        fi
        [[ $SECONDS -lt $deadline ]] || break
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    deadline=$((SECONDS + NETWORK_START_CHECK_ANSWER_SECONDS))
    while [[ "$begun" == "true" ]]; do
        read -r direct through <<< "$(network_start_check_ask "$node_name" "$4" "$5" "$6")"
        still_running=false
        network_start_check_init_runs "$node_name" "$instance_id" $((SECONDS - restarted)) && still_running=true
        reason=$(network_start_check_second_failure_reason "$begun" "$still_running" "$direct" "$through")
        [[ -z "$reason" || "$still_running" != "true" || $SECONDS -ge $deadline ]] && break
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    reason=$(network_start_check_second_failure_reason "$begun" "$still_running" "$direct" "$through")
    [[ -z "$reason" ]] || fail "$NETWORK_START_CHECK_ID FAILED: on $node_name: $reason"
    log "  $node_name got both answers while the init step ran, $((SECONDS - restarted)) s after the restart"
}

# network_start_check_answers restarts the node's agent, then asks from there twice: in time from the
# restart, and while the init step runs. Arguments: node, instance, remote IP, service address, port.
network_start_check_answers() {
    local restarted=$SECONDS
    ssh_vm "$1" "sudo systemctl restart cca-agent" || fail "$NETWORK_START_CHECK_ID FAILED: agent restart on $1"
    network_start_check_first_answers "$restarted" "$@"
    network_start_check_answers_while_held "$restarted" "$@"
}

# network_start_check_body applies the test service, waits for its init step and runs the restart.
network_start_check_body() {
    local status_json holder="" instance_id node_name backend remote_ip address port
    scp_to_vm "$CTRL_NODE" "$WORKLOADS_DIR/$NETWORK_START_CHECK_SERVICE.cca" "/tmp/$NETWORK_START_CHECK_SERVICE.cca" \
        || fail "$NETWORK_START_CHECK_ID FAILED: cannot copy the test service's configuration"
    ssh_vm "$CTRL_NODE" "sudo /usr/local/bin/cca apply --values /tmp/e2e-values.ccv /tmp/$NETWORK_START_CHECK_SERVICE.cca" \
        >/dev/null || fail "$NETWORK_START_CHECK_ID FAILED: cannot apply the test service"
    local deadline=$((SECONDS + NETWORK_START_CHECK_INIT_TIMEOUT))
    while [[ -z "$holder" ]]; do
        [[ $SECONDS -lt $deadline ]] || fail "$NETWORK_START_CHECK_ID FAILED: no init step of the test service runs" \
            "after ${NETWORK_START_CHECK_INIT_TIMEOUT} s"
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
        status_json=$(fetch_cluster_status) || continue
        holder=$(network_start_check_holder <<< "$status_json")
    done
    read -r instance_id node_name <<< "$holder"
    backend=$(network_start_check_remote_backend "$node_name" <<< "$status_json")
    [[ -n "$backend" ]] || fail "$NETWORK_START_CHECK_ID FAILED: no running whoami instance on a node other than $node_name"
    remote_ip="${backend#* }"
    read -r address port <<< "$(network_start_check_address <<< "$status_json")"
    [[ -n "$address" && -n "$port" ]] || fail "$NETWORK_START_CHECK_ID FAILED: whoami has no service address"
    network_start_check_answers "$node_name" "$instance_id" "$remote_ip" "$address" "$port"
}

# network_start_check_remove scales the test service to 0 and waits until it has no instance.
network_start_check_remove() {
    local status_json count
    control_plane_cca scale "$NETWORK_START_CHECK_SERVICE" 0 >/dev/null \
        || fail "$NETWORK_START_CHECK_ID FAILED: cannot scale the test service to 0"
    local deadline=$((SECONDS + NETWORK_START_CHECK_REMOVAL_TIMEOUT))
    while true; do
        if status_json=$(fetch_cluster_status); then
            count=$(jq --arg service "$NETWORK_START_CHECK_SERVICE" \
                '[.instances[]? | select(.service == $service and .state != "stopped")] | length' <<< "$status_json")
            [[ "$count" == "0" ]] && return 0
        fi
        [[ $SECONDS -lt $deadline ]] || fail "$NETWORK_START_CHECK_ID FAILED: the test service still has instances" \
            "after scale to 0"
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
}

# run_network_start_check runs the body in a subshell and removes the test service on every way out of it.
run_network_start_check() {
    log "Validating that a node reaches other nodes while an init step holds its agent ($NETWORK_START_CHECK_ID)..."
    local body_status=0
    ( network_start_check_body ) || body_status=$?
    network_start_check_remove
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($NETWORK_START_CHECK_ID): the network did not wait for the init step"
}
