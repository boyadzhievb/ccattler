#!/usr/bin/env bash
# An instance gets an answer from its own service address, from 127.0.0.1 and from its own IP (M384, specs
# service-traffic "Several instances" and container-network "Both addresses answer"). Sourced by
# cluster_test.sh in the node-failure group when whoami is deployed; uses its log, fail, ssh_vm and
# fetch_cluster_status. The check is deploy-run:service-reaches-itself. It changes nothing: no agent restart,
# nothing to clean up. run_service_reaches_itself_check takes the node, so it runs with any data plane.
#
# The calls are made with "ip netns exec": the instance's network, but the processes stay in the host's
# cgroup, which is where the eBPF connect hook is reached.

# shellcheck source=extra_address_checks.sh
source "$(dirname "${BASH_SOURCE[0]}")/extra_address_checks.sh"

SERVICE_ITSELF_CHECK_ID="deploy-run:service-reaches-itself"
SERVICE_ITSELF_CHECK_SERVICE="whoami"    # the deployed service with several instances
SERVICE_ITSELF_CHECK_CALLS=60            # calls to the service address, at most
SERVICE_ITSELF_CHECK_SECONDS=40          # no new call to the service address after this time

# service_itself_check_instances prints "<id>=<ip>" of every running instance of the service, from the status
# JSON on standard input.
service_itself_check_instances() {
    jq -r --arg service "$SERVICE_ITSELF_CHECK_SERVICE" \
        '[.instances[]? | select(.service == $service and .state == "running" and (.ip // "") != "")]
            | sort_by(.id) | .[] | "\(.id)=\(.ip)"'
}

# service_itself_check_node prints the node of the first running instance of the service, from the status JSON
# on standard input; nothing without one.
service_itself_check_node() {
    jq -r --arg service "$SERVICE_ITSELF_CHECK_SERVICE" \
        '[.instances[]? | select(.service == $service and .state == "running" and (.node // "") != "")]
            | sort_by(.id) | .[0].node // empty'
}

# service_itself_check_calls runs on the node. From the network of the client "<id>=<ip>" ($1) it calls the URL
# $2 until every instance "<id>=<ip>" ($5 on) has answered, at most $3 times within $4 seconds, then 127.0.0.1
# and the client's own IP. It prints what was not answered, and "done" at the end.
service_itself_check_calls() {
    local client="${1%=*}" client_address="${1#*=}" url="$2" most="$3" seconds="$4"
    shift 4
    local -a get=(sudo ip netns exec "cca-$client" curl -s --connect-timeout 1 --max-time 2)
    local -A silent=()
    local target instance answer address calls=0 unanswered=0 started=$SECONDS
    for target in "$@"; do silent[${target%=*}]="${target#*=}"; done
    while ((${#silent[@]} > 0 && calls < most && SECONDS - started < seconds)); do
        calls=$((calls + 1))
        answer=$("${get[@]}" "$url") || answer=""
        [[ -n "$answer" ]] || { unanswered=$((unanswered + 1)); continue; }
        for instance in "${!silent[@]}"; do
            ! grep -qxF "IP: ${silent[$instance]}" <<< "$answer" || unset "silent[$instance]"
        done
    done
    echo "calls $calls unanswered $unanswered"
    for instance in "${!silent[@]}"; do echo "silent $instance ${silent[$instance]}"; done
    for address in 127.0.0.1 "$client_address"; do
        answer=$("${get[@]}" "http://$address:80/") || answer=""
        grep -qxF "IP: $client_address" <<< "$answer" || echo "no-answer $address"
    done
    echo "done"
}

# service_itself_check_failure_reason prints what is wrong with the result of the calls on standard input, made
# by the instance $1, or nothing. Pure.
service_itself_check_failure_reason() {
    local client="$1" word first second rest calls="" complete="" reasons=""
    while read -r word first second rest; do
        case "$word" in
            calls)
                calls="$first"
                [[ "$rest" == 0 ]] || reasons+="$rest of $calls calls to the service address had no answer; " ;;
            silent)
                [[ "$first" != "$client" ]] || second+=", the calling one"
                reasons+="instance $first ($second) never answered through the service address; " ;;
            no-answer) reasons+="instance $client did not answer itself on $first; " ;;
            done) complete=yes ;;
        esac
    done
    [[ -n "$complete" && -n "$calls" ]] || reasons+="the calls gave no complete result; "
    echo "${reasons%; }"
}

# run_service_reaches_itself_check makes the calls from an instance on the node $1.
run_service_reaches_itself_check() {
    local node_name="$1" status_json client target client_target="" address port result reason
    local -a targets=()
    log "Validating that an instance reaches itself on $node_name ($SERVICE_ITSELF_CHECK_ID)..."
    status_json=$(fetch_cluster_status) || fail "$SERVICE_ITSELF_CHECK_ID FAILED: no cluster status"
    mapfile -t targets < <(service_itself_check_instances <<< "$status_json")
    ((${#targets[@]} >= 2)) || fail "$SERVICE_ITSELF_CHECK_ID FAILED: not proven: needs two running" \
        "$SERVICE_ITSELF_CHECK_SERVICE instances, got '${targets[*]}'"
    client=$(extra_address_check_local "$node_name" "$SERVICE_ITSELF_CHECK_SERVICE" <<< "$status_json")
    for target in "${targets[@]}"; do
        [[ "${target%=*}" != "$client" ]] || client_target="$target"
    done
    read -r address port <<< "$(extra_address_check_vip "$SERVICE_ITSELF_CHECK_SERVICE" <<< "$status_json")"
    [[ -n "$client_target" && -n "$address" && -n "$port" ]] \
        || fail "$SERVICE_ITSELF_CHECK_ID FAILED: not proven: needs a running $SERVICE_ITSELF_CHECK_SERVICE" \
            "instance on '$node_name' whose network namespace exists, and the service address" \
            "(got '$client', '$address', '$port')"
    result=$(extra_address_check_run_on_node "$node_name" service_itself_check_calls "$client_target" \
        "http://$address:$port/" "$SERVICE_ITSELF_CHECK_CALLS" "$SERVICE_ITSELF_CHECK_SECONDS" \
        "${targets[@]}") || true
    reason=$(service_itself_check_failure_reason "$client" <<< "$result")
    [[ -z "$reason" ]] || fail "$SERVICE_ITSELF_CHECK_ID FAILED: from instance $client on $node_name: $reason"
    log "PASS ($SERVICE_ITSELF_CHECK_ID): instance $client on $node_name reached every instance, itself included"
}
