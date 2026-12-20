#!/usr/bin/env bash
# Self-test for the per-service checks (M317, spec deploy-test-runs "The
# testbed's per-service checks reach every service"). It sources the real
# node_ssh.sh and service_checks.sh and runs them against fake `vmherd` and
# `ssh` commands that read ALL of their stdin on every call, as real ssh does,
# so a remote call that eats the caller's service list is detected.
# Runs without a cluster: ./test/e2e/service_loops_selftest.sh (needs jq).
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=test/e2e/node_ssh.sh
source "$SCRIPT_DIR/node_ssh.sh"
# shellcheck source=test/e2e/service_checks.sh
source "$SCRIPT_DIR/service_checks.sh"

WORK_DIR="$(mktemp -d)"
trap 'rm -r "$WORK_DIR"' EXIT
FAILURES=0                          # cases that failed
STATUS_FILE="$WORK_DIR/status.json" # cluster status the fakes answer DNS from
FAKE_BIN_DIR="$WORK_DIR/bin"        # holds the fake vmherd and ssh

# Three services: a non-HTTP database, an HTTP service on 8080 and whoami (the
# fast-start service) last, so a loop that stops early never reaches it.
SERVICE_NAMES=(db web whoami)
SERVICE_VIPS=(10.200.0.11 10.200.0.12 10.200.0.13)
SERVICE_PORTS=(5432 8080 80)
LAST_VIP="${SERVICE_VIPS[2]}"
NODE_NAMES=(ctrl worker-1 worker-2)   # ctrl runs no agent
AGENT_NODES=(worker-1 worker-2)
declare -A NODE_IPS=([ctrl]=192.0.2.10 [worker-1]=192.0.2.20 [worker-2]=192.0.2.30)
SSH_USER=tester

# log, fail and warn are what the scripts define: fail exits, warn marks the health check unhealthy.
log() { echo "$*"; }
fail() { log "FAIL: $*"; exit 1; }
warn() { log "  WARNING: $*"; HEALTHY=false; WARNINGS=$((WARNINGS + 1)); }

# write_status_file writes the three-service cluster status JSON.
write_status_file() {
    local index
    for index in "${!SERVICE_NAMES[@]}"; do
        jq -n --arg service "${SERVICE_NAMES[$index]}" --arg vip "${SERVICE_VIPS[$index]}" \
            --argjson port "${SERVICE_PORTS[$index]}" \
            '{service: $service, vip: $vip, port: $port, dns: "\($service).cca.local"}'
    done | jq -s '{networking: .}' > "$STATUS_FILE"
}

# write_fake_commands writes the fake remote answerer and the fake vmherd and
# ssh. Both fakes read all stdin first, log the call, then answer by the
# remote command's leading word; an unknown command is logged as UNANSWERED.
write_fake_commands() {
    mkdir -p "$FAKE_BIN_DIR"
    cat > "$FAKE_BIN_DIR/answer" <<'ANSWER'
#!/usr/bin/env bash
node="$1"; command="$2"
printf '%s\t%s\n' "$node" "$command" >> "$FAKE_CALL_LOG"
read -ra words <<<"$command"
case "${words[0]}" in
    systemctl)
        if [[ "$node" == "$FAKE_INACTIVE_NODE" ]]; then echo inactive; exit 3; fi
        echo active ;;
    nc)
        if [[ "${words[3]}" == "$FAKE_UNREACHABLE_VIP" ]]; then
            echo "nc: connect to ${words[3]} port ${words[4]} (tcp) timed out"; exit 1
        fi
        echo "Connection to ${words[3]} ${words[4]} port [tcp/*] succeeded!" ;;
    dig)
        jq -r --arg dns "${words[2]}" '.networking[] | select(.dns == $dns) | .vip' "$FAKE_STATUS_FILE" ;;
    curl)
        url="$(grep -o 'http://[^ ]*' <<<"$command")"; vip="${url#http://}"; vip="${vip%%:*}"
        if [[ "$vip" == "$FAKE_UNREACHABLE_VIP" ]]; then
            [[ "$command" == *" -w "* ]] && echo 000
            exit 7
        fi
        if [[ "$command" == *" -w "* ]]; then echo -n 200; else echo "Hostname: fake-container"; fi ;;
    timeout)
        if [[ "$command" == *"/dev/tcp/${FAKE_UNREACHABLE_VIP}/"* ]]; then echo no; else echo yes; fi ;;
    *)
        printf 'UNANSWERED\t%s\t%s\n' "$node" "$command" >> "$FAKE_CALL_LOG"
        exit 99 ;;
esac
ANSWER
    cat > "$FAKE_BIN_DIR/vmherd" <<'FAKE_VMHERD'
#!/usr/bin/env bash
# Fake `vmherd ssh <vm> -- <command>`: consumes all stdin like real ssh.
cat > /dev/null
exec "$(dirname "$0")/answer" "$2" "${@: -1}"
FAKE_VMHERD
    cat > "$FAKE_BIN_DIR/ssh" <<'FAKE_SSH'
#!/usr/bin/env bash
# Fake `ssh ... user@ip <command>`: consumes all stdin like real ssh.
cat > /dev/null
for argument in "${@:1:$#-1}"; do
    [[ "$argument" == *@* ]] && node="${argument#*@}"
done
exec "$(dirname "$0")/answer" "$node" "${@: -1}"
FAKE_SSH
    chmod +x "$FAKE_BIN_DIR/answer" "$FAKE_BIN_DIR/vmherd" "$FAKE_BIN_DIR/ssh"
}

# run_case_checks runs the named check functions in a subshell (fail exits) with
# the fakes, writing output, exit status and the call log under the case directory.
# Arguments: case name, BAREMETAL value, unreachable VIP (or "none"), functions...
run_case_checks() {
    local case_name="$1" baremetal="$2" unreachable_vip="$3"; shift 3
    local case_dir="$WORK_DIR/$case_name" check_function status_json
    mkdir -p "$case_dir"; : > "$case_dir/calls"
    status_json="$(cat "$STATUS_FILE")"
    (
        export FAKE_CALL_LOG="$case_dir/calls" FAKE_STATUS_FILE="$STATUS_FILE"
        export FAKE_UNREACHABLE_VIP="$unreachable_vip" FAKE_INACTIVE_NODE=ctrl
        BAREMETAL="$baremetal"; VMHERD_DIR="$FAKE_BIN_DIR"; VMHERD_BIN="$FAKE_BIN_DIR/vmherd"
        if [[ "$baremetal" == "true" ]]; then
            FAKE_INACTIVE_NODE="${NODE_IPS[ctrl]}"; export FAKE_INACTIVE_NODE
        fi
        PATH="$FAKE_BIN_DIR:$PATH"
        VM_NAMES=("${NODE_NAMES[@]}"); ACTIVE_AGENT_NODE=worker-1
        HEALTHY=true; WARNINGS=0; VIP_RETRY_PAUSE_SECONDS=0
        for check_function in "$@"; do "$check_function" "$status_json"; done
        echo "HEALTHY=$HEALTHY"
    ) > "$case_dir/output" 2>&1
    echo $? > "$case_dir/status"
}

# node_identity prints how a node appears in the call log: its name for vmherd, its IP for ssh.
node_identity() {
    if [[ "$1" == "true" ]]; then echo "${NODE_IPS[$2]}"; else echo "$2"; fi
}

# case_problems prints one line per violated expectation for the case directory.
# Arguments: case name, expected exit status ("zero" or "nonzero"), then
# "calls" lines "node|prefix" (a call that must be in the log) are read from stdin.
case_problems() {
    local case_name="$1" expected_status="$2"
    local case_dir="$WORK_DIR/$case_name" status expected_node expected_prefix
    status="$(cat "$case_dir/status")"
    if [[ "$expected_status" == "zero" && "$status" != "0" ]]; then echo "exit status $status, want 0"; fi
    if [[ "$expected_status" == "nonzero" && "$status" == "0" ]]; then echo "exit status 0, want non-zero"; fi
    if grep -q '^UNANSWERED' "$case_dir/calls"; then echo "a call the fakes cannot answer: $(grep -m1 '^UNANSWERED' "$case_dir/calls")"; fi
    while IFS='|' read -r expected_node expected_prefix; do
        [[ -z "$expected_node" ]] && continue
        grep -qF -- "${expected_node}"$'\t'"${expected_prefix}" "$case_dir/calls" \
            || echo "call not made: $expected_node: $expected_prefix"
    done
}

# every_service_expected_calls prints the "node|command prefix" lines that every
# service must produce when all checks run. Argument: BAREMETAL value.
every_service_expected_calls() {
    local baremetal="$1" index node vip port
    for index in "${!SERVICE_NAMES[@]}"; do
        vip="${SERVICE_VIPS[$index]}"; port="${SERVICE_PORTS[$index]}"
        for node in "${AGENT_NODES[@]}"; do
            echo "$(node_identity "$baremetal" "$node")|nc -zv -w5 $vip $port"
        done
        for node in "${NODE_NAMES[@]}"; do
            echo "$(node_identity "$baremetal" "$node")|dig +short ${SERVICE_NAMES[$index]}.cca.local"
        done
        # Check 9 sends one request per service from the active agent node.
        echo "$(node_identity "$baremetal" worker-1)|curl -sf -o /dev/null -w '%{http_code}' --connect-timeout 5 http://$vip:$port/"
    done
    for index in 1 2; do   # the two HTTP-port services, from both agent nodes
        for node in "${AGENT_NODES[@]}"; do
            echo "$(node_identity "$baremetal" "$node")|curl -sf -o /dev/null -w '%{http_code}' --connect-timeout 5 http://${SERVICE_VIPS[$index]}:${SERVICE_PORTS[$index]}/"
        done
    done
}

# every_service_expected_output prints the log lines every check must report
# for every service (spec: each check reports its result for every service).
# Node names here are VM names even on bare metal: only the call log has IPs.
every_service_expected_output() {
    local index node vip port name
    for index in "${!SERVICE_NAMES[@]}"; do
        name="${SERVICE_NAMES[$index]}"; vip="${SERVICE_VIPS[$index]}"; port="${SERVICE_PORTS[$index]}"
        for node in "${AGENT_NODES[@]}"; do
            echo "VIP $vip:$port ($name) reachable from $node"
        done
        for node in "${NODE_NAMES[@]}"; do
            echo "DNS $name.cca.local -> $vip (correct) from $node"
        done
        echo "$name ($vip:$port): HTTP 200 — ok"   # Check 9
    done
    for index in 1 2; do   # the two HTTP-port services, from each agent node
        for node in "${AGENT_NODES[@]}"; do
            echo "HTTP 200 from $node -> ${SERVICE_NAMES[$index]} (${SERVICE_VIPS[$index]}:${SERVICE_PORTS[$index]})"
        done
    done
}

# missing_output_lines reads expected log lines on stdin and prints one problem
# line for each that is not in the case's output. Argument: case name.
missing_output_lines() {
    local case_name="$1" expected_line
    while IFS= read -r expected_line; do
        grep -qF -- "$expected_line" "$WORK_DIR/$case_name/output" || echo "output lacks: $expected_line"
    done
}

# report_case prints PASS or FAIL with the problems and output for a case.
# Arguments: case name, then the problem lines on stdin.
report_case() {
    local case_name="$1" problems
    problems="$(cat)"
    if [[ -z "$problems" ]]; then
        echo "PASS  $case_name"
    else
        echo "FAIL  $case_name"
        printf '        %s\n' "${problems//$'\n'/$'\n        '}"
        sed 's/^/        output: /' "$WORK_DIR/$case_name/output"
        sed 's/^/        calls:  /' "$WORK_DIR/$case_name/calls"
        FAILURES=$((FAILURES + 1))
    fi
}

# case_every_service runs all three checks and expects every service to be reached.
# Arguments: case name, BAREMETAL value.
case_every_service() {
    local case_name="$1" baremetal="$2"
    run_case_checks "$case_name" "$baremetal" none \
        check_vip_reachability_and_dns check_http_through_vips check_endpoint_reachability
    # Process substitution, not a pipe: report_case must run in this shell so its FAILURES count survives.
    report_case "$case_name" < <(
        every_service_expected_calls "$baremetal" | case_problems "$case_name" zero
        every_service_expected_output | missing_output_lines "$case_name"
    )
}

# case_last_failure expects the named check to flag the unreachable last service.
# Arguments: case name, check function, exit status, expected output line, optional second line.
case_last_failure() {
    local case_name="$1" check_function="$2" expected_status="$3" expected_line="$4" second_line="${5:-}" problems
    run_case_checks "$case_name" false "$LAST_VIP" "$check_function"
    problems="$(case_problems "$case_name" "$expected_status" </dev/null)"
    grep -qF -- "$expected_line" "$WORK_DIR/$case_name/output" || problems+=$'\n'"output lacks: $expected_line"
    if [[ -n "$second_line" ]]; then
        grep -qF -- "$second_line" "$WORK_DIR/$case_name/output" || problems+=$'\n'"output lacks: $second_line"
    fi
    report_case "$case_name" <<<"${problems#$'\n'}"
}

if ! command -v jq >/dev/null; then echo "FAIL  jq is required"; exit 1; fi
write_status_file
write_fake_commands
case_every_service every-service-vmherd false
case_every_service every-service-baremetal true
case_last_failure last-vip-unreachable check_vip_reachability_and_dns nonzero \
    "WARNING: VIP $LAST_VIP:80 (whoami) NOT reachable from worker-1"
case_last_failure last-endpoint-unreachable check_endpoint_reachability zero \
    "1 endpoint(s) unreachable" "HEALTHY=false"
case_last_failure last-fast-start-http-fails check_http_through_vips nonzero \
    "FAIL: Fast-start service HTTP check failed"

if [[ "$FAILURES" -gt 0 ]]; then
    echo "$FAILURES case(s) failed"
    exit 1
fi
echo "all cases passed"
