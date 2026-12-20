#!/usr/bin/env bash
# Self-test for the per-service checks (M317, spec deploy-test-runs "The
# testbed's per-service checks reach every service"). It sources the real
# node_ssh.sh and service_checks.sh and runs them against fake `vmherd` and
# `ssh` commands that read ALL of their stdin on every call, as real ssh does,
# so a remote call that eats the caller's service list is detected.
# M335 adds cases for the endpoint readiness wait: the fake status API serves a
# different status JSON on each poll (by poll number, never by elapsed time).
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
PASSING_CASE_DEADLINE_SECONDS=3600   # a case expected to pass never reaches this
TIMEOUT_CASE_DEADLINE_SECONDS=1      # a case expected to time out ends within one second tick
DEFAULT_POLL_CAP=20                  # polls past this fail the case, so no case can spin to the deadline

# log, fail and warn are what the scripts define: fail exits, warn marks the health check unhealthy.
log() { echo "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }   # stderr, as in cluster_test.sh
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
        printf '%s\t%s\t%s\n' "$(cat "$FAKE_POLL_DIR/poll_count" 2>/dev/null || echo 0)" "$node" "${words[3]}" \
            >> "$FAKE_POLL_DIR/nc_polls"
        if [[ "${words[3]}" == "$FAKE_UNREACHABLE_VIP" && ( -z "$FAKE_UNREACHABLE_NODE" || "$node" == "$FAKE_UNREACHABLE_NODE" ) ]]; then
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

# fetch_cluster_status is the fake status API: poll N serves poll.N.json of the
# case directory (the last one once N is past the end). The poll number is kept
# in a file because each call runs in a command substitution subshell.
fetch_cluster_status() {
    local poll_number poll_file
    poll_number=$(( $(cat "$FAKE_POLL_DIR/poll_count" 2>/dev/null || echo 0) + 1 ))
    if [[ "$poll_number" -gt "$FAKE_POLL_CAP" ]]; then
        echo "FAKE POLL CAP EXCEEDED: more than $FAKE_POLL_CAP status polls" >&2
        kill -TERM "$FAKE_CASE_PID"   # end the case now: a failed fetch would only make the wait poll again
        return 1
    fi
    echo "$poll_number" > "$FAKE_POLL_DIR/poll_count"
    poll_file="$FAKE_POLL_DIR/poll.$poll_number.json"
    [[ -f "$poll_file" ]] || poll_file="$(printf '%s\n' "$FAKE_POLL_DIR"/poll.*.json | sort -V | tail -1)"
    cat "$poll_file"
}

# wait_then_check_vips runs Step 5.6's wait and then Step 5.7, the way
# cluster_test.sh calls them: a failed wait ends the run (set -e there).
wait_then_check_vips() {
    local ready_status_json
    ready_status_json=$(wait_for_ready_service_endpoints) || exit 1
    check_vip_reachability_and_dns "$ready_status_json"
}

# run_case_checks runs the named check functions in a subshell (fail exits) with
# the fakes, writing output, exit status and the call log under the case directory.
# Arguments: case name, BAREMETAL value, unreachable VIP (or "none"), functions...
run_case_checks() {
    local case_name="$1" baremetal="$2" unreachable_vip="$3"; shift 3
    local case_dir="$WORK_DIR/$case_name" check_function status_json
    mkdir -p "$case_dir"; : > "$case_dir/calls"; : > "$case_dir/nc_polls"
    status_json="$(cat "$STATUS_FILE")"
    (
        export FAKE_CALL_LOG="$case_dir/calls" FAKE_STATUS_FILE="$STATUS_FILE"
        export FAKE_UNREACHABLE_VIP="$unreachable_vip" FAKE_INACTIVE_NODE=ctrl
        export FAKE_UNREACHABLE_NODE="${CASE_UNREACHABLE_NODE:-}" FAKE_POLL_DIR="$case_dir"
        BAREMETAL="$baremetal"; VMHERD_DIR="$FAKE_BIN_DIR"; VMHERD_BIN="$FAKE_BIN_DIR/vmherd"
        if [[ "$baremetal" == "true" ]]; then
            FAKE_INACTIVE_NODE="${NODE_IPS[ctrl]}"; export FAKE_INACTIVE_NODE
        fi
        PATH="$FAKE_BIN_DIR:$PATH"
        VM_NAMES=("${NODE_NAMES[@]}"); ACTIVE_AGENT_NODE=worker-1
        HEALTHY=true; WARNINGS=0; VIP_RETRY_PAUSE_SECONDS=0
        # No sleeps in the self-test. The deadline is far beyond any case's polls, so whole-second SECONDS
        # ticks cannot time out a passing case; a timeout case sets CASE_READY_DEADLINE_SECONDS itself.
        ENDPOINT_READY_DEADLINE_SECONDS="${CASE_READY_DEADLINE_SECONDS:-$PASSING_CASE_DEADLINE_SECONDS}"
        ENDPOINT_READY_POLL_SECONDS=0
        FAKE_POLL_CAP="${CASE_POLL_CAP:-$DEFAULT_POLL_CAP}"; FAKE_CASE_PID=$BASHPID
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
    if grep -q 'FAKE POLL CAP EXCEEDED' "$case_dir/output"; then echo "the fake status API was polled past its cap"; fi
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

# write_poll_status writes the status the fake API serves on one poll.
# Arguments: case name, poll number, then one state per service in SERVICE_NAMES:
# ready (endpoint on the VIP port), noendpoint (desired 1, nothing running),
# novip (as noendpoint, and no VIP yet), zero (desired 0), wrongport (endpoint
# on a port other than the VIP port).
write_poll_status() {
    local case_name="$1" poll_number="$2" index state desired running has_vip endpoint_port instance_json
    shift 2
    mkdir -p "$WORK_DIR/$case_name"
    for index in "${!SERVICE_NAMES[@]}"; do
        state="$1"; shift
        desired=1; running=1; has_vip=true; endpoint_port="${SERVICE_PORTS[$index]}"
        instance_json='{"state":"running","startup":"started","readiness":"ready","status_reason":""}'
        case "$state" in
            noendpoint|novip)
                running=0; endpoint_port=0
                instance_json='{"state":"starting","startup":"failing","readiness":"unknown","status_reason":"startup probe failing"}'
                [[ "$state" == "novip" ]] && has_vip=false ;;
            zero) desired=0; running=0; endpoint_port=0; instance_json=null ;;
            wrongport) endpoint_port=$((endpoint_port + 1)) ;;
        esac
        jq -n --arg name "${SERVICE_NAMES[$index]}" --arg vip "${SERVICE_VIPS[$index]}" \
            --argjson port "${SERVICE_PORTS[$index]}" --argjson desired "$desired" --argjson running "$running" \
            --argjson hasVip "$has_vip" --argjson endpointPort "$endpoint_port" --argjson instance "$instance_json" '
            {service: {name: $name, desired: $desired, running: $running, ports: [$port]},
             network: (if $hasVip then {service: $name, vip: $vip, port: $port, dns: "\($name).cca.local"} else null end),
             endpoint: (if $endpointPort > 0 then {service: $name, instance_id: "\($name)-1", port: $endpointPort,
                        address: "10.100.0.5:\($endpointPort)"} else null end),
             instance: (if $instance == null then null else ({id: "\($name)-1", service: $name} + $instance) end)}'
    done | jq -s '{services: map(.service), networking: map(.network | select(. != null)),
                   endpoints: map(.endpoint | select(. != null)), instances: map(.instance | select(. != null))}' \
        > "$WORK_DIR/$case_name/poll.$poll_number.json"
}

# first_nc_poll prints the poll number during which the first nc call was made, or "none".
first_nc_poll() {
    if [[ -s "$WORK_DIR/$1/nc_polls" ]]; then head -1 "$WORK_DIR/$1/nc_polls" | cut -f1; else echo none; fi
}

# output_problems reads expectations on stdin and prints a problem line for each
# violated one: "+text" must be in the case output, "-text" must not be.
output_problems() {
    local case_name="$1" expectation
    while IFS= read -r expectation; do
        [[ -z "$expectation" ]] && continue
        if [[ "${expectation:0:1}" == "+" ]]; then
            grep -qF -- "${expectation:1}" "$WORK_DIR/$case_name/output" || echo "output lacks: ${expectation:1}"
        else
            ! grep -qF -- "${expectation:1}" "$WORK_DIR/$case_name/output" || echo "output has: ${expectation:1}"
        fi
    done
}

# vip_probe_calls prints the "node|nc command prefix" lines for the service at
# the given index, one per agent node.
vip_probe_calls() {
    local index="$1" node
    for node in "${AGENT_NODES[@]}"; do
        echo "$node|nc -zv -w5 ${SERVICE_VIPS[$index]} ${SERVICE_PORTS[$index]}"
    done
}

# case_wait_then_vips runs the wait and then the VIP check and reports the case.
# Arguments: case name, expected exit status, unreachable VIP, unreachable node,
# expected poll of the first nc call. The expected nc calls and output lines
# are read from the case's want_calls and want_output files.
case_wait_then_vips() {
    local case_name="$1" expected_status="$2" unreachable_vip="$3" unreachable_node="$4" expected_poll="$5" problems
    CASE_UNREACHABLE_NODE="$unreachable_node" run_case_checks "$case_name" false "$unreachable_vip" wait_then_check_vips
    problems="$(case_problems "$case_name" "$expected_status" < "$WORK_DIR/$case_name/want_calls")"
    [[ "$(first_nc_poll "$case_name")" == "$expected_poll" ]] \
        || problems+=$'\n'"first nc call on poll $(first_nc_poll "$case_name"), want $expected_poll"
    problems+=$'\n'"$(output_problems "$case_name" < "$WORK_DIR/$case_name/want_output")"
    report_case "$case_name" <<<"$(sed '/^$/d' <<<"$problems")"
}

# case_endpoint_delayed: the third service's endpoint appears on poll 3.
case_endpoint_delayed() {
    local case_name=endpoint-delayed
    write_poll_status $case_name 1 ready ready noendpoint
    write_poll_status $case_name 2 ready ready noendpoint
    write_poll_status $case_name 3 ready ready ready
    { vip_probe_calls 0; vip_probe_calls 1; vip_probe_calls 2; } > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+Endpoint ready: whoami" "+All VIPs reachable from all nodes" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name zero none "" 3
}

# case_endpoint_wrong_port: the third service's only endpoint is on another port on poll 1.
case_endpoint_wrong_port() {
    local case_name=endpoint-wrong-port
    write_poll_status $case_name 1 ready ready wrongport
    write_poll_status $case_name 2 ready ready ready
    vip_probe_calls 2 > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+Endpoint ready: whoami" "+Endpoint ready: db" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name zero none "" 2
}

# case_vip_allocated_late: the third service has no VIP on poll 1.
case_vip_allocated_late() {
    local case_name=vip-allocated-late
    write_poll_status $case_name 1 ready ready novip
    write_poll_status $case_name 2 ready ready ready
    { vip_probe_calls 0; vip_probe_calls 1; vip_probe_calls 2; } > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+Endpoint ready: whoami" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name zero none "" 2
}

# case_scaled_to_zero_not_awaited: the third service has desired 0; the wait is
# skipped for it (not reported ready) and its VIP is still probed from every agent node.
case_scaled_to_zero_not_awaited() {
    local case_name=scaled-to-zero-not-awaited
    write_poll_status $case_name 1 ready ready zero
    { vip_probe_calls 0; vip_probe_calls 1; vip_probe_calls 2; } > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+Endpoint waiting skipped for whoami: desired count is 0" "-Endpoint ready: whoami" \
        "+Endpoint ready: db" "+VIP ${SERVICE_VIPS[2]}:${SERVICE_PORTS[2]} (whoami) reachable from worker-1" \
        "+VIP ${SERVICE_VIPS[2]}:${SERVICE_PORTS[2]} (whoami) reachable from worker-2" \
        "-Endpoint readiness timeout" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name zero none "" 1
}

# case_endpoint_never_ready: desired 1, nothing running, never an endpoint.
case_endpoint_never_ready() {
    local case_name=endpoint-never-ready
    write_poll_status $case_name 1 ready ready noendpoint
    : > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+Endpoint readiness timeout after 1 s: whoami has no ready endpoint on VIP port 80" \
        "+desired 1, running 0" "+state=starting startup=failing readiness=unknown status_reason=startup probe failing" \
        "-unreachable" "-NOT reachable" "-DNAT" > "$WORK_DIR/$case_name/want_output"
    CASE_READY_DEADLINE_SECONDS=$TIMEOUT_CASE_DEADLINE_SECONDS CASE_POLL_CAP=1000000 \
        case_wait_then_vips $case_name nonzero none "" none
}

# case_vip_unreachable_after_ready: all endpoints ready; the third VIP fails from worker-2.
case_vip_unreachable_after_ready() {
    local case_name=vip-unreachable-after-ready
    write_poll_status $case_name 1 ready ready ready
    { vip_probe_calls 0; vip_probe_calls 1; vip_probe_calls 2; } > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+VIP unreachable although its endpoint was ready: whoami from worker-2" \
        "-whoami from worker-1" "-Endpoint readiness timeout" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name nonzero "$LAST_VIP" worker-2 1
}

# case_vip_unreachable_scaled_to_zero: the third service has desired 0 (its wait
# was skipped) and its VIP fails from worker-2: still a failure, worded as skipped.
case_vip_unreachable_scaled_to_zero() {
    local case_name=vip-unreachable-scaled-to-zero
    write_poll_status $case_name 1 ready ready zero
    { vip_probe_calls 0; vip_probe_calls 1; vip_probe_calls 2; } > "$WORK_DIR/$case_name/want_calls"
    printf '%s\n' "+whoami from worker-2 (endpoint wait skipped: desired count 0)" \
        "-VIP unreachable although its endpoint was ready: whoami" "-whoami from worker-1" \
        "-Endpoint readiness timeout" > "$WORK_DIR/$case_name/want_output"
    case_wait_then_vips $case_name nonzero "$LAST_VIP" worker-2 1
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
case_endpoint_delayed
case_endpoint_wrong_port
case_vip_allocated_late
case_scaled_to_zero_not_awaited
case_endpoint_never_ready
case_vip_unreachable_after_ready
case_vip_unreachable_scaled_to_zero

if [[ "$FAILURES" -gt 0 ]]; then
    echo "$FAILURES case(s) failed"
    exit 1
fi
echo "all cases passed"
