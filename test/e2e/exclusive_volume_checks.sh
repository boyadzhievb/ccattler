#!/usr/bin/env bash
# Exclusive volumes and clean database shutdown on real machines (M358). Sourced by cluster_test.sh when the airflow
# workload is deployed; uses its log, fail, ssh_vm, scp_to_vm, VM_NAMES, CTRL_NODE, WORKLOADS_DIR and LOCAL_REGISTRY.
#
#   deploy-run:exclusive-volume-no-overlap  no two containers ever ran with the same exclusive volume mounted, during the
#       whole test: read from containerd on every node (exclusive_volume_watch.py), never from CCattler's records.
#   deploy-run:database-clean-shutdown      after each replacement PostgreSQL itself says, in the log of its next start,
#       that it had been shut down, and not that it was interrupted and had to recover.
#
# Both are proven able to fail in the same run: two containers are started together on one directory, and the throwaway
# database is killed once. A run in which these are not noticed fails too.

EXCLUSIVE_OVERLAP_CHECK_ID="deploy-run:exclusive-volume-no-overlap"
DATABASE_SHUTDOWN_CHECK_ID="deploy-run:database-clean-shutdown"
EXCLUSIVE_CHECK_CCA="${EXCLUSIVE_CHECK_CCA:-sudo /usr/local/bin/cca}"  # how cca is called on the control node
EXCLUSIVE_CHECK_SERVICE="exclusive-check"                 # the throwaway database's service
EXCLUSIVE_CHECK_VOLUME="exclusive-check-data"             # its volume
EXCLUSIVE_CHECK_DATABASE="metadata-db"                    # airflow's database, which has connected clients
EXCLUSIVE_CHECK_STEP_TIMEOUT=300                          # seconds for one replacement
EXCLUSIVE_CHECK_ROLLBACK_TIMEOUT=600                      # seconds until a broken image is rolled back and the old one runs
EXCLUSIVE_CHECK_LEAST_RUNS=6                              # runs on the check volume that the steps below make at least
EXCLUSIVE_WATCH_UNIT="cca-volume-watch"                   # systemd unit of the watcher on each node
EXCLUSIVE_WATCH_FILE="/run/cca-volume-watch.jsonl"        # its records on the node
EXCLUSIVE_WATCH_LIFETIME=4h                               # after which a forgotten watcher ends by itself
EXCLUSIVE_CONTROL_DIRECTORY="/run/cca-volume-watch-control"  # directory that two containers mount together on purpose
EXCLUSIVE_CONTROL_NAMESPACE="cca-volume-check"            # containerd namespace of these two, not CCattler's

# exclusive_watch_select_nodes sets EXCLUSIVE_WATCH_NODES to the nodes on which cca-agent is installed, running or not:
# only they run instances, and the LAN cluster's control node has no agent.
EXCLUSIVE_WATCH_NODES=()   # nodes that are watched
exclusive_watch_select_nodes() {
    local node_name unit_file
    EXCLUSIVE_WATCH_NODES=()
    for node_name in "${VM_NAMES[@]}"; do
        unit_file=$(ssh_vm "$node_name" "test -e /etc/systemd/system/cca-agent.service && echo present || echo absent") \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot ask $node_name whether it has an agent"
        [[ "$unit_file" == present ]] && EXCLUSIVE_WATCH_NODES+=("$node_name")
    done
    [[ ${#EXCLUSIVE_WATCH_NODES[@]} -gt 0 ]] || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: no node has an agent"
}

# exclusive_watch_start starts the watcher on every node with an agent, with an empty record.
exclusive_watch_start() {
    local node_name
    for node_name in "${EXCLUSIVE_WATCH_NODES[@]}"; do
        scp_to_vm "$node_name" "$SCRIPT_DIR/exclusive_volume_watch.py" /tmp/exclusive_volume_watch.py \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot copy the watcher to $node_name"
        ssh_vm "$node_name" "sudo systemctl stop $EXCLUSIVE_WATCH_UNIT 2>/dev/null; sudo rm -f $EXCLUSIVE_WATCH_FILE;
            sudo systemd-run -q --collect --unit $EXCLUSIVE_WATCH_UNIT --property RuntimeMaxSec=$EXCLUSIVE_WATCH_LIFETIME \
                python3 /tmp/exclusive_volume_watch.py watch $EXCLUSIVE_WATCH_FILE" \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot start the watcher on $node_name"
    done
    log "$EXCLUSIVE_OVERLAP_CHECK_ID: watching containerd on ${EXCLUSIVE_WATCH_NODES[*]}"
}

# exclusive_check_same_program fails unless every node's running agent and the control node's server are the program that
# this test installed, so that the checks cannot pass on an earlier build.
exclusive_check_same_program() {
    local expected node_name unit running
    expected=$(sha256sum "$1" | cut -d' ' -f1)
    while read -r unit node_name; do
        running=$(ssh_vm "$node_name" "sudo sha256sum /proc/\$(systemctl show -p MainPID --value $unit)/exe" | cut -d' ' -f1) || running=""
        [[ "$running" == "$expected" ]] \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: $unit on $node_name runs program ${running:-<none>}, this test built $expected"
    done < <(printf 'cca-agent %s\n' "${EXCLUSIVE_WATCH_NODES[@]}"; echo "cca-server $CTRL_NODE")
    log "  every agent and the server run the program under test (sha256 ${expected:0:12})"
}

# exclusive_check_start_control runs two containers on one directory at the same time, outside CCattler, which the
# watcher must report; without this a watcher that sees nothing would look like a pass.
exclusive_check_start_control() {
    local image="$LOCAL_REGISTRY/whoami:latest" ctr="sudo ctr -n $EXCLUSIVE_CONTROL_NAMESPACE" name
    local node_name="${EXCLUSIVE_WATCH_NODES[0]}"
    ssh_vm "$node_name" "sudo mkdir -p $EXCLUSIVE_CONTROL_DIRECTORY && $ctr images pull --plain-http $image >/dev/null" \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot pull the control containers' image"
    for name in control-1 control-2; do
        ssh_vm "$node_name" "$ctr tasks kill -s SIGKILL $name >/dev/null 2>&1; sleep 1; $ctr containers delete $name >/dev/null 2>&1
            $ctr run -d --mount type=bind,src=$EXCLUSIVE_CONTROL_DIRECTORY,dst=/control,options=rbind:ro $image $name" \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot start $name"
    done
    sleep 2
    for name in control-1 control-2; do
        ssh_vm "$node_name" "$ctr tasks kill -s SIGKILL $name; sleep 1; $ctr containers delete $name" \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot remove $name"
    done
}

# exclusive_check_instance prints "<instance id> <node>" of the service's running instance, or nothing.
exclusive_check_instance() {
    fetch_cluster_status 2>/dev/null | jq -r --arg service "$1" \
        '[.instances[]? | select(.service == $service and .state == "running")] | first // empty | "\(.id) \(.node)"'
}

# exclusive_check_container prints "<CreatedAt> <task state>" of an instance's container, which changes with every new one.
exclusive_check_container() {
    local service="$1" instance_id="$2" node_name="$3"
    ssh_vm "$node_name" "sudo ctr -n ccattler containers info $service-$instance_id | grep -m1 CreatedAt | tr -d ' ,';
        sudo ctr -n ccattler tasks ls | awk '\$1 == \"$service-$instance_id\" { print \$3 }'" 2>/dev/null | tr '\n' ' '
}

# database_start_verdict reads the log of one PostgreSQL start (stdin) and prints what the database found on its disk:
# "clean", "unclean", or "unknown" when it does not say so or is not ready yet. The last finding before the last "ready"
# counts. The image's first start initialises the directory with a temporary server that says "ready" too: nothing it says
# counts, because until the initialisation is complete the container ignores the stop signal.
database_start_verdict() {
    awk '/files belonging to this database system will be owned by/ { initialising = 1 }
         /PostgreSQL init process complete/ { initialising = 0; ready = 0; found = verdict = "" }
         /database system was shut down at/ { found = "clean" }
         /database system was interrupted|not properly shut down|automatic recovery in progress/ { found = "unclean" }
         /ready to accept connections/ { ready = 1; verdict = found }
         END { print (ready && verdict && !initialising) ? verdict : "unknown" }'
}

# database_check_wait_start waits until the service runs in a container that differs from the given one and its database is
# ready. It sets DATABASE_CHECK_CONTAINER, _INSTANCE, _NODE and _VERDICT. Arguments: service, old container, seconds, image
# that must run (optional).
DATABASE_CHECK_CONTAINER=""   # "<id> <CreatedAt> <task state>" of the container found last
DATABASE_CHECK_INSTANCE=""    # its instance ID
DATABASE_CHECK_NODE=""        # its node
DATABASE_CHECK_VERDICT=""     # what the database found at that start (database_start_verdict)
database_check_wait_start() {
    local service="$1" old_container="$2" deadline=$((SECONDS + $3)) instance_id node_name container log_file
    while [[ $SECONDS -lt $deadline ]]; do
        read -r instance_id node_name <<< "$(exclusive_check_instance "$service")"
        if [[ -n "$instance_id" && -n "$node_name" ]]; then
            container="$instance_id $(exclusive_check_container "$service" "$instance_id" "$node_name")"
            log_file="/var/lib/ccattler/logs/$instance_id/$instance_id-json.log"
            DATABASE_CHECK_VERDICT=$(ssh_vm "$node_name" "sudo cat $log_file" 2>/dev/null | database_start_verdict)
            if [[ "$container" == *RUNNING* && "$container" != "$old_container" && "$DATABASE_CHECK_VERDICT" != "unknown" ]]; then
                DATABASE_CHECK_CONTAINER="$container" DATABASE_CHECK_INSTANCE="$instance_id" DATABASE_CHECK_NODE="$node_name"
                return 0
            fi
        fi
        sleep 3
    done
    ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA describe service $service" >&2 || true
    return 1
}

# database_check_expect waits for the next start of the service's database and fails unless its own finding is the wanted
# one. Arguments: service, what was done, wanted verdict, seconds.
database_check_expect() {
    local service="$1" done_step="$2" wanted="$3" seconds="$4"
    database_check_wait_start "$service" "$DATABASE_CHECK_CONTAINER" "$seconds" \
        || fail "$DATABASE_SHUTDOWN_CHECK_ID: $service has no new container with a started database ${seconds}s after $done_step"
    [[ "$DATABASE_CHECK_VERDICT" == "$wanted" ]] \
        || fail "$DATABASE_SHUTDOWN_CHECK_ID FAILED: after $done_step the database of $service says its last shutdown was" \
            "$DATABASE_CHECK_VERDICT, expected $wanted"
    log "  $done_step: $service runs as $DATABASE_CHECK_INSTANCE on $DATABASE_CHECK_NODE; the database found its last shutdown $wanted"
}

# exclusive_check_apply applies the throwaway database with the given image.
exclusive_check_apply() {
    ssh_vm "$CTRL_NODE" "printf 'checkImage: %s\n' '$1' > /tmp/exclusive-check.ccv
        $EXCLUSIVE_CHECK_CCA apply --values /tmp/exclusive-check.ccv /tmp/exclusive-volume-check.cca >/dev/null" \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot apply the throwaway database with image $1"
}

# exclusive_check_wait_rollout waits until the throwaway database's rollout has ended in the wanted state (as cca describe
# shows it), so that the next step does not begin in the middle of it. Arguments: state, seconds.
exclusive_check_wait_rollout() {
    local deadline=$((SECONDS + $2)) rollout=""
    while [[ $SECONDS -lt $deadline ]]; do
        rollout=$(ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA describe service $EXCLUSIVE_CHECK_SERVICE" 2>/dev/null \
            | sed -n '/^Rollout/,/^$/p') || rollout=""
        [[ "$(awk '$1 == "State:" { print $2 }' <<< "$rollout")" == "$1" ]] && return 0
        sleep 3
    done
    fail "$EXCLUSIVE_OVERLAP_CHECK_ID: the rollout did not become $1 within $2 s: $rollout"
}

# run_exclusive_volume_steps replaces a database that has an exclusive volume in every way a user can cause on a healthy
# cluster: restart, rollout, broken image with its rollback, killed process; then airflow's own database, with its clients.
run_exclusive_volume_steps() {
    log "Replacing databases with exclusive volumes ($EXCLUSIVE_OVERLAP_CHECK_ID, $DATABASE_SHUTDOWN_CHECK_ID)..."
    local image="$LOCAL_REGISTRY/postgres:16" same_image digest instance_id node_name
    digest=$(ssh_vm "$CTRL_NODE" "curl -sfI -H 'Accept: application/vnd.docker.distribution.manifest.v2+json' \
        -H 'Accept: application/vnd.oci.image.manifest.v1+json' -H 'Accept: application/vnd.oci.image.index.v1+json' \
        http://$LOCAL_REGISTRY/v2/postgres/manifests/16" | tr -d '\r' | awk 'tolower($1) == "docker-content-digest:" { print $2 }') || digest=""
    [[ "$digest" == sha256:* ]] || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: the registry names no digest for $image"
    same_image="$LOCAL_REGISTRY/postgres@$digest"

    exclusive_check_start_control
    scp_to_vm "$CTRL_NODE" "$WORKLOADS_DIR/exclusive-volume-check.cca" /tmp/exclusive-volume-check.cca \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot copy the throwaway database's configuration"
    DATABASE_CHECK_CONTAINER=""
    exclusive_check_apply "$image"
    database_check_expect "$EXCLUSIVE_CHECK_SERVICE" "the first start" clean "$EXCLUSIVE_CHECK_STEP_TIMEOUT"

    ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA restart $DATABASE_CHECK_INSTANCE" >/dev/null \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cca restart $DATABASE_CHECK_INSTANCE failed"
    database_check_expect "$EXCLUSIVE_CHECK_SERVICE" "a restart" clean "$EXCLUSIVE_CHECK_STEP_TIMEOUT"

    exclusive_check_apply "$same_image"
    database_check_expect "$EXCLUSIVE_CHECK_SERVICE" "a rollout" clean "$EXCLUSIVE_CHECK_STEP_TIMEOUT"
    exclusive_check_wait_rollout complete "$EXCLUSIVE_CHECK_STEP_TIMEOUT"

    # whoami runs with the volume mounted but does not answer on the database's port: it never becomes ready, so the
    # rollout is rolled back and the volume passes from one image to the other and back.
    exclusive_check_apply "$LOCAL_REGISTRY/whoami:latest"
    exclusive_check_wait_rollout rolled-back "$EXCLUSIVE_CHECK_ROLLBACK_TIMEOUT"
    database_check_expect "$EXCLUSIVE_CHECK_SERVICE" "a broken image and its rollback" clean "$EXCLUSIVE_CHECK_ROLLBACK_TIMEOUT"

    ssh_vm "$DATABASE_CHECK_NODE" \
        "sudo ctr -n ccattler tasks kill -s SIGKILL $EXCLUSIVE_CHECK_SERVICE-$DATABASE_CHECK_INSTANCE" \
        || fail "$DATABASE_SHUTDOWN_CHECK_ID: cannot kill the throwaway database"
    database_check_expect "$EXCLUSIVE_CHECK_SERVICE" "a kill on purpose" unclean "$EXCLUSIVE_CHECK_STEP_TIMEOUT"

    read -r instance_id node_name <<< "$(exclusive_check_instance "$EXCLUSIVE_CHECK_DATABASE")"
    [[ -n "$instance_id" ]] || fail "$DATABASE_SHUTDOWN_CHECK_ID: no running $EXCLUSIVE_CHECK_DATABASE instance"
    DATABASE_CHECK_CONTAINER="$instance_id $(exclusive_check_container "$EXCLUSIVE_CHECK_DATABASE" "$instance_id" "$node_name")"
    ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA restart $instance_id" >/dev/null \
        || fail "$DATABASE_SHUTDOWN_CHECK_ID: cca restart $instance_id failed"
    database_check_expect "$EXCLUSIVE_CHECK_DATABASE" "a restart with connected clients" clean "$EXCLUSIVE_CHECK_STEP_TIMEOUT"
    log "PASS ($DATABASE_SHUTDOWN_CHECK_ID): every planned replacement was a clean shutdown for the database; the kill was noticed"
}

# exclusive_watch_judge stops the watchers, fetches their records and fails unless they are complete, contain the runs the
# steps made and the overlap made on purpose, and show no other overlap on any exclusive volume. Argument: result directory.
exclusive_watch_judge() {
    local directory="$1" node_name volumes until_facts="{}" verdict
    volumes=$(ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA get volumes -o json" \
        | jq -c '[.[] | select(.access == "exclusive" and .mount_path != null)] | map({(.name): .mount_path}) | add // {}') \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot read the exclusive volumes"
    local check_path; check_path=$(jq -r --arg name "$EXCLUSIVE_CHECK_VOLUME" '.[$name] // empty' <<< "$volumes")
    [[ -n "$check_path" ]] || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: $EXCLUSIVE_CHECK_VOLUME is not listed as an exclusive volume"
    for node_name in "${EXCLUSIVE_WATCH_NODES[@]}"; do
        until_facts=$(jq -c --arg node "$node_name" --argjson now "$(ssh_vm "$node_name" "date +%s")" '.[$node] = $now' <<< "$until_facts")
        ssh_vm "$node_name" "sudo systemctl is-active -q $EXCLUSIVE_WATCH_UNIT && sudo cat $EXCLUSIVE_WATCH_FILE" > "$directory/$node_name" \
            || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: the watcher on $node_name no longer runs"
        ssh_vm "$node_name" "sudo systemctl stop $EXCLUSIVE_WATCH_UNIT" || true
    done
    jq -n --argjson volumes "$volumes" --argjson until "$until_facts" --arg control "$EXCLUSIVE_CONTROL_DIRECTORY" \
        --arg path "$check_path" --argjson least "$EXCLUSIVE_CHECK_LEAST_RUNS" \
        '{volumes: $volumes, control: $control, runs: {($path): $least}, until: $until}' > "$directory/spec.json"
    if verdict=$(cd "$directory" && python3 "$SCRIPT_DIR/exclusive_volume_watch.py" judge spec.json "${EXCLUSIVE_WATCH_NODES[@]}"); then
        log "$verdict"
        log "PASS ($EXCLUSIVE_OVERLAP_CHECK_ID): no exclusive volume had two running containers; the overlap made on purpose was seen"
    else
        log "$verdict"
        fail "$EXCLUSIVE_OVERLAP_CHECK_ID FAILED: see OVERLAP, INCOMPLETE and BLIND above; records in $directory"
    fi
}

# exclusive_check_remove takes the throwaway database out of the final status check; its volume stays, unused.
exclusive_check_remove() {
    ssh_vm "$CTRL_NODE" "$EXCLUSIVE_CHECK_CCA scale $EXCLUSIVE_CHECK_SERVICE 0" >/dev/null \
        || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: cannot scale the throwaway database to 0"
    local deadline=$((SECONDS + EXCLUSIVE_CHECK_STEP_TIMEOUT))
    until [[ "$(fetch_cluster_status | jq --arg service "$EXCLUSIVE_CHECK_SERVICE" '[.instances[]? | select(.service == $service)] | length')" == 0 ]]; do
        [[ $SECONDS -lt $deadline ]] || fail "$EXCLUSIVE_OVERLAP_CHECK_ID: the throwaway database still has instances after scale to 0"
        sleep 3
    done
}
