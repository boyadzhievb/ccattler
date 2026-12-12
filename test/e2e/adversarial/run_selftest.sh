#!/usr/bin/env bash
# Self-test for run.sh case selection (M231, spec deploy-test-runs "Replay
# cases can be selected by name"), and of the step fields retry_seconds and
# capture and of {{registry}} in case files (M311). No cluster needed:
# selection uses --list-cases, the rest a fake vmherd on PATH.
# Needs yq and jq, like run.sh.
#   ./test/e2e/adversarial/run_selftest.sh
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
RUN_SCRIPT="$SCRIPT_DIR/run.sh"
FAILURES=0

# expect_equal compares an actual value with the expected one and counts failures.
expect_equal() {
  local description="$1" actual="$2" expected="$3"
  if [[ "$actual" != "$expected" ]]; then
    echo "FAIL  $description: got '$actual', want '$expected'"
    FAILURES=$((FAILURES + 1))
  else
    echo "PASS  $description"
  fi
}

all_case_count=$(yq '. | length' "$SCRIPT_DIR/cases.yml")
expect_equal "no filter selects every case" "$("$RUN_SCRIPT" --list-cases | wc -l | tr -d ' ')" "$all_case_count"
expect_equal "scale-* selects the two scale cases" "$("$RUN_SCRIPT" --case 'scale-*' --list-cases | tr '\n' ' ')" \
  "scale-undeclared-service scale-upper-bound "
expect_equal "two patterns" "$("$RUN_SCRIPT" --case 'scale-upper-bound,gc-requires-admin' --list-cases | sort | tr '\n' ' ')" \
  "gc-requires-admin scale-upper-bound "

"$RUN_SCRIPT" --case 'no-such-case-*' --list-cases >/dev/null 2>&1
expect_equal "pattern matching nothing fails" "$?" "1"
"$RUN_SCRIPT" --case >/dev/null 2>&1
expect_equal "--case without a value fails" "$?" "1"
"$RUN_SCRIPT" --case '' --list-cases >/dev/null 2>&1
expect_equal "--case with an empty value fails" "$?" "1"

# A filter that matches only known_failure cases runs nothing, so it must fail.
known_failure_cases=$(mktemp)
yq '.[0].known_failure = "self-test"' "$SCRIPT_DIR/cases.yml" > "$known_failure_cases"
first_case_name=$(yq '.[0].name' "$SCRIPT_DIR/cases.yml")
CASES_FILE_OVERRIDE="$known_failure_cases" "$RUN_SCRIPT" --case "$first_case_name" --list-cases >/dev/null 2>&1
expect_equal "filter matching only a known_failure case fails" "$?" "1"
rm -f "$known_failure_cases"

# --- retry_seconds, capture, {{registry}} (M311): run.sh against a fake vmherd, no cluster ---
retry_dir=$(mktemp -d)
cat > "$retry_dir/vmherd" <<'FAKE_VMHERD'
#!/usr/bin/env bash
# Fake vmherd: answers run.sh's remote cca commands. scp copies the staged
# file into SELFTEST_STAGED_DIR. Token mint → a JWT-shaped token;
# adv-nongrant's status → forbidden; "selftest-attempt" counts its attempts in
# SELFTEST_ATTEMPTS_FILE (pass-on-third passes from the third, capture-on-third
# prints a running row from the third); "selftest-rows" prints instance rows;
# "selftest-echo" echoes its argument; "selftest-whoami" prints the token it
# ran with; everything else succeeds silently. Like ssh, it reads stdin.
if [[ "$1" == "scp" ]]; then
  cp "$2" "$SELFTEST_STAGED_DIR/$(basename "${3#*:}")"
  exit 0
fi
[[ "$1" == "ssh" ]] || exit 0
cat > /dev/null
remote_command="${*: -1}"
case "$remote_command" in
  *"cca user token "*) echo "selftest.${remote_command##* }.token" ;;
  *"selftest-attempt"*)
    attempt_count=$(( $(cat "$SELFTEST_ATTEMPTS_FILE" 2>/dev/null || echo 0) + 1 ))
    echo "$attempt_count" > "$SELFTEST_ATTEMPTS_FILE"
    if [[ "$remote_command" == *"capture-on-third"* ]]; then
      [[ $attempt_count -ge 3 ]] && echo "adv-y-0123456789  1/1  running  0  1m" || echo "adv-y-0123456789  0/1  pulling  0  1m"
      exit 0
    fi
    if [[ "$remote_command" == *"pass-on-third"* && $attempt_count -ge 3 ]]; then
      echo "ready after $attempt_count attempts"
      exit 0
    fi
    echo "not ready (attempt $attempt_count)"
    exit 1 ;;
  *"selftest-rows two"*) printf 'CONTAINER  READY  STATUS\nadv-x-0123456789  1/1  running\nadv-x-abcdef0123  1/1  running\n' ;;
  *"selftest-rows"*) printf 'CONTAINER  READY  STATUS\nadv-x-0123456789  1/1  running\nadv-z-0123456789  0/1  pulling\n' ;;
  *"selftest-echo "*) echo "got ${remote_command##*selftest-echo }" ;;
  *"selftest-whoami"*) used_token="${remote_command#*CCA_TOKEN=}"; echo "token ${used_token%% *}" ;;
  *"adv-nongrant"*" status"*) echo "forbidden: no grant"; exit 1 ;;
  *) exit 0 ;;
esac
FAKE_VMHERD
chmod +x "$retry_dir/vmherd"
mkdir "$retry_dir/staged"
printf 'registry: selftest.registry:5000\n' > "$retry_dir/values.ccv"
printf '# no registry here\n' > "$retry_dir/values-without-registry.ccv"
# Attempts run at 0, 5 and 10 s: 30 s lets the third pass; 7 s ends after the third.
cat > "$retry_dir/cases.yml" <<'RETRY_CASES'
- name: selftest-retry-passes-on-third-attempt
  description: "a step that passes on its third attempt"
  identity: adv-reader
  steps:
    - command: "selftest-attempt pass-on-third"
      retry_seconds: 30
      must_contain: ["ready after 3 attempts"]
- name: selftest-retry-fails-at-deadline
  description: "a step that never passes fails once retry_seconds have passed"
  identity: adv-reader
  steps:
    - command: "selftest-attempt never"
      retry_seconds: 7
      must_contain: ["ready"]
- name: selftest-capture-used-later
  description: "one match is captured (its group) and used in a later command and pattern"
  identity: adv-reader
  steps:
    - command: "selftest-rows"
      capture: {name: X_CONTAINER, pattern: "^(adv-x-[0-9a-f]{10})[[:space:]]+1/1[[:space:]]+running"}
    - command: "selftest-echo ${X_CONTAINER}"
      must_contain: ["^got ${X_CONTAINER}$"]
- name: selftest-capture-no-match
  description: "a capture without a match fails the step"
  identity: adv-reader
  steps:
    - command: "selftest-rows"
      capture: {name: Z_CONTAINER, pattern: "^(adv-z-[0-9a-f]{10})[[:space:]]+1/1[[:space:]]+running"}
- name: selftest-capture-two-matches
  description: "a capture with two matches fails the step"
  identity: adv-reader
  steps:
    - command: "selftest-rows two"
      capture: {name: X_CONTAINER, pattern: "^(adv-x-[0-9a-f]{10})[[:space:]]+1/1[[:space:]]+running"}
- name: selftest-capture-on-a-later-attempt
  description: "a retried step goes on until its capture matches"
  identity: adv-reader
  steps:
    - command: "selftest-attempt capture-on-third"
      retry_seconds: 30
      capture: {name: Y_CONTAINER, pattern: "^(adv-y-[0-9a-f]{10})[[:space:]]+1/1[[:space:]]+running"}
    - command: "selftest-echo ${Y_CONTAINER}"
      must_contain: ["^got adv-y-0123456789$"]
- name: selftest-capture-unknown-name
  description: "a command naming an unknown capture fails without running"
  identity: adv-reader
  steps:
    - command: "selftest-echo ${NEVER_CAPTURED}"
- name: selftest-registry-file
  description: "{{registry}} in a case file becomes the values file's registry"
  identity: adv-reader
  files:
    - path: /tmp/selftest-registry.cca
      content: |
        image "{{registry}}/nginx:1.27"
  steps:
    - command: "status"
- name: selftest-two-captured-tokens
  description: "both users of a capture_token list get a token, and each step runs with its own"
  identity: adv-reader
  capture_token: [selftest-first, selftest-second]
  steps:
    - command: "selftest-whoami"
      as: selftest-first
      must_contain: ["^token selftest.selftest-first.token$"]
    - command: "selftest-whoami"
      as: selftest-second
      must_contain: ["^token selftest.selftest-second.token$"]
- name: selftest-step-without-token
  description: "a step whose identity has no token stops the run instead of passing on exit 1"
  identity: adv-reader
  steps:
    - command: "selftest-echo refused"
      as: selftest-tokenless
      expect_exit: 1
RETRY_CASES

# run_selftest_case runs one case of the self-test cases through run.sh with
# the fake vmherd first on PATH and values_file as the values file, and prints
# run.sh's exit code.
run_selftest_case() {
  local case_name="$1" values_file="${2:-$retry_dir/values.ccv}"
  rm -f "$retry_dir/attempts" "$retry_dir/transcript.md" "$retry_dir/run-output" "$retry_dir/staged/"*
  PATH="$retry_dir:$PATH" CASES_FILE_OVERRIDE="$retry_dir/cases.yml" TRANSCRIPT_OVERRIDE="$retry_dir/transcript.md" \
    VALUES_FILE_OVERRIDE="$values_file" SELFTEST_ATTEMPTS_FILE="$retry_dir/attempts" SELFTEST_STAGED_DIR="$retry_dir/staged" \
    "$RUN_SCRIPT" --env deploy --case "$case_name" > "$retry_dir/run-output" 2>&1 < /dev/null
  echo "$?"
}

# transcript_count prints how many transcript lines match an extended regex.
transcript_count() {
  grep -cE -- "$1" "$retry_dir/transcript.md"
}

expect_equal "retry: a step passing on its third attempt passes" "$(run_selftest_case selftest-retry-passes-on-third-attempt)" "0"
expect_equal "retry: it ran three attempts" "$(cat "$retry_dir/attempts")" "3"
expect_equal "retry: every attempt is in the transcript" \
  "$(transcript_count '^.cca selftest-attempt pass-on-third. \(as adv-reader, attempt [0-9]+\) → exit')" "3"
expect_equal "retry: a step that never passes fails" "$(run_selftest_case selftest-retry-fails-at-deadline)" "1"
expect_equal "retry: attempts stop at the deadline" "$(cat "$retry_dir/attempts")" "3"
expect_equal "retry: the transcript records the deadline" \
  "$(transcript_count '^- Attempt 3 failed \(expected exit 0, got 1\); 7s passed, no retry$')" "1"

expect_equal "capture: one match is used by a later step" "$(run_selftest_case selftest-capture-used-later)" "0"
expect_equal "capture: the group alone is captured and in the transcript" \
  "$(transcript_count '^- Captured X_CONTAINER=adv-x-0123456789$')" "1"
expect_equal "capture: the later command got the value" "$(transcript_count '^got adv-x-0123456789$')" "1"
expect_equal "capture: no match fails" "$(run_selftest_case selftest-capture-no-match)" "1"
expect_equal "capture: the failure names 0 matches" "$(transcript_count 'capture Z_CONTAINER: .* matched 0 times')" "1"
expect_equal "capture: two matches fail" "$(run_selftest_case selftest-capture-two-matches)" "1"
expect_equal "capture: the failure names 2 matches" "$(transcript_count 'capture X_CONTAINER: .* matched 2 times')" "1"
expect_equal "capture: a retry goes on until the capture matches" "$(run_selftest_case selftest-capture-on-a-later-attempt)" "0"
expect_equal "capture: matched on the third attempt" "$(cat "$retry_dir/attempts")" "3"
expect_equal "capture: an unknown name fails the step" "$(run_selftest_case selftest-capture-unknown-name)" "1"
expect_equal "capture: the failure names the unknown capture" "$(transcript_count 'unknown capture \$\{NEVER_CAPTURED\}')" "1"

expect_equal "tokens: both users of a capture_token list get their own token" \
  "$(run_selftest_case selftest-two-captured-tokens)" "0"
expect_equal "tokens: both steps passed" "$(grep -c '^  PASS  selftest-two-captured-tokens$' "$retry_dir/run-output")" "2"
expect_equal "tokens: a step without a token stops the run" "$(run_selftest_case selftest-step-without-token)" "1"
expect_equal "tokens: the run says FATAL and names the identity" \
  "$(grep -c '^FATAL: no token for selftest-tokenless (would run as admin)$' "$retry_dir/run-output")" "1"
expect_equal "tokens: the step is counted neither passed nor failed" \
  "$(grep -cE '^  (PASS|FAIL)  selftest-step-without-token' "$retry_dir/run-output")" "0"

expect_equal "registry: {{registry}} is filled into a case file" "$(run_selftest_case selftest-registry-file)" "0"
expect_equal "registry: the staged file holds the values file's registry" \
  "$(cat "$retry_dir/staged/selftest-registry.cca")" 'image "selftest.registry:5000/nginx:1.27"'
expect_equal "registry: a missing registry value fails the run" \
  "$(run_selftest_case selftest-registry-file "$retry_dir/values-without-registry.ccv")" "1"
expect_equal "registry: the failure names the values file" \
  "$(grep -c "no registry: value in $retry_dir/values-without-registry.ccv" "$retry_dir/run-output")" "1"
expect_equal "registry: a missing values file fails the run" \
  "$(run_selftest_case selftest-registry-file "$retry_dir/no-such-values.ccv")" "1"
expect_equal "registry: nothing was staged without a registry" "$(find "$retry_dir/staged" -type f | wc -l | tr -d ' ')" "0"
rm -f "$retry_dir/vmherd" "$retry_dir/cases.yml" "$retry_dir/attempts" "$retry_dir/transcript.md" "$retry_dir/run-output" \
  "$retry_dir/values.ccv" "$retry_dir/values-without-registry.ccv"
rmdir "$retry_dir/staged" "$retry_dir"

if [[ $FAILURES -gt 0 ]]; then
  echo "run.sh self-test: $FAILURES failure(s)"
  exit 1
fi
echo "run.sh self-test: all passed"
