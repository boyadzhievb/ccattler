#!/usr/bin/env bash
# Containers keep their way out after a firewall flush (M376, spec node-network, "Everything flushed" and "Flushed
# while the agent is dead"). Sourced by cluster_test.sh in the node-failure group when whoami is deployed, in the
# deploy cluster only; uses its log, fail, ssh_vm, fetch_cluster_status and WORKER1_NODE. The check is
# deploy-run:egress-after-flush. The machine outside the cluster is the deploy host, at the node's default gateway.

# shellcheck source=extra_address_checks.sh
source "$(dirname "${BASH_SOURCE[0]}")/extra_address_checks.sh"

EGRESS_CHECK_ID="deploy-run:egress-after-flush"
EGRESS_CHECK_OUTSIDE_PORT=5000      # the deploy host's image registry
EGRESS_CHECK_TIMEOUT=60             # seconds after a flush, or an agent start, for the way out to be back
EGRESS_CHECK_CLEANUP_TIMEOUT=300    # seconds for the node's containers to be back after the cleanup
EGRESS_CHECK_POLL_SECONDS=3         # pause between two looks
EGRESS_CHECK_NODE=""                # the node whose firewall this check has flushed, empty without

# egress_check_same_node prints "<id> <ip>" of a running whoami instance on the node $1, from the status JSON on
# standard input; nothing without one.
egress_check_same_node() {
    jq -r --arg node "$1" \
        '[.instances[]? | select(.service == "whoami" and .state == "running" and .node == $node and (.ip // "") != "")]
            | sort_by(.id) | .[0] // empty | "\(.id) \(.ip)"'
}

# egress_check_without prints the status JSON on standard input without the instance $1.
egress_check_without() {
    jq -c --arg id "$1" '.instances = [.instances[]? | select(.id != $id)]'
}

# egress_check_flush runs on the node: it flushes every firewall rule and prints
# "plugin=<before>/<after> own=<before>/<after>", the rules that give containers a way out: the container
# plugin's for the network cca-net and the node's own (the jump to CCA_EGRESS or the table cca_egress).
egress_check_flush() {
    local plugin_before own_before
    rules() { { sudo nft list ruleset; sudo iptables -t nat -S; } 2>/dev/null; }
    plugin() { rules | grep -c 'cca-net'; }
    own() { rules | grep -cE '(-j|jump) CCA_EGRESS|^table ip cca_egress'; }
    plugin_before=$(plugin) own_before=$(own)
    sudo nft flush ruleset || return 1
    if sudo grep -qx nat /proc/net/ip_tables_names 2>/dev/null && command -v iptables-legacy >/dev/null; then
        sudo iptables-legacy -t nat -F && sudo iptables-legacy -F || return 1
    fi
    echo "plugin=$plugin_before/$(plugin) own=$own_before/$(own)"
}

# egress_check_flush_reason prints why the result $1 of a flush proves nothing, or nothing. $2 is "running" or
# "dead", the agent at the flush: a running one may have restored its own rule before the second count. Pure.
egress_check_flush_reason() {
    if [[ ! "$1" =~ ^plugin=([0-9]+)/([0-9]+)\ own=([0-9]+)/([0-9]+)$ ]]; then
        echo "not proven: the firewall was not flushed: '${1:-<no output>}'"
        return
    fi
    local plugin_before="${BASH_REMATCH[1]}" plugin_after="${BASH_REMATCH[2]}"
    local own_before="${BASH_REMATCH[3]}" own_after="${BASH_REMATCH[4]}"
    if [[ $((plugin_before + own_before)) -eq 0 ]]; then
        echo "not proven: there were no rules that give containers a way out before the flush"
    elif [[ "$2" == running && "$plugin_before" -eq 0 ]]; then
        echo "not proven: there were no rules of the container plugin before the flush"
    elif [[ "$plugin_after" -ne 0 ]]; then
        echo "not proven: the flush did not remove the plugin's rules ($plugin_after left)"
    elif [[ "$2" != running && "$own_after" -ne 0 ]]; then
        echo "not proven: the flush did not remove the node's own rule ($own_after left)"
    fi
}

# egress_check_source_reason prints why the addresses are wrong, or nothing. Arguments: the outside status code,
# the client another node saw, the one wanted, the client the same node saw, the container's address. Pure.
egress_check_source_reason() {
    local reasons=""
    [[ "$1" == "200" ]] || reasons="the machine outside is not reached (status '${1:-<none>}')"
    [[ "$2" == "$3" ]] || reasons+="${reasons:+; }another node saw '${2:-<no answer>}', want $3"
    [[ "$4" == "$5" ]] || reasons+="${reasons:+; }the same node saw '${4:-<no answer>}', want $5"
    echo "$reasons"
}

# egress_check_outside prints the status code of the machine outside, asked from the instance $2 on node $1.
egress_check_outside() {
    local gateway
    gateway=$(ssh_vm "$1" "ip -4 route show default | awk '{print \$3; exit}'") || return 0
    ssh_vm "$1" "sudo ip netns exec cca-$2 curl -s -o /dev/null -w '%{http_code}' --connect-timeout 2 --max-time 4 \
        http://$gateway:$EGRESS_CHECK_OUTSIDE_PORT/v2/" || true
}

# egress_check_wait_outside waits until the instance $2 on node $1 reaches the machine outside, at most $3 s.
egress_check_wait_outside() {
    local deadline=$((SECONDS + $3))
    until [[ "$(egress_check_outside "$1" "$2")" == "200" ]]; do
        [[ "$SECONDS" -lt "$deadline" ]] || return 1
        sleep "$EGRESS_CHECK_POLL_SECONDS"
    done
}

# egress_check_assert waits for the way out of the source and checks what each side sees of it. Arguments: what
# happened, node, source ID, source address, other node's whoami, same node's whoami, the tunnel address.
egress_check_assert() {
    local what="$1" node_name="$2" source_id="$3" source_ip="$4" remote_ip="$5" same_ip="$6" tunnel="$7"
    local outside other same reason
    egress_check_wait_outside "$node_name" "$source_id" "$EGRESS_CHECK_TIMEOUT" || true
    outside=$(egress_check_outside "$node_name" "$source_id")
    other=$(extra_address_check_client "$(extra_address_check_get "$node_name" "$source_id" "http://$remote_ip:80/")")
    same=$(extra_address_check_client "$(extra_address_check_get "$node_name" "$source_id" "http://$same_ip:80/")")
    reason=$(egress_check_source_reason "$outside" "$other" "$tunnel" "$same" "$source_ip")
    [[ -z "$reason" ]] || fail "$EGRESS_CHECK_ID FAILED: $what, container $source_id on $node_name: $reason"
    log "  $what: the machine outside is reached, another node sees $other, the same node sees $same"
}

# egress_check_flush_node flushes the firewall of node $1, whose agent is $2 ("running" or "dead"), and fails
# when that proves nothing.
egress_check_flush_node() {
    local result reason
    EGRESS_CHECK_NODE="$1"
    result=$(extra_address_check_run_on_node "$1" egress_check_flush) || result=""
    reason=$(egress_check_flush_reason "$result" "$2")
    [[ -z "$reason" ]] || fail "$EGRESS_CHECK_ID FAILED: $reason"
}

# egress_check_body flushes once with the agent running and once with it killed.
egress_check_body() {
    local node_name="$1" status_json remote_ip same_id same_ip source_id source_ip bridge tunnel
    status_json=$(fetch_cluster_status) || fail "$EGRESS_CHECK_ID FAILED: no cluster status"
    remote_ip=$(extra_address_check_remote "$node_name" <<< "$status_json")
    read -r same_id same_ip <<< "$(egress_check_same_node "$node_name" <<< "$status_json")"
    source_id=$(egress_check_without "$same_id" <<< "$status_json" | extra_address_check_local "$node_name")
    source_ip=$(jq -r --arg id "$source_id" '.instances[]? | select(.id == $id) | .ip' <<< "$status_json")
    bridge=$(ssh_vm "$node_name" "ip -4 -o addr show dev cca0") || bridge=""
    tunnel=$(extra_address_check_tunnel_address "$bridge")
    [[ -n "$remote_ip" && -n "$same_ip" && -n "$source_id" && -n "$source_ip" && -n "$tunnel" ]] \
        || fail "$EGRESS_CHECK_ID FAILED: not proven: needs a whoami instance on $node_name and elsewhere and a" \
            "second container there (got '$remote_ip', '$same_ip', '$source_id', '$source_ip', '$tunnel')"

    egress_check_assert "before any flush" "$node_name" "$source_id" "$source_ip" "$remote_ip" "$same_ip" "$tunnel"
    egress_check_flush_node "$node_name" running
    egress_check_assert "after a full flush" "$node_name" "$source_id" "$source_ip" "$remote_ip" "$same_ip" "$tunnel"

    ssh_vm "$node_name" "sudo systemctl kill -s SIGKILL cca-agent && sudo systemctl stop cca-agent" \
        || fail "$EGRESS_CHECK_ID FAILED: cannot kill the agent of $node_name"
    egress_check_flush_node "$node_name" dead
    ssh_vm "$node_name" "sudo systemctl start cca-agent" \
        || fail "$EGRESS_CHECK_ID FAILED: cannot start the agent of $node_name"
    egress_check_assert "flushed while the agent was dead" "$node_name" "$source_id" "$source_ip" "$remote_ip" \
        "$same_ip" "$tunnel"
}

# egress_check_agent_up runs on the node: true once the current agent process has said that it runs. From then
# on it handles the stop signal and its runtime lists the containers, so a stop stops the adopted ones too.
egress_check_agent_up() {
    local invocation
    systemctl is-active --quiet cca-agent || return 1
    invocation=$(systemctl show -p InvocationID --value cca-agent)
    [[ -n "$invocation" ]] || return 1
    grep -q ' running (runtime: ' <<<"$(sudo journalctl -o cat "_SYSTEMD_INVOCATION_ID=$invocation")"
}

# egress_check_start_agent starts the agent of node $1, which changes nothing when it runs, and waits until it
# is up.
egress_check_start_agent() {
    local node_name="$1" deadline=$((SECONDS + EGRESS_CHECK_CLEANUP_TIMEOUT))
    ssh_vm "$node_name" "sudo systemctl start cca-agent" \
        || fail "$EGRESS_CHECK_ID FAILED: cannot start the agent of $node_name"
    until extra_address_check_run_on_node "$node_name" egress_check_agent_up; do
        [[ "$SECONDS" -lt "$deadline" ]] || fail "$EGRESS_CHECK_ID FAILED: the agent of $node_name does not run"
        sleep "$EGRESS_CHECK_POLL_SECONDS"
    done
}

# egress_check_restore puts the flushed node back: an orderly agent restart starts its containers again, which
# gives them the plugin's rules, also the ones for host ports that CCattler does not restore. A stopped agent
# is started first: restarting it would only start it, and it would keep the containers as they are.
egress_check_restore() {
    local node_name="$1" deadline status_json
    egress_check_start_agent "$node_name"
    ssh_vm "$node_name" "sudo systemctl restart cca-agent" \
        || fail "$EGRESS_CHECK_ID FAILED: cannot restart the agent of $node_name"
    deadline=$((SECONDS + EGRESS_CHECK_CLEANUP_TIMEOUT))
    until status_json=$(fetch_cluster_status) && [[ -n "$(egress_check_same_node "$node_name" <<< "$status_json")" ]] \
        && ssh_vm "$node_name" "{ sudo nft list ruleset; sudo iptables -t nat -S; } 2>/dev/null | grep -q cca-net"; do
        [[ "$SECONDS" -lt "$deadline" ]] \
            || fail "$EGRESS_CHECK_ID FAILED: the containers of $node_name are not back after the check"
        sleep "$EGRESS_CHECK_POLL_SECONDS"
    done
    EGRESS_CHECK_NODE=""
}

# egress_after_flush_cleanup_on_exit restores the node of an interrupted check; cluster_test.sh's exit handler
# calls it.
egress_after_flush_cleanup_on_exit() {
    [[ -z "$EGRESS_CHECK_NODE" ]] || egress_check_restore "$EGRESS_CHECK_NODE"
}

# run_egress_after_flush_check runs the body in a subshell and restores the node on every way out of it.
run_egress_after_flush_check() {
    log "Validating that containers keep their way out after a firewall flush ($EGRESS_CHECK_ID)..."
    local node_name="$WORKER1_NODE" body_status=0
    EGRESS_CHECK_NODE="$node_name"
    ( egress_check_body "$node_name" ) || body_status=$?
    egress_check_restore "$node_name"
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($EGRESS_CHECK_ID): containers on $node_name keep their way out after a flush"
}
