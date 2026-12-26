#!/usr/bin/env bash
# Container networks after an agent crash (M360). Sourced by cluster_test.sh after exclusive_volume_checks.sh when the
# airflow workload is deployed; uses its log, fail, ssh_vm and fetch_cluster_status, and exclusive_check_container.
#
#   deploy-run:same-id-after-agent-crash  the agent of one node is killed, then the process of a stateless and of a
#       stateful container: both run again under their ID and with their IP address, the node's network namespaces are
#       exactly those of its containers, and every address is a container's or an instance's that is placed there. The
#       namespaces cluster_test.sh deletes between runs are not deleted within one. Both also have their MAC address
#       again (M367) and answer, soon after they run, a connect from their node and from another container there.

NETWORK_CRASH_CHECK_ID="deploy-run:same-id-after-agent-crash"
NETWORK_CRASH_STATEFUL_SERVICES="metadata-db redis"                      # stateful services to choose from
NETWORK_CRASH_STATELESS_SERVICES="whoami webserver scheduler worker"     # stateless services to choose from
NETWORK_CRASH_TIMEOUT=300                                                # seconds until both run and the node is tidy
NETWORK_CRASH_POLL=5                                                     # seconds between two looks
NETWORK_CRASH_ANSWER_LIMIT=10                                            # seconds a restarted container may take to answer
NETWORK_CRASH_PROBE_PORT=1                                               # a port nobody listens on

# network_crash_targets reads /api/status (stdin) and prints "<node> <stateful service> <id> <stateless service> <id>" for
# the first node that runs one of each, or nothing. Arguments: stateful services, stateless services.
network_crash_targets() {
    jq -r --arg stateful "$1" --arg stateless "$2" '
        [.instances[]? | select(.state == "running")] as $running
        | [($stateful | split(" "))[] as $first | $running[] | select(.service == $first) | . as $one
           | ($stateless | split(" "))[] as $second | $running[] | select(.service == $second and .node == $one.node)
           | "\($one.node) \($one.service) \($one.id) \(.service) \(.id)"] | first // empty'
}

# network_inventory_verdict reads "namespace <id>", "address <id> <IP>", "container <id>" and "placed <id>" lines (stdin)
# and fails, naming the difference, unless every container has exactly one namespace and one address, and the only other
# address is at most one of each placed instance without a container. A reservation whose content a power cut destroyed
# ("address unreadable <IP>") has no provable owner and is kept by design: it is named, not failed.
network_inventory_verdict() {
    local lines containers kind difference status=0
    lines=$(cat)
    containers=$(awk '$1 == "container" { print $2 }' <<< "$lines" | sort)
    grep '^address unreadable' <<< "$lines" >&2
    lines=$(grep -v '^address unreadable' <<< "$lines")
    lines=$(awk 'NR == FNR { if ($1 == "container") running[$2] = 1; if ($1 == "placed") placed[$2] = 1; next }
        $1 == "address" && placed[$2] && !running[$2] && !waiting[$2]++ { next } { print }' \
        <(echo "$lines") <(echo "$lines"))
    [[ -n "$containers" ]] || { echo "no container with a network was read"; return 1; }
    for kind in namespace address; do
        difference=$(diff <(echo "$containers") <(awk -v kind="$kind" '$1 == kind { print $2 }' <<< "$lines" | sort))
        [[ -z "$difference" ]] && continue
        local plural="${kind}s"; [[ "$kind" == address ]] && plural=addresses
        echo "containers (<) and $plural (>) differ: $(grep '^[<>]' <<< "$difference" | tr '\n' ' ')"
        status=1
    done
    return $status
}

# network_crash_address prints the addresses the inventory (stdin) shows for the instance, sorted, in one line.
network_crash_address() {
    awk -v id="$1" '$1 == "address" && $2 == id { print $3 }' | sort | paste -sd ' ' -
}

# network_crash_mac prints the MAC address in "ip -o link show" output (stdin), nothing without one.
network_crash_mac() {
    sed -n 's|.*link/ether \([0-9a-f:]\{17\}\) .*|\1|p'
}

# network_crash_hardware_address prints the MAC of the instance's container. Arguments: node, id.
network_crash_hardware_address() {
    ssh_vm "$1" "sudo ip -n cca-$2 -o link show eth0" | network_crash_mac
}

# network_crash_answered succeeds when a connect's output (stdin), ending in "exit <status>", shows an answer:
# connected, or refused by the other kernel. A timeout or "no route" is none.
network_crash_answered() {
    local output
    output=$(tr -d '\r')
    [[ "$output" == *"Connection refused"* || "${output##*$'\n'}" == "exit 0" ]]
}

# network_crash_answers waits at most NETWORK_CRASH_ANSWER_LIMIT seconds until the address answers. Arguments:
# node, the instance whose container connects ("" for the node itself), address.
network_crash_answers() {
    local node_name="$1" from="$2" address="$3" enter="" deadline=$((SECONDS + NETWORK_CRASH_ANSWER_LIMIT))
    [[ -z "$from" ]] || enter="ip netns exec cca-$from "
    while true; do
        ssh_vm "$node_name" "sudo ${enter}env LC_ALL=C timeout 1 bash -c 'exec 3<>/dev/tcp/$address/$NETWORK_CRASH_PROBE_PORT' 2>&1; echo exit \$?" \
            | network_crash_answered && return 0
        [[ $SECONDS -lt $deadline ]] || return 1
        sleep 1
    done
}

# network_crash_observer prints a container of the inventory (stdin) that is neither of the two instances.
network_crash_observer() {
    awk -v first="$1" -v second="$2" '$1 == "container" && $2 != first && $2 != second { print $2; exit }'
}

# network_crash_require_answers fails unless the address answers the node and the observer. Arguments: node,
# observer, id, address.
network_crash_require_answers() {
    local node_name="$1" observer="$2" instance_id="$3" address="$4"
    network_crash_answers "$node_name" "" "$address" \
        || fail "$NETWORK_CRASH_CHECK_ID FAILED: $instance_id at $address does not answer $node_name" \
            "within ${NETWORK_CRASH_ANSWER_LIMIT}s"
    network_crash_answers "$node_name" "$observer" "$address" \
        || fail "$NETWORK_CRASH_CHECK_ID FAILED: $instance_id at $address does not answer the container of $observer" \
            "within ${NETWORK_CRASH_ANSWER_LIMIT}s"
}

# network_crash_inventory prints the node's network namespaces, address holders, containers and placed instances.
network_crash_inventory() {
    local node_name="$1" held containers placed
    # shellcheck disable=SC2016 # expanded on the node
    held=$(ssh_vm "$node_name" 'sudo sh -c '\''
        for file in /var/run/netns/cca-*; do [ -e "$file" ] && echo "namespace ${file##*/cca-}"; done
        for file in /var/lib/cni/networks/cca-net/[0-9]*; do [ -e "$file" ] || continue
            holder=$(head -n 1 "$file" | tr -d "\\000\\r"); echo "address ${holder:-unreadable} ${file##*/}"; done
        true'\''' | tr -d '\r') || return 1
    # shellcheck disable=SC2016 # expanded on the node
    containers=$(ssh_vm "$node_name" 'for name in $(sudo ctr -n ccattler containers ls -q); do
        sudo ctr -n ccattler containers info "$name"; done') || return 1
    placed=$(fetch_cluster_status | jq -r --arg node "$node_name" '.instances[]? | select(.node == $node) | "placed \(.id)"') \
        || return 1
    echo "$held"
    echo "$placed"
    jq -r '.Spec.linux.namespaces[]? | select(.type == "network") | .path // empty' <<< "$containers" \
        | sed -n 's|^.*/cca-|container |p'
}

# network_crash_ids prints the service's instance IDs, sorted, in one line.
network_crash_ids() {
    fetch_cluster_status | jq -r --arg service "$1" '[.instances[]? | select(.service == $service) | .id] | sort | join(" ")'
}

# network_crash_replaced succeeds when the instance is recorded running in a running container other than the given one.
# Arguments: service, id, node, old container.
network_crash_replaced() {
    local state container
    state=$(fetch_cluster_status | jq -r --arg id "$2" '.instances[]? | select(.id == $id) | .state') || return 1
    container=$(exclusive_check_container "$1" "$2" "$3")
    [[ "$state" == running && "$container" == *RUNNING* && "$container" != "$4" ]]
}

# run_same_id_after_agent_crash_check is the check NETWORK_CRASH_CHECK_ID described above.
run_same_id_after_agent_crash_check() {
    local node_name stateful stateful_id stateless stateless_id stateful_ids stateless_ids stateful_old stateless_old
    read -r node_name stateful stateful_id stateless stateless_id <<< "$(fetch_cluster_status \
        | network_crash_targets "$NETWORK_CRASH_STATEFUL_SERVICES" "$NETWORK_CRASH_STATELESS_SERVICES")"
    [[ -n "$stateless_id" ]] \
        || fail "$NETWORK_CRASH_CHECK_ID: no node runs both a stateful and a stateless instance"
    log "$NETWORK_CRASH_CHECK_ID: on $node_name, killing the agent, then $stateful $stateful_id and $stateless $stateless_id"
    stateful_ids=$(network_crash_ids "$stateful"); stateless_ids=$(network_crash_ids "$stateless")
    stateful_old=$(exclusive_check_container "$stateful" "$stateful_id" "$node_name")
    stateless_old=$(exclusive_check_container "$stateless" "$stateless_id" "$node_name")
    local inventory stateful_address stateless_address
    inventory=$(network_crash_inventory "$node_name") || fail "$NETWORK_CRASH_CHECK_ID: cannot read the networks of $node_name"
    stateful_address=$(network_crash_address "$stateful_id" <<< "$inventory")
    stateless_address=$(network_crash_address "$stateless_id" <<< "$inventory")
    [[ -n "$stateful_address" && -n "$stateless_address" ]] \
        || fail "$NETWORK_CRASH_CHECK_ID: $node_name shows no address of $stateful_id or $stateless_id"
    local observer stateful_mac stateless_mac
    observer=$(network_crash_observer "$stateful_id" "$stateless_id" <<< "$inventory")
    [[ -n "$observer" ]] || fail "$NETWORK_CRASH_CHECK_ID: $node_name has no third container to connect from"
    stateful_mac=$(network_crash_hardware_address "$node_name" "$stateful_id")
    stateless_mac=$(network_crash_hardware_address "$node_name" "$stateless_id")
    [[ -n "$stateful_mac" && -n "$stateless_mac" ]] \
        || fail "$NETWORK_CRASH_CHECK_ID: cannot read the MAC addresses of $stateful_id and $stateless_id"
    # Before the kill, so that the node and the observer know the MAC addresses of now.
    network_crash_require_answers "$node_name" "$observer" "$stateful_id" "$stateful_address"
    network_crash_require_answers "$node_name" "$observer" "$stateless_id" "$stateless_address"

    ssh_vm "$node_name" "sudo systemctl kill -s SIGKILL cca-agent && sudo systemctl stop cca-agent" \
        || fail "$NETWORK_CRASH_CHECK_ID: cannot kill the agent on $node_name"
    ssh_vm "$node_name" "sudo ctr -n ccattler tasks kill -s SIGKILL $stateful-$stateful_id &&
        sudo ctr -n ccattler tasks kill -s SIGKILL $stateless-$stateless_id" \
        || fail "$NETWORK_CRASH_CHECK_ID: cannot kill the two containers' processes"
    ssh_vm "$node_name" "sudo systemctl start cca-agent" \
        || fail "$NETWORK_CRASH_CHECK_ID: cannot start the agent on $node_name again"

    local deadline=$((SECONDS + NETWORK_CRASH_TIMEOUT)) verdict="not read"
    while [[ $SECONDS -lt $deadline ]]; do
        sleep "$NETWORK_CRASH_POLL"
        network_crash_replaced "$stateful" "$stateful_id" "$node_name" "$stateful_old" || continue
        network_crash_replaced "$stateless" "$stateless_id" "$node_name" "$stateless_old" || continue
        inventory=$(network_crash_inventory "$node_name") || continue
        verdict=$(network_inventory_verdict <<< "$inventory") || continue
        [[ "$(network_crash_ids "$stateful")" == "$stateful_ids" && "$(network_crash_ids "$stateless")" == "$stateless_ids" ]] \
            || fail "$NETWORK_CRASH_CHECK_ID FAILED: the instance IDs of $stateful or $stateless changed"
        [[ "$(network_crash_address "$stateful_id" <<< "$inventory")" == "$stateful_address" \
            && "$(network_crash_address "$stateless_id" <<< "$inventory")" == "$stateless_address" ]] \
            || fail "$NETWORK_CRASH_CHECK_ID FAILED: the address of $stateful_id or $stateless_id changed"
        network_crash_require_answers "$node_name" "$observer" "$stateful_id" "$stateful_address"
        network_crash_require_answers "$node_name" "$observer" "$stateless_id" "$stateless_address"
        [[ "$(network_crash_hardware_address "$node_name" "$stateful_id")" == "$stateful_mac" \
            && "$(network_crash_hardware_address "$node_name" "$stateless_id")" == "$stateless_mac" ]] \
            || fail "$NETWORK_CRASH_CHECK_ID FAILED: the MAC address of $stateful_id or $stateless_id changed"
        log "PASS ($NETWORK_CRASH_CHECK_ID): both run again and answer under their ID, address and MAC; $node_name has only the networks of its containers and instances"
        return 0
    done
    ssh_vm "$CTRL_NODE" "sudo /usr/local/bin/cca describe node $node_name" >&2 || true
    fail "$NETWORK_CRASH_CHECK_ID FAILED: after ${NETWORK_CRASH_TIMEOUT}s $stateful $stateful_id or $stateless $stateless_id" \
        "does not run again, or the node is not tidy ($verdict)"
}
