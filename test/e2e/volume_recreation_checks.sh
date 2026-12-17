#!/usr/bin/env bash
# Volume survives recreation (M316 8.3.2, spec persistent-volumes, scenario "On
# the deploy cluster, the bind mount and data survive recreation"). Sourced by
# cluster_test.sh when the airflow workload is deployed; uses its log, fail,
# ssh_vm, fetch_cluster_status and CTRL_NODE. The check is deploy-run:volume-survives-recreation.

VOLUME_CHECK_ID="deploy-run:volume-survives-recreation"
VOLUME_CHECK_SERVICE="redis"           # airflow's service that mounts the volume
VOLUME_CHECK_VOLUME="redisdata"        # its volume (type local, exclusive)
VOLUME_CHECK_MOUNT_PATH="/data"        # where the service mounts it
VOLUME_CHECK_CONTAINERD_NAMESPACE="ccattler"
VOLUME_CHECK_CCA="sudo /usr/local/bin/cca"
VOLUME_CHECK_RECREATE_TIMEOUT=180      # seconds for a replacement running instance and task after cca restart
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
# redis instance, or nothing. An optional argument names an instance ID to skip.
volume_check_running_instance() {
    local skipped_instance_id="${1:-}"
    fetch_cluster_status 2>/dev/null \
        | jq -r --arg service "$VOLUME_CHECK_SERVICE" --arg skipped "$skipped_instance_id" \
        '[.instances[]? | select(.service == $service and .state == "running" and .id != $skipped)]
         | first // empty | "\(.id) \(.node)"'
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

# volume_check_task_is_running succeeds when the node has the container and a
# running task of the same ID.
volume_check_task_is_running() {
    local node_name="$1" container_id
    container_id=$(volume_check_container_id "$2")
    local ctr_command="sudo ctr -n $VOLUME_CHECK_CONTAINERD_NAMESPACE"
    ssh_vm "$node_name" "$ctr_command containers list -q | grep -qx '$container_id'" >/dev/null 2>&1 \
        && ssh_vm "$node_name" "$ctr_command tasks list | grep -qE '^$container_id +[0-9]+ +RUNNING'" >/dev/null 2>&1
}

# volume_check_wait_for_replacement waits for a running redis instance other
# than the old one whose container has a running task and sets
# VOLUME_CHECK_REPLACEMENT_ID and VOLUME_CHECK_REPLACEMENT_NODE. Fails the run
# when none appears in time.
VOLUME_CHECK_REPLACEMENT_ID=""    # replacement instance, set by volume_check_wait_for_replacement
VOLUME_CHECK_REPLACEMENT_NODE=""  # its node, set by volume_check_wait_for_replacement
volume_check_wait_for_replacement() {
    local old_instance_id="$1" marker_node="$2" marker_file="$3"
    local deadline=$((SECONDS + VOLUME_CHECK_RECREATE_TIMEOUT))
    while [[ $SECONDS -lt $deadline ]]; do
        read -r VOLUME_CHECK_REPLACEMENT_ID VOLUME_CHECK_REPLACEMENT_NODE \
            <<< "$(volume_check_running_instance "$old_instance_id")"
        if [[ -n "$VOLUME_CHECK_REPLACEMENT_ID" && -n "$VOLUME_CHECK_REPLACEMENT_NODE" ]] \
            && volume_check_task_is_running "$VOLUME_CHECK_REPLACEMENT_NODE" "$VOLUME_CHECK_REPLACEMENT_ID"; then
            return 0
        fi
        sleep "$VOLUME_CHECK_POLL_SECONDS"
    done
    volume_check_fail "$marker_node" "$marker_file" "no running $VOLUME_CHECK_SERVICE instance other than" \
        "$old_instance_id with a running container after cca restart (${VOLUME_CHECK_RECREATE_TIMEOUT}s)"
}

# run_volume_recreation_check proves that a volume's bind mount and data
# survive the recreation of the instance that mounts it: the host path from
# cca get volumes is bound into the container, a marker written in the container
# lands in it, and a replacement container binds the same path and reads it.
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

    ssh_vm "$CTRL_NODE" "$VOLUME_CHECK_CCA restart $old_instance_id" >/dev/null 2>&1 \
        || volume_check_fail "$marker_node" "$marker_file" "cca restart $old_instance_id failed"
    volume_check_wait_for_replacement "$old_instance_id" "$marker_node" "$marker_file"
    local new_instance_id="$VOLUME_CHECK_REPLACEMENT_ID" new_node="$VOLUME_CHECK_REPLACEMENT_NODE"
    log "  replacement: $new_instance_id on $new_node (old $old_instance_id on $old_node)"

    volume_check_assert_mount "$new_instance_id" "$new_node" "after restart" "$marker_node" "$marker_file"
    [[ "$VOLUME_CHECK_MOUNT_HOST_PATH" == "$host_path" ]] \
        || volume_check_fail "$marker_node" "$marker_file" \
            "host path changed from $host_path to $VOLUME_CHECK_MOUNT_HOST_PATH ($VOLUME_CHECK_MOUNT_NODE)"
    local read_command="$VOLUME_CHECK_CCA exec $new_instance_id -- cat $VOLUME_CHECK_MOUNT_PATH/$marker_name"
    [[ "$(ssh_vm "$CTRL_NODE" "$read_command" 2>/dev/null | tr -d '[:space:]')" == "$marker_value" ]] \
        || volume_check_fail "$marker_node" "$marker_file" "the new container $new_instance_id on $new_node" \
            "does not read the marker back from $VOLUME_CHECK_MOUNT_PATH/$marker_name"

    local remove_command="$VOLUME_CHECK_CCA exec $new_instance_id -- rm -f $VOLUME_CHECK_MOUNT_PATH/$marker_name"
    ssh_vm "$CTRL_NODE" "$remove_command" >/dev/null 2>&1 \
        || volume_check_fail "$marker_node" "$marker_file" "cca exec could not remove the marker in $new_instance_id"
    log "PASS ($VOLUME_CHECK_ID): $VOLUME_CHECK_VOLUME at $host_path survived the recreation of" \
        "$old_instance_id as $new_instance_id"
}
