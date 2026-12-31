#!/usr/bin/env bash
# A long stop holds up nothing else on its machine (M381, spec instance-stop, "On a real cluster"). Sourced by
# cluster_test.sh in the node-failure group when whoami is deployed, in the deploy cluster only; uses its log, fail,
# ssh_vm, scp_to_vm, fetch_cluster_status, control_plane_cca, CTRL_NODE, WORKER1_NODE, WORKER2_NODE, WORKLOADS_DIR
# and the values file it copied. The checks are deploy-run:long-stop-holds-up-nothing and, for a container that was
# created and never started (M381 D8), deploy-run:unstarted-container-holds-up-nothing.

# shellcheck source=scale_down_wait.sh
source "$(dirname "${BASH_SOURCE[0]}")/scale_down_wait.sh"

LONG_STOP_CHECK_ID="deploy-run:long-stop-holds-up-nothing"
LONG_STOP_CHECK_SERVICE="long-stop-check"       # ignores its stop signal for its stop period of 120 s
LONG_STOP_CHECK_WITNESS="long-stop-witness"     # placed on the same node while the first is stopped
LONG_STOP_CHECK_LINE="long-stop-got-term"       # what the first writes when it gets the stop signal
LONG_STOP_CHECK_PROCESS="long-stop-got-ter[m]"  # its process for pgrep and pkill; does not match their own shell
LONG_STOP_CHECK_LOG_DIRECTORY="/var/lib/ccattler/logs"
LONG_STOP_CHECK_LIMIT=45                        # seconds of the stop within which the witness has to run
LONG_STOP_CHECK_TIMEOUT=180                     # seconds for an instance to run, a stop to begin or to be gone
LONG_STOP_CHECK_POLL_SECONDS=2                  # pause between two looks
LONG_STOP_CHECK_DISABLED=""                     # the nodes this check has disabled, space-separated
LONG_STOP_CHECK_APPLIED=""                      # set while the throwaway services may have instances

UNSTARTED_CHECK_ID="deploy-run:unstarted-container-holds-up-nothing"
UNSTARTED_CHECK_SERVICE="unstarted-check"       # its image stops on SIGWINCH, its stop period is 120 s
UNSTARTED_CHECK_WITNESS="unstarted-witness"     # placed on the same node while the first is stopped
UNSTARTED_CHECK_LIMIT=40                        # seconds from the witness's scaling; a lock wait is told by the journal
UNSTARTED_CHECK_STOP_SEEN_LIMIT=45              # seconds after the agent's start for its stop to be seen
UNSTARTED_CHECK_LOCK="/run/ccattler/container-start.lock"   # held alone while a leftover is stopped or removed
# What the agent logs when a start gave up waiting for one of its two start locks (runtime lockForStart).
UNSTARTED_CHECK_REFUSAL='(container-start\.lock|instance-start-[^ ]+) is held'
UNSTARTED_CHECK_SETTLE_SECONDS=20               # a leftover is judged from 15 s on (M374 leftoverMinimumAge)
UNSTARTED_CHECK_ATTEMPTS=5                      # tries to catch the start between the task's creation and its start
UNSTARTED_CHECK_FREEZE_SECONDS=90               # how long one try waits for the start
UNSTARTED_CHECK_APPLIED=""                      # set while the services may exist or the agent may be stopped

# long_stop_check_instance prints "<id> <state> <node>" of the first instance of the service $1 that is not
# stopped, from the status JSON on standard input; nothing without one.
long_stop_check_instance() {
    jq -r --arg service "$1" \
        '[.instances[]? | select(.service == $service and .state != "stopped")]
            | sort_by(.id) | .[0] // empty | "\(.id) \(.state) \(if (.node // "") == "" then "-" else .node end)"'
}

# long_stop_check_verdict judges one look, or prints nothing while the answer is open. Pure. Arguments: the
# witness's state and node, the stopped node, the old process (alive, gone, empty when unknown), the seconds
# since the stop was seen, the limit.
long_stop_check_verdict() {
    local state="$1" node="$2" wanted="$3" old="$4" elapsed="$5" limit="$6"
    if [[ "$old" == gone ]]; then
        echo "not proven: the old container was gone before another instance was seen to run beside it"
    elif [[ "$state" == running && "$node" == "$wanted" && "$old" == alive ]]; then
        echo "pass"
    elif [[ "$elapsed" -lt "$limit" ]]; then
        return 0
    elif [[ "$old" != alive ]]; then
        echo "not proven: it cannot be told whether the old container is still there"
    elif [[ "$node" != "$wanted" ]]; then
        echo "not proven: no other instance was placed on $wanted (node '${node:-<none>}')"
    else
        echo "another instance placed on $wanted is '$state' after $elapsed s of the stop, not running"
    fi
}

# long_stop_check_process prints alive or gone for the old container's process, nothing when the node does not
# answer.
long_stop_check_process() {
    ssh_vm "$WORKER1_NODE" "pgrep -f '$LONG_STOP_CHECK_PROCESS' >/dev/null && echo alive || echo gone" || true
}

# long_stop_check_disable allows no new placement on the nodes and remembers them.
long_stop_check_disable() {
    local node_name
    for node_name in "$@"; do
        LONG_STOP_CHECK_DISABLED+="$node_name "
        control_plane_cca disable-node "$node_name" >/dev/null \
            || fail "$LONG_STOP_CHECK_ID FAILED: cca disable-node $node_name"
    done
}

# long_stop_check_enable enables every node the check disabled.
long_stop_check_enable() {
    local node_name
    for node_name in $LONG_STOP_CHECK_DISABLED; do
        control_plane_cca enable-node "$node_name" >/dev/null \
            || fail "$LONG_STOP_CHECK_ID FAILED: cca enable-node $node_name"
    done
    LONG_STOP_CHECK_DISABLED=""
}

# long_stop_check_start applies the services and waits until the first one's process runs on worker-1; prints
# its instance ID.
long_stop_check_start() {
    local deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT)) status_json id="" state="" node=""
    local file="$LONG_STOP_CHECK_SERVICE.cca"
    scp_to_vm "$CTRL_NODE" "$WORKLOADS_DIR/$file" "/tmp/$file" >/dev/null \
        || fail "$LONG_STOP_CHECK_ID FAILED: cannot copy the configuration"
    ssh_vm "$CTRL_NODE" "sudo /usr/local/bin/cca apply --values /tmp/e2e-values.ccv /tmp/$file" >/dev/null \
        || fail "$LONG_STOP_CHECK_ID FAILED: cannot apply $file"
    while true; do
        if status_json=$(fetch_cluster_status); then
            read -r id state node <<< "$(long_stop_check_instance "$LONG_STOP_CHECK_SERVICE" <<< "$status_json")"
        fi
        [[ "$state" != running || "$node" != "$WORKER1_NODE" || "$(long_stop_check_process)" != alive ]] || break
        [[ $SECONDS -lt $deadline ]] || fail "$LONG_STOP_CHECK_ID FAILED: not proven: $LONG_STOP_CHECK_SERVICE is" \
            "'${state:-<none>}' on '${node:-<none>}', want running on $WORKER1_NODE"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    echo "$id"
}

# long_stop_check_wait_signal waits until the instance $1 has written that it got the stop signal: the agent's
# stop is then under way.
long_stop_check_wait_signal() {
    local log_file="$LONG_STOP_CHECK_LOG_DIRECTORY/$1/$1-json.log" deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT))
    until ssh_vm "$WORKER1_NODE" "sudo grep -qs '$LONG_STOP_CHECK_LINE' '$log_file'"; do
        [[ $SECONDS -lt $deadline ]] \
            || fail "$LONG_STOP_CHECK_ID FAILED: not proven: the stop of $1 did not begin"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
}

# long_stop_check_watch looks until the witness runs beside the old container or the limit has passed, and fails
# on the verdict. $1 is when the stop was seen (SECONDS).
long_stop_check_watch() {
    local began="$1" status_json id state node old verdict=""
    while [[ -z "$verdict" ]]; do
        id="" state="" node=""
        if status_json=$(fetch_cluster_status); then
            read -r id state node <<< "$(long_stop_check_instance "$LONG_STOP_CHECK_WITNESS" <<< "$status_json")"
        fi
        old=$(long_stop_check_process) # after the status: alive now means alive when the witness was seen
        verdict=$(long_stop_check_verdict "$state" "$node" "$WORKER1_NODE" "$old" $((SECONDS - began)) \
            "$LONG_STOP_CHECK_LIMIT")
        [[ -n "$verdict" ]] || sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    [[ "$verdict" == pass ]] || fail "$LONG_STOP_CHECK_ID FAILED: $verdict"
    log "  $LONG_STOP_CHECK_WITNESS $id runs $((SECONDS - began)) s into the stop, the old container still there"
}

# long_stop_check_body puts the first service on worker-1, scales it to 0 and, once its stop is under way, scales
# the witness to 1 there.
long_stop_check_body() {
    local instance_id began
    long_stop_check_disable "$CTRL_NODE" "$WORKER2_NODE"
    LONG_STOP_CHECK_APPLIED=true
    instance_id=$(long_stop_check_start) || exit 1
    control_plane_cca scale "$LONG_STOP_CHECK_SERVICE" 0 >/dev/null \
        || fail "$LONG_STOP_CHECK_ID FAILED: cannot scale $LONG_STOP_CHECK_SERVICE to 0"
    long_stop_check_wait_signal "$instance_id"
    began=$SECONDS
    control_plane_cca scale "$LONG_STOP_CHECK_WITNESS" 1 >/dev/null \
        || fail "$LONG_STOP_CHECK_ID FAILED: cannot scale $LONG_STOP_CHECK_WITNESS to 1"
    long_stop_check_watch "$began"
}

# long_stop_check_remove enables the nodes, scales both services to 0, kills the process that ignores its stop
# signal instead of waiting out its stop period, and waits until neither service has an instance or a process.
long_stop_check_remove() {
    local service_name deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT))
    long_stop_check_enable
    [[ -n "$LONG_STOP_CHECK_APPLIED" ]] || return 0
    for service_name in "$LONG_STOP_CHECK_SERVICE" "$LONG_STOP_CHECK_WITNESS"; do
        control_plane_cca scale "$service_name" 0 >/dev/null || log "  cannot scale $service_name to 0"
    done
    while true; do
        ssh_vm "$WORKER1_NODE" "sudo pkill -KILL -f '$LONG_STOP_CHECK_PROCESS'" || true # exit 1: none left
        if scale_down_wait 0 0 stopped "$LONG_STOP_CHECK_SERVICE" "$LONG_STOP_CHECK_WITNESS" \
            && [[ "$(long_stop_check_process)" == gone ]]; then
            break
        fi
        [[ $SECONDS -lt $deadline ]] || fail "$LONG_STOP_CHECK_ID FAILED: the test services still have instances"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    LONG_STOP_CHECK_APPLIED=""
}

# long_stop_cleanup_on_exit undoes an interrupted check; cluster_test.sh's exit handler calls it.
long_stop_cleanup_on_exit() {
    [[ -z "$UNSTARTED_CHECK_APPLIED" ]] || unstarted_check_remove
    [[ -z "$LONG_STOP_CHECK_DISABLED$LONG_STOP_CHECK_APPLIED" ]] || long_stop_check_remove
}

# run_long_stop_check runs the body in a subshell and removes what it made on every way out of it. The subshell
# changes copies of the two variables, so both count as set until the removal ends.
run_long_stop_check() {
    log "Validating that a long stop holds up nothing else on its node ($LONG_STOP_CHECK_ID)..."
    local body_status=0
    LONG_STOP_CHECK_APPLIED=true
    LONG_STOP_CHECK_DISABLED="$CTRL_NODE $WORKER2_NODE "
    ( LONG_STOP_CHECK_DISABLED=""; long_stop_check_body ) || body_status=$?
    long_stop_check_remove
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($LONG_STOP_CHECK_ID): another instance ran on $WORKER1_NODE while a stop there was under way"
}

# unstarted_check_freeze runs on the node as root: it restarts the agent, freezes it while the start of instance $1
# (container $2) has its mark and a process, gives containerd time to finish the task and kills the agent. It
# prints the task's state, and "marked" while the mark is there. $3 is how long it waits for the start.
unstarted_check_freeze() {
    local mark="/var/lib/ccattler/starts/$1.json" processes="/sys/fs/cgroup/ccattler/$2/cgroup.procs"
    local deadline=$((SECONDS + $3)) agent_process=""
    systemctl restart --no-block cca-agent
    while [[ $SECONDS -lt $deadline ]]; do
        [[ -e "$mark" ]] || continue
        # Asked before the process appears: the agent must be frozen within the milliseconds before its start.
        [[ -n "$agent_process" ]] || agent_process=$(systemctl show -p MainPID --value cca-agent)
        if { read -r _ < "$processes"; } 2>/dev/null; then
            [[ "$agent_process" -le 1 ]] || kill -STOP "$agent_process"
            sleep 2
            break
        fi
    done
    systemctl kill -s SIGKILL cca-agent
    systemctl stop cca-agent
    ctr -n ccattler tasks ls | awk -v name="$2" '$1 == name { print $3 }'
    [[ ! -e "$mark" ]] || echo marked
}

# unstarted_check_verdict judges one look, or prints nothing while the answer is open. Pure. Arguments: the
# witness's state and node, the stopped node, the never-started container (there, held, gone, empty when unknown),
# the seconds since the witness's scaling, the limit, the agent's refused start (none, empty when not read).
unstarted_check_verdict() {
    local state="$1" node="$2" wanted="$3" container="$4" elapsed="$5" limit="$6" refused="$7" still=""
    [[ "$container" == gone || -z "$container" ]] || still=", while the never-started container is still there"
    if [[ -n "$refused" && "$refused" != none ]]; then
        echo "a start was refused by the start lock: $refused"
    elif [[ "$state" == running && "$node" == "$wanted" && "$container" == gone && "$refused" == none
            && "$elapsed" -le "$limit" ]]; then
        echo "pass"
    elif [[ "$elapsed" -lt "$limit" ]]; then
        return 0
    elif [[ -z "$container" ]]; then
        echo "not proven: it cannot be told whether the never-started container is still there"
    elif [[ "$node" != "$wanted" ]]; then
        echo "not proven: no other instance was placed on $wanted (node '${node:-<none>}')"
    elif [[ "$state" != running ]]; then
        echo "another instance placed on $wanted is '$state' $elapsed s after its scaling$still"
    elif [[ -n "$still" ]]; then
        echo "the never-started container is still there $elapsed s after the witness's scaling"
    elif [[ -z "$refused" ]]; then
        echo "not proven: the agent's journal cannot be read"
    else
        echo "another instance ran on $wanted only $elapsed s after its scaling, the limit is $limit"
    fi
}

# unstarted_check_wait_running waits until the service runs on worker-1 with a started task; prints its ID.
unstarted_check_wait_running() {
    local deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT)) status_json id="" state="" node="" task=""
    while true; do
        if status_json=$(fetch_cluster_status); then
            read -r id state node <<< "$(long_stop_check_instance "$UNSTARTED_CHECK_SERVICE" <<< "$status_json")"
        fi
        if [[ "$state" == running && "$node" == "$WORKER1_NODE" ]]; then
            task=$(ssh_vm "$WORKER1_NODE" "sudo ctr -n ccattler tasks ls" \
                | awk -v name="$UNSTARTED_CHECK_SERVICE-$id" '$1 == name { print $3 }') || task=""
            [[ "$task" != RUNNING ]] || break
        fi
        [[ $SECONDS -lt $deadline ]] || fail "$UNSTARTED_CHECK_ID FAILED: not proven: $UNSTARTED_CHECK_SERVICE is" \
            "'${state:-<none>}' on '${node:-<none>}' with task '${task:-<none>}', want running on $WORKER1_NODE"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    echo "$id"
}

# unstarted_check_arrange leaves the instance $1 with a created, never started task and its mark, the agent
# stopped. A start that was not caught in time is tried again.
unstarted_check_arrange() {
    local instance_id="$1" attempt script found=""
    script="$(declare -f unstarted_check_freeze)
unstarted_check_freeze $instance_id $UNSTARTED_CHECK_SERVICE-$instance_id $UNSTARTED_CHECK_FREEZE_SECONDS"
    script=$(base64 -w0 <<< "$script")
    for ((attempt = 1; attempt <= UNSTARTED_CHECK_ATTEMPTS; attempt++)); do
        found=$(ssh_vm "$WORKER1_NODE" "sudo bash -c \"\$(echo $script | base64 -d)\"") \
            || fail "$UNSTARTED_CHECK_ID FAILED: not proven: cannot interrupt a start on $WORKER1_NODE"
        [[ "$found" != $'CREATED\nmarked' ]] || return 0
        log "  attempt $attempt did not leave a created task with its mark (got '${found//$'\n'/ }')"
        ssh_vm "$WORKER1_NODE" "sudo systemctl start cca-agent" \
            || fail "$UNSTARTED_CHECK_ID FAILED: cannot start the agent of $WORKER1_NODE"
        unstarted_check_wait_running >/dev/null
    done
    fail "$UNSTARTED_CHECK_ID FAILED: not proven: no created task with a mark in $UNSTARTED_CHECK_ATTEMPTS attempts"
}

# unstarted_check_look prints gone once the container $1 is, held while it is there and the start lock is held
# alone (its stop is under way), else there; nothing when the node does not answer.
unstarted_check_look() {
    ssh_vm "$WORKER1_NODE" "names=\$(sudo ctr -n ccattler containers ls -q) || exit 1
        if ! printf '%s\\n' \"\$names\" | grep -qxF '$1'; then echo gone; exit 0; fi
        sudo flock -n -s -E 75 $UNSTARTED_CHECK_LOCK true
        if [ \$? -eq 75 ]; then echo held; else echo there; fi" || true # no answer is no look
}

# unstarted_check_refusal prints the first start the running agent of worker-1 gave up on a start lock, none when
# its journal has no such line, and nothing when the journal cannot be read.
unstarted_check_refusal() {
    ssh_vm "$WORKER1_NODE" "run=\$(systemctl show -p InvocationID --value cca-agent) && [ -n \"\$run\" ] &&
        lines=\$(sudo journalctl -o cat _SYSTEMD_INVOCATION_ID=\$run) && [ -n \"\$lines\" ] &&
        { printf '%s\\n' \"\$lines\" | grep -m1 -E '$UNSTARTED_CHECK_REFUSAL' || echo none; }" || true
}

# unstarted_check_wait_stop waits, after the agent's start, until its first cycle has come to the stale container
# $1: it is gone, or its stop is under way. Only then may another instance be placed.
unstarted_check_wait_stop() {
    local began=$SECONDS found=""
    while true; do
        found=$(unstarted_check_look "$1")
        [[ "$found" != gone && "$found" != held ]] || break
        [[ $((SECONDS - began)) -lt "$UNSTARTED_CHECK_STOP_SEEN_LIMIT" ]] \
            || fail "$UNSTARTED_CHECK_ID FAILED: not proven: no stop of $1 was seen in" \
                "$UNSTARTED_CHECK_STOP_SEEN_LIMIT s after the agent's start (container '${found:-<unknown>}')"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    log "  $((SECONDS - began)) s after the agent's start the container is $found"
}

# unstarted_check_watch looks until the witness runs and the container $2 is gone, a start was refused or the
# limit has passed, and fails on the verdict. $1 is when the witness was scaled (SECONDS).
unstarted_check_watch() {
    local scaled="$1" container="$2" status_json id state node found refused elapsed verdict=""
    while [[ -z "$verdict" ]]; do
        id="" state="" node=""
        if status_json=$(fetch_cluster_status); then
            read -r id state node <<< "$(long_stop_check_instance "$UNSTARTED_CHECK_WITNESS" <<< "$status_json")"
        fi
        elapsed=$((SECONDS - scaled))
        found=$(unstarted_check_look "$container")
        refused=$(unstarted_check_refusal)
        verdict=$(unstarted_check_verdict "$state" "$node" "$WORKER1_NODE" "$found" "$elapsed" \
            "$UNSTARTED_CHECK_LIMIT" "$refused")
        [[ -n "$verdict" ]] || sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    [[ "$verdict" == pass ]] || fail "$UNSTARTED_CHECK_ID FAILED: $verdict"
    log "  $UNSTARTED_CHECK_WITNESS $id runs $elapsed s after its scaling, $container is gone, no start refused"
}

# unstarted_check_warm_witness runs the witness on worker-1 once and removes it, so that the measured start
# pulls no image.
unstarted_check_warm_witness() {
    local deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT)) status_json id="" state="" node=""
    control_plane_cca scale "$UNSTARTED_CHECK_WITNESS" 1 >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot scale $UNSTARTED_CHECK_WITNESS to 1"
    until [[ "$state" == running && "$node" == "$WORKER1_NODE" ]]; do
        if status_json=$(fetch_cluster_status); then
            read -r id state node <<< "$(long_stop_check_instance "$UNSTARTED_CHECK_WITNESS" <<< "$status_json")"
        fi
        [[ $SECONDS -lt $deadline ]] || fail "$UNSTARTED_CHECK_ID FAILED: not proven: $UNSTARTED_CHECK_WITNESS is" \
            "'${state:-<none>}', want running on $WORKER1_NODE before the check"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    control_plane_cca scale "$UNSTARTED_CHECK_WITNESS" 0 >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot scale $UNSTARTED_CHECK_WITNESS to 0"
    scale_down_wait "$LONG_STOP_CHECK_TIMEOUT" "$LONG_STOP_CHECK_POLL_SECONDS" stopped "$UNSTARTED_CHECK_WITNESS" \
        || fail "$UNSTARTED_CHECK_ID FAILED: not proven: $UNSTARTED_CHECK_WITNESS was not removed"
}

# unstarted_check_body leaves a never-started container on worker-1 and scales its service to 0 while the agent is
# stopped; it starts the agent and scales the witness to 1 once the agent has come to the stale container.
unstarted_check_body() {
    local instance_id scaled file="$UNSTARTED_CHECK_SERVICE.cca"
    long_stop_check_disable "$CTRL_NODE" "$WORKER2_NODE"
    scp_to_vm "$CTRL_NODE" "$WORKLOADS_DIR/$file" "/tmp/$file" >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot copy the configuration"
    ssh_vm "$CTRL_NODE" "sudo /usr/local/bin/cca apply --values /tmp/e2e-values.ccv /tmp/$file" >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot apply $file"
    unstarted_check_warm_witness
    control_plane_cca scale "$UNSTARTED_CHECK_SERVICE" 1 >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot scale $UNSTARTED_CHECK_SERVICE to 1"
    instance_id=$(unstarted_check_wait_running) || exit 1
    unstarted_check_arrange "$instance_id"
    control_plane_cca scale "$UNSTARTED_CHECK_SERVICE" 0 >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot scale $UNSTARTED_CHECK_SERVICE to 0"
    sleep "$UNSTARTED_CHECK_SETTLE_SECONDS"
    ssh_vm "$WORKER1_NODE" "sudo systemctl start cca-agent" \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot start the agent of $WORKER1_NODE"
    unstarted_check_wait_stop "$UNSTARTED_CHECK_SERVICE-$instance_id"
    scaled=$SECONDS
    control_plane_cca scale "$UNSTARTED_CHECK_WITNESS" 1 >/dev/null \
        || fail "$UNSTARTED_CHECK_ID FAILED: cannot scale $UNSTARTED_CHECK_WITNESS to 1"
    unstarted_check_watch "$scaled" "$UNSTARTED_CHECK_SERVICE-$instance_id"
}

# unstarted_check_remove lets the agent of worker-1 run again, stopped or frozen as it may be, enables the nodes,
# scales both services to 0 and kills what is left of the first one's container until both are gone.
unstarted_check_remove() {
    local deadline=$((SECONDS + LONG_STOP_CHECK_TIMEOUT))
    ssh_vm "$WORKER1_NODE" "sudo systemctl kill -s SIGCONT cca-agent 2>/dev/null; sudo systemctl start cca-agent" \
        || log "  cannot start the agent of $WORKER1_NODE"
    long_stop_check_enable
    control_plane_cca scale "$UNSTARTED_CHECK_SERVICE" 0 >/dev/null || log "  cannot scale $UNSTARTED_CHECK_SERVICE to 0"
    control_plane_cca scale "$UNSTARTED_CHECK_WITNESS" 0 >/dev/null || log "  cannot scale $UNSTARTED_CHECK_WITNESS to 0"
    until scale_down_wait 0 0 stopped "$UNSTARTED_CHECK_SERVICE" "$UNSTARTED_CHECK_WITNESS" \
        && ssh_vm "$WORKER1_NODE" "! sudo ctr -n ccattler containers ls -q | grep -q '^$UNSTARTED_CHECK_SERVICE-'"; do
        ssh_vm "$WORKER1_NODE" "sudo ctr -n ccattler tasks ls -q | grep '^$UNSTARTED_CHECK_SERVICE-' |
            xargs -r -n1 sudo ctr -n ccattler tasks kill -s SIGKILL" || true # none left
        [[ $SECONDS -lt $deadline ]] || fail "$UNSTARTED_CHECK_ID FAILED: the test services still have containers"
        sleep "$LONG_STOP_CHECK_POLL_SECONDS"
    done
    UNSTARTED_CHECK_APPLIED=""
}

# run_unstarted_check runs the body in a subshell and removes what it made on every way out of it.
run_unstarted_check() {
    log "Validating that a never-started container holds up nothing on its node ($UNSTARTED_CHECK_ID)..."
    local body_status=0
    UNSTARTED_CHECK_APPLIED=true
    LONG_STOP_CHECK_DISABLED="$CTRL_NODE $WORKER2_NODE "
    ( LONG_STOP_CHECK_DISABLED=""; unstarted_check_body ) || body_status=$?
    unstarted_check_remove
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($UNSTARTED_CHECK_ID): another instance ran on $WORKER1_NODE and the container was removed at once"
}
