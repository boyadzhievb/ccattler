#!/usr/bin/env bash
# WordPress deploy checks (M231, spec deploy-test-runs "WordPress is a deploy
# workload"). Sourced by cluster_test.sh when the wordpress workload is
# deployed; uses its log, fail, ssh_vm, vm_has_active_agent, NODE_IPS, VM_NAMES,
# CCA_API and control_plane_api_curl. Every request is sent from one agent node
# (M312), so the check also runs where the control node has no agent.

WORDPRESS_READY_TIMEOUT=300    # seconds for MariaDB, WordPress and nginx to answer (first start initialises the database)
WORDPRESS_GATE_HOST="wordpress.home.arpa"
WORDPRESS_GATE_PORT=443        # agent --proxy-tls-listen port
WORDPRESS_RETRY_SECONDS=5      # pause between attempts

# wordpress_answer prints "<status> R<redirect URL> <WordPress markers in the
# body>" for a request sent from the given agent node (extra curl arguments
# after it). The R prefix keeps the field present when there is no redirect.
wordpress_answer() {
    local sender_node="$1"; shift
    ssh_vm "$sender_node" "curl -s -o /tmp/wordpress-check-body -w '%{http_code} R%{redirect_url}' --max-time 10 $*; \
        echo \" \$(grep -cE 'wp-content|wp-includes|wp-admin' /tmp/wordpress-check-body 2>/dev/null || true)\"" \
        2>/dev/null || echo "000 R 0"
}

# wordpress_is_answering reports whether an answer comes from WordPress: the
# fresh installation's 302 to wp-admin/install.php (or wp-login.php), or a 200
# page that references WordPress assets. nginx's own pages do neither.
wordpress_is_answering() {
    local answer_code="$1" redirect_url="$2" marker_count="$3"
    if [[ "$answer_code" == "302" ]]; then
        [[ "$redirect_url" == *"/wp-admin/install.php"* || "$redirect_url" == *"/wp-login.php"* ]]
        return
    fi
    [[ "$answer_code" == "200" && "${marker_count:-0}" -gt 0 ]]
}

# wordpress_wait_for retries one request until WordPress answers or the
# timeout passes; the request is sent from sender_node and description names
# what is being checked.
wordpress_wait_for() {
    local sender_node="$1" description="$2"; shift 2
    local deadline=$((SECONDS + WORDPRESS_READY_TIMEOUT)) answer_code="000" redirect_url="-" marker_count=0
    while [[ $SECONDS -lt $deadline ]]; do
        read -r answer_code redirect_url marker_count <<< "$(wordpress_answer "$sender_node" "$@")"
        redirect_url="${redirect_url#R}"
        if wordpress_is_answering "$answer_code" "$redirect_url" "$marker_count"; then
            log "  WordPress answers $answer_code ${redirect_url} through $description"
            return 0
        fi
        sleep "$WORDPRESS_RETRY_SECONDS"
    done
    fail "wordpress: no WordPress page through $description after ${WORDPRESS_READY_TIMEOUT}s (last: HTTP $answer_code, redirect '$redirect_url', WordPress markers $marker_count)"
}

# run_wordpress_checks checks the site through the nginx service VIP and
# through the gate on an agent node's :443 listener.
run_wordpress_checks() {
    log "Validating WordPress (VIP and gate)..."
    local networking_json nginx_vip nginx_port gate_node=""
    for vm in "${VM_NAMES[@]}"; do
        if vm_has_active_agent "$vm"; then
            gate_node="$vm"
            break
        fi
    done
    [[ -n "$gate_node" ]] || fail "wordpress: no node runs cca-agent to serve the gate"
    networking_json=$(control_plane_api_curl -sf -H "Accept: application/json" "${CCA_API}/api/status" 2>/dev/null || echo "{}")
    nginx_vip=$(echo "$networking_json" | jq -r '.networking[]? | select(.service == "nginx") | .vip' | head -1)
    nginx_port=$(echo "$networking_json" | jq -r '.networking[]? | select(.service == "nginx") | .port' | head -1)
    [[ -n "$nginx_vip" && "$nginx_vip" != "null" ]] || fail "wordpress: service nginx has no VIP in /api/status"
    wordpress_wait_for "$gate_node" "the nginx VIP ${nginx_vip}:${nginx_port} from ${gate_node}" \
        "http://${nginx_vip}:${nginx_port}/"
    wordpress_wait_for "$gate_node" "gate ${WORDPRESS_GATE_HOST} on ${gate_node}" \
        "-k --resolve ${WORDPRESS_GATE_HOST}:${WORDPRESS_GATE_PORT}:${NODE_IPS[$gate_node]} https://${WORDPRESS_GATE_HOST}/"
    log "WordPress checks PASSED"
}
