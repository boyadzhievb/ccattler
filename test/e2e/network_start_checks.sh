#!/usr/bin/env bash
# A node's network does not wait for its agent's first pass over the instances (M372, spec node-network,
# scenario "Connection to another node"). Sourced by cluster_test.sh in the node-failure group when whoami
# is deployed; uses its log, fail, ssh_vm, scp_to_vm, fetch_cluster_status, control_plane_cca, CTRL_NODE
# and WORKLOADS_DIR, DATAPLANE_TYPE and the values file it copied. The check is deploy-run:network-before-init.
# New connections go to an instance at random (M373): one round asks the service address up to five times.

NETWORK_START_CHECK_ID="deploy-run:network-before-init"
NETWORK_START_CHECK_SERVICE="network-start-check"
NETWORK_START_CHECK_INIT_COMMAND="sleep 75"   # the init step, as workloads/network-start-check.cca has it
NETWORK_START_CHECK_ANSWER_SECONDS=15         # from the agent's restart to the answers from another node
NETWORK_START_CHECK_ROUND_CONNECTIONS=5       # new connections to the service address in one round, at most
NETWORK_START_CHECK_SAMPLE_CONNECTIONS=12     # single connections of the slow sample
NETWORK_START_CHECK_SAMPLE_PAUSE=1.2          # seconds between them, more than one agent pass (1 s)
NETWORK_START_CHECK_INIT_TIMEOUT=180          # seconds until the init step first runs
NETWORK_START_CHECK_BEGIN_SECONDS=120         # after the answers, until the restarted agent's init step runs
NETWORK_START_CHECK_END_SECONDS=180           # without answers, until the instance runs, its init step over
NETWORK_START_CHECK_REMOVAL_TIMEOUT=180       # seconds until the scaled-down instance is gone
NETWORK_START_CHECK_POLL_SECONDS=1            # pause between two attempts
NETWORK_START_CHECK_ANSWERS_FILE=/dev/null    # every request and who answered it, for the failure report
NETWORK_START_CHECK_RESTARTED_MS=0            # when the agent was restarted
# The node's firewall rules of CCattler, nftables or iptables.
# shellcheck disable=SC2016 # expanded on the node, not here
NETWORK_START_CHECK_RULES_COMMAND='found=; sudo nft list table ip cca 2>/dev/null && found=1
sudo iptables-save -t nat 2>/dev/null | grep CCA && found=1
[ -n "$found" ] || echo "no nftables table and no iptables chain of CCattler"'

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

# network_start_check_now_ms prints the time in milliseconds.
network_start_check_now_ms() {
    echo $(( ${EPOCHREALTIME/[^0-9]/} / 1000 ))
}

# network_start_check_since_restart prints the milliseconds since the agent's restart.
network_start_check_since_restart() {
    echo $(( $(network_start_check_now_ms) - NETWORK_START_CHECK_RESTARTED_MS ))
}

# network_start_check_restart_age prints the seconds since the agent's restart, rounded up.
network_start_check_restart_age() {
    echo $(( ($(network_start_check_since_restart) + 999) / 1000 ))
}

# network_start_check_answered_ip prints the address of the container that gave the whoami answer $1. Pure.
network_start_check_answered_ip() {
    awk '$1 == "IP:" && $2 ~ /^[0-9]+\./ && $2 !~ /^127\./ { print $2; exit }' <<< "$1"
}

# network_start_check_get makes one new connection from the node $2 to the URL $3, prints the answer and
# records who gave it. $1 names the request: direct or service.
network_start_check_get() {
    local answer answered
    answer=$(ssh_vm "$2" "curl -sf --connect-timeout 1 --max-time 2 $3") || answer=""
    answered=$(network_start_check_answered_ip "$answer")
    echo "$(network_start_check_since_restart) $1 ${answered:-no answer}" >> "$NETWORK_START_CHECK_ANSWERS_FILE"
    echo "$answer"
}

# network_start_check_ask is one round from the node $1: the remote container by its own address, then new
# connections to the service address until it answers from there, one stays unanswered or five were made.
# Prints "<direct> <through>", true or false each. The other arguments: remote IP, service address, port.
network_start_check_ask() {
    local node_name="$1" remote_ip="$2" address="$3" port="$4" answer connection direct=false through=false
    answer=$(network_start_check_get direct "$node_name" "http://$remote_ip:80/")
    network_start_check_names_ip "$remote_ip" "$answer" && direct=true
    for ((connection = 0; connection < NETWORK_START_CHECK_ROUND_CONNECTIONS; connection++)); do
        answer=$(network_start_check_get service "$node_name" "http://$address:$port/")
        if network_start_check_names_ip "$remote_ip" "$answer"; then through=true; break; fi
        [[ -n "$answer" ]] || break
    done
    echo "$direct $through"
}

# network_start_check_report prints what tells why the check failed on the node $1: the requests and who
# answered them, the whoami instances and the node's firewall rules.
network_start_check_report() {
    local status_json
    echo "--- requests (ms after the restart, kind, address of the answering container):"
    cat "$NETWORK_START_CHECK_ANSWERS_FILE"
    echo "--- whoami instances (id, address, node, state):"
    if status_json=$(fetch_cluster_status); then
        jq -r '.instances[]? | select(.service == "whoami") | "\(.id) \(.ip) \(.node) \(.state)"' <<< "$status_json" \
            || echo "cannot read the status"
    else
        echo "cannot read the status"
    fi
    echo "--- firewall rules on $1:"
    if [[ "${DATAPLANE_TYPE:-}" == "ebpf" ]]; then
        echo "eBPF data plane: the rules are in BPF maps, not in nftables or iptables"
    else
        ssh_vm "$1" "$NETWORK_START_CHECK_RULES_COMMAND" || echo "cannot read the rules"
    fi
}

# network_start_check_fail reports the node $1 and fails the check with the rest of the arguments.
network_start_check_fail() {
    network_start_check_report "$1" >&2
    fail "$NETWORK_START_CHECK_ID FAILED: ${*:2}"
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
    network_start_check_fail "$node_name" "the network did not answer within ${NETWORK_START_CHECK_ANSWER_SECONDS} s" \
        "of the agent restart on $node_name ($missing; the init step was $init_then then);" \
        "$when: ${later:-both answers came}"
}

# network_start_check_first_answers asks until both answers come, within the limit from the restart. An
# answer after the limit fails. The init step need not run yet. Arguments: node, instance, remote IP,
# service address, port.
network_start_check_first_answers() {
    local node_name="$1" instance_id="$2" direct through missing init_then age_ms
    local limit_ms=$((NETWORK_START_CHECK_ANSWER_SECONDS * 1000))
    while true; do
        init_then="not running"
        network_start_check_init_runs "$node_name" "$instance_id" "$(network_start_check_restart_age)" \
            && init_then="running"
        read -r direct through <<< "$(network_start_check_ask "$node_name" "$3" "$4" "$5")"
        age_ms=$(network_start_check_since_restart)   # after the answers: the round may have begun in time
        missing=$(network_start_check_missing_answer "$direct" "$through")
        [[ -z "$missing" && $age_ms -le $limit_ms ]] && break
        if [[ $age_ms -ge $limit_ms ]]; then
            network_start_check_fail_unanswered "${missing:-both answers came only after $age_ms ms}" \
                "$init_then" "$@"
        fi
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    log "  $node_name reached $3 directly and through $4:$5, $age_ms ms after the restart"
}

# network_start_check_answers_while_held waits for the restarted agent's init step and asks again while it
# runs; an answer after the limit fails. The arguments are those of network_start_check_first_answers.
network_start_check_answers_while_held() {
    local node_name="$1" instance_id="$2" direct=false through=false
    local begun=false still_running=false reason asked_ms=0 waited_ms=0
    local limit_ms=$((NETWORK_START_CHECK_ANSWER_SECONDS * 1000))
    local deadline=$((SECONDS + NETWORK_START_CHECK_BEGIN_SECONDS))
    while true; do
        if network_start_check_init_runs "$node_name" "$instance_id" "$(network_start_check_restart_age)"; then
            begun=true
            break
        fi
        [[ $SECONDS -lt $deadline ]] || break
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    asked_ms=$(network_start_check_now_ms)
    while [[ "$begun" == "true" ]]; do
        read -r direct through <<< "$(network_start_check_ask "$node_name" "$3" "$4" "$5")"
        waited_ms=$(( $(network_start_check_now_ms) - asked_ms ))
        still_running=false
        network_start_check_init_runs "$node_name" "$instance_id" "$(network_start_check_restart_age)" \
            && still_running=true
        reason=$(network_start_check_second_failure_reason "$begun" "$still_running" "$direct" "$through")
        [[ -z "$reason" || "$still_running" != "true" || $waited_ms -ge $limit_ms ]] && break
        sleep "$NETWORK_START_CHECK_POLL_SECONDS"
    done
    reason=$(network_start_check_second_failure_reason "$begun" "$still_running" "$direct" "$through")
    if [[ -z "$reason" && $waited_ms -gt $limit_ms ]]; then
        reason="the network was lost while the init step ran: both answers came only after $waited_ms ms"
    fi
    [[ -z "$reason" ]] || network_start_check_fail "$node_name" "on $node_name: $reason"
    log "  $node_name got both answers while the init step ran, $(network_start_check_since_restart) ms after the restart"
}

# network_start_check_running_addresses prints the addresses of the running whoami instances in the status
# JSON on standard input.
network_start_check_running_addresses() {
    jq -r '.instances[]? | select(.service == "whoami" and .state == "running" and (.ip // "") != "") | .ip'
}

# network_start_check_slow_sample makes single connections to the service address, more than an agent pass
# apart, and wants two instances to answer: rules that count their turns start again at every pass and
# send all of them to one. Arguments: node, service address, port.
network_start_check_slow_sample() {
    local node_name="$1" status_json running answer answered answered_list="" running_count distinct connection
    status_json=$(fetch_cluster_status) \
        || network_start_check_fail "$node_name" "slow sample not proven: cannot read the status"
    running=$(network_start_check_running_addresses <<< "$status_json")
    running_count=$(grep -c . <<< "$running") || true
    [[ "$running_count" -ge 2 ]] || network_start_check_fail "$node_name" \
        "slow sample not proven: whoami has $running_count running instance(s), it needs 2"
    for ((connection = 0; connection < NETWORK_START_CHECK_SAMPLE_CONNECTIONS; connection++)); do
        sleep "$NETWORK_START_CHECK_SAMPLE_PAUSE"
        answer=$(network_start_check_get service "$node_name" "http://$2:$3/")
        answered=$(network_start_check_answered_ip "$answer")
        if [[ -n "$answered" ]] && grep -qxF -- "$answered" <<< "$running"; then
            answered_list+="$answered"$'\n'
        fi
    done
    distinct=$(sort -u <<< "$answered_list" | grep -c .) || true
    [[ "$distinct" -ge 2 ]] || network_start_check_fail "$node_name" \
        "slow requests from $node_name reached $distinct of $running_count whoami instances in" \
        "$NETWORK_START_CHECK_SAMPLE_CONNECTIONS connections"
    log "  $NETWORK_START_CHECK_SAMPLE_CONNECTIONS slow connections from $node_name reached $distinct instances"
}

# network_start_check_answers restarts the node's agent, then asks from there: in time from the restart,
# while the init step runs, and then slowly. Arguments: node, instance, remote IP, service address, port.
network_start_check_answers() {
    NETWORK_START_CHECK_RESTARTED_MS=$(network_start_check_now_ms)
    ssh_vm "$1" "sudo systemctl restart cca-agent" || network_start_check_fail "$1" "agent restart on $1"
    network_start_check_first_answers "$@"
    network_start_check_answers_while_held "$@"
    network_start_check_slow_sample "$1" "$4" "$5"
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
    [[ -n "$backend" ]] || network_start_check_fail "$node_name" "no running whoami instance on a node other than $node_name"
    remote_ip="${backend#* }"
    read -r address port <<< "$(network_start_check_address <<< "$status_json")"
    [[ -n "$address" && -n "$port" ]] || network_start_check_fail "$node_name" "whoami has no service address"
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
    NETWORK_START_CHECK_ANSWERS_FILE=$(mktemp)
    ( network_start_check_body ) || body_status=$?
    rm -f "$NETWORK_START_CHECK_ANSWERS_FILE"
    network_start_check_remove
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($NETWORK_START_CHECK_ID): the network did not wait for the init step"
}
