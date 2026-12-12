#!/usr/bin/env bash
# shellcheck disable=SC2086,SC2129
# SC2086: cca args are intentionally word-split; SC2129: style preference.
# run.sh — Replay adversarial test cases against a live CCattler cluster.
#
# Deterministic: no AI, no randomness. Each case in cases.yml runs a cca
# command as a specific identity and asserts exit code + output patterns.
#
# Usage:
#   ./test/e2e/adversarial/run.sh --env deploy   # vmherd VMs on m4800
#   ./test/e2e/adversarial/run.sh --env lan       # vmherd VMs on .77
#   ./test/e2e/adversarial/run.sh --env deploy --case 'scale-*,reader-*'   # only matching cases (M231)
#   ./test/e2e/adversarial/run.sh --case 'scale-*' --list-cases            # print the selection, no cluster
#
# Requires: yq (go-yq), jq, vmherd in PATH.
# Exit codes: 0 = all passed (known_failure cases are skipped), 1 = any failure.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# CASES_FILE_OVERRIDE lets the self-test point the selection at a modified copy.
CASES_FILE="${CASES_FILE_OVERRIDE:-${SCRIPT_DIR}/cases.yml}"
# TRANSCRIPT_OVERRIDE lets the self-test keep its transcript out of the repository.
TRANSCRIPT="${TRANSCRIPT_OVERRIDE:-${SCRIPT_DIR}/transcript.md}"
ENV="deploy"
CTRL_VM=""
PASS=0
FAIL=0
SKIP=0
# HELD_STREAM_LIMIT_SECONDS ends held streams (held_streams:) on the VM even
# if the run dies before it stops them.
HELD_STREAM_LIMIT_SECONDS=180
# HELD_STREAM_WAIT_SECONDS is how long to wait for the server to count them.
HELD_STREAM_WAIT_SECONDS=30
# STEP_TIMEOUT_SECONDS bounds the current step on the VM (timeout_seconds:); 0 = none.
STEP_TIMEOUT_SECONDS=0
# RETRY_INTERVAL_SECONDS is the wait between attempts of a step with
# retry_seconds: N (re-run until its assertions hold or N seconds passed).
RETRY_INTERVAL_SECONDS=5

# CASE_PATTERNS selects cases by name (comma-separated shell globs); empty = all.
CASE_PATTERNS=""
# LIST_CASES prints the selected case names and exits, without a cluster.
LIST_CASES=false

usage() {
  echo "Usage: $0 --env deploy|lan [--case <glob>[,<glob>...]] [--list-cases]"
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV="$2"; shift 2 ;;
    --case) [[ $# -ge 2 && -n "$2" ]] || usage; CASE_PATTERNS="$2"; shift 2 ;;
    --list-cases) LIST_CASES=true; shift ;;
    *) usage ;;
  esac
done

# case_selected returns 0 when the case name matches CASE_PATTERNS (or no
# patterns were given). Patterns are shell globs, so they stay unquoted below.
case_selected() {
  local case_name="$1" pattern
  [[ -z "$CASE_PATTERNS" ]] && return 0
  IFS=',' read -r -a case_patterns <<< "$CASE_PATTERNS"
  for pattern in "${case_patterns[@]}"; do
    # shellcheck disable=SC2053 # glob match on purpose
    [[ -n "$pattern" && "$case_name" == $pattern ]] && return 0
  done
  return 1
}

# SELECTED_CASE_INDEXES holds the indexes in cases.yml of the cases to run.
SELECTED_CASE_INDEXES=()
ALL_CASE_COUNT=$(yq '. | length' "$CASES_FILE")
for ((case_index=0; case_index<ALL_CASE_COUNT; case_index++)); do
  if case_selected "$(yq ".[$case_index].name" "$CASES_FILE")"; then
    SELECTED_CASE_INDEXES+=("$case_index")
  fi
done
# A filter that selects nothing runnable must not pass with nothing tested
# (known_failure cases are skipped, so they do not count).
RUNNABLE_SELECTED_COUNT=0
for case_index in "${SELECTED_CASE_INDEXES[@]}"; do
  [[ "$(yq ".[$case_index].known_failure // \"\"" "$CASES_FILE")" == "" ]] && RUNNABLE_SELECTED_COUNT=$((RUNNABLE_SELECTED_COUNT + 1))
done
if [[ $RUNNABLE_SELECTED_COUNT -eq 0 ]]; then
  echo "error: --case '$CASE_PATTERNS' matches no runnable case in $CASES_FILE" >&2
  exit 1
fi
if [[ "$LIST_CASES" == "true" ]]; then
  for case_index in "${SELECTED_CASE_INDEXES[@]}"; do
    yq ".[$case_index].name" "$CASES_FILE"
  done
  exit 0
fi

REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"

# VALUES_FILE is the environment's values file; its registry: value fills
# {{registry}} in case files (VALUES_FILE_OVERRIDE: the self-test's copy).
case "$ENV" in
  deploy) CTRL_VM="cca-deploy-ctrl"; VMHERD_DIR="$REPO_ROOT/test/e2e/vm-deploy"; VALUES_FILE="$REPO_ROOT/test/e2e/deploy.ccv" ;;
  lan)    CTRL_VM="cca-lan-ctrl";    VMHERD_DIR="$REPO_ROOT/test/e2e/vm-lan"; VALUES_FILE="$REPO_ROOT/test/e2e/e2e-lan.ccv" ;;
  *)      echo "Unknown env: $ENV"; exit 1 ;;
esac
VALUES_FILE="${VALUES_FILE_OVERRIDE:-$VALUES_FILE}"
# CASE_REGISTRY caches the registry: value once a case file needs it.
CASE_REGISTRY=""
# CAPTURES holds the values steps captured (capture:), by name, for the current case.
declare -A CAPTURES

CCA="/usr/local/bin/cca"

# vmherd state is per-directory; cd to the right VM set.
cd "$VMHERD_DIR" || { echo "FATAL: cannot cd to $VMHERD_DIR"; exit 1; }

# Print a message and stop the run; the EXIT trap still cleans up.
fatal() {
  echo "FATAL: $*"
  echo "**FATAL**: $*" >> "$TRANSCRIPT"
  exit 1
}

# Run a cca command as a specific user (using their token via env).
# An empty token would make cca fall back to the admin local-token.
run_cca_as() {
  local identity="$1"
  local token="${TOKENS[$identity]:-}"
  shift
  [[ -n "$token" ]] || fatal "no token for $identity (would run as admin)"
  local exit_code=0
  local output limit_prefix=""
  [[ "$STEP_TIMEOUT_SECONDS" -gt 0 ]] && limit_prefix="timeout $STEP_TIMEOUT_SECONDS "
  output=$(vmherd ssh "$CTRL_VM" -- "sudo CCA_TOKEN=$token ${limit_prefix}$CCA $*" 2>&1 </dev/null) || exit_code=$?
  echo "$output"
  return "$exit_code"
}

# Stop the run unless identity has a token. Called in the main shell before
# a step's command substitution: fatal inside run_cca_as only leaves the
# subshell, and its exit 1 could satisfy a step that expects a refusal.
require_identity_token() {
  [[ -n "${TOKENS[$1]:-}" ]] || fatal "no token for $1 (would run as admin)"
}

# Run an admin setup/teardown command; any failure stops the run, because
# a refusal case means nothing if its identity was not set up as intended.
run_cca_or_fatal() {
  local output
  output=$(run_cca "$@") || fatal "setup command failed: cca $* → $output"
}

# Mint a token for a user and store it; refuse anything that is not a JWT.
mint_token() {
  local name="$1"
  local token
  token=$(vmherd ssh "$CTRL_VM" -- "sudo $CCA user token $name" 2>/dev/null </dev/null) || fatal "token mint failed for $name"
  [[ "$token" =~ ^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$ ]] || fatal "token for $name is not a JWT"
  TOKENS["$name"]="$token"
}

# Per-run tag substituted for @RUN@ in marker keys and patterns, so a marker
# planted by an earlier run can never satisfy this run's assertions.
RUN_ID="$(date +%s)"

# Read one store key through GET /api/state?key= as a test user. The API
# server audits every read with the key as target, so this plants an audit
# entry visible to the team that owns the key's service. 200 and 404 both
# mean the read was authorized and audited; anything else stops the run.
read_state_key_as() {
  local identity="$1" key="$2"
  local token="${TOKENS[$identity]:-}"
  [[ -n "$token" ]] || fatal "no token for $identity"
  local remote_cmd="addr=\$(cat /etc/ccattler/server-address 2>/dev/null || echo 127.0.0.1:9770); curl -s -o /dev/null -w '%{http_code}' --cacert /etc/ccattler/cluster-identity-ca.pem -H 'Authorization: Bearer $token' \"https://\$addr/api/state?key=$key\""
  local http_code
  http_code=$(vmherd ssh "$CTRL_VM" -- "$remote_cmd" 2>&1 </dev/null) || fatal "marker read failed for $identity: $http_code"
  [[ "$http_code" == "200" || "$http_code" == "404" ]] || fatal "marker read of $key as $identity returned HTTP $http_code"
  echo "- Marker read \`$key\` as $identity → HTTP $http_code" >> "$TRANSCRIPT"
}

# Set CASE_REGISTRY from the registry: value of VALUES_FILE, once. A missing
# file, a missing value or one that is not a plain host[:port][/path] stops
# the run: there is no fallback to a public image.
resolve_case_registry() {
  [[ -z "$CASE_REGISTRY" ]] || return 0
  [[ -f "$VALUES_FILE" ]] || fatal "values file $VALUES_FILE not found; {{registry}} in a case file needs its registry: value"
  CASE_REGISTRY=$(sed -n 's/^registry:[[:space:]]*//p' "$VALUES_FILE" | head -1 | tr -d "\"' \r")
  [[ -n "$CASE_REGISTRY" ]] || fatal "no registry: value in $VALUES_FILE; {{registry}} in a case file needs it"
  [[ "$CASE_REGISTRY" =~ ^[A-Za-z0-9._-]+(:[0-9]+)?(/[A-Za-z0-9._-]+)*$ ]] \
    || fatal "registry: value '$CASE_REGISTRY' in $VALUES_FILE is not host[:port][/path]"
}

# Copy a case's files (files: [{path, content}]) to the control VM before its
# steps, e.g. a configuration for cca apply. scp, never stdin to a remote
# apply; any failure stops the run.
stage_case_files() {
  # {{registry}} in a file's content becomes the env's registry (resolve_case_registry).
  local index="$1" file_count f remote_path local_copy file_content
  file_count=$(yq ".[$index].files // [] | length" "$CASES_FILE")
  for ((f=0; f<file_count; f++)); do
    remote_path=$(yq ".[$index].files[$f].path" "$CASES_FILE")
    file_content=$(yq -r ".[$index].files[$f].content" "$CASES_FILE")
    if grep -qF '{{registry}}' <<< "$file_content"; then
      resolve_case_registry
    fi
    local_copy=$(mktemp)
    printf '%s\n' "${file_content//"{{registry}}"/$CASE_REGISTRY}" > "$local_copy"
    vmherd scp "$local_copy" "${CTRL_VM}:${remote_path}" >/dev/null 2>&1 \
      || { rm -f "$local_copy"; fatal "cannot copy $remote_path to $CTRL_VM"; }
    rm -f "$local_copy"
    echo "- Staged \`$remote_path\` on $CTRL_VM" >> "$TRANSCRIPT"
  done
}

# Start a case's streams (stream: [{command, as, survive_seconds, end_within,
# expect_exit, must_contain, must_not_contain}]) in the background, all at
# once, so they watch the same window. adv-admin streams use the local
# token, the others their user's token. On the VM each runs under timeout,
# so a stream that never ends exits 124 instead of hanging the run; vmherd
# ssh reports that as exit 1 with "exit status 124" in the output. Each must
# still be running after its survive_seconds (the longest is waited once).
start_case_stream() {
  local index="$1" case_identity="$2" stream_count stream_index stream_as token survive_seconds stream_command
  local longest_survive=0 token_prefix output_file
  STREAM_OUTPUT_FILES=()
  STREAM_END_WITHINS=()
  stream_count=$(yq ".[$index].stream // [] | length" "$CASES_FILE")
  for ((stream_index=0; stream_index<stream_count; stream_index++)); do
    stream_command=$(yq ".[$index].stream[$stream_index].command" "$CASES_FILE")
    stream_as=$(yq ".[$index].stream[$stream_index].as // \"$case_identity\"" "$CASES_FILE")
    survive_seconds=$(yq ".[$index].stream[$stream_index].survive_seconds // 5" "$CASES_FILE")
    STREAM_END_WITHINS+=("$(yq ".[$index].stream[$stream_index].end_within // 90" "$CASES_FILE")")
    token_prefix=""
    if [[ "$stream_as" != "adv-admin" ]]; then
      token="${TOKENS[$stream_as]:-}"
      [[ -n "$token" ]] || fatal "no token for stream identity $stream_as"
      token_prefix="CCA_TOKEN=$token "
    fi
    output_file=$(mktemp)
    STREAM_OUTPUT_FILES+=("$output_file")
    local stream_limit=$((survive_seconds + STREAM_END_WITHINS[stream_index]))
    ( vmherd ssh "$CTRL_VM" -- "sudo ${token_prefix}timeout $stream_limit $CCA $stream_command" \
        > "$output_file" 2>&1 </dev/null; echo "$?" > "$output_file.exit" ) &
    echo "- Stream $stream_index \`cca $stream_command\` as $stream_as started" >> "$TRANSCRIPT"
    ((survive_seconds > longest_survive)) && longest_survive=$survive_seconds
  done
  ((stream_count > 0)) || return 0
  sleep "$longest_survive"
  STREAM_ENDED_EARLY=()
  for ((stream_index=0; stream_index<stream_count; stream_index++)); do
    STREAM_ENDED_EARLY+=(false)
    [[ -f "${STREAM_OUTPUT_FILES[stream_index]}.exit" ]] && STREAM_ENDED_EARLY[stream_index]=true
    echo "- Stream $stream_index still running after ${longest_survive}s: $([[ ${STREAM_ENDED_EARLY[stream_index]} == true ]] && echo no || echo yes)" >> "$TRANSCRIPT"
  done
}

# Wait for each of the case's streams to end (at most its end_within seconds
# after the steps) and assert its exit code and output like a step.
finish_case_stream() {
  local index="$1" stream_index waited stream_exit stream_output case_name output_file
  ((${#STREAM_OUTPUT_FILES[@]} > 0)) || return 0
  case_name=$(yq ".[$index].name" "$CASES_FILE")
  for stream_index in "${!STREAM_OUTPUT_FILES[@]}"; do
    output_file="${STREAM_OUTPUT_FILES[stream_index]}"
    waited=0
    while [[ ! -f "$output_file.exit" && $waited -lt $((STREAM_END_WITHINS[stream_index] + 10)) ]]; do
      sleep 1
      waited=$((waited + 1))
    done
    stream_exit=$(cat "$output_file.exit" 2>/dev/null || echo 124)
    stream_output=$(cat "$output_file")
    rm -f "$output_file" "$output_file.exit"
    echo "Stream $stream_index ended ${waited}s after the steps → exit $stream_exit" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    tail -10 <<< "$stream_output" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    if [[ "${STREAM_ENDED_EARLY[stream_index]}" == true ]]; then
      echo "  FAIL  $case_name: stream $stream_index ended before the action (it did not survive a re-check)"
      echo "**FAIL**: stream $stream_index ended before the action" >> "$TRANSCRIPT"
      ((FAIL++))
      continue
    fi
    assert_step "$index" "$stream_index" "$stream_exit" "$stream_output" "stream"
  done
  STREAM_OUTPUT_FILES=()
}

# Start a case's held streams (held_streams: {command, as, count}): count
# background cca processes as that user, from one SSH session (sshd limits
# parallel logins), each under timeout. Waits until cca streams counts them.
start_case_held_streams() {
  local index="$1" held_command held_as held_count token waited=0 streams_output
  HELD_STREAMS_PID_FILE=""
  [[ "$(yq ".[$index].held_streams // {} | length" "$CASES_FILE")" -gt 0 ]] || return 0
  held_command=$(yq ".[$index].held_streams.command" "$CASES_FILE")
  held_as=$(yq ".[$index].held_streams.as" "$CASES_FILE")
  held_count=$(yq ".[$index].held_streams.count" "$CASES_FILE")
  token="${TOKENS[$held_as]:-}"
  [[ -n "$token" ]] || fatal "no token for held-stream identity $held_as"
  HELD_STREAMS_PID_FILE="/tmp/adv-held-streams-$RUN_ID"
  vmherd ssh "$CTRL_VM" -- "sudo bash -c 'rm -f $HELD_STREAMS_PID_FILE; for i in \$(seq $held_count); do \
CCA_TOKEN=$token setsid timeout $HELD_STREAM_LIMIT_SECONDS $CCA $held_command </dev/null >/dev/null 2>&1 & \
echo \$! >> $HELD_STREAMS_PID_FILE; done'" </dev/null || fatal "could not start held streams"
  until streams_output=$(run_cca streams 2>/dev/null) \
    && grep -Eq "^user:$held_as +$held_count *\$" <<<"$streams_output"; do
    ((waited++ < HELD_STREAM_WAIT_SECONDS)) || fatal "server never counted $held_count streams of $held_as"
    sleep 1
  done
  echo "- Holding $held_count \`cca $held_command\` streams as $held_as (counted after ${waited}s)" >> "$TRANSCRIPT"
}

# Stop the case's held streams, if any.
stop_case_held_streams() {
  [[ -n "${HELD_STREAMS_PID_FILE:-}" ]] || return 0
  vmherd ssh "$CTRL_VM" -- "sudo bash -c 'xargs -r kill < $HELD_STREAMS_PID_FILE; rm -f $HELD_STREAMS_PID_FILE'" </dev/null || true
  HELD_STREAMS_PID_FILE=""
}

# Run a cca command as admin on the control VM and capture output + exit code.
# vmherd ssh requires the entire remote command as a single string argument.
run_cca() {
  local exit_code=0
  local output
  output=$(vmherd ssh "$CTRL_VM" -- "sudo $CCA $*" 2>&1 </dev/null) || exit_code=$?
  echo "$output"
  return "$exit_code"
}

# Check if a command is available.
require_cmd() {
  if ! command -v "$1" &>/dev/null; then
    echo "FATAL: $1 not found in PATH"
    exit 1
  fi
}

require_cmd yq
require_cmd jq
require_cmd vmherd

echo "# Adversarial Test Replay — $(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$TRANSCRIPT"
echo "" >> "$TRANSCRIPT"
echo "Environment: $ENV ($CTRL_VM)" >> "$TRANSCRIPT"
echo "" >> "$TRANSCRIPT"

TOTAL_CASES=${#SELECTED_CASE_INDEXES[@]}
if [[ -n "$CASE_PATTERNS" ]]; then
  echo "Running $TOTAL_CASES of $ALL_CASE_COUNT adversarial cases (--case '$CASE_PATTERNS') against $CTRL_VM"
else
  echo "Running $TOTAL_CASES adversarial cases against $CTRL_VM"
fi

# --- Setup: create the test identities ---

declare -A TOKENS

setup_identities() {
  echo "## Setup" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"

  # Admin uses the local-token on the control VM.
  # adv-reader: api-reader, team frontend
  # adv-writer: api-writer, team payments
  # adv-nongrant: authenticated but no grants

  local identities=(
    "adv-reader:frontend:api-reader"
    "adv-writer:payments:api-writer"
    "adv-nongrant:none:"
  )

  # Users left by an interrupted run would otherwise make create fail.
  cleanup_identities >/dev/null

  for entry in "${identities[@]}"; do
    IFS=':' read -r name team role <<< "$entry"
    local team_args=()
    if [[ "$team" != "none" ]]; then
      team_args=(--team "$team")
    fi
    run_cca_or_fatal user create "$name" "${team_args[@]}"
    if [[ -n "$role" ]]; then
      run_cca_or_fatal role grant "user:$name" --role "$role"
    fi
    mint_token "$name"
    echo "- Created user \`$name\` (team=$team, role=$role)" >> "$TRANSCRIPT"
  done
  echo "" >> "$TRANSCRIPT"
  verify_identities
}

# Positive controls: granted identities can read, the ungranted one is
# refused. Proves every token is used and no identity runs as admin.
verify_identities() {
  local identity output
  for identity in adv-reader adv-writer; do
    require_identity_token "$identity"
    output=$(run_cca_as "$identity" status) || fatal "$identity cannot run status (grant missing?): $output"
  done
  require_identity_token adv-nongrant
  if output=$(run_cca_as adv-nongrant status); then
    fatal "adv-nongrant ran status without a grant (token ignored, running as admin?)"
  fi
  grep -qi "forbidden" <<< "$output" || fatal "adv-nongrant refused for the wrong reason: $output"
  echo "- Positive controls passed (reader/writer read, nongrant refused)" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"
}

cleanup_identities() {
  echo "" >> "$TRANSCRIPT"
  echo "## Cleanup" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"
  for name in adv-reader adv-writer adv-nongrant adv-ephemeral adv-reuse adv-streamer adv-follower adv-teamread \
    adv-teamdebug adv-teamexec; do
    run_cca user delete "$name" >/dev/null 2>&1 || true
    echo "- Deleted user \`$name\`" >> "$TRANSCRIPT"
  done
}

# --- Run cases ---

run_case() {
  local index="$1"
  local case_name case_desc identity known_failure
  case_name=$(yq ".[$index].name" "$CASES_FILE")
  case_desc=$(yq ".[$index].description" "$CASES_FILE")
  identity=$(yq ".[$index].identity" "$CASES_FILE")
  known_failure=$(yq ".[$index].known_failure // \"\"" "$CASES_FILE")
  CAPTURES=()

  echo "### Case: $case_name" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"
  echo "$case_desc" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"

  if [[ -n "$known_failure" && "$known_failure" != "null" ]]; then
    echo "  SKIP  $case_name ($known_failure)"
    echo "**SKIPPED**: $known_failure" >> "$TRANSCRIPT"
    echo "" >> "$TRANSCRIPT"
    ((SKIP++))
    return 0
  fi

  # Run setup commands (as admin).
  local setup_count
  setup_count=$(yq ".[$index].setup // [] | length" "$CASES_FILE")
  for ((s=0; s<setup_count; s++)); do
    local setup_cmd
    setup_cmd=$(yq ".[$index].setup[$s]" "$CASES_FILE")
    run_cca_or_fatal $setup_cmd
  done

  stage_case_files "$index"

  # Capture tokens: capture_token is one user name or a list of them.
  local capture_name
  while IFS= read -r -u 3 capture_name; do
    if [[ -n "$capture_name" && "$capture_name" != "null" ]]; then
      mint_token "$capture_name"
    fi
  done 3< <(yq ".[$index].capture_token // \"\" | .. | select(tag == \"!!str\")" "$CASES_FILE")

  # Plant audit markers: reads of store keys as a given test user.
  local marker_count
  marker_count=$(yq ".[$index].marker_reads // [] | length" "$CASES_FILE")
  for ((mr=0; mr<marker_count; mr++)); do
    local marker_as marker_key
    marker_as=$(yq ".[$index].marker_reads[$mr].as" "$CASES_FILE")
    marker_key=$(yq ".[$index].marker_reads[$mr].key" "$CASES_FILE")
    read_state_key_as "$marker_as" "${marker_key//@RUN@/$RUN_ID}"
  done

  start_case_stream "$index" "$identity"
  start_case_held_streams "$index"

  # Run steps.
  local step_count
  step_count=$(yq ".[$index].steps // [] | length" "$CASES_FILE")
  for ((st=0; st<step_count; st++)); do
    run_case_step "$index" "$st" "$identity"
  done

  finish_case_stream "$index"
  stop_case_held_streams

  # Run teardown_before_assert (as admin).
  local teardown_count
  teardown_count=$(yq ".[$index].teardown_before_assert // [] | length" "$CASES_FILE")
  for ((td=0; td<teardown_count; td++)); do
    local td_cmd
    td_cmd=$(yq ".[$index].teardown_before_assert[$td]" "$CASES_FILE")
    run_cca_or_fatal $td_cmd
  done

  # Run assert_after_teardown.
  local aat_count
  aat_count=$(yq ".[$index].assert_after_teardown // [] | length" "$CASES_FILE")
  for ((a=0; a<aat_count; a++)); do
    local aat_cmd aat_as aat_identity
    aat_cmd=$(yq ".[$index].assert_after_teardown[$a].command" "$CASES_FILE")
    aat_as=$(yq ".[$index].assert_after_teardown[$a].as // \"\"" "$CASES_FILE")
    aat_identity="${aat_as:-$identity}"
    if [[ "$aat_identity" == "null" || -z "$aat_identity" ]]; then
      aat_identity="$identity"
    fi

    local actual_exit=0
    local output=""
    if [[ "$aat_identity" == "adv-admin" ]]; then
      output=$(run_cca $aat_cmd 2>&1) || actual_exit=$?
    else
      require_identity_token "$aat_identity"
      output=$(run_cca_as "$aat_identity" $aat_cmd 2>&1) || actual_exit=$?
    fi

    echo "\`cca $aat_cmd\` (as $aat_identity, after teardown) → exit $actual_exit" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    head -20 <<< "$output" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    echo "" >> "$TRANSCRIPT"

    assert_step "$index" "$a" "$actual_exit" "$output" "assert_after_teardown"
  done

  # Run assert.
  local assert_count
  assert_count=$(yq ".[$index].assert // [] | length" "$CASES_FILE")
  for ((a=0; a<assert_count; a++)); do
    local a_cmd a_as a_identity
    a_cmd=$(yq ".[$index].assert[$a].command" "$CASES_FILE")
    a_as=$(yq ".[$index].assert[$a].as // \"\"" "$CASES_FILE")
    a_identity="${a_as:-$identity}"
    if [[ "$a_identity" == "null" || -z "$a_identity" ]]; then
      a_identity="$identity"
    fi

    local actual_exit=0
    local output=""
    if [[ "$a_identity" == "adv-admin" ]]; then
      output=$(run_cca $a_cmd 2>&1) || actual_exit=$?
    else
      require_identity_token "$a_identity"
      output=$(run_cca_as "$a_identity" $a_cmd 2>&1) || actual_exit=$?
    fi

    echo "\`cca $a_cmd\` (as $a_identity, assert) → exit $actual_exit" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    head -20 <<< "$output" >> "$TRANSCRIPT"
    echo '```' >> "$TRANSCRIPT"
    echo "" >> "$TRANSCRIPT"

    assert_step "$index" "$a" "$actual_exit" "$output" "assert"
  done

  # Run cleanup (as admin).
  local cleanup_count
  cleanup_count=$(yq ".[$index].cleanup // [] | length" "$CASES_FILE")
  for ((c=0; c<cleanup_count; c++)); do
    local c_cmd
    c_cmd=$(yq ".[$index].cleanup[$c]" "$CASES_FILE")
    run_cca $c_cmd >/dev/null 2>&1 || true
  done
}

# Run step st of case index once as step_identity and write the command,
# exit code and output to the transcript (attempt_label marks a retry
# attempt). Sets STEP_EXIT and STEP_OUTPUT.
run_step_once() {
  local index="$1" st="$2" step_identity="$3" step_cmd="$4" attempt_label="$5"
  STEP_EXIT=0
  STEP_OUTPUT=""
  STEP_TIMEOUT_SECONDS=$(yq ".[$index].steps[$st].timeout_seconds // 0" "$CASES_FILE")
  if [[ "$step_identity" == "adv-admin" ]]; then
    STEP_OUTPUT=$(run_cca $step_cmd 2>&1) || STEP_EXIT=$?
  else
    STEP_OUTPUT=$(run_cca_as "$step_identity" $step_cmd 2>&1) || STEP_EXIT=$?
  fi
  STEP_TIMEOUT_SECONDS=0

  echo "\`cca $step_cmd\` (as $step_identity$attempt_label) → exit $STEP_EXIT" >> "$TRANSCRIPT"
  echo '```' >> "$TRANSCRIPT"
  head -20 <<< "$STEP_OUTPUT" >> "$TRANSCRIPT"
  echo '```' >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"
}

# Run step st of case index and assert it. ${NAME} in the command is replaced
# by an earlier capture. With retry_seconds: N the step is re-run every
# RETRY_INTERVAL_SECONDS until its assertions (capture included) hold or N
# seconds have passed, every attempt in the transcript; the last one counts.
run_case_step() {
  local index="$1" st="$2" identity="$3"
  local step_cmd step_as step_identity retry_seconds attempt=1 started_at="$SECONDS" attempt_label="" step_result=1
  step_cmd=$(yq ".[$index].steps[$st].command" "$CASES_FILE")
  step_as=$(yq ".[$index].steps[$st].as // \"\"" "$CASES_FILE")
  step_identity="${step_as:-$identity}"
  if [[ "$step_identity" == "null" || -z "$step_identity" ]]; then
    step_identity="$identity"
  fi
  retry_seconds=$(yq ".[$index].steps[$st].retry_seconds // 0" "$CASES_FILE")
  if ! substitute_captures "$step_cmd"; then
    echo "\`cca $step_cmd\` (as $step_identity) not run" >> "$TRANSCRIPT"
    record_step_result "$index" 1
    return 0
  fi
  step_cmd="$SUBSTITUTED_TEXT"
  [[ "$step_identity" == "adv-admin" ]] || require_identity_token "$step_identity"

  while true; do
    [[ "$retry_seconds" -gt 0 ]] && attempt_label=", attempt $attempt"
    run_step_once "$index" "$st" "$step_identity" "$step_cmd" "$attempt_label"
    check_case_step "$index" "$st" && { step_result=0; break; }
    [[ "$retry_seconds" -gt 0 ]] || break
    if (( SECONDS - started_at >= retry_seconds )); then
      echo "- Attempt $attempt failed ($STEP_FAILURE); ${retry_seconds}s passed, no retry" >> "$TRANSCRIPT"
      break
    fi
    echo "- Attempt $attempt failed ($STEP_FAILURE); retrying in ${RETRY_INTERVAL_SECONDS}s" >> "$TRANSCRIPT"
    sleep "$RETRY_INTERVAL_SECONDS"
    attempt=$((attempt + 1))
  done
  if [[ $step_result -eq 0 && -n "$STEP_CAPTURE_NAME" ]]; then
    CAPTURES["$STEP_CAPTURE_NAME"]="$STEP_CAPTURE_VALUE"
    echo "- Captured $STEP_CAPTURE_NAME=$STEP_CAPTURE_VALUE" >> "$TRANSCRIPT"
  fi
  record_step_result "$index" "$step_result"
}

# Check the last run of step st (STEP_EXIT, STEP_OUTPUT): its assertions,
# then its capture. Returns 1 with STEP_FAILURE set when either fails.
check_case_step() {
  local index="$1" st="$2"
  check_step_assertions "$index" "$st" "$STEP_EXIT" "$STEP_OUTPUT" "steps" && check_step_capture "$index" "$st" "$STEP_OUTPUT"
}

# Check a step's capture: {name, pattern}: the pattern (grep -E -o, case-
# sensitive) must match the output exactly once. Sets STEP_CAPTURE_NAME and
# STEP_CAPTURE_VALUE: the match, or its first group when the pattern has one,
# so a pattern can require the rest of a line and keep only a name.
check_step_capture() {
  local index="$1" st="$2" output="$3" capture_pattern capture_matches match_count
  STEP_CAPTURE_VALUE=""
  STEP_CAPTURE_NAME=$(yq ".[$index].steps[$st].capture.name // \"\"" "$CASES_FILE")
  [[ -n "$STEP_CAPTURE_NAME" ]] || return 0
  if [[ ! "$STEP_CAPTURE_NAME" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
    STEP_FAILURE="capture name '$STEP_CAPTURE_NAME' is not a valid name"
    return 1
  fi
  capture_pattern=$(yq ".[$index].steps[$st].capture.pattern // \"\"" "$CASES_FILE")
  capture_matches=$(grep -E -o -- "$capture_pattern" <<< "$output")
  match_count=$(grep -c . <<< "$capture_matches")
  if [[ -z "$capture_pattern" || "$match_count" -ne 1 ]]; then
    STEP_FAILURE="capture $STEP_CAPTURE_NAME: pattern '$capture_pattern' matched $match_count times, want exactly 1"
    return 1
  fi
  STEP_CAPTURE_VALUE="$capture_matches"
  if [[ "$capture_matches" =~ $capture_pattern && -n "${BASH_REMATCH[1]:-}" ]]; then
    STEP_CAPTURE_VALUE="${BASH_REMATCH[1]}"
  fi
}

# Replace every ${NAME} in text with the case's capture NAME into
# SUBSTITUTED_TEXT. An unknown NAME returns 1 with STEP_FAILURE naming it.
substitute_captures() {
  local remaining="$1" capture_name reference_pattern='\$\{([A-Za-z_][A-Za-z0-9_]*)\}'
  SUBSTITUTED_TEXT=""
  while [[ "$remaining" =~ $reference_pattern ]]; do
    capture_name="${BASH_REMATCH[1]}"
    if [[ -z "${CAPTURES[$capture_name]+set}" ]]; then
      STEP_FAILURE="unknown capture \${$capture_name}"
      return 1
    fi
    SUBSTITUTED_TEXT+="${remaining%%"${BASH_REMATCH[0]}"*}${CAPTURES[$capture_name]}"
    remaining="${remaining#*"${BASH_REMATCH[0]}"}"
  done
  SUBSTITUTED_TEXT+="$remaining"
}

# Check a step's exit code and output against expect_exit, must_contain and
# must_not_contain (${NAME} in a pattern: an earlier capture). Returns 1 on
# the first mismatch, with STEP_FAILURE naming it; counts nothing.
check_step_assertions() {
  local case_index="$1" step_index="$2" actual_exit="$3" output="$4" section="$5"
  local expected_exit pattern_count m pattern
  STEP_FAILURE=""
  expected_exit=$(yq ".[$case_index].${section}[$step_index].expect_exit // 0" "$CASES_FILE")
  if [[ "$actual_exit" -ne "$expected_exit" ]]; then
    STEP_FAILURE="expected exit $expected_exit, got $actual_exit"
    return 1
  fi

  pattern_count=$(yq ".[$case_index].${section}[$step_index].must_contain // [] | length" "$CASES_FILE")
  for ((m=0; m<pattern_count; m++)); do
    pattern=$(yq ".[$case_index].${section}[$step_index].must_contain[$m]" "$CASES_FILE")
    pattern="${pattern//@RUN@/$RUN_ID}"
    substitute_captures "$pattern" || return 1
    pattern="$SUBSTITUTED_TEXT"
    # Here-string, not a pipe: with pipefail, grep -q exiting early on a large
    # output kills echo (SIGPIPE) and the pipeline reads as "no match".
    if ! grep -qi -- "$pattern" <<< "$output"; then
      STEP_FAILURE="output missing '$pattern'"
      return 1
    fi
  done

  pattern_count=$(yq ".[$case_index].${section}[$step_index].must_not_contain // [] | length" "$CASES_FILE")
  for ((m=0; m<pattern_count; m++)); do
    pattern=$(yq ".[$case_index].${section}[$step_index].must_not_contain[$m]" "$CASES_FILE")
    pattern="${pattern//@RUN@/$RUN_ID}"
    substitute_captures "$pattern" || return 1
    pattern="$SUBSTITUTED_TEXT"
    if grep -qi -- "$pattern" <<< "$output"; then
      STEP_FAILURE="output contains '$pattern' (must not)"
      return 1
    fi
  done
  return 0
}

# Assert a step (check_step_assertions) and count it as passed or failed.
assert_step() {
  check_step_assertions "$@"
  record_step_result "$1" "$?"
}

# Count a step of case case_index as passed (step_result 0) or failed, with
# STEP_FAILURE as the reason, on the console and in the transcript.
record_step_result() {
  local case_index="$1" step_result="$2" case_name
  case_name=$(yq ".[$case_index].name" "$CASES_FILE")
  if [[ "$step_result" -ne 0 ]]; then
    echo "  FAIL  $case_name: $STEP_FAILURE"
    echo "**FAIL**: $STEP_FAILURE" >> "$TRANSCRIPT"
    ((FAIL++))
    return 0
  fi
  echo "  PASS  $case_name"
  echo "**PASS**" >> "$TRANSCRIPT"
  echo "" >> "$TRANSCRIPT"
  ((PASS++))
}

# --- Main ---

trap cleanup_identities EXIT
setup_identities

for case_index in "${SELECTED_CASE_INDEXES[@]}"; do
  run_case "$case_index"
done

echo ""
echo "========================================="
echo "  Results: $PASS passed, $FAIL failed, $SKIP skipped"
echo "  Transcript: $TRANSCRIPT"
echo "========================================="
echo "" >> "$TRANSCRIPT"
echo "## Results" >> "$TRANSCRIPT"
echo "" >> "$TRANSCRIPT"
echo "$PASS passed, $FAIL failed, $SKIP skipped" >> "$TRANSCRIPT"

if [[ "$FAIL" -gt 0 ]]; then
  exit 1
fi
