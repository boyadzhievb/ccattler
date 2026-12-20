#!/usr/bin/env bash
# Volume survives recreation (M316 8.3.2, spec persistent-volumes, scenario "On
# the deploy cluster, the bind mount and data survive recreation"). Sourced by
# cluster_test.sh when the airflow workload is deployed; uses its log, fail,
# ssh_vm, fetch_cluster_status and CTRL_NODE. The check is deploy-run:volume-survives-recreation.
#
# Redis is stateful (M336): `cca restart redis-0` recreates the SAME instance ID,
# so recreation is proven by the container's runtime identity, not by a new ID:
# the containerd container's CreatedAt plus its task PID. The agent removes the
# old container (`rm -f`, runtime/container.go:418) and `run -d --name` creates a
# new one (runtime/container.go:232-258), so both change; an unchanged identity
# means the old container was observed, not recreated.

VOLUME_CHECK_ID="deploy-run:volume-survives-recreation"
VOLUME_CHECK_SERVICE="redis"           # airflow's service that mounts the volume
VOLUME_CHECK_VOLUME="redisdata"        # its volume (type local, exclusive)
VOLUME_CHECK_MOUNT_PATH="/data"        # where the service mounts it
VOLUME_CHECK_CONTAINERD_NAMESPACE="ccattler"
VOLUME_CHECK_CCA="sudo /usr/local/bin/cca"
VOLUME_CHECK_RECREATE_TIMEOUT=180      # seconds for the recreated container and its running task after cca restart
VOLUME_CHECK_POLL_SECONDS=3            # pause between status reads while waiting

# volume_check_fail removes the marker (best effort) and fails the run naming
# the check. Arguments: node, host path of the marker file, message.
volume_check_fail() {
    local marker_node="$1" marker_file="$2"; shift 2
    local message="$*"
    if [[ -n "$marker_node" && -n "$marker_file" ]]; then
        ssh_vm "$marker_node" "sudo rm -f '$marker_file'" >/dev/null 2>&1 || true
    fi
    fail "$VOLUME_CHECK_ID FAILED: $message"
}

# volume_check_running_instance prints "<instance id> <node>" of the running
# redis instance, or nothing.
volume_check_running_instance() {
    fetch_cluster_status 2>/dev/null \
        | jq -r --arg service "$VOLUME_CHECK_SERVICE" \
        '[.instances[]? | select(.service == $service and .state == "running")] | first // empty | "\(.id) \(.node)"'
}

# volume_check_container_id prints the containerd container ID of an instance:
# the service name, a dash and the instance ID (as in `ctr containers list`).
volume_check_container_id() {
    echo "$VOLUME_CHECK_SERVICE-$1"
}

# volume_check_attachment prints "<recorded node> <host path> <state> <instance>"
# of the volume, looked up by name, or nothing; an absent instance prints "-". An
# exclusive volume carries node, mount_path, state and instance itself (M326: the
# record names the instance that mounts it); a shared one lists attachments[], the
# given instance's entry is taken, and the volume's state is the controller's.
volume_check_attachment() {
    local instance_id="$1"
    ssh_vm "$CTRL_NODE" "$VOLUME_CHECK_CCA get volumes -o json" 2>/dev/null \
        | jq -r --arg volume "$VOLUME_CHECK_VOLUME" --arg instance "$instance_id" \
            '[(if type == "array" then .[] else . end)
              | select(.name == $volume)
              | . as $record
              | (if has("attachments")
                 then ($record.attachments[]? | select(.instance == $instance) | . + {state: $record.state})
                 else . end)]
             | first // empty | "\(.node) \(.mount_path) \(.state) \(.instance // "-")"'
}

# volume_check_bind_source prints the host source of the container's bind mount
# at the volume's container path, read from the containerd spec on the node.
volume_check_bind_source() {
    local node_name="$1" container_id
    container_id=$(volume_check_container_id "$2")
    ssh_vm "$node_name" "sudo ctr -n $VOLUME_CHECK_CONTAINERD_NAMESPACE containers info $container_id" 2>/dev/null \
        | jq -r --arg destination "$VOLUME_CHECK_MOUNT_PATH" \
            '[.Spec.mounts[]? | select(.destination == $destination and .type == "bind")] | first // empty | .source'
}

# volume_check_assert_mount reads the volume's record (node, host path, state,
# instance) and asserts it says "attached" and names the checked instance (M326:
# the record follows the replacement), that the node is the instance's node and
# that the container's bind source is the host path. It sets VOLUME_CHECK_MOUNT_NODE
# and VOLUME_CHECK_MOUNT_HOST_PATH (not printed: fail must run in the main shell).
# The marker arguments only serve failure cleanup.
VOLUME_CHECK_MOUNT_NODE=""        # recorded node of the volume, set by volume_check_assert_mount
VOLUME_CHECK_MOUNT_HOST_PATH=""   # recorded host path of the attachment, set by volume_check_assert_mount
VOLUME_CHECK_MOUNT_STATE=""       # recorded state of the volume, set by volume_check_assert_mount
VOLUME_CHECK_MOUNT_INSTANCE=""    # recorded instance of the volume ("-" when none), set by volume_check_assert_mount
volume_check_assert_mount() {
    local instance_id="$1" instance_node="$2" phase="$3" marker_node="$4" marker_file="$5"
    local bind_source
    read -r VOLUME_CHECK_MOUNT_NODE VOLUME_CHECK_MOUNT_HOST_PATH VOLUME_CHECK_MOUNT_STATE VOLUME_CHECK_MOUNT_INSTANCE \
        <<< "$(volume_check_attachment "$instance_id")"
    [[ -n "$VOLUME_CHECK_MOUNT_NODE" && -n "$VOLUME_CHECK_MOUNT_HOST_PATH" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "$phase: no $VOLUME_CHECK_VOLUME node and host path in cca get volumes"
    [[ "$VOLUME_CHECK_MOUNT_STATE" == "attached" && "$VOLUME_CHECK_MOUNT_INSTANCE" == "$instance_id" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "$phase: $VOLUME_CHECK_VOLUME is recorded $VOLUME_CHECK_MOUNT_STATE naming $VOLUME_CHECK_MOUNT_INSTANCE," \
            "want attached naming $instance_id"
    [[ "$VOLUME_CHECK_MOUNT_NODE" == "$instance_node" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "$phase: $VOLUME_CHECK_VOLUME is recorded on $VOLUME_CHECK_MOUNT_NODE, $instance_id runs on $instance_node"
    bind_source=$(volume_check_bind_source "$VOLUME_CHECK_MOUNT_NODE" "$instance_id")
    [[ "$bind_source" == "$VOLUME_CHECK_MOUNT_HOST_PATH" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "$phase: $instance_id binds '${bind_source:-<none>}' at $VOLUME_CHECK_MOUNT_PATH" \
            "on $VOLUME_CHECK_MOUNT_NODE," \
            "volume host path is '$VOLUME_CHECK_MOUNT_HOST_PATH'"
    log "  $phase: $VOLUME_CHECK_VOLUME is $VOLUME_CHECK_MOUNT_STATE naming $VOLUME_CHECK_MOUNT_INSTANCE;" \
        "$instance_id on $VOLUME_CHECK_MOUNT_NODE binds $VOLUME_CHECK_MOUNT_HOST_PATH at $VOLUME_CHECK_MOUNT_PATH"
}

# volume_check_runtime_identity prints "<CreatedAt>|<task pid>" of the instance's
# container on the node: it identifies the container generation. Prints nothing
# when the container or its running task is missing.
volume_check_runtime_identity() {
    local node_name="$1" container_id created_at task_pid
    container_id=$(volume_check_container_id "$2")
    local ctr_command="sudo ctr -n $VOLUME_CHECK_CONTAINERD_NAMESPACE"
    created_at=$(ssh_vm "$node_name" "$ctr_command containers info $container_id" 2>/dev/null | jq -r '.CreatedAt // empty')
    task_pid=$(ssh_vm "$node_name" "$ctr_command tasks list" 2>/dev/null \
        | awk -v id="$container_id" '$1 == id && $3 == "RUNNING" { print $2 }')
    [[ -n "$created_at" && -n "$task_pid" ]] && echo "$created_at|$task_pid"
}

# volume_check_recreation_failure_reason prints why the recreation does not prove
# the volume check, or nothing when every assertion holds. Pure: it only compares.
# Arguments: old instance ID, new instance ID, old runtime identity, new runtime
# identity, recorded volume state, recorded instance, recorded node, instance node,
# recorded host path, container bind source, marker written, marker read back.
volume_check_recreation_failure_reason() {
    local old_id="$1" new_id="$2" old_identity="$3" new_identity="$4" record_state="$5" record_instance="$6"
    local record_node="$7" instance_node="$8" host_path="$9" bind_source="${10}" marker_written="${11}" marker_read="${12}"
    if [[ "$new_id" != "$old_id" ]]; then
        echo "the instance ID changed from $old_id to ${new_id:-<none>}; a stateful $VOLUME_CHECK_SERVICE keeps its ID"
    elif [[ -z "$new_identity" || "$new_identity" == "$old_identity" ]]; then
        echo "the container runtime identity is ${new_identity:-<missing>} (before: $old_identity): not recreated"
    elif [[ "$record_state" != "attached" || "$record_instance" != "$new_id" ]]; then
        echo "$VOLUME_CHECK_VOLUME is recorded ${record_state:-<none>} naming ${record_instance:-<none>}, want attached naming $new_id"
    elif [[ "$record_node" != "$instance_node" ]]; then
        echo "$VOLUME_CHECK_VOLUME is recorded on ${record_node:-<none>}, $new_id runs on $instance_node"
    elif [[ -z "$host_path" || "$bind_source" != "$host_path" ]]; then
        echo "$new_id binds '${bind_source:-<none>}' at $VOLUME_CHECK_MOUNT_PATH, the volume host path is '${host_path:-<none>}'"
    elif [[ -z "$marker_written" || "$marker_read" != "$marker_written" ]]; then
        echo "the recreated container does not read the marker back from $VOLUME_CHECK_MOUNT_PATH (read '${marker_read:-<nothing>}')"
    fi
}

# volume_check_wait_for_recreation waits until the running redis instance has the
# old instance ID and a runtime identity that differs from the old one, with a
# running task. It sets VOLUME_CHECK_NEW_NODE and VOLUME_CHECK_NEW_IDENTITY. A
# running redis instance with another ID fails at once; so does the timeout.
VOLUME_CHECK_NEW_NODE=""          # node of the recreated instance, set by volume_check_wait_for_recreation
VOLUME_CHECK_NEW_IDENTITY=""      # its runtime identity, set by volume_check_wait_for_recreation
volume_check_wait_for_recreation() {
    local old_instance_id="$1" old_identity="$2" marker_node="$3" marker_file="$4"
    local deadline=$((SECONDS + VOLUME_CHECK_RECREATE_TIMEOUT)) running_id running_node running_identity
    while [[ $SECONDS -lt $deadline ]]; do
        read -r running_id running_node <<< "$(volume_check_running_instance)"
        if [[ -n "$running_id" && "$running_id" != "$old_instance_id" ]]; then
            volume_check_fail "$marker_node" "$marker_file" \
                "the instance ID changed from $old_instance_id to $running_id; a stateful $VOLUME_CHECK_SERVICE keeps its ID"
        fi
        if [[ "$running_id" == "$old_instance_id" && -n "$running_node" ]]; then
            running_identity=$(volume_check_runtime_identity "$running_node" "$running_id")
            if [[ -n "$running_identity" && "$running_identity" != "$old_identity" ]]; then
                VOLUME_CHECK_NEW_NODE="$running_node"
                VOLUME_CHECK_NEW_IDENTITY="$running_identity"
                return 0
            fi
        fi
        sleep "$VOLUME_CHECK_POLL_SECONDS"
    done
    volume_check_fail "$marker_node" "$marker_file" "$old_instance_id has no new container runtime identity" \
        "(still $old_identity) with a running task after cca restart (${VOLUME_CHECK_RECREATE_TIMEOUT}s)"
}

# run_volume_recreation_check proves that a volume's bind mount and data
# survive the recreation of the instance that mounts it: the host path from
# cca get volumes is bound into the container, a marker written in the container
# lands in it, and the recreated container (same ID, new runtime identity)
# binds the same path and reads it.
run_volume_recreation_check() {
    log "Validating that $VOLUME_CHECK_VOLUME survives recreation ($VOLUME_CHECK_ID)..."
    local old_instance_id old_node marker_name marker_value marker_file marker_node host_path
    read -r old_instance_id old_node <<< "$(volume_check_running_instance)"
    [[ -n "$old_instance_id" ]] || volume_check_fail "" "" "no running $VOLUME_CHECK_SERVICE instance"

    volume_check_assert_mount "$old_instance_id" "$old_node" "before restart" "" ""
    marker_node="$VOLUME_CHECK_MOUNT_NODE"
    host_path="$VOLUME_CHECK_MOUNT_HOST_PATH"
    marker_name="recreation-marker-$$-$RANDOM"
    marker_value="marker-$old_instance_id-$RANDOM$RANDOM"
    marker_file="$host_path/$marker_name"

    # ssh_vm gets one command string: vmherd ssh quotes each argument on its own.
    local write_command="$VOLUME_CHECK_CCA exec $old_instance_id -- sh -c"
    write_command+=" \"echo $marker_value > $VOLUME_CHECK_MOUNT_PATH/$marker_name\""
    ssh_vm "$CTRL_NODE" "$write_command" >/dev/null 2>&1 \
        || volume_check_fail "$marker_node" "$marker_file" "cca exec could not write the marker in $old_instance_id"
    [[ "$(ssh_vm "$marker_node" "sudo cat '$marker_file'" 2>/dev/null | tr -d '[:space:]')" == "$marker_value" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "the marker written in $old_instance_id is not in $marker_file on $marker_node"
    log "  marker $marker_name is in $marker_file on $marker_node"

    local old_identity
    old_identity=$(volume_check_runtime_identity "$old_node" "$old_instance_id")
    [[ -n "$old_identity" ]] \
        || volume_check_fail "$marker_node" "$marker_file" "no runtime identity (container and running task) for $old_instance_id"

    ssh_vm "$CTRL_NODE" "$VOLUME_CHECK_CCA restart $old_instance_id" >/dev/null 2>&1 \
        || volume_check_fail "$marker_node" "$marker_file" "cca restart $old_instance_id failed"
    volume_check_wait_for_recreation "$old_instance_id" "$old_identity" "$marker_node" "$marker_file"
    local new_node="$VOLUME_CHECK_NEW_NODE" new_identity="$VOLUME_CHECK_NEW_IDENTITY"
    log "  recreated: $old_instance_id on $new_node, runtime identity $old_identity -> $new_identity"

    local record_node record_path record_state record_instance bind_source marker_read
    read -r record_node record_path record_state record_instance <<< "$(volume_check_attachment "$old_instance_id")"
    bind_source=$(volume_check_bind_source "$record_node" "$old_instance_id")
    marker_read=$(ssh_vm "$CTRL_NODE" "$VOLUME_CHECK_CCA exec $old_instance_id -- cat $VOLUME_CHECK_MOUNT_PATH/$marker_name" \
        2>/dev/null | tr -d '[:space:]')
    local failure_reason
    failure_reason=$(volume_check_recreation_failure_reason "$old_instance_id" "$old_instance_id" "$old_identity" "$new_identity" \
        "$record_state" "$record_instance" "$record_node" "$new_node" "$record_path" "$bind_source" "$marker_value" "$marker_read")
    [[ -z "$failure_reason" ]] || volume_check_fail "$marker_node" "$marker_file" "after restart: $failure_reason"
    [[ "$record_path" == "$host_path" ]] \
        || volume_check_fail "$marker_node" "$marker_file" "host path changed from $host_path to $record_path ($record_node)"
    log "  after restart: $VOLUME_CHECK_VOLUME is $record_state naming $record_instance; $old_instance_id binds $bind_source at $VOLUME_CHECK_MOUNT_PATH"

    local remove_command="$VOLUME_CHECK_CCA exec $old_instance_id -- rm -f $VOLUME_CHECK_MOUNT_PATH/$marker_name"
    ssh_vm "$CTRL_NODE" "$remove_command" >/dev/null 2>&1 \
        || volume_check_fail "$marker_node" "$marker_file" "cca exec could not remove the marker in $old_instance_id"
    log "PASS ($VOLUME_CHECK_ID): $VOLUME_CHECK_VOLUME at $host_path survived the recreation of" \
        "$old_instance_id (runtime identity changed)"
}
