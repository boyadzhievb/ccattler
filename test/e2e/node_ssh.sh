#!/usr/bin/env bash
# Remote-call helpers shared by cluster_test.sh, health_check.sh and the
# service-check self-test (M317). Uses from the caller: BAREMETAL (optional,
# default false), VMHERD_DIR and VMHERD_BIN for VMs, NODE_IPS, SSH_USER and
# fail for bare metal.

# ssh_vm runs a command on a node and passes its stdout, stderr and exit status
# through. Its stdin is /dev/null on both branches, so the remote command never
# consumes the caller's stdin (a `while read` list); callers cannot send data
# through stdin and must use another helper for that.
ssh_vm() {
    local vm_name="$1"; shift
    if [[ "${BAREMETAL:-false}" != "true" ]]; then
        (cd "$VMHERD_DIR" && "$VMHERD_BIN" ssh "$vm_name" -- "$@") < /dev/null
    else
        local ip="${NODE_IPS[$vm_name]}"
        [[ -n "$ip" ]] || fail "Unknown node: $vm_name (not in NODE_IPS)"
        ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "${SSH_USER}@${ip}" "$@" < /dev/null
    fi
}

# Succeeds when cca-agent is active on the node. Only agent nodes program the
# VIP data plane; the bare-metal control-plane node runs no agent.
vm_has_active_agent() {
    local vm_name="$1"
    local agent_state
    agent_state=$(ssh_vm "$vm_name" "systemctl is-active cca-agent 2>/dev/null" || echo "inactive")
    [[ "$agent_state" == "active" ]]
}
