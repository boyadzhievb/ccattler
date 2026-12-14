#!/usr/bin/env bash
# health_check.sh — Check health of a running CCattler deploy cluster
#
# Verifies: VM reachability, API health, node count, service convergence,
# instance health, container count, systemd services, endpoint reachability,
# container drift.
#
# All cluster topology and configuration is discovered dynamically from
# vmherd and the running cluster — no hardcoded VM names, ports, or paths.
#
# Usage: health_check.sh [--env deploy|lan]
#   deploy (default): the m4800 deploy cluster (vm-deploy, deploy-inventory.ini)
#   lan: the bridged-LAN cluster of testbed-100.77 (vm-lan, lan-e2e-inventory.ini)
#
# Exit codes: 0 = healthy or skipped (every VM stopped), 1 = unhealthy
#
# Prerequisites:
#   - Cluster deployed via cluster_test.sh --env deploy|lan or deploy workflow
#   - vmherd installed and in PATH

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"

# ---- Layout (--env) ----
HEALTH_ENV="deploy"
while [[ $# -gt 0 ]]; do
    case "$1" in
        --env)
            HEALTH_ENV="${2:-}"
            shift 2 || { echo "ERROR: --env needs a value (deploy|lan)" >&2; exit 1; }
            ;;
        *)
            echo "ERROR: unknown argument: $1 (usage: health_check.sh [--env deploy|lan])" >&2
            exit 1
            ;;
    esac
done
case "$HEALTH_ENV" in
    deploy)
        VMHERD_DIR="$SCRIPT_DIR/vm-deploy"
        INVENTORY_FILE="$REPO_DIR/deploy/ansible/deploy-inventory.ini"
        ;;
    lan)
        VMHERD_DIR="$SCRIPT_DIR/vm-lan"
        INVENTORY_FILE="$REPO_DIR/deploy/ansible/lan-e2e-inventory.ini"
        ;;
    *)
        echo "ERROR: unknown --env '$HEALTH_ENV' (expected deploy or lan)" >&2
        exit 1
        ;;
esac
# shellcheck source=test/e2e/health_check_vm_state.sh
source "$SCRIPT_DIR/health_check_vm_state.sh"

VMHERD_BIN=$(command -v vmherd 2>/dev/null || echo "")
if [[ -z "$VMHERD_BIN" ]]; then
    echo "ERROR: vmherd not found in PATH" >&2
    exit 1
fi

# ---- Discover VMs from vmherd ----
VM_LISTING=$( (cd "$VMHERD_DIR" && "$VMHERD_BIN" status 2>/dev/null) || true)

# VM state comes first: all stopped skips the check, some stopped fails (M312, D6).
VM_STATE_DECISION=$(decide_health_check_vm_state <<<"$VM_LISTING") || true
case "$VM_STATE_DECISION" in
    empty)
        echo "ERROR: no VMs found in $VMHERD_DIR — is the Herdfile present?" >&2
        exit 1
        ;;
    skip\ *)
        skip_message="Health check skipped: all LAN VMs are stopped (${VM_STATE_DECISION#skip })"
        echo "$skip_message"
        if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
            echo "$skip_message" >> "$GITHUB_STEP_SUMMARY"
        fi
        exit 0
        ;;
    stopped\ *)
        echo "ERROR: VMs stopped while others run: ${VM_STATE_DECISION#stopped }" >&2
        exit 1
        ;;
esac

ALL_VM_NAMES=()
ALL_VM_IPS=()
declare -A VM_IP_MAP
while read -r vm_name _ vm_ip _; do
    [[ "$vm_name" == "NAME" || "$vm_name" == "----" ]] && continue
    ALL_VM_NAMES+=("$vm_name")
    ALL_VM_IPS+=("$vm_ip")
    VM_IP_MAP["$vm_name"]="$vm_ip"
done <<<"$VM_LISTING"

# Expected agent nodes: the inventory's [workers] hosts (the deploy inventory
# lists its control node there too; the LAN control node runs no agent).
AGENT_NODE_NAMES=()
while read -r agent_host_name _; do
    AGENT_NODE_NAMES+=("$agent_host_name")
done < <(awk '/^\[/ { in_workers = ($0 == "[workers]"); next }
    in_workers && NF > 0 && $1 !~ /^[#;]/ { print $1 }' "$INVENTORY_FILE")
if [[ ${#AGENT_NODE_NAMES[@]} -eq 0 ]]; then
    echo "ERROR: no [workers] hosts in $INVENTORY_FILE" >&2
    exit 1
fi

HEALTHY=true
WARNINGS=0

log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*"; }

warn() {
    log "  WARNING: $*"
    HEALTHY=false
    WARNINGS=$((WARNINGS + 1))
}

ssh_vm() {
    local vm_name="$1"; shift
    (cd "$VMHERD_DIR" && "$VMHERD_BIN" ssh "$vm_name" -- "$@")
}

# Admin API reads use the control plane's local token (M280 CR-H1).
# shellcheck source=test/e2e/local_admin_access.sh
source "$SCRIPT_DIR/local_admin_access.sh"

# control_plane_api_curl runs curl on the control-plane host with its local
# admin token; takes curl's arguments (URLs on CCA_API_URL, that host's replica).
control_plane_api_curl() {
    ssh_vm "$CTRL_NAME" "$(local_admin_curl_remote_command "$@")"
}

count_running_instances() {
    local node_name="$1"
    if [[ -n "$STATUS_JSON" ]]; then
        echo "$STATUS_JSON" | jq --arg node "$node_name" '[.instances[] | select(.node == $node and .state == "running")] | length'
    else
        echo "0"
    fi
}

# ---- Check 1: VM reachability ----
log "Check 1: VM reachability"
REACHABLE_VMS=()
for vm in "${ALL_VM_NAMES[@]}"; do
    if ssh_vm "$vm" "true" 2>/dev/null; then
        log "  $vm: reachable"
        REACHABLE_VMS+=("$vm")
    else
        warn "$vm: UNREACHABLE"
    fi
done

EXPECTED_NODES=${#AGENT_NODE_NAMES[@]}
if [[ ${#REACHABLE_VMS[@]} -lt "$EXPECTED_NODES" ]]; then
    log "Only ${#REACHABLE_VMS[@]}/$EXPECTED_NODES VMs reachable — remaining checks may fail"
fi

# ---- Auto-detect control plane node ----
# The control plane runs cca-server. Find it dynamically instead of assuming
# the first VM. Fall back to first reachable VM if detection fails.
CTRL_NAME=""
for vm in "${REACHABLE_VMS[@]}"; do
    if ssh_vm "$vm" "systemctl is-active cca-server" >/dev/null 2>&1; then
        CTRL_NAME="$vm"
        break
    fi
done
if [[ -z "$CTRL_NAME" ]]; then
    CTRL_NAME="${REACHABLE_VMS[0]:-${ALL_VM_NAMES[0]}}"
    log "  Could not detect control plane — falling back to $CTRL_NAME"
fi
log "  Control plane: $CTRL_NAME"

# ---- Auto-detect API connection settings ----
# Discover the API port from the running cca-server process. Admin reads
# authenticate with the local token, not a certificate (M280 CR-H1); the TLS
# scheme follows whether a cluster CA is installed (M280 name or old ca.pem).
CCA_API_PORT=""
CCA_API_SCHEME="https"

SERVER_CMDLINE=$(ssh_vm "$CTRL_NAME" "tr '\\0' ' ' < /proc/\$(pgrep -f 'cca server' | head -1)/cmdline 2>/dev/null || true" 2>/dev/null || true)

PORT_PATTERN='--api-port[= ]([0-9]+)'

if [[ -n "$SERVER_CMDLINE" ]]; then
    if [[ "$SERVER_CMDLINE" =~ $PORT_PATTERN ]]; then
        CCA_API_PORT="${BASH_REMATCH[1]}"
    fi
fi
CCA_API_PORT="${CCA_API_PORT:-9770}"

ca_installed_check=""
for ca_candidate in $LOCAL_ADMIN_CA_CANDIDATES; do
    ca_installed_check+="${ca_installed_check:+ || }test -f $ca_candidate"
done
if ! ssh_vm "$CTRL_NAME" "$ca_installed_check" 2>/dev/null; then
    CCA_API_SCHEME="http"
fi

CCA_API_URL="${CCA_API_SCHEME}://localhost:${CCA_API_PORT}"
log "  API: $CCA_API_URL (TLS: $([[ "$CCA_API_SCHEME" == "https" ]] && echo "yes" || echo "no"))"

# ---- Check 2: control plane health (via cca status) ----
log "Check 2: control plane health"
HEALTHZ_OK=false
HEALTHZ_MAX_RETRIES=3
for healthz_attempt in $(seq 1 "$HEALTHZ_MAX_RETRIES"); do
    if ssh_vm "$CTRL_NAME" "sudo cca status" >/dev/null 2>&1; then
        HEALTHZ_OK=true
        break
    fi
    if [[ "$healthz_attempt" -lt "$HEALTHZ_MAX_RETRIES" ]]; then
        sleep 5
    fi
done
if [[ "$HEALTHZ_OK" == "true" ]]; then
    log "  cca status: OK"
else
    warn "cca status: UNHEALTHY (failed after $HEALTHZ_MAX_RETRIES attempts)"
fi

# ---- Check 3: cca server API (JSON via curl on node) ----
log "Check 3: cca server API"
STATUS_JSON=""
if STATUS_JSON=$(control_plane_api_curl -sf "${CCA_API_URL}/api/status" 2>/dev/null); then
    log "  API /status: reachable"
else
    warn "API /status: UNREACHABLE"
fi

# ---- Check 4: Node count ----
log "Check 4: Node count"
if [[ -n "$STATUS_JSON" ]]; then
    alive_count=$(echo "$STATUS_JSON" | jq '[.nodes[] | select(.state == "alive")] | length')
    log "  Alive nodes: $alive_count/$EXPECTED_NODES"
    if [[ "$alive_count" -lt "$EXPECTED_NODES" ]]; then
        warn "expected $EXPECTED_NODES alive nodes, got $alive_count"
    fi
else
    log "  Skipped (no status JSON)"
fi

# ---- Diagnostic helper: collect logs for NOT CONVERGED services ----
collect_convergence_diagnostics() {
    log "  --- Convergence diagnostics ---"
    for svc_name in "${NOT_CONVERGED_SERVICES[@]}"; do
        log "  [$svc_name] Instance states:"
        echo "$STATUS_JSON" | jq -r --arg svc "$svc_name" \
            '.instances[] | select(.service == $svc) | "    \(.id) state=\(.state) node=\(.node) health=\(.health) init=\(.init_phase // "-") exit=\(.exit_reason // "-")"'

        instance_ids=$(echo "$STATUS_JSON" | jq -r --arg svc "$svc_name" \
            '.instances[] | select(.service == $svc and .state != "running") | .id')

        for instance_id in $instance_ids; do
            log "  [$svc_name/$instance_id] Probe progress:"
            probe_json=$(control_plane_api_curl -sf \
                "${CCA_API_URL}/api/state?prefix=observed/instance/${instance_id}/probe-progress" \
                2>/dev/null || true)
            if [[ -n "$probe_json" ]] && echo "$probe_json" | jq -e '.[0].value' >/dev/null 2>&1; then
                echo "$probe_json" | jq -r '.[0].value' | jq -r \
                    '"    startup_failures=\(.startup_failures // 0)/\(.startup_threshold // "-") error=\(.startup_error // "-")"' \
                    2>/dev/null || log "    (probe data unparseable)"
            else
                log "    (no probe data)"
            fi
        done

        log "  [$svc_name] Container logs (last 20 lines):"
        container_logs=$(ssh_vm "$CTRL_NAME" \
            "sudo cca logs $svc_name --tail 20" 2>/dev/null || true)
        if [[ -n "$container_logs" ]]; then
            echo "$container_logs" | sed 's/^/    /'
        else
            log "    (no logs available)"
        fi
    done
    log "  --- End diagnostics ---"
}

# ---- Check 5: Service convergence ----
log "Check 5: Service convergence"
if [[ -n "$STATUS_JSON" ]]; then
    service_count=$(echo "$STATUS_JSON" | jq '.services | length')
    log "  Deployed services: $service_count"

    if [[ "$service_count" -eq 0 ]]; then
        warn "no services deployed"
    else
        NOT_CONVERGED_SERVICES=()
        while read -r svc_name svc_desired svc_running; do
            if [[ "$svc_desired" -ne "$svc_running" ]]; then
                log "  $svc_name: desired=$svc_desired running=$svc_running — NOT CONVERGED"
                NOT_CONVERGED_SERVICES+=("$svc_name")
            else
                log "  $svc_name: desired=$svc_desired running=$svc_running — ok"
            fi
        done < <(echo "$STATUS_JSON" | jq -r '.services[] | "\(.name) \(.desired) \(.running)"')

        not_converged=$(echo "$STATUS_JSON" | jq '[.services[] | select(.desired != .running)] | length')
        if [[ "$not_converged" -gt 0 ]]; then
            warn "$not_converged service(s) not converged (desired != running)"
            collect_convergence_diagnostics
        fi
    fi
else
    log "  Skipped (no status JSON)"
fi

# ---- Check 6: Instance health ----
log "Check 6: Instance health"
if [[ -n "$STATUS_JSON" ]]; then
    total_instances=$(echo "$STATUS_JSON" | jq '.instances | length')
    running_instances=$(echo "$STATUS_JSON" | jq '[.instances[] | select(.state == "running")] | length')
    failed_instances=$(echo "$STATUS_JSON" | jq '[.instances[] | select(.state == "failed")] | length')
    # Crash-looping instances are restarted in place, never failed (Flow 33, M238 D6).
    crash_loop_instances=$(echo "$STATUS_JSON" \
        | jq '[.instances[] | select(.state == "crash-loop-backoff")] | length')

    log "  Total: $total_instances, Running: $running_instances, Failed: $failed_instances," \
        "Crash-loop-backoff: $crash_loop_instances"

    if [[ "$failed_instances" -gt 0 ]]; then
        warn "$failed_instances instance(s) in failed state"
        echo "$STATUS_JSON" | jq -r '.instances[] | select(.state == "failed") | "    \(.id) (\(.service)) on \(.node)"'
    fi

    if [[ "$crash_loop_instances" -gt 0 ]]; then
        warn "$crash_loop_instances instance(s) in crash-loop-backoff"
        echo "$STATUS_JSON" | jq -r '.instances[] | select(.state == "crash-loop-backoff")
            | "    \(.id) (\(.service)) on \(.node): \(.status_reason // "")"'
    fi

    # A stalled or rolled-back rollout is never quiet (M241 D8).
    rollout_filter='.services[]? | select(.rollout_state == "stalled" or .rollout_state == "rolled-back")'
    rollout_problems=$(echo "$STATUS_JSON" | jq "[$rollout_filter] | length")
    if [[ "$rollout_problems" -gt 0 ]]; then
        warn "$rollout_problems service rollout(s) stalled or rolled back"
        rollout_line='"    \(.name) \(.rollout_state): \((if .rollout_state == "stalled"
            then .rollout_reason else .rollout_rollback_reason end) // "")"'
        echo "$STATUS_JSON" | jq -r "$rollout_filter | $rollout_line"
    fi

    unhealthy_filter='[.instances[] | select(.health != null and .health != "" and .health != "healthy" and .health != "-")] | length'
    unhealthy_instances=$(echo "$STATUS_JSON" | jq "$unhealthy_filter")
    if [[ "$unhealthy_instances" -gt 0 ]]; then
        warn "$unhealthy_instances instance(s) unhealthy"
        echo "$STATUS_JSON" | jq -r '.instances[] | select(.health != null and .health != "" and .health != "healthy" and .health != "-") | "    \(.id) (\(.service)) health=\(.health)"'
    fi

    unprobed_instances=$(echo "$STATUS_JSON" | jq '[.instances[] | select(.health == "-")] | length')
    if [[ "$unprobed_instances" -gt 0 ]]; then
        log "  Info: $unprobed_instances instance(s) have no health probe data yet"
    fi
else
    log "  Skipped (no status JSON)"
fi

# ---- Check 7: Running instance count (from API) ----
log "Check 7: Running instances"
if [[ -n "$STATUS_JSON" ]]; then
    total_running=0
    for vm in "${ALL_VM_NAMES[@]}"; do
        count=$(count_running_instances "$vm")
        log "  $vm: $count running instances"
        total_running=$((total_running + count))
    done
    log "  Total running: $total_running"

    expected_total=$(echo "$STATUS_JSON" | jq '[.services[].desired] | add // 0')
    if [[ "$expected_total" -gt 0 && "$total_running" -lt "$expected_total" ]]; then
        warn "expected $expected_total running instances, found $total_running"
    elif [[ "$total_running" -lt 1 ]]; then
        warn "no running instances on any node"
    fi
else
    log "  Skipped (no status JSON)"
fi

# ---- Check 8: systemd services ----
log "Check 8: systemd services"
declare -A EXPECTED_AGENT_NODE=()
for agent_node_name in "${AGENT_NODE_NAMES[@]}"; do
    EXPECTED_AGENT_NODE["$agent_node_name"]=1
done
ACTIVE_AGENT_NODE=""  # first expected agent node whose agent is active (Check 9 sender)
for vm in "${ALL_VM_NAMES[@]}"; do
    server_active=$(ssh_vm "$vm" "systemctl is-active cca-server 2>/dev/null || true" 2>/dev/null | tr -d '\n\r')
    agent_active=$(ssh_vm "$vm" "systemctl is-active cca-agent 2>/dev/null || true" 2>/dev/null | tr -d '\n\r')
    log "  $vm: server=${server_active:-unknown} agent=${agent_active:-unknown}"
    if [[ -z "${EXPECTED_AGENT_NODE[$vm]:-}" ]]; then
        continue
    fi
    if [[ "${agent_active:-inactive}" != "active" ]]; then
        warn "$vm cca-agent not running"
    elif [[ -z "$ACTIVE_AGENT_NODE" ]]; then
        ACTIVE_AGENT_NODE="$vm"
    fi
done
# An expected agent node with no VM listed has no agent either.
for agent_node_name in "${AGENT_NODE_NAMES[@]}"; do
    if [[ -z "${VM_IP_MAP[$agent_node_name]:-}" ]]; then
        warn "$agent_node_name is in the inventory but not in the vmherd listing"
    fi
done

# ---- Check 9: Endpoint reachability ----
log "Check 9: Endpoint reachability"
if [[ -n "$STATUS_JSON" ]]; then
    networking_count=$(echo "$STATUS_JSON" | jq '.networking | length // 0' 2>/dev/null || echo 0)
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
        done < <(echo "$STATUS_JSON" | jq -r '.networking[] | "\(.service) \(.vip) \(.port)"' 2>/dev/null)
        if [[ "$endpoint_failures" -gt 0 ]]; then
            warn "$endpoint_failures endpoint(s) unreachable"
        fi
    else
        log "  No networking entries in status"
    fi
else
    log "  Skipped (no status JSON)"
fi

# ---- Check 10: Container drift (debug API) ----
log "Check 10: Container drift"
if [[ -n "$STATUS_JSON" ]]; then
    for vm in "${ALL_VM_NAMES[@]}"; do
        debug_address=$(echo "$STATUS_JSON" | jq -r --arg node "$vm" '.nodes[] | select(.id == $node) | .debug_address // empty' 2>/dev/null || true)
        if [[ -z "$debug_address" ]]; then
            debug_address=$(control_plane_api_curl -sf \
                "${CCA_API_URL}/api/state?prefix=observed/node/${vm}/debug_address" 2>/dev/null \
                | jq -r '.[0].value // empty' 2>/dev/null || true)
        fi
        if [[ -z "$debug_address" ]]; then
            log "  $vm: no debug address — skipping"
            continue
        fi
        stats_json=$(control_plane_api_curl -sf \
            "${CCA_API_URL}/api/node/debug/${vm}/stats" 2>/dev/null || echo "")
        if [[ -z "$stats_json" ]]; then
            log "  $vm: debug API unreachable at $debug_address — skipping"
            continue
        fi
        workload_count=$(echo "$stats_json" | jq '.workload_count // 0' 2>/dev/null || echo 0)
        running_count=$(echo "$stats_json" | jq '.running_count // 0' 2>/dev/null || echo 0)
        stopped_count=$(echo "$stats_json" | jq '.stopped_count // 0' 2>/dev/null || echo 0)
        log_dir_count=$(echo "$stats_json" | jq '.log_dir_count // 0' 2>/dev/null || echo 0)

        expected_running=$(count_running_instances "$vm")
        log "  $vm: containers=$workload_count (running=$running_count stopped=$stopped_count) log_dirs=$log_dir_count expected_running=$expected_running"

        if [[ "$stopped_count" -gt 5 ]]; then
            warn "$vm: $stopped_count stopped containers (threshold: 5)"
        fi
        total_double=$((expected_running * 2))
        if [[ "$expected_running" -gt 0 && "$workload_count" -gt "$total_double" ]]; then
            warn "$vm: total containers ($workload_count) exceeds 2x expected ($expected_running)"
        fi
        log_threshold=$((workload_count + 5))
        if [[ "$log_dir_count" -gt "$log_threshold" ]]; then
            log "  INFO: $vm: log dirs ($log_dir_count) exceed container count + 5 ($log_threshold)"
        fi
    done
else
    log "  Skipped (no status JSON)"
fi

# ---- Result ----
echo ""
if [[ "$HEALTHY" == "true" ]]; then
    log "HEALTH CHECK: PASS (0 warnings)"
    exit 0
else
    log "HEALTH CHECK: FAIL ($WARNINGS warning(s))"
    exit 1
fi
