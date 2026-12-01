#!/usr/bin/env bash
# ha_test.sh — HA cluster validation for CCattler
#
# Tests etcd 3-node quorum, leader election, workload placement,
# VIP routing, control plane failover, and etcd member failure recovery.
#
# Topology: 3 ctrl (etcd + cca-server) + 1 worker (cca-agent)
# Subnet: 192.168.125.0/24 on vmherd
#
# Prerequisites:
#   - VMs running: cd test/e2e/vm-ha && vmherd up
#   - Cluster deployed: ansible-playbook -i ha-vmherd-inventory.ini ha-deploy.yml
#
# Usage:
#   ./test/e2e/vm-ha/ha_test.sh
#   ./test/e2e/vm-ha/ha_test.sh --skip-failover   # skip destructive tests
#   HA_VM_SET=lan HA_VMHERD_DIR=<dir of the running vm-ha-lan set> ./test/e2e/vm-ha/ha_test.sh
#                                                  # vm-ha-lan on testbed-100.77 (e2e-ha.yml)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/../../.." && pwd)"
# Admin API reads use each control-plane host's local token (M280 CR-H1).
# shellcheck source=test/e2e/local_admin_access.sh
source "$REPO_DIR/test/e2e/local_admin_access.sh"
# HA_VM_SET picks the VM set: "vmherd" (default, test/e2e/vm-ha, NAT
# 192.168.125.x) or "lan" (test/e2e/vm-ha-lan on testbed-100.77, bridged
# 192.168.100.53–.56; used by the e2e-ha workflow).
case "${HA_VM_SET:-vmherd}" in
    vmherd)
        VMHERD_DIR="$SCRIPT_DIR"
        CTRL1_IP="192.168.125.11"; CTRL2_IP="192.168.125.12"; CTRL3_IP="192.168.125.13"
        WORKER1_IP="192.168.125.21"
        NAME_PREFIX="cca-ha"
        VALUES_FILE="$SCRIPT_DIR/../deploy.ccv"
        ;;
    lan)
        VMHERD_DIR="$SCRIPT_DIR/../vm-ha-lan"
        CTRL1_IP="192.168.100.53"; CTRL2_IP="192.168.100.54"; CTRL3_IP="192.168.100.55"
        WORKER1_IP="192.168.100.56"
        NAME_PREFIX="cca-ha-lan"
        # Registry on testbed-100.77, reachable from the bridged VMs.
        VALUES_FILE="$SCRIPT_DIR/../e2e-lan.ccv"
        ;;
    *) echo "unknown HA_VM_SET=${HA_VM_SET} (vmherd or lan)" >&2; exit 2 ;;
esac
# vmherd keeps VM state per directory: point HA_VMHERD_DIR at the directory
# the running set was created from, or vmherd would address another set.
VMHERD_DIR="${HA_VMHERD_DIR:-$VMHERD_DIR}"

CTRL_IPS=("$CTRL1_IP" "$CTRL2_IP" "$CTRL3_IP")
CTRL_NAMES=("${NAME_PREFIX}-ctrl-1" "${NAME_PREFIX}-ctrl-2" "${NAME_PREFIX}-ctrl-3")
WORKER_NAMES=("${NAME_PREFIX}-worker-1")
ALL_NAMES=("${CTRL_NAMES[@]}" "${WORKER_NAMES[@]}")

ETCD_ENDPOINTS="https://${CTRL1_IP}:2379,https://${CTRL2_IP}:2379,https://${CTRL3_IP}:2379"

VMHERD_BIN="${VMHERD_BIN:-vmherd}"
VM_SSH_KEY="${SCRIPT_DIR}/.vmherd/id_ed25519"

SKIP_FAILOVER=false
for arg in "$@"; do
    case "$arg" in
        --skip-failover) SKIP_FAILOVER=true ;;
    esac
done

PASSED=0
FAILED=0
TOTAL=0

log()  { echo "[$(date '+%H:%M:%S')] $*"; }
pass() { log "  PASS: $*"; PASSED=$((PASSED + 1)); TOTAL=$((TOTAL + 1)); }
fail() { log "  FAIL: $*"; FAILED=$((FAILED + 1)); TOTAL=$((TOTAL + 1)); }

ssh_vm() {
    local vm_name="$1"; shift
    (cd "$VMHERD_DIR" && "$VMHERD_BIN" ssh "$vm_name" -- "$@")
}

scp_to_vm() {
    local vm_name="$1" local_path="$2" remote_path="$3"
    (cd "$VMHERD_DIR" && "$VMHERD_BIN" scp "$local_path" "${vm_name}:${remote_path}")
}

etcd_tls_flags() {
    echo "--cacert /etc/ccattler/pki/etcd-access-ca.pem --cert /etc/ccattler/pki/node-etcd-client-certificate.pem --key /etc/ccattler/pki/node-etcd-client-certificate-key.pem"
}

api_curl() {
    local ctrl_ip="$1" path="$2"
    local ctrl_name
    for index in "${!CTRL_IPS[@]}"; do
        if [[ "${CTRL_IPS[$index]}" == "$ctrl_ip" ]]; then
            ctrl_name="${CTRL_NAMES[$index]}"
            break
        fi
    done
    # Run on ctrl_ip's own host: its local admin token is valid only on that replica (M280 CR-H1).
    ssh_vm "$ctrl_name" "$(local_admin_curl_remote_command -sf "https://${ctrl_ip}:9770${path}")" 2>/dev/null
}

wait_for_condition() {
    local description="$1" timeout="$2"
    shift 2
    local deadline=$((SECONDS + timeout))
    while [[ $SECONDS -lt $deadline ]]; do
        if "$@" 2>/dev/null; then
            return 0
        fi
        sleep 3
    done
    return 1
}

# ============================================================
# Check 1: VM reachability
# ============================================================
log "Check 1: VM reachability"
for vm_name in "${ALL_NAMES[@]}"; do
    if ssh_vm "$vm_name" "true" 2>/dev/null; then
        pass "$vm_name reachable"
    else
        fail "$vm_name UNREACHABLE"
    fi
done

# ============================================================
# Check 2: etcd cluster health — all 3 members healthy
# ============================================================
log "Check 2: etcd cluster health"
ETCD_HEALTHY_COUNT=0
for index in "${!CTRL_NAMES[@]}"; do
    ctrl_name="${CTRL_NAMES[$index]}"
    ctrl_ip="${CTRL_IPS[$index]}"
    etcd_health_output=$(ssh_vm "$ctrl_name" "sudo ETCDCTL_API=3 etcdctl --endpoints https://${ctrl_ip}:2379 $(etcd_tls_flags) endpoint health" 2>&1 || true)
    if grep -q "is healthy" <<< "$etcd_health_output"; then
        pass "etcd on $ctrl_name healthy"
        ETCD_HEALTHY_COUNT=$((ETCD_HEALTHY_COUNT + 1))
    else
        fail "etcd on $ctrl_name NOT healthy: $(head -3 <<< "$etcd_health_output")"
    fi
done

if [[ "$ETCD_HEALTHY_COUNT" -ge 2 ]]; then
    pass "etcd quorum: $ETCD_HEALTHY_COUNT/3 healthy (quorum=2)"
else
    fail "etcd quorum LOST: only $ETCD_HEALTHY_COUNT/3 healthy"
fi

# Verify member list shows 3 members
MEMBER_COUNT=$(ssh_vm "${CTRL_NAMES[0]}" "sudo ETCDCTL_API=3 etcdctl --endpoints https://${CTRL1_IP}:2379 $(etcd_tls_flags) member list" 2>/dev/null | wc -l | tr -d ' ')
if [[ "$MEMBER_COUNT" -eq 3 ]]; then
    pass "etcd cluster has 3 members"
else
    fail "etcd cluster has $MEMBER_COUNT members (expected 3)"
fi

# ============================================================
# Check 3: cca-server API responds on all 3 ctrl nodes
# ============================================================
log "Check 3: cca-server API health"
for index in "${!CTRL_NAMES[@]}"; do
    ctrl_ip="${CTRL_IPS[$index]}"
    ctrl_name="${CTRL_NAMES[$index]}"
    if healthz_output=$(api_curl "$ctrl_ip" "/healthz") && grep -qi "ok\|healthy" <<<"$healthz_output"; then
        pass "cca-server on $ctrl_name serves API"
    else
        fail "cca-server on $ctrl_name NOT responding"
    fi
done

# ============================================================
# Check 4: leader election — exactly one controller leader
# ============================================================
log "Check 4: leader election"
LEADER_HOLDER=$(ssh_vm "${CTRL_NAMES[0]}" "sudo ETCDCTL_API=3 etcdctl --endpoints https://${CTRL1_IP}:2379 $(etcd_tls_flags) get /ccattler/leader/controlplane/holder --print-value-only" 2>/dev/null | tr -d '\n')
if [[ -n "$LEADER_HOLDER" ]]; then
    pass "leader elected: $LEADER_HOLDER"
else
    fail "no leader holder found in etcd"
fi

# ============================================================
# Check 5: node registration — every worker node alive
# ============================================================
log "Check 5: node registration"
STATUS_JSON=$(api_curl "${CTRL1_IP}" "/api/status" 2>/dev/null || echo "{}")
ALIVE_NODES=$(echo "$STATUS_JSON" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    nodes = data.get('nodes', [])
    alive = [n for n in nodes if n.get('state') == 'alive']
    print(len(alive))
except:
    print(0)
" 2>/dev/null || echo "0")
# Only workers run cca-agent (ha-deploy.yml), so only they register as nodes.
EXPECTED_NODES=${#WORKER_NAMES[@]}
if [[ "$ALIVE_NODES" -eq "$EXPECTED_NODES" ]]; then
    pass "all $EXPECTED_NODES worker node(s) alive"
elif [[ "$ALIVE_NODES" -ge 1 ]]; then
    fail "only $ALIVE_NODES/$EXPECTED_NODES worker nodes alive"
else
    fail "cannot read node status from API"
fi

# ============================================================
# Check 6: deploy test workload and verify placement
# ============================================================
log "Check 6: workload deployment"
scp_to_vm "${CTRL_NAMES[0]}" "$VALUES_FILE" "/tmp/e2e-values.ccv"
scp_to_vm "${CTRL_NAMES[0]}" "$SCRIPT_DIR/ha-test.cca" "/tmp/ha-test.cca"
ssh_vm "${CTRL_NAMES[0]}" "sudo /usr/local/bin/cca apply --values /tmp/e2e-values.ccv /tmp/ha-test.cca" \
    || fail "cca apply of ha-test.cca on ${CTRL_NAMES[0]} failed (see the error above)"
log "  Waiting for workload convergence (90s max)..."

workload_converged() {
    local status_json running_count
    for check_ip in "${CTRL_IPS[@]}"; do
        status_json=$(api_curl "$check_ip" "/api/status" 2>/dev/null) && break
    done
    running_count=$(echo "$status_json" | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    instances = data.get('instances', [])
    running = [i for i in instances if i.get('state') == 'running']
    print(len(running))
except:
    print(0)
" 2>/dev/null || echo "0")
    [[ "$running_count" -ge 5 ]]
}

if wait_for_condition "workload convergence" 90 workload_converged; then
    pass "5 instances running (3 whoami + 2 whoami-multiport)"
else
    fail "workload did not converge within 90s"
fi

# ============================================================
# Check 6b: ha:user-token-cross-replica (M283) — a user token minted on
# replica 1 works on replica 2 (one signing key in the keyring), and both
# replicas publish the same JWKS. The token is minted on replica 1's host into
# a root-only file and never leaves it: the remote root shell reads it into
# CCA_TOKEN and calls replica 2's API (the CLI sends no client certificate),
# so it is never printed, captured here or in an argv (as gate_tls_checks.sh).
# ============================================================
log "Check 6b: user token accepted by another replica (ha:user-token-cross-replica)"
HA_TOKEN_USER="e2e-ha-admin"                      # user with a direct cluster.admin grant
HA_TOKEN_FILE="/root/.cca-e2e-ha-admin-token"     # root-only token file on replica 1's host
CTRL1_CCA="$(local_admin_cca_remote_command "https://${CTRL1_IP}:9770" user delete "$HA_TOKEN_USER") >/dev/null 2>&1;"
CTRL1_CCA+=" $(local_admin_cca_remote_command "https://${CTRL1_IP}:9770" user create "$HA_TOKEN_USER") >/dev/null &&"
CTRL1_CCA+=" $(local_admin_cca_remote_command "https://${CTRL1_IP}:9770" role grant "user:${HA_TOKEN_USER}" --capability cluster.admin --scope cluster) >/dev/null &&"
CTRL1_CCA+=" sudo sh -c 'umask 077; $(local_admin_cca_remote_command "https://${CTRL1_IP}:9770" user token "$HA_TOKEN_USER" --ttl 1h)"
CTRL1_CCA+=" > $HA_TOKEN_FILE && test -s $HA_TOKEN_FILE'"
# \$(cat …) is expanded by the remote root shell on replica 1's host, never here.
CTRL2_STATUS="sudo sh -c 'CCA_TOKEN=\$(cat $HA_TOKEN_FILE) && export CCA_TOKEN \
    && CCA_API=https://${CTRL2_IP}:9770 /usr/local/bin/cca status >/dev/null 2>&1'"
# Every step is a condition, so a failure is counted and cleaned up below,
# never an abort under set -euo pipefail.
if ! ssh_vm "${CTRL_NAMES[0]}" "$CTRL1_CCA"; then
    fail "ha:user-token-cross-replica: no user token minted on ${CTRL_NAMES[0]}"
elif ssh_vm "${CTRL_NAMES[0]}" "$CTRL2_STATUS"; then
    pass "ha:user-token-cross-replica: token from ${CTRL_NAMES[0]} accepted by ${CTRL_NAMES[1]}"
else
    fail "ha:user-token-cross-replica: token from ${CTRL_NAMES[0]} refused by ${CTRL_NAMES[1]}"
fi
JWKS_CTRL1=$(api_curl "${CTRL1_IP}" "/oidc/jwks" || echo "ctrl-1 unreachable")
JWKS_CTRL2=$(api_curl "${CTRL2_IP}" "/oidc/jwks" || echo "ctrl-2 unreachable")
if [[ "$JWKS_CTRL1" == "$JWKS_CTRL2" && "$JWKS_CTRL1" == *'"kid"'* ]]; then
    pass "ha:user-token-cross-replica: /oidc/jwks identical on ${CTRL_NAMES[0]} and ${CTRL_NAMES[1]}"
else
    fail "ha:user-token-cross-replica: /oidc/jwks differs: ${JWKS_CTRL1} vs ${JWKS_CTRL2}"
fi
ssh_vm "${CTRL_NAMES[0]}" "sudo rm -f $HA_TOKEN_FILE; \
    $(local_admin_cca_remote_command "https://${CTRL1_IP}:9770" user delete "$HA_TOKEN_USER") >/dev/null 2>&1" || true

# ============================================================
# Check 7: VIP routing — curl whoami VIP from each worker node
# ============================================================
log "Check 7: VIP routing"
WHOAMI_VIP=$(api_curl "${CTRL1_IP}" "/api/status" 2>/dev/null | python3 -c "
import sys, json
try:
    data = json.load(sys.stdin)
    for entry in data.get('networking', []):
        if entry.get('service') == 'whoami' and entry.get('vip'):
            print(entry['vip'])
            break
except:
    pass
" 2>/dev/null || echo "")

if [[ -n "$WHOAMI_VIP" ]]; then
    pass "whoami VIP assigned: $WHOAMI_VIP"
    # VIP rules are installed by cca-agent, which runs only on workers.
    for vm_name in "${WORKER_NAMES[@]}"; do
        if vip_body=$(ssh_vm "$vm_name" "curl -sf --max-time 5 http://${WHOAMI_VIP}:80/" 2>/dev/null) \
            && grep -qi "hostname" <<<"$vip_body"; then
            pass "VIP reachable from $vm_name"
        else
            fail "VIP NOT reachable from $vm_name"
        fi
    done
else
    fail "whoami VIP not assigned"
fi

# ============================================================
# Check 8: control plane failover (destructive)
# ============================================================
if [[ "$SKIP_FAILOVER" == "true" ]]; then
    log "Check 8: SKIPPED (--skip-failover)"
else
    log "Check 8: control plane failover"

    # Find which ctrl is the leader and stop its cca-server
    LEADER_CTRL_NAME=""
    LEADER_CTRL_INDEX=""
    for index in "${!CTRL_NAMES[@]}"; do
        if [[ "${CTRL_NAMES[$index]}" == "$LEADER_HOLDER" || "$LEADER_HOLDER" == *"${CTRL_NAMES[$index]}"* ]]; then
            LEADER_CTRL_NAME="${CTRL_NAMES[$index]}"
            LEADER_CTRL_INDEX="$index"
            break
        fi
    done

    if [[ -z "$LEADER_CTRL_NAME" ]]; then
        # Leader holder might be an IP or unexpected format — try IP match
        for index in "${!CTRL_IPS[@]}"; do
            if [[ "$LEADER_HOLDER" == *"${CTRL_IPS[$index]}"* ]]; then
                LEADER_CTRL_NAME="${CTRL_NAMES[$index]}"
                LEADER_CTRL_INDEX="$index"
                break
            fi
        done
    fi

    if [[ -z "$LEADER_CTRL_NAME" ]]; then
        log "  WARNING: Could not match leader '$LEADER_HOLDER' to any ctrl, defaulting to ctrl-1"
        LEADER_CTRL_NAME="${CTRL_NAMES[0]}"
        LEADER_CTRL_INDEX=0
    fi

    log "  Stopping cca-server on leader: $LEADER_CTRL_NAME"
    ssh_vm "$LEADER_CTRL_NAME" "sudo systemctl stop cca-server" 2>/dev/null || true

    # Pick a surviving ctrl to check
    SURVIVOR_INDEX=$(( (LEADER_CTRL_INDEX + 1) % 3 ))
    SURVIVOR_NAME="${CTRL_NAMES[$SURVIVOR_INDEX]}"
    SURVIVOR_IP="${CTRL_IPS[$SURVIVOR_INDEX]}"

    log "  Waiting for new leader election on surviving nodes (30s)..."
    new_leader_elected() {
        local new_holder
        new_holder=$(ssh_vm "$SURVIVOR_NAME" "sudo ETCDCTL_API=3 etcdctl --endpoints https://${SURVIVOR_IP}:2379 $(etcd_tls_flags) get /ccattler/leader/controlplane/holder --print-value-only" 2>/dev/null | tr -d '\n')
        [[ -n "$new_holder" && "$new_holder" != "$LEADER_HOLDER" ]]
    }

    if wait_for_condition "new leader" 30 new_leader_elected; then
        NEW_LEADER=$(ssh_vm "$SURVIVOR_NAME" "sudo ETCDCTL_API=3 etcdctl --endpoints https://${SURVIVOR_IP}:2379 $(etcd_tls_flags) get /ccattler/leader/controlplane/holder --print-value-only" 2>/dev/null | tr -d '\n')
        pass "new leader elected: $NEW_LEADER (was: $LEADER_HOLDER)"
    else
        fail "no new leader elected within 30s"
    fi

    # Verify API still works on surviving nodes
    if healthz_output=$(api_curl "$SURVIVOR_IP" "/healthz" 2>/dev/null) \
        && grep -qi "ok\|healthy" <<<"$healthz_output"; then
        pass "API still healthy on $SURVIVOR_NAME after leader failover"
    else
        fail "API unhealthy on $SURVIVOR_NAME after leader failover"
    fi

    # Verify workloads still running
    if workload_converged; then
        pass "workloads still running after leader failover"
    else
        fail "workloads disrupted after leader failover"
    fi

    # Restart the stopped cca-server
    log "  Restarting cca-server on $LEADER_CTRL_NAME"
    ssh_vm "$LEADER_CTRL_NAME" "sudo systemctl start cca-server" 2>/dev/null
    sleep 5
    if healthz_output=$(api_curl "${CTRL_IPS[$LEADER_CTRL_INDEX]}" "/healthz" 2>/dev/null) \
        && grep -qi "ok\|healthy" <<<"$healthz_output"; then
        pass "$LEADER_CTRL_NAME rejoined cluster"
    else
        fail "$LEADER_CTRL_NAME did not rejoin after restart"
    fi
fi

# ============================================================
# Check 9: etcd member failure (destructive)
# ============================================================
if [[ "$SKIP_FAILOVER" == "true" ]]; then
    log "Check 9: SKIPPED (--skip-failover)"
else
    log "Check 9: etcd member failure"

    # Stop etcd on ctrl-3 (least likely to be leader)
    ETCD_VICTIM="${CTRL_NAMES[2]}"
    ETCD_VICTIM_IP="$CTRL3_IP"
    log "  Stopping etcd on $ETCD_VICTIM"
    # A stop that fails would make the quorum checks below pass without testing anything.
    if ! ssh_vm "$ETCD_VICTIM" "sudo systemctl stop etcd"; then
        fail "could not stop etcd on $ETCD_VICTIM; the quorum checks below are not meaningful"
    fi
    sleep 3

    # Verify quorum holds with 2/3 members (check via ctrl-1 or ctrl-2, not victim ctrl-3)
    QUORUM_OK=false
    for quorum_index in 0 1; do
        quorum_name="${CTRL_NAMES[$quorum_index]}"
        quorum_ip="${CTRL_IPS[$quorum_index]}"
        if etcd_health_output=$(ssh_vm "$quorum_name" \
            "sudo ETCDCTL_API=3 etcdctl --endpoints https://${quorum_ip}:2379 $(etcd_tls_flags) endpoint health" \
            2>/dev/null) && grep -q "is healthy" <<<"$etcd_health_output"; then
            QUORUM_OK=true
            break
        fi
    done
    if [[ "$QUORUM_OK" == "true" ]]; then
        pass "etcd quorum holds with 2/3 members"
    else
        fail "etcd quorum LOST after stopping one member"
    fi

    # Verify API still works on a surviving ctrl
    API_OK=false
    for api_index in 0 1; do
        if healthz_output=$(api_curl "${CTRL_IPS[$api_index]}" "/healthz" 2>/dev/null) \
            && grep -qi "ok\|healthy" <<<"$healthz_output"; then
            API_OK=true
            break
        fi
    done
    if [[ "$API_OK" == "true" ]]; then
        pass "API still works with 2/3 etcd members"
    else
        fail "API broken with 2/3 etcd members"
    fi

    # Restart etcd on victim
    log "  Restarting etcd on $ETCD_VICTIM"
    ssh_vm "$ETCD_VICTIM" "sudo systemctl start etcd" 2>/dev/null
    sleep 5

    # Verify it rejoins
    if etcd_health_output=$(ssh_vm "$ETCD_VICTIM" \
        "sudo ETCDCTL_API=3 etcdctl --endpoints https://${ETCD_VICTIM_IP}:2379 $(etcd_tls_flags) endpoint health" \
        2>/dev/null) && grep -q "is healthy" <<<"$etcd_health_output"; then
        pass "etcd member $ETCD_VICTIM rejoined cluster"
    else
        fail "etcd member $ETCD_VICTIM did not rejoin"
    fi
fi

# ============================================================
# Summary
# ============================================================
echo ""
log "========================================="
log "HA Test Results: $PASSED passed, $FAILED failed ($TOTAL total)"
log "========================================="

if [[ "$FAILED" -gt 0 ]]; then
    exit 1
fi
