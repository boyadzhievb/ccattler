#!/usr/bin/env bash
# Self-test for run.sh case selection (M231, spec deploy-test-runs "Replay
# cases can be selected by name"), and of step retry_seconds (M311). No
# cluster needed: selection uses --list-cases, retry a fake vmherd on PATH.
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

# --- retry_seconds (M311): run.sh steps against a fake vmherd, no cluster ---
retry_dir=$(mktemp -d)
cat > "$retry_dir/vmherd" <<'FAKE_VMHERD'
#!/usr/bin/env bash
# Fake vmherd: answers run.sh's remote cca commands. Token mint → a JWT-shaped
# token; adv-nongrant's status → forbidden; "selftest-attempt" counts its
# attempts in SELFTEST_ATTEMPTS_FILE and, for pass-on-third, passes from the
# third; everything else succeeds silently.
[[ "$1" == "ssh" ]] || exit 0
remote_command="${*: -1}"
case "$remote_command" in
  *"cca user token "*) echo "selftest.${remote_command##* }.token" ;;
  *"selftest-attempt"*)
    attempt_count=$(( $(cat "$SELFTEST_ATTEMPTS_FILE" 2>/dev/null || echo 0) + 1 ))
    echo "$attempt_count" > "$SELFTEST_ATTEMPTS_FILE"
    if [[ "$remote_command" == *"pass-on-third"* && $attempt_count -ge 3 ]]; then
      echo "ready after $attempt_count attempts"
      exit 0
    fi
    echo "not ready (attempt $attempt_count)"
    exit 1 ;;
  *"adv-nongrant"*" status"*) echo "forbidden: no grant"; exit 1 ;;
  *) exit 0 ;;
esac
FAKE_VMHERD
chmod +x "$retry_dir/vmherd"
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
RETRY_CASES

# run_retry_case runs one case of the retry cases through run.sh with the fake
# vmherd first on PATH, and prints run.sh's exit code.
run_retry_case() {
  local case_name="$1"
  rm -f "$retry_dir/attempts" "$retry_dir/transcript.md"
  PATH="$retry_dir:$PATH" CASES_FILE_OVERRIDE="$retry_dir/cases.yml" TRANSCRIPT_OVERRIDE="$retry_dir/transcript.md" \
    SELFTEST_ATTEMPTS_FILE="$retry_dir/attempts" "$RUN_SCRIPT" --env deploy --case "$case_name" >/dev/null 2>&1
  echo "$?"
}

expect_equal "retry: a step passing on its third attempt passes" "$(run_retry_case selftest-retry-passes-on-third-attempt)" "0"
expect_equal "retry: it ran three attempts" "$(cat "$retry_dir/attempts")" "3"
# shellcheck disable=SC2016 # the backticks are literal transcript text
expect_equal "retry: every attempt is in the transcript" \
  "$(grep -c '^`cca selftest-attempt pass-on-third` (as adv-reader, attempt [0-9]*) → exit' "$retry_dir/transcript.md")" "3"
expect_equal "retry: a step that never passes fails" "$(run_retry_case selftest-retry-fails-at-deadline)" "1"
expect_equal "retry: attempts stop at the deadline" "$(cat "$retry_dir/attempts")" "3"
expect_equal "retry: the transcript records the deadline" \
  "$(grep -c '^- Attempt 3 failed (expected exit 0, got 1); 7s passed, no retry$' "$retry_dir/transcript.md")" "1"
rm -f "$retry_dir/vmherd" "$retry_dir/cases.yml" "$retry_dir/attempts" "$retry_dir/transcript.md"
rmdir "$retry_dir"

if [[ $FAILURES -gt 0 ]]; then
  echo "run.sh self-test: $FAILURES failure(s)"
  exit 1
fi
echo "run.sh self-test: all passed"
