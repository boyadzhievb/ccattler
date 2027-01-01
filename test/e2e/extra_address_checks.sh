#!/usr/bin/env bash
# An extra address on a node does not cut it off from containers on other nodes (M375, spec node-network,
# "Extra address on the loopback interface" and "The address appears while the agent runs"). Sourced by
# cluster_test.sh in the node-failure group when whoami is deployed; uses its log, fail, ssh_vm,
# fetch_cluster_status and WORKER1_NODE. The check is deploy-run:extra-node-address. No agent restart.

EXTRA_ADDRESS_CHECK_ID="deploy-run:extra-node-address"
EXTRA_ADDRESS_CHECK_ADDRESS="192.0.2.77/32"     # a documentation address (RFC 5737)
EXTRA_ADDRESS_CHECK_SERVICE_ATTEMPTS=20         # new connections until a remote instance answers
EXTRA_ADDRESS_CHECK_NODE=""                     # the node that has the address now, empty without

# extra_address_check_remote prints "<ip>" of a running whoami instance on a node other than $1, from the
# status JSON on standard input; nothing without one.
extra_address_check_remote() {
    jq -r --arg node "$1" \
        '[.instances[]? | select(.service == "whoami" and .state == "running" and .node != $node and (.ip // "") != "")]
            | sort_by(.id) | .[0].ip // empty'
}

# extra_address_check_run_on_node runs the function $2 of this file on the node $1 with the other arguments.
# Any login shell passes the encoded script on unchanged.
extra_address_check_run_on_node() {
    local node_name="$1" function_name="$2" script
    shift 2
    script="$(declare -f extra_address_check_answer "$function_name")
$function_name $*"
    script=$(base64 -w0 <<< "$script")
    ssh_vm "$node_name" "bash -c \"\$(echo $script | base64 -d)\""
}

# extra_address_check_existing runs on the node: it prints the ID of the first "<id>=<ip>" argument whose
# network namespace exists now and has that address; nothing without one.
extra_address_check_existing() {
    local candidate addresses
    for candidate in "$@"; do
        addresses=$(sudo ip netns exec "cca-${candidate%=*}" ip -4 -o addr show 2>/dev/null) || continue
        if [[ "$addresses" == *" inet ${candidate#*=}/"* ]]; then
            echo "${candidate%=*}"
            return 0
        fi
    done
}

# extra_address_check_local prints the ID of a container on the node $1, of the service $2 or, without it, of
# any. The status JSON on standard input can call an instance running whose container is gone (after an agent
# restart), so the node is asked which of them exists.
extra_address_check_local() {
    local candidates
    candidates=$(jq -r --arg node "$1" --arg service "${2:-}" \
        '[.instances[]? | select(.state == "running" and .node == $node and (.ip // "") != ""
            and ($service == "" or .service == $service))]
            | sort_by(.id) | .[] | "\(.id)=\(.ip)"' | tr '\n' ' ')
    [[ -z "$candidates" ]] || extra_address_check_run_on_node "$1" extra_address_check_existing "$candidates" || true
}

# extra_address_check_vip prints "<address> <port>" of the address of the service $1, whoami without it;
# nothing without one.
extra_address_check_vip() {
    jq -r --arg service "${1:-whoami}" \
        '[.networking[]? | select(.service == $service)] | .[0] // empty | "\(.vip) \(.port)"'
}

# extra_address_check_tunnel_address prints the first address of the subnet of the bridge address line $1
# ("10.100.3.1/24" gives 10.100.3.0). Pure.
extra_address_check_tunnel_address() {
    sed -n 's|.* inet \([0-9]*\.[0-9]*\.[0-9]*\)\.1/24 .*|\1.0|p' <<< "$1" | head -1
}

# extra_address_check_client prints the client address a whoami answer $1 reports. Pure.
extra_address_check_client() {
    sed -n 's|^RemoteAddr: \([0-9.]*\):[0-9]*.*|\1|p' <<< "$1" | head -1
}

# extra_address_check_failure_reason prints why the answer $3 of the connection $1 is wrong, or nothing.
# $2 is the client address wanted. Pure.
extra_address_check_failure_reason() {
    local client
    client=$(extra_address_check_client "$3")
    if [[ -z "$3" ]]; then
        echo "$1: no answer"
    elif [[ "$client" != "$2" ]]; then
        echo "$1: the container saw the client '${client:-<none>}', want $2"
    fi
}

# extra_address_check_answer reads one whoami answer from the open connection on the descriptor $1: the
# headers, then as many bytes as they announce. It prints the body. Runs on the node.
extra_address_check_answer() {
    local line length=0 body
    while IFS= read -r -t 5 -u "$1" line; do
        line="${line%$'\r'}"
        [[ -n "$line" ]] || break
        [[ "${line,,}" != content-length:* ]] || length="${line##*[: ]}"
    done
    [[ "$length" -gt 0 ]] || return 1
    IFS= read -r -t 5 -u "$1" -N "$length" body || return 1
    printf '%s\n' "$body"
}

# extra_address_check_hold runs on the node: it opens a connection to each "host:port" argument, asks once,
# adds the address $1, asks again over the same connections and prints "<host:port> kept" or "lost".
extra_address_check_hold() {
    local address="$1" target descriptor index
    shift
    local -a targets=("$@") descriptors=()
    for target in "${targets[@]}"; do
        exec {descriptor}<>"/dev/tcp/${target%:*}/${target#*:}" || { echo "$target lost"; return 1; }
        descriptors+=("$descriptor")
        printf 'GET / HTTP/1.1\r\nHost: %s\r\n\r\n' "$target" >&"$descriptor"
        extra_address_check_answer "$descriptor" >/dev/null || { echo "$target lost"; return 1; }
    done
    sudo ip addr add "$address" dev lo || { echo "add failed"; return 1; }
    for index in "${!descriptors[@]}"; do
        target="${targets[$index]}"
        descriptor="${descriptors[$index]}"
        printf 'GET / HTTP/1.1\r\nHost: %s\r\n\r\n' "$target" >&"$descriptor"
        if extra_address_check_answer "$descriptor" >/dev/null; then echo "$target kept"; else echo "$target lost"; fi
    done
}

# extra_address_check_add opens the connections on the node $1, adds the address while they are open and
# fails when one does not go on. The other arguments are the "host:port" targets.
extra_address_check_add() {
    local node_name="$1" result
    shift
    result=$(extra_address_check_run_on_node "$node_name" extra_address_check_hold \
        "$EXTRA_ADDRESS_CHECK_ADDRESS" "$@") || true
    [[ "$(grep -c ' kept$' <<< "$result")" -eq $# ]] \
        || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: open connections did not go on when $EXTRA_ADDRESS_CHECK_ADDRESS" \
            "was added on $node_name: ${result:-no output}"
}

# extra_address_check_get asks the URL $3 from the node $1, or from the network namespace of the instance $2
# when it is not empty, and prints the answer.
extra_address_check_get() {
    local prefix=""
    [[ -z "$2" ]] || prefix="sudo ip netns exec cca-$2 "
    ssh_vm "$1" "${prefix}curl -sf --connect-timeout 2 --max-time 4 $3" || true
}

# extra_address_check_ask_service asks the service address until the instance with the address $4 (on another
# node) answers, and prints that answer; a connection without an answer ends it with none.
extra_address_check_ask_service() {
    local answer attempt
    for ((attempt = 0; attempt < EXTRA_ADDRESS_CHECK_SERVICE_ATTEMPTS; attempt++)); do
        answer=$(extra_address_check_get "$1" "$2" "$3")
        [[ -n "$answer" ]] || return 0
        if grep -qxF "IP: $4" <<< "$answer"; then
            echo "$answer"
            return 0
        fi
    done
}

# extra_address_check_body adds the address under open connections and makes the four new ones.
extra_address_check_body() {
    local node_name="$1" status_json remote_ip local_id address port bridge wanted reason failures=""
    status_json=$(fetch_cluster_status) || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: no cluster status"
    remote_ip=$(extra_address_check_remote "$node_name" <<< "$status_json")
    local_id=$(extra_address_check_local "$node_name" <<< "$status_json")
    read -r address port <<< "$(extra_address_check_vip whoami <<< "$status_json")"
    [[ -n "$remote_ip" && -n "$local_id" && -n "$address" && -n "$port" ]] \
        || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: not proven: needs a whoami instance elsewhere, an existing" \
            "container on $node_name and the whoami address (got '$remote_ip', '$local_id', '$address', '$port')"
    bridge=$(ssh_vm "$node_name" "ip -4 -o addr show dev cca0") || bridge=""
    wanted=$(extra_address_check_tunnel_address "$bridge")
    [[ -n "$wanted" ]] || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: cannot read the subnet of $node_name from '$bridge'"

    extra_address_check_add "$node_name" "$remote_ip:80" "$address:$port"
    local from target name
    for from in "" "$local_id"; do
        name="node"
        [[ -z "$from" ]] || name="container"
        for target in direct service; do
            if [[ "$target" == "direct" ]]; then
                reason=$(extra_address_check_failure_reason "$name, direct" "$wanted" \
                    "$(extra_address_check_get "$node_name" "$from" "http://$remote_ip:80/")")
            else
                reason=$(extra_address_check_failure_reason "$name, service address" "$wanted" \
                    "$(extra_address_check_ask_service "$node_name" "$from" "http://$address:$port/" "$remote_ip")")
            fi
            [[ -z "$reason" ]] || failures+="${failures:+; }$reason"
        done
    done
    [[ -z "$failures" ]] || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: with $EXTRA_ADDRESS_CHECK_ADDRESS on lo of" \
        "$node_name: $failures"
}

# extra_address_check_remove takes the address off the node again and fails when it is still there.
extra_address_check_remove() {
    local node_name="$1" left
    ssh_vm "$node_name" "sudo ip addr del $EXTRA_ADDRESS_CHECK_ADDRESS dev lo 2>/dev/null || true" || true
    left=$(ssh_vm "$node_name" "ip -4 -o addr show dev lo") \
        || fail "$EXTRA_ADDRESS_CHECK_ID FAILED: cannot check that $node_name has no $EXTRA_ADDRESS_CHECK_ADDRESS"
    if grep -qF "inet $EXTRA_ADDRESS_CHECK_ADDRESS " <<< "$left"; then
        fail "$EXTRA_ADDRESS_CHECK_ID FAILED: $EXTRA_ADDRESS_CHECK_ADDRESS is still on lo of $node_name"
    fi
    EXTRA_ADDRESS_CHECK_NODE=""
}

# extra_node_address_cleanup_on_exit removes the address of an interrupted check; cluster_test.sh's exit
# handler calls it.
extra_node_address_cleanup_on_exit() {
    [[ -z "$EXTRA_ADDRESS_CHECK_NODE" ]] || extra_address_check_remove "$EXTRA_ADDRESS_CHECK_NODE"
}

# run_extra_node_address_check runs the body in a subshell and removes the address on every way out of it.
run_extra_node_address_check() {
    log "Validating that an extra address on a node does not cut it off ($EXTRA_ADDRESS_CHECK_ID)..."
    local node_name="$WORKER1_NODE" body_status=0
    extra_address_check_remove "$node_name"   # one left by an earlier run would make the check meaningless
    EXTRA_ADDRESS_CHECK_NODE="$node_name"
    ( extra_address_check_body "$node_name" ) || body_status=$?
    extra_address_check_remove "$node_name"
    [[ "$body_status" -eq 0 ]] || exit "$body_status"
    log "PASS ($EXTRA_ADDRESS_CHECK_ID): $node_name and its containers reach other nodes with an extra address"
}
