#!/usr/bin/env bash
# Stateful instances across an unreachable node (M356). Sourced by cluster_test.sh for the node-failure test; uses its
# log, fail and fetch_cluster_status.
#
#   deploy-run:stateful-identity-after-node-loss  while the agent of one node is stopped, its stateful instances keep
#       their ID and node, are shown failed with a reason that names that node, and no other stateful instance appears;
#       with the agent back, the same IDs run on the same nodes.

STATEFUL_IDENTITY_CHECK_ID="deploy-run:stateful-identity-after-node-loss"
STATEFUL_IDENTITY_SERVICES="metadata-db redis"   # stateful services of the testbed workloads
STATEFUL_IDENTITY_TIMEOUT=180                    # seconds until the instances are as expected
STATEFUL_IDENTITY_POLL=5                         # seconds between two looks
STATEFUL_IDENTITY_BEFORE=""                      # "<id> <node>" lines read before the agent is stopped

# stateful_identity_snapshot reads /api/status (stdin) and prints "<id> <node>" of every stateful instance that is not
# stopped, sorted. Argument: stateful services.
stateful_identity_snapshot() {
    jq -r --arg services "$1" '($services | split(" ")) as $names
        | .instances[]? | select(.state != "stopped" and (.service | IN($names[]))) | "\(.id) \(.node)"' | sort
}

# stateful_identity_down_verdict reads /api/status (stdin) while a node's agent is stopped and fails, naming the
# difference, unless the IDs and nodes are unchanged and every instance of that node is shown as waiting for it.
# Arguments: stateful services, snapshot from before, the node.
stateful_identity_down_verdict() {
    local status now wrong
    status=$(cat)
    now=$(stateful_identity_snapshot "$1" <<< "$status")
    [[ "$now" == "$2" ]] || { echo "instances were '${2//$'\n'/, }', are '${now//$'\n'/, }'"; return 1; }
    wrong=$(jq -r --arg services "$1" --arg node "$3" '($services | split(" ")) as $names
        | .instances[]? | select(.node == $node and .state != "stopped" and (.service | IN($names[])))
        | select(.state != "failed" or ((.status_reason // "") | contains("waiting for node " + $node + ",") | not))
        | "\(.id) is \(.state): \(.status_reason // "no reason")"' <<< "$status")
    [[ -z "$wrong" ]] || { echo "${wrong//$'\n'/, }"; return 1; }
}

# stateful_identity_back_verdict reads /api/status (stdin) after the agent is back and fails, naming the difference,
# unless the IDs and nodes are those from before and all of them run. Arguments: stateful services, snapshot from before.
stateful_identity_back_verdict() {
    local status now stopped
    status=$(cat)
    now=$(stateful_identity_snapshot "$1" <<< "$status")
    [[ "$now" == "$2" ]] || { echo "instances were '${2//$'\n'/, }', are '${now//$'\n'/, }'"; return 1; }
    stopped=$(jq -r --arg services "$1" '($services | split(" ")) as $names
        | .instances[]? | select(.state != "stopped" and .state != "running" and (.service | IN($names[])))
        | "\(.id) is \(.state)"' <<< "$status")
    [[ -z "$stopped" ]] || { echo "${stopped//$'\n'/, }"; return 1; }
}

# stateful_identity_wait polls /api/status until the verdict function accepts it, and fails the run with the last
# verdict after the timeout. Arguments: verdict function, further arguments of the verdict.
stateful_identity_wait() {
    local verdict_function="$1" deadline verdict
    shift
    deadline=$((SECONDS + STATEFUL_IDENTITY_TIMEOUT))
    until verdict=$(fetch_cluster_status | "$verdict_function" "$@"); do
        [[ $SECONDS -lt $deadline ]] || fail "$STATEFUL_IDENTITY_CHECK_ID FAILED: $verdict"
        sleep "$STATEFUL_IDENTITY_POLL"
    done
}

# stateful_identity_record remembers the stateful instances before a node's agent is stopped.
stateful_identity_record() {
    STATEFUL_IDENTITY_BEFORE=$(fetch_cluster_status | stateful_identity_snapshot "$STATEFUL_IDENTITY_SERVICES") \
        || fail "$STATEFUL_IDENTITY_CHECK_ID FAILED: cannot read the stateful instances"
}

# stateful_identity_check_down checks the instances while the agent of the given node is stopped, and says when the
# node has none, so that the run does not count as evidence for an unreachable node.
stateful_identity_check_down() {
    local node_name="$1"
    if ! grep -q " ${node_name}$" <<< "$STATEFUL_IDENTITY_BEFORE"; then
        log "  $STATEFUL_IDENTITY_CHECK_ID NOT EXERCISED: no stateful instance on $node_name"
        return 0
    fi
    stateful_identity_wait stateful_identity_down_verdict \
        "$STATEFUL_IDENTITY_SERVICES" "$STATEFUL_IDENTITY_BEFORE" "$node_name"
    log "  $STATEFUL_IDENTITY_CHECK_ID: the stateful instances of $node_name wait for it under their names"
}

# stateful_identity_check_back checks that the same stateful instances run again once the agent is back.
stateful_identity_check_back() {
    [[ -n "$STATEFUL_IDENTITY_BEFORE" ]] || return 0
    stateful_identity_wait stateful_identity_back_verdict "$STATEFUL_IDENTITY_SERVICES" "$STATEFUL_IDENTITY_BEFORE"
    log "$STATEFUL_IDENTITY_CHECK_ID PASSED for names and nodes: ${STATEFUL_IDENTITY_BEFORE//$'\n'/, }"
}
