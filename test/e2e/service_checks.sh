#!/usr/bin/env bash
# Per-service reachability checks (M317) and the endpoint readiness wait that
# precedes them (M335), sourced by cluster_test.sh and health_check.sh. Each
# check takes the cluster status JSON as its argument.
# Uses from the caller: log, ssh_vm and vm_has_active_agent (node_ssh.sh);
# fail, VM_NAMES and fetch_cluster_status (cluster_test.sh); warn, HEALTHY and
# ACTIVE_AGENT_NODE (health_check.sh).

VIP_RETRY_PAUSE_SECONDS=5   # pause between the attempts to reach one VIP
# Longest wait for every tested service's endpoint: Airflow's webserver needs up
# to 700 s (startup 60 s + 60 x 10 s, then readiness initial delay 30 s + period
# 10 s) plus reconciliation margin. TestE2EEndpointReadyDeadlineCoversWorkloadProbes keeps it in step with the workloads.
ENDPOINT_READY_DEADLINE_SECONDS=720
ENDPOINT_READY_POLL_SECONDS=5   # pause between two status polls of the readiness wait
HTTP_PORTS_REGEX="^(80|443|8080|8443|8000|3000|9090)$"  # VIP ports that serve HTTP
FAST_START_SERVICES="whoami"  # services whose HTTP failure is a hard failure

# ENDPOINT_READINESS_JQ prints "<state> <service> <vip port>" for every service
# with an exposed port in the status: skipped (desired 0, not applicable),
# novip (no networking entry yet), noendpoint (none on the VIP port) or ready.
# Readiness comes only from endpoints[] (D1); instance fields are never read.
# shellcheck disable=SC2016  # $-names are jq variables
ENDPOINT_READINESS_JQ='(.networking // []) as $networks | (.endpoints // []) as $endpoints
    | .services[] | select((.ports // []) | length > 0) | . as $service
    | ($networks | map(select(.service == $service.name)) | .[0]) as $network
    | if $service.desired == 0 then "skipped \($service.name) 0"
      elif $network == null then "novip \($service.name) 0"
      elif ($endpoints | any(.service == $service.name and .port == $network.port))
      then "ready \($service.name) \($network.port)"
      else "noendpoint \($service.name) \($network.port)" end'

# report_endpoint_wait_progress logs each service the first time it is ready or
# skipped. Arguments: the readiness lines, the caller's associative array of
# logged states (updated), the caller's variable for the count of waiting services.
report_endpoint_wait_progress() {
    local readiness_lines="$1"
    local -n logged_states_ref="$2"
    local -n waiting_count_ref="$3"
    local state service_name vip_port logged_key
    waiting_count_ref=0
    while read -r state service_name vip_port; do
        [[ -z "$state" ]] && continue
        case "$state" in
            ready|skipped)
                logged_key="$state:$service_name"
                [[ -n "${logged_states_ref[$logged_key]:-}" ]] && continue
                # shellcheck disable=SC2004  # an associative array key, not arithmetic
                logged_states_ref[$logged_key]=1
                if [[ "$state" == "ready" ]]; then
                    log "  Endpoint ready: $service_name (VIP port $vip_port)" >&2
                else
                    log "  Endpoint waiting skipped for $service_name: desired count is 0 (readiness not applicable)" >&2
                fi ;;
            *) waiting_count_ref=$((waiting_count_ref + 1)) ;;
        esac
    done <<< "$readiness_lines"
}

# fail_endpoint_readiness_timeout reports every service without a ready
# endpoint, with its counts and instance probe results, then fails.
# Arguments: the last status JSON ("" if the API never answered), its readiness lines.
fail_endpoint_readiness_timeout() {
    local status_json="$1" readiness_lines="$2"
    local state service_name vip_port waiting_names=""
    local timeout_prefix="Endpoint readiness timeout after ${ENDPOINT_READY_DEADLINE_SECONDS} s"
    [[ -z "$status_json" ]] && fail "$timeout_prefix: the status API never answered"
    while read -r state service_name vip_port; do
        [[ "$state" == "novip" || "$state" == "noendpoint" ]] || continue
        waiting_names+="${waiting_names:+, }$service_name"
        if [[ "$state" == "novip" ]]; then
            log "$timeout_prefix: $service_name has no VIP yet and no ready endpoint" >&2
        else
            log "$timeout_prefix: $service_name has no ready endpoint on VIP port $vip_port" >&2
        fi
        jq -r --arg name "$service_name" '
            (.services[] | select(.name == $name)) as $service
            | "  \($name): desired \($service.desired), running \($service.running)",
              (.instances[]? | select(.service == $name)
               | "    instance \(.id): state=\(.state) startup=\(.startup // "") readiness=\(.readiness // "") status_reason=\(.status_reason // "")")' \
            <<< "$status_json" >&2
    done <<< "$readiness_lines"
    fail "$timeout_prefix: no ready endpoint for $waiting_names"
}

# wait_for_ready_service_endpoints polls the cluster status until every service
# with an exposed port has a VIP and an endpoint on its VIP port (services with
# desired 0 are skipped, not counted ready). Prints the last status JSON; logs go
# to stderr. Fails at the deadline (M335).
wait_for_ready_service_endpoints() {
    local deadline=$((SECONDS + ENDPOINT_READY_DEADLINE_SECONDS))
    local status_json poll_lines waiting_count
    local last_status_json="" last_lines=""
    # shellcheck disable=SC2034  # used through the nameref in report_endpoint_wait_progress
    local -A logged_states=()
    while true; do
        if status_json=$(fetch_cluster_status 2>/dev/null) \
            && poll_lines=$(jq -r "$ENDPOINT_READINESS_JQ" <<< "$status_json" 2>/dev/null); then
            last_status_json="$status_json"; last_lines="$poll_lines"
            report_endpoint_wait_progress "$poll_lines" logged_states waiting_count
            if [[ "$waiting_count" -eq 0 ]]; then
                printf '%s\n' "$status_json"
                return 0
            fi
        else
            log "  Cluster status fetch failed; polling again" >&2
        fi
        if [[ $SECONDS -ge $deadline ]]; then
            fail_endpoint_readiness_timeout "$last_status_json" "$last_lines"
        fi
        sleep "$ENDPOINT_READY_POLL_SECONDS"
    done
}

# fail_vip_unreachable fails with one message per kind of unreachable VIP.
# Arguments: awaited entries, "--", then entries whose endpoint wait was skipped.
fail_vip_unreachable() {
    local -a awaited_entries=() skipped_entries=()
    while [[ "$1" != "--" ]]; do awaited_entries+=("$1"); shift; done
    shift
    skipped_entries=("$@")
    local message=""
    if [[ ${#awaited_entries[@]} -gt 0 ]]; then
        message="VIP unreachable although its endpoint was ready: $(printf '%s, ' "${awaited_entries[@]}" | sed 's/, $//')"
    fi
    if [[ ${#skipped_entries[@]} -gt 0 ]]; then
        message+="${message:+; }VIP unreachable: $(printf '%s, ' "${skipped_entries[@]}" | sed 's/, $//')"
    fi
    fail "$message"
}

# check_vip_reachability_and_dns tests every service's VIP and DNS name from
# every node with an active agent. Argument: the cluster status JSON.
check_vip_reachability_and_dns() {
    local status_json="$1"
    VIP_SERVICES=$(echo "$status_json" | jq -r '.networking[] | "\(.service) \(.vip) \(.port) \(.dns)"' 2>/dev/null || echo "")

if [[ -n "$VIP_SERVICES" ]]; then
    VIP_PASS=true
    DNS_PASS=true
    vip_failures=()   # "service from node" for each awaited service's VIP still unreachable after the retries
    skipped_wait_failures=()   # the same for services whose endpoint wait was skipped (desired 0)
    zero_desired_services=$(jq -r '.services[]? | select(.desired == 0) | .name' <<< "$status_json" 2>/dev/null || echo "")

    while IFS=' ' read -r svc_name svc_vip svc_port svc_dns; do
        [[ -z "$svc_name" ]] && continue

        # Test VIP connectivity from nodes running an agent (agents install DNAT rules).
        for vm in "${VM_NAMES[@]}"; do
            if ! vm_has_active_agent "$vm"; then
                log "  VIP $svc_vip:$svc_port ($svc_name) skipped on $vm (no agent)"
                continue
            fi
            vip_reachable=false
            for attempt in 1 2 3; do
                nc_out=$(ssh_vm "$vm" "nc -zv -w5 $svc_vip $svc_port 2>&1" || true)
                if grep -q "succeeded\|open" <<<"$nc_out"; then
                    vip_reachable=true
                    break
                fi
                [[ $attempt -lt 3 ]] && sleep "$VIP_RETRY_PAUSE_SECONDS"
            done
            if [[ "$vip_reachable" == "true" ]]; then
                log "  VIP $svc_vip:$svc_port ($svc_name) reachable from $vm"
            else
                log "  WARNING: VIP $svc_vip:$svc_port ($svc_name) NOT reachable from $vm (nc: $nc_out)"
                VIP_PASS=false
                if grep -qxF -- "$svc_name" <<< "$zero_desired_services"; then
                    skipped_wait_failures+=("$svc_name from $vm (endpoint wait skipped: desired count 0)")
                else
                    vip_failures+=("$svc_name from $vm")
                fi
            fi
        done

        # Test DNS resolution from each node (short name via search domain).
        short_name="${svc_name}"
        for vm in "${VM_NAMES[@]}"; do
            resolved=$(ssh_vm "$vm" "dig +short $svc_dns @\$(grep nameserver /etc/resolv.conf | head -1 | awk '{print \$2}') 2>/dev/null" || echo "")
            if [[ -z "$resolved" ]]; then
                resolved=$(ssh_vm "$vm" "getent hosts $svc_dns 2>/dev/null | awk '{print \$1}'" || echo "")
            fi
            if [[ "$resolved" == "$svc_vip" ]]; then
                log "  DNS $svc_dns -> $resolved (correct) from $vm"
            elif [[ -n "$resolved" ]]; then
                log "  WARNING: DNS $svc_dns -> $resolved (expected $svc_vip) from $vm"
                DNS_PASS=false
            else
                log "  WARNING: DNS $svc_dns unresolvable from $vm"
                DNS_PASS=false
            fi
        done
    done <<< "$VIP_SERVICES"

    if [[ "$VIP_PASS" == "true" ]]; then
        log "All VIPs reachable from all nodes"
    else
        fail_vip_unreachable "${vip_failures[@]}" -- "${skipped_wait_failures[@]}"
    fi
    if [[ "$DNS_PASS" == "true" ]]; then
        log "All service DNS names resolve correctly from all nodes"
    else
        log "WARNING: Some DNS names did not resolve (non-fatal)"
    fi
else
    log "WARNING: No networking entries in status — skipping VIP/DNS checks"
fi
}

# check_http_through_vips tests the HTTP-port services through their VIPs from
# nodes with an active agent. Argument: the cluster status JSON.
check_http_through_vips() {
    local status_json="$1"
    VIP_SERVICES=$(echo "$status_json" | jq -r '.networking[] | "\(.service) \(.vip) \(.port)"' 2>/dev/null || echo "")

if [[ -n "$VIP_SERVICES" ]]; then
    HTTP_HARD_PASS=true
    HTTP_SOFT_PASS=true
    HTTP_TESTED=0

    while IFS=' ' read -r svc_name svc_vip svc_port; do
        [[ -z "$svc_name" ]] && continue

        if ! [[ "$svc_port" =~ $HTTP_PORTS_REGEX ]]; then
            log "  Skipping $svc_name ($svc_vip:$svc_port) — non-HTTP port (TCP-verified in Step 5.7)"
            continue
        fi

        HTTP_TESTED=$((HTTP_TESTED + 1))
        IS_FAST_START=false
        if grep -qw "$svc_name" <<<"$FAST_START_SERVICES"; then
            IS_FAST_START=true
        fi

        http_test_count=0
        for vm in "${VM_NAMES[@]}"; do
            if ! vm_has_active_agent "$vm"; then
                log "  HTTP $svc_name skipped on $vm (no agent)"
                continue
            fi
            [[ $http_test_count -ge 2 ]] && break
            http_test_count=$((http_test_count + 1))
            HTTP_CODE=$(ssh_vm "$vm" "curl -sf -o /dev/null -w '%{http_code}' --connect-timeout 5 http://${svc_vip}:${svc_port}/ 2>/dev/null" 2>/dev/null || echo "000")
            if [[ "$HTTP_CODE" =~ ^[23] ]]; then
                log "  HTTP $HTTP_CODE from $vm -> $svc_name ($svc_vip:$svc_port)"
            else
                log "  WARNING: HTTP $HTTP_CODE from $vm -> $svc_name ($svc_vip:$svc_port)"
                if [[ "$IS_FAST_START" == "true" ]]; then
                    HTTP_HARD_PASS=false
                else
                    HTTP_SOFT_PASS=false
                fi
            fi
        done

        if [[ "$svc_name" == "whoami" ]]; then
            WHOAMI_CHECK_NODE=""
            for vm in "${VM_NAMES[@]}"; do
                if vm_has_active_agent "$vm"; then
                    WHOAMI_CHECK_NODE="$vm"
                    break
                fi
            done
            WHOAMI_BODY=$(ssh_vm "${WHOAMI_CHECK_NODE:-${VM_NAMES[0]}}" "curl -sf --connect-timeout 5 http://${svc_vip}:${svc_port}/ 2>/dev/null" || echo "")
            if grep -qi "hostname" <<<"$WHOAMI_BODY"; then
                log "  whoami response body contains hostname — container reachable"
            elif [[ -n "$WHOAMI_BODY" ]]; then
                log "  whoami response body received (no hostname field): $(echo "$WHOAMI_BODY" | head -3)"
            else
                log "  FAIL: whoami returned empty body — data plane broken"
                HTTP_HARD_PASS=false
            fi
        fi
    done <<< "$VIP_SERVICES"

    if [[ "$HTTP_TESTED" -eq 0 ]]; then
        log "No HTTP-capable VIP services deployed — TCP validation sufficient"
    elif [[ "$HTTP_HARD_PASS" == "true" && "$HTTP_SOFT_PASS" == "true" ]]; then
        log "HTTP traffic through all HTTP-capable VIPs verified ($HTTP_TESTED services)"
    elif [[ "$HTTP_HARD_PASS" == "false" ]]; then
        fail "Fast-start service HTTP check failed — data plane is broken (see warnings above)"
    else
        log "WARNING: Some slow-start VIPs did not return valid HTTP responses"
        log "  (Slow-start services may need more initialization time — data plane validated via TCP in Step 5.7)"
    fi
else
    log "WARNING: No networking entries in status — skipping HTTP traffic checks"
fi
}

# check_endpoint_reachability sends one request per service VIP from the first
# active agent node (health check Check 9). Argument: the cluster status JSON.
check_endpoint_reachability() {
    local status_json="$1"
    if [[ -n "$status_json" ]]; then
        networking_count=$(echo "$status_json" | jq '.networking | length // 0' 2>/dev/null || echo 0)
        if [[ "$networking_count" -gt 0 && -z "$ACTIVE_AGENT_NODE" ]]; then
            warn "no node with an active agent to send the endpoint requests from"
        elif [[ "$networking_count" -gt 0 ]]; then
            log "  Sending requests from $ACTIVE_AGENT_NODE"
            endpoint_failures=0
            while read -r svc_name svc_vip svc_port; do
                if [[ -z "$svc_vip" ]] || [[ "$svc_vip" == "null" ]]; then
                    log "  $svc_name: no VIP assigned, skipping"
                    continue
                fi
                http_status=$(ssh_vm "$ACTIVE_AGENT_NODE" \
                    "curl -sf -o /dev/null -w '%{http_code}' --connect-timeout 5 http://${svc_vip}:${svc_port}/" \
                    2>/dev/null | tr -d "'\n\r" || true)
                http_status="${http_status:-000}"
                if [[ "$http_status" =~ ^[23] ]]; then
                    log "  $svc_name (${svc_vip}:${svc_port}): HTTP $http_status — ok"
                elif [[ "$http_status" == "000" ]]; then
                    tcp_ok=$(ssh_vm "$ACTIVE_AGENT_NODE" \
                        "timeout 5 bash -c 'echo > /dev/tcp/${svc_vip}/${svc_port}' 2>/dev/null && echo yes || echo no" \
                        2>/dev/null | tr -d '\n\r' || true)
                    if [[ "$tcp_ok" == "yes" ]]; then
                        log "  $svc_name (${svc_vip}:${svc_port}): TCP open (non-HTTP service)"
                    else
                        log "  $svc_name (${svc_vip}:${svc_port}): unreachable"
                        endpoint_failures=$((endpoint_failures + 1))
                    fi
                else
                    log "  $svc_name (${svc_vip}:${svc_port}): HTTP $http_status"
                fi
            done < <(echo "$status_json" | jq -r '.networking[] | "\(.service) \(.vip) \(.port)"' 2>/dev/null)
            if [[ "$endpoint_failures" -gt 0 ]]; then
                warn "$endpoint_failures endpoint(s) unreachable"
            fi
        else
            log "  No networking entries in status"
        fi
    else
        log "  Skipped (no status JSON)"
    fi
}
