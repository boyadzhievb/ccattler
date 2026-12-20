# Tasks

Milestone M335. The motivation is in proposal.md.

- **Requirements:** specs/deploy-test-runs/spec.md.
- **Decisions:** design.md D1–D5.
- **Base commit:** the commit that adds this change.
- **Evidence:** each ticked task records its evidence under its checkbox: the command and its result, a commit, or a
  run ID.

Who does what (CLAUDE.md):

- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1–3 with `openspec-apply-change`.
- **The main session** writes the records (group 0), verifies after each hand-back (group 4), runs the closing checks
  (group 5), and handles the reviews.
- **The user** pushes and dispatches the Deploy Testbed run.

Rules for every test:

- **Readiness comes only from `endpoints[]`.** The fake status carries `services[]`, `networking[]`, `endpoints[]`
  and `instances[]` in the shape `api/status.go` produces. No case decides readiness from instance fields (D1).
- **No sleeps in the self-test.** The self-test overrides the deadline and the poll interval after sourcing. A case
  advances the fake status by poll number, not by elapsed time.
- **No rerun until green:** a check that fails and then passes without a code change is recorded as a test bug.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 335: link `openspec/changes/vip-checks-wait-for-ready-endpoints/` and set the status
  to "proposal in review, not approved for implementation".
  - Verify: `grep -n "vip-checks-wait-for-ready-endpoints" milestones.md` finds the link, and
    `openspec validate vip-checks-wait-for-ready-endpoints --strict` passes.
  - Evidence (main session, 2026-12-20): the link and status are in the M335 header and the Phase 335 closing line.
    The index row says "OpenSpec change open, 1/18 tasks done". `openspec validate
    vip-checks-wait-for-ready-endpoints --strict` → "Change 'vip-checks-wait-for-ready-endpoints' is valid".
- [x] 0.2 The user approves the proposal, specs and design (D1–D5) for implementation, including D2's scale-to-zero
  exemption. Record the date and the user's words here.
  - User decision 2026-12-20: "Approved: M335 is cleared for implementation. Commit the proposal and milestone update
    locally. D2 is also approved, with one important qualification." "M335 implementation is authorized. Nothing is
    authorized for push or release yet."
  - D2 qualification, quoted: "Do not wait for a ready endpoint when its effective desired replica count is exactly
    zero." "Do not classify it as ready; classify endpoint readiness as not applicable for this service." "Continue
    probing its VIP using the existing check and pass/fail behavior." "Make the diagnostic explicit that endpoint
    waiting was skipped because the desired count was zero." "Zero observed replicas when desired replicas are
    greater than zero is a failure condition. The latter must still wait until the deadline and report an
    endpoint-readiness timeout." "The scaled-to-zero regression test must verify both that the readiness wait is
    skipped and that the VIP probe still executes." Folded into design.md D2 and the spec's scaled-to-zero and
    never-ready scenarios before apply.
  - Also approved: `/api/status` endpoint readiness as the condition; every service checked; 5 s polls, 720 s
    deadline; the two failures kept separate, each non-zero; the six regression scenarios; the budget test with the
    shipped timings, "enforcing that margin as workloads evolve". Historical figures for 50630246295 stay 9 services,
    52 passing lines (25 VIP, 27 DNS).
  - Approved sequence: commit locally; implement test-first; independent verification; correctness and patterns
    reviews; M335's full Deploy Testbed closing run; only after M335 closes, M317's repeated full closing run.

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Extend the fake status so each case can serve a different status JSON on each poll.
  - A fake `fetch_cluster_status` returns the JSON of poll N, and returns the last one when N is past the end. It
    counts its calls in a file, because each call runs in a subshell.
  - Add the `services[]`, `endpoints[]` and `instances[]` fields to `write_status_file`, keeping its existing output
    for M317's cases.
  - Verify: M317's existing cases still pass unchanged
    (`bash test/e2e/service_loops_selftest.sh` reports them all PASS).
  - Evidence (lead-developer, 2026-12-20): `write_status_file` is unchanged. New `write_poll_status` writes
    `poll.N.json` per case (services, networking, endpoints, instances) and the fake `fetch_cluster_status` serves poll
    N by a counter file (last poll repeated). The fake `fail` now writes to stderr, as cluster_test.sh does, so a
    failure inside `$(...)` stays visible. `bash test/e2e/service_loops_selftest.sh`: the five M317 cases PASS.
- [x] 1.2 Add the self-test cases named in the spec.
  - The cases: `endpoint-delayed`, `endpoint-wrong-port`, `vip-allocated-late`, `scaled-to-zero-not-awaited`,
    `endpoint-never-ready` and `vip-unreachable-after-ready`.
  - Each case runs Step 5.6's wait followed by `check_vip_reachability_and_dns`, the way cluster_test.sh calls them.
  - Each asserts the exit status, the expected log lines, and from the call log the poll on which the first `nc`
    call was made.
  - `endpoint-never-ready` (desired 1, no running instance) asserts that no `nc` call was made and that no
    "unreachable" line appears.
  - `scaled-to-zero-not-awaited` asserts the "endpoint waiting skipped, desired count 0" line, no ready line for that
    service, the first `nc` call on the first poll, and an `nc` call for that service's VIP from every agent node.
  - `vip-unreachable-after-ready` asserts that the "endpoint was ready" message names the service and the node, and
    that no timeout line appears.
  - Verify: on the base commit every new case FAILs and every M317 case still PASSes. Record the output, trimmed to
    the case lines, here.
  - Evidence, run on the tests-only commit (base code, `wait_for_ready_service_endpoints` not yet defined; full
    output in scratchpad m335/selftest-base.txt):
    ```
    PASS  every-service-vmherd
    PASS  every-service-baremetal
    PASS  last-vip-unreachable
    PASS  last-endpoint-unreachable
    PASS  last-fast-start-http-fails
    FAIL  endpoint-delayed
    FAIL  endpoint-wrong-port
    FAIL  vip-allocated-late
    FAIL  scaled-to-zero-not-awaited
    FAIL  endpoint-never-ready
    FAIL  vip-unreachable-after-ready
    6 case(s) failed
    ```
    Each failure reads "wait_for_ready_service_endpoints: command not found". `scaled-to-zero-not-awaited` asserts the
    skip line, no ready line for whoami, the first `nc` on poll 1, and an `nc` call for the whoami VIP from worker-1
    and worker-2 (agent nodes). shellcheck warns SC2034 for the two `ENDPOINT_READY_*` overrides until the constants
    exist in service_checks.sh (group 2).
- [x] 1.3 Add `TestE2EEndpointReadyDeadlineCoversWorkloadProbes` in `integration/`.
  - It parses every `test/e2e/workloads/*.cca`, using `lang.RenderTemplate` and the parser as
    `TestParseAllWorkloadAndExampleFiles` does.
  - It computes each service's worst case to readiness by the formula in design.md D4.
  - It reads `ENDPOINT_READY_DEADLINE_SECONDS` from `test/e2e/service_checks.sh`.
  - It fails with the service's name and its budget when the budget exceeds the deadline, and also when the constant
    is missing.
  - Verify: `go test ./integration/ -run TestE2EEndpointReadyDeadlineCoversWorkloadProbes` fails on the base with
    "constant missing". Record the output here.
  - Evidence: `go test ./integration/ -run TestE2EEndpointReadyDeadlineCoversWorkloadProbes` on the tests-only commit:
    `--- FAIL ... endpoint_ready_deadline_test.go:71: constant missing: ENDPOINT_READY_DEADLINE_SECONDS is not set in
    test/e2e/service_checks.sh`. gofmt and golangci-lint on the new file: 0 issues.
- [x] 1.4 Commit the tests alone as the first commit, after running gofmt and golangci-lint on the new Go file.
  Record the commit here.

## 2. Readiness wait (lead-developer)

  - Evidence: tests-only commit 9565c4e4 (gofmt 0 files; golangci-lint ./integration/ 0 issues; shellcheck only the
    SC2034 noted in 1.2).
- [x] 2.1 In `test/e2e/service_checks.sh`, add `ENDPOINT_READY_DEADLINE_SECONDS=720`, `ENDPOINT_READY_POLL_SECONDS=5`
  and `wait_for_ready_service_endpoints`, following design.md D2–D5.
  - Tested services come from `.services[]` with `ports`, and a service with `desired == 0` is exempt.
  - Readiness requires a networking entry and an endpoint on its VIP port.
  - Each poll fetches once and logs every service the first time it is ready.
  - On success the function prints the last status JSON.
  - On timeout it calls `fail` naming each service that is not ready, with its desired and running counts and its
    instances' state, startup, readiness and status_reason.
  - A failed fetch is logged and polling continues.
  - Name `fetch_cluster_status` in the file header as a caller dependency.
  - Keep the function within 80 lines and comment it, per the CLAUDE.md style rules.
  - Verify: the cases `endpoint-delayed`, `endpoint-wrong-port`, `vip-allocated-late`, `scaled-to-zero-not-awaited`
    and `endpoint-never-ready` PASS.
  - Evidence: `bash test/e2e/service_loops_selftest.sh` -> the five new wait cases PASS (endpoint-delayed,
    endpoint-wrong-port, vip-allocated-late, scaled-to-zero-not-awaited, endpoint-never-ready). Helpers
    `report_endpoint_wait_progress` and `fail_endpoint_readiness_timeout` keep every function under 80 lines. Logs go
    to stderr so the stdout stays the status JSON. A status fetch that fails, or has no `services` array, is logged
    and polled again.
- [x] 2.2 In `test/e2e/cluster_test.sh`, replace Step 5.6's `ENDPOINT_COUNT` loop with a call to the wait, and set
  `NET_JSON` from its output. Keep the `VIP/networking entries` log line.
  - Verify: `bash -n test/e2e/cluster_test.sh` passes; `grep -n ENDPOINT_COUNT test/e2e/cluster_test.sh` finds
    nothing; shellcheck at the repository's settings reports no new warnings.

## 3. VIP failure after readiness, and docs (lead-developer)

  - Evidence: `bash -n test/e2e/cluster_test.sh` ok; `grep -n ENDPOINT_COUNT test/e2e/cluster_test.sh` finds nothing;
    shellcheck on service_checks.sh and the self-test is clean apart from the existing `short_name` SC2034. The
    `VIP/networking entries` line is kept.
- [x] 3.1 Change Step 5.7's final failure in `check_vip_reachability_and_dns` to name every failing service and node
  pair: "VIP unreachable although its endpoint was ready: …". Keep the per-node lines, the 3 attempts and the pause
  unchanged.
  - Verify: `vip-unreachable-after-ready` PASSes, as do M317's `last-vip-unreachable` case and every other case
    (update that case's expected final line only, recording the reason here).
  - Evidence: `vip-unreachable-after-ready` PASS; M317's `last-vip-unreachable` PASS with no change to its expected
    lines (it checks the per-node WARNING line, not the final message).
- [x] 3.2 Update design/TESTING.md:
  - the VIP step's description: it waits for ready endpoints, with the deadline and the two failures;
  - the self-test line;
  - the budget test.
  - Verify: `go test ./integration/ -run TestDocCrossCheck` passes.
  - Evidence: design/TESTING.md (VIP step wait paragraph, self-test line) and design/graphs/CI_GRAPH.md updated;
    `go test ./integration/ -run TestDocCrossCheck` ok.
- [x] 3.3 Commit the implementation as the second commit, after lint, and record it here.
  - Verify: `bash test/e2e/service_loops_selftest.sh` shows every case PASS;
    `go test ./integration/ -run 'TestE2EServiceLoopsReachEveryService|TestE2EEndpointReadyDeadlineCoversWorkloadProbes'`
    passes.
  - Evidence: self-test: all 11 cases PASS; `go test ./integration/ -run
    'TestE2EServiceLoopsReachEveryService|TestE2EEndpointReadyDeadlineCoversWorkloadProbes|TestDocCrossCheck'` ok.
    Implementation commit: the second commit after 9565c4e4 on master (`git log --oneline -2`).

## 4. Main-session verification (main session, after each hand-back)

- [x] 4.1 Run the self-test, both Go tests, `go test ./integration/ -run TestDocCrossCheck`, gofmt, golangci-lint and
  shellcheck. Record the commands and results.
  - Round 1 (main session, 2026-12-20, on 565bf863):
    - `bash test/e2e/service_loops_selftest.sh`: 11/11 PASS on the first run.
    - gofmt clean; `golangci-lint run ./integration/` → 0 issues; shellcheck shows only the old SC2034 (`short_name`).
    - **Flaky.** The first `go test ./integration/ -count=1 -run
      'TestE2EServiceLoopsReachEveryService|TestE2EEndpointReadyDeadlineCoversWorkloadProbes|TestDocCrossCheck'`
      FAILED, and the same command then passed with no code change. Classified as a test bug and not rerun to green.
    - A diagnostic loop of the self-test failed 1 run in 10, on `endpoint-wrong-port`: "Endpoint readiness timeout
      after 1 s: whoami has no ready endpoint on VIP port 80", after one poll, with "first nc call on poll none, want 2".
    - Cause, verified in the code: `run_case_checks` sets `ENDPOINT_READY_DEADLINE_SECONDS=1` for every case, and
      `wait_for_ready_service_endpoints` computes its deadline as `$((SECONDS + ENDPOINT_READY_DEADLINE_SECONDS))`.
      Bash's `SECONDS` counts whole seconds, so when it ticks during poll 1 the deadline has passed before poll 2.
    - Every case that must pass after more than one poll is exposed: `endpoint-wrong-port` (2 polls),
      `vip-allocated-late` (2 polls) and `endpoint-delayed` (3 polls).
    - Production effect: the 720 s deadline can end up to 1 s early. No impact.
    - Fix: rework. Only the cases that expect a timeout get the short deadline; every other case gets a deadline far
      beyond its polls. No assertion is weakened.
- [x] 4.2 Check out the tests-only commit and confirm that every new case and the budget test fail there. Record the
  output.
  - Evidence (main session, 2026-12-20): a worktree at 9565c4e4.
    - `bash test/e2e/service_loops_selftest.sh`: the 5 M317 cases PASS. The 6 new cases FAIL, each with
      "wait_for_ready_service_endpoints: command not found".
    - `go test ./integration/ -run TestE2EEndpointReadyDeadlineCoversWorkloadProbes` → FAIL, "constant missing:
      ENDPOINT_READY_DEADLINE_SECONDS is not set in test/e2e/service_checks.sh".
  - Mutation check, so the red does not rest on "command not found" alone. A stub with the base behaviour,
    `wait_for_ready_service_endpoints() { fetch_cluster_status; }` (no wait, uncommitted, worktree removed), was
    appended to service_checks.sh on 9565c4e4. Every new case FAILs for its behavioural reason:
    - `endpoint-delayed`: "first nc call on poll 1, want 3".
    - `endpoint-wrong-port`: "first nc call on poll 1, want 2".
    - `vip-allocated-late`: "first nc call on poll 1, want 2", and whoami's VIP is never probed.
    - `scaled-to-zero-not-awaited`: no skip line.
    - `endpoint-never-ready`: "exit status 0, want non-zero", "first nc call on poll 1, want none".
    - `vip-unreachable-after-ready`: no "although its endpoint was ready" line.

    The M317 cases still PASS against the stub.
- [x] 4.3 Read the implementation against every requirement and scenario in the spec, and against D1–D5. Look for
  reachable cases the tests miss, among them:
  - a service that is in `networking[]` but not in `services[]`;
  - an empty status;
  - a multi-port service;
  - the deadline passing in the middle of a poll.

  Record each finding as fixed or rejected, with one line of reasoning.
  - Round 1 (main session, 2026-12-20, on 565bf863). Read: `service_checks.sh` (the wait, its two helpers and the VIP
    check), the call site at cluster_test.sh:1067, and the self-test's `wait_then_check_vips`.
    - Failure path: OK, no change. Inside `NET_JSON=$(wait_for_ready_service_endpoints)`, `fail` exits the command
      substitution with status 1. At the top level, `set -Eeuo pipefail` (cluster_test.sh:57) then exits the run and
      the ERR trap names the line. The self-test models this with `|| exit 1`.
    - Readiness source and condition (D1, D2): OK. One jq program reads only `services[]`, `networking[]` and
      `endpoints[]`. Instance fields appear only in the timeout diagnostics.
    - Multi-port service: OK. A service is ready only with an endpoint on its `networking[]` port; this is covered by
      `endpoint-wrong-port`.
    - Deadline mid-poll: OK. The deadline is checked after each poll, so at least one poll runs, and a service ready
      on the last poll passes.
    - Empty status, or `services: []`: OK, behaviour unchanged. With no services there is nothing to wait for, and
      Step 5.7 logs "No networking entries" as before. A status without `services` fails jq, which counts as a
      failed fetch.
    - F1, the self-test deadline flake (4.1): to fix in the rework.
    - F2, to fix in the rework. A service with desired 0 whose VIP stays unreachable fails with "VIP unreachable
      although its endpoint was ready: <svc> from <node>". That is false: its endpoint wait was skipped.
      - Reachable: a manual run with `--workload all` deploys `nginx-warmzero` (`min 0`, `idle_timeout 30s`).
      - It contradicts the approved D2: "Make the diagnostic explicit that endpoint waiting was skipped because the
        desired count was zero."
      - Fix: the final message marks each such service with "endpoint wait skipped: desired count 0" instead of the
        ready wording. The pass/fail rule is unchanged.
      - It needs a new self-test case: desired 0, VIP unreachable from one node.
    - Rejected, a service in `networking[]` but not in `services[]` (lead-developer note 5). The network controller
      creates a VIP only for a defined service and removes stale VIPs after a deletion. No service is deleted between
      deploy and Step 5.6, and such a VIP is still probed by Step 5.7, exactly as before M335.
  - Rework round 1 (lead-developer, 2026-12-20):
    - F1 fixed in the self-test only: passing cases get `PASSING_CASE_DEADLINE_SECONDS=3600`; only
      `endpoint-never-ready` sets the 1 s deadline (`TIMEOUT_CASE_DEADLINE_SECONDS`), so its message is unchanged.
      The fake `fetch_cluster_status` caps polls (`DEFAULT_POLL_CAP=20`): past it, it prints "FAKE POLL CAP EXCEEDED",
      kills the case and `case_problems` reports it. Checked with the cap at 1: `endpoint-delayed` fails fast (143).
    - F2 fixed in `service_checks.sh`: `fail_vip_unreachable`; a desired-0 service (from `.services[]`) is reported as
      "<svc> from <node> (endpoint wait skipped: desired count 0)"; awaited services keep the old wording.
    - New case `vip-unreachable-scaled-to-zero`: FAILED before the fix (1 case(s) failed), passes after.
    - `service_loops_selftest.sh` 30 runs: 30/30 PASS. The Go tests (ServiceLoops, EndpointReadyDeadline, DocCrossCheck)
      pass. shellcheck: same findings as on HEAD (SC2034, SC1091 info); no Go code changed.
  - Round 2 (main session, 2026-12-20, on 8bac4d95). Read the diff against F1, F2 and D2.
    - F1: closed. Passing cases use a 3600 s deadline and a poll cap of 20; only `endpoint-never-ready` uses 1 s.
      The kill goes to `$BASHPID` of the case subshell, which is reached from inside the `$(...)` fetch.
    - F2: closed. The pass/fail behaviour is unchanged, and the desired-0 test is the same `.desired == 0` that the
      wait uses.
    - `bash test/e2e/service_loops_selftest.sh` × 30: 30/30 PASS, 12 cases each. Logs are in the session
      scratchpad, m335-verify2/.
    - `go test ./integration/ -count=1 -run
      'TestE2EServiceLoopsReachEveryService|TestE2EEndpointReadyDeadlineCoversWorkloadProbes|TestDocCrossCheck'` → ok.
    - shellcheck on `service_checks.sh` shows only the old SC2034 `short_name`.
    - Red: the self-test at 8bac4d95 with 565bf863's `service_checks.sh` → `FAIL vip-unreachable-scaled-to-zero`
      ("output has: VIP unreachable although its endpoint was ready: whoami").
    - Poll cap, checked in a throwaway worktree with `DEFAULT_POLL_CAP=1`: `endpoint-delayed`, `endpoint-wrong-port`
      and `vip-allocated-late` fail with exit 143 and "call not made". The whole run takes 5.6 s, with no hang.
    - Main session: added `fail_vip_unreachable` to design/graphs/CI_GRAPH.md:75 (the graph must list new functions).

## 5. Closing (main session and user)

- [x] 5.1 Push CI on the fix commit: Test (which runs both Go tests), CodeQL, Trivy, Pages. Record the run IDs and
  results.
  - All four passed on 6e067fc6, pushed 2026-12-20: Test 50639212839, CodeQL 50639212847, Trivy 50639212910,
    Pages 50639212873.
- [x] 5.2 Push E2E run (whoami, wordpress) on the fix commit. Its log shows a readiness line for every service before
  the first VIP line, and every VIP reachable from every agent node. Record the run ID and the lines.
  - E2E Cluster Test 50639212863 on 6e067fc6 passed ("All checks passed", "TEST PASSED", stability 7/7).
  - Readiness came first, at 16:49:19: "Endpoint ready: mariadb (VIP port 3306)", "nginx (VIP port 80)", "whoami
    (VIP port 80)", "wordpress (VIP port 80)". No line was skipped: no service has a desired count of 0.
  - The only earlier VIP line is the data-plane rule check ("Validating VIP data plane", 16:49:18). It reads nftables
    rules and probes no VIP.
  - From 16:49:25 to 16:49:35 there are 8 lines of the form "VIP <ip>:<port> (<svc>) reachable from <node>": 4
    services × cca-lan-worker-1 and cca-lan-worker-2. Then "All VIPs reachable from all nodes". No VIP was
    unreachable.
  - Log in the session scratchpad: m335-verify3/e2e-50639212863.log.
- [x] 5.3 Independent review per CLAUDE.md:
  - `code-reviewer` on Opus, effort high, for correctness, including its Codex adversarial review;
  - a separate `code-reviewer` patterns review of the diff against design/Anti-pattern.md and its references, naming
    the data-structures and algorithms checklist.

  Record every finding as fixed or rejected, and stop for the user's go after each round (at most 2 rounds).
  - Round 1, patterns review (`code-reviewer`, Opus, on 30eba000..c5e38a5d): REQUEST CHANGES, 1 Medium. Report in the
    session scratchpad, m335-review1/patterns.md.
    - The anti-patterns, GoF and data-structures-and-algorithms checklists are clean. The DSA checks: per-service jq
      lookups, sorted `/api/status` arrays, a bounded poll, and the node count off the wait path.
    - The Codex adversarial review approved with no findings.
    - **P1 (Medium), CONFIRMED by the main session; the user decided on 2026-12-20: fix it, keep 720 s (recorded in design.md D4).** `worstCaseTimeToReady`
      (integration/endpoint_ready_deadline_test.go:57) returns `max(startup budget, readiness delay) + period`.
      - The agent creates the readiness tracker only once startup is complete (agent/probes.go:165-169), and
        `executeReadinessProbe` counts `initialDelay` from it (probes.go:309-313). Startup and the readiness delay run
        one after the other, not in parallel.
      - Webserver (test/e2e/workloads/airflow.cca): startup 60 s + 60 × 10 s, then a readiness `initial_delay 30s`,
        then a readiness period of 10 s. That is a worst case of **700 s** in D4's counting, not 670 s. 720 s still
        covers it, with 20 s of margin rather than 50 s.
      - Trigger: a supported workload edit, e.g. a readiness `initial_delay` of 90 s, makes the real worst case 760 s.
        The test computes 670 s and passes, so CI stays green and the deploy run times out instead.
      - Impact: D4's guarantee fails.
      - Fix: budget = startup budget + readiness delay + readiness period, plus a test case with both probes. The
        "670 s" in design.md D4, the spec and the comment at service_checks.sh:10-12 needs correcting. That changes
        the frozen design and the figure the user approved, so it needs the user's decision.
  - Round 1, correctness review (`code-reviewer`, Opus, high effort, on 30eba000..c5e38a5d): APPROVE, no finding
    admitted. Report in the session scratchpad, m335-review1/correctness.md.
    - Evidence:
      - The new tests are red on 30eba000: 7 new self-test cases FAIL and the budget test says "constant missing".
      - Against a stub that does not wait, each case fails for its own reason.
      - With the deadline lowered to 665 s, the budget test fails and names the webserver.
      - A harness using cluster_test.sh's `set -Eeuo pipefail` and ERR trap shows a flaky API that keeps being polled,
        a stdout that carries only the JSON, and exit 1 on a timeout or when the API never answers.
    - Its "670 s under 720 s" uses the test's own formula; P1 above corrects that.
    - Codex (job review-mxvxfq09-cqxper), 1 Medium, **rejected** after a main-session check. Step 5.7 fetches the
      status again (cluster_test.sh:1187), and 1196/1210 did so on the base too. The VIPs come from `networking[]`,
      which does not change between the wait and the new fetch, so the outcome cannot differ.
    - A side note from that check: the comment at cluster_test.sh:1066 ("the status it prints is what Steps 5.7 and
      5.8 test") is inaccurate. Correcting it, or passing the wait's status on, can go with the P1 rework.
  - Rework round 2 (lead-developer, 2026-12-20):
    - P1 fixed: `worstCaseTimeToReady` now returns startup budget + readiness initial delay + readiness period
      (integration/endpoint_ready_deadline_test.go); the webserver is 700 s. The comparison moved into
      `deadlineViolations`, used by the CI test and the new cases.
    - New tests: `TestWorstCaseTimeToReadyAddsStartupAndReadiness` (both probes 700 s, startup only 660 s, readiness
      only 35 s, none 0) and `TestDeadlineViolationsFlagOversizedReadinessDelay` (readiness delay 120 s gives 790 s,
      one violation; 30 s fits 720 s). Both FAILED on b943ff85 (11m10s vs want 11m40s; no violation), pass now.
    - Comments corrected: service_checks.sh (700 s) and cluster_test.sh Step 5.6 (the wait gates 5.7/5.8, which
      re-read a fresh status). Deadline stays 720, poll 5.
    - Checks: gofmt clean, golangci-lint 0 issues, the Go tests pass, the self-test 10/10 (12 PASS lines each),
      shellcheck unchanged (74 findings on HEAD and now).
  - Main-session verification of rework 2 (2026-12-20, on 544639bd):
    - The diff matches the approved rework: the sum formula; `deadlineViolations` shared by the CI test and the
      regression case; the comments at service_checks.sh:10-12 and cluster_test.sh:1066.
    - Red: in a throwaway worktree of 544639bd with only the old `return max(...)` line restored, both new tests
      FAIL with their final text. One says "both probes add up: worst case 11m10s, want 11m40s"; the other, "want
      one violation naming 13m10s (790 s), got []". The test's own wording correction ("790s" → "13m10s") does not
      affect this red.
    - The user's example, on the real path: in a throwaway worktree with airflow.cca:107's webserver readiness
      `initial_delay 30s` → `120s`, `TestE2EEndpointReadyDeadlineCoversWorkloadProbes` FAILs with "airflow.cca:
      service webserver: worst case to ready 13m10s exceeds ENDPOINT_READY_DEADLINE_SECONDS 12m0s".
    - `bash test/e2e/service_loops_selftest.sh` × 10: 10/10, 12 PASS each. That includes the six original M335
      scenarios (endpoint-delayed, endpoint-wrong-port, vip-allocated-late, scaled-to-zero-not-awaited,
      endpoint-never-ready, vip-unreachable-after-ready) and vip-unreachable-scaled-to-zero.
    - `go test ./integration/ -count=1 -run 'TestE2EServiceLoopsReachEveryService|TestE2EEndpointReadyDeadline…|
      TestDocCrossCheck|TestWorstCase|TestDeadlineViolations'` → ok. gofmt clean, golangci-lint 0 issues.
      shellcheck on service_checks.sh shows only the old SC2034.
  - Round 2, the final targeted review (`code-reviewer`, Opus, correctness + patterns, on 84d4c2d3..11cea55e):
    REQUEST CHANGES, 1 Medium. Report in the session scratchpad, m335-review2/.
    - The sum formula matches the agent's order (probes.go:166-171, 310-316).
    - The comments, the design text and the CI coverage of every service are correct.
    - The anti-patterns, GoF and data-structures-and-algorithms checklists are clean: linear loops, fixed order, every
      new function has a caller.
    - Codex (job review-mxvxzbo2-wk2aqp) approved with no findings.
    - **P2 (Medium), CONFIRMED by the main session; the user decided on 2026-12-20: fix it, keep 720 s, main-session verification instead of a third round (design.md D4).** The budget ignores
      `success_threshold`.
      - The agent writes `StartupProbeSucceeded` and `ReadinessProbeReady` only after `config.successThreshold`
        passes in a row (agent/probes.go:232 and :329), one period apart.
      - The DSL parses the setting (lang/parser.go:508), compiles it (lang/compiler.go:1537), and the agent loads it
        (probes.go:462).
      - Trigger: `success_threshold 6` in the webserver's readiness block. The real worst case is then ≥ 650 + 30 +
        5 × 10 = 730 s, over 720 s, while the test computes 700 s and passes. The reviewer reproduced this in a
        throwaway worktree.
      - Today every workload uses 1: wordpress.cca sets 1 explicitly (:75, :133, :161), and the rest take the default
        (parser.go:463, probes.go:35). The deadline holds now; the guarantee for future edits does not.
      - The fix adds a term D4 does not list, (success threshold − 1) × period for each probe, so it needs the user's
        decision. This was the last review round allowed.
  - Rework round 3 (lead-developer, 2026-12-20):
    - P2 fixed in `worstCaseTimeToReady` (integration/endpoint_ready_deadline_test.go): each probe adds
      (success threshold - 1) x its period (`consecutiveSuccessWait`; unset 0 counts as `defaultSuccessThreshold` 1).
    - New cases: readiness threshold 6 gives 750 s; startup threshold 3 gives 720 s; both give 770 s; thresholds 0 and 1
      keep 700 s. `TestDeadlineViolationsFlagOversizedSuccessThreshold`: readiness 6 gives one violation naming 12m30s,
      startup 4 gives one naming 12m10s, startup 3 (720 s) fits. These FAILED on 89bed880 (11m40s vs want 12m30s etc.).
    - Real workloads: 15 files and 25 services before and after, the webserver still 11m40s (700 s); no workload sets
      a success_threshold above 1. Deadline 720 and poll 5 unchanged. gofmt clean, golangci-lint 0 issues.
  - Main-session verification of rework 3 (2026-12-20, fd1ffc57). It replaces a third review round, as the user
    decided (design.md D4). Script and output are in the session scratchpad, m335-verify3/.
    - The diff matches the approved formula. Startup and readiness each add (S − 1) × their own period, still in
      sequence. An unset threshold counts as 1, as in the agent (probes.go:35). The only file changed is
      integration/endpoint_ready_deadline_test.go.
    - Red: in a throwaway worktree I made `consecutiveSuccessWait` return 0, which is the old formula. Five new cases
      failed: "readiness success threshold 6: worst case 11m40s, want 12m30s"; startup 3 "want 12m0s"; both "want
      12m50s"; and the enforcement test "readiness threshold 6 / startup threshold 4: want one violation …, got []".
    - The real-workload path, the user's acceptance condition 3: I added `success_threshold 6` to the webserver's
      readiness probe in airflow.cca, in a throwaway worktree. The CI test then fails with "airflow.cca: service
      webserver: worst case to ready 12m30s exceeds ENDPOINT_READY_DEADLINE_SECONDS 12m0s" (750 s > 720 s).
    - Green on fd1ffc57: `go test ./integration/ -count=1 -run 'TestE2EServiceLoopsReachEveryService|
      TestE2EEndpointReadyDeadlineCoversWorkloadProbes|TestDocCrossCheck|TestWorstCase|TestDeadlineViolations'` → ok.
      Today's workloads still come to 700 s: the threshold 0 and 1 cases pass, and the CI test passes against the real
      workloads.
    - Coverage: the CI test globs test/e2e/workloads/*.cca, which is 15 files, the same count the implementer reported
      before and after. Workloads set `success_threshold` only to 1 (wordpress.cca, 3 times).
    - The shell self-test passes 12/12, with no FAIL. That includes the six original scenarios.
    - gofmt clean, golangci-lint ./integration/ 0 issues. Both worktrees were removed afterwards.
- [ ] 5.4 M335's closing full Deploy Testbed run on the final commit (default workloads including Airflow, no check
  group skipped, every replay case). Its job summary says `full run`. Record the run ID, the readiness lines (with
  `webserver`), and the VIP lines from every agent node (check `deploy-run:vip-after-ready-endpoints`).
  - Attempt 1, Deploy Testbed 50639280033 on 6e067fc6 (2026-12-20, dispatched by the user): FAILED. Do not rerun
    it or overwrite its evidence. The VMs were kept. Logs are in the session scratchpad, m335-deploy/.
    - The new check behaved as specified. At 17:05:59 it reported "Endpoint readiness timeout after 720 s: webserver
      has no ready endpoint on VIP port 8080", then "FAIL: Endpoint readiness timeout after 720 s: no ready endpoint
      for webserver". The test exited non-zero at cluster_test.sh:1067, before any VIP probe.
    - The cause was the webserver, not the check. The first webserver instance, c2c33e82fd on cca-deploy-ctrl:
      - started at 14:50:02 and finished its init steps at 14:52:32;
      - then exited with code 1 three times, each about 2 min 50 s after starting (14:55:22, 14:58:22, 15:01:30);
      - never answered `/health`;
      - was replaced at 15:03:59 after 60 startup-probe failures, the probe's configured limit.
    - The replacement f64554f507 started at 15:04:01 and was healthy by 15:09, so the image and config work. No
      out-of-memory kill appears in the ctrl kernel log from 14:45 to 15:10. The ctrl VM has 2 vCPUs, and the
      webserver is limited to `cpu 500m`.
    - In the M317 run 50630246295, three hours earlier, the same webserver became ready in about 4 minutes with no
      exits.
    - Classification is open. The crashed instance's container logs were removed with it, so the cause is not
      established. The hypothesis, unverified: under the 500m CPU limit, Airflow's gunicorn did not report ready
      within Airflow's own 120 s master timeout, and the `airflow webserver` process exited 1. This is not an M335
      defect and not a flake of the check. The decision is with the user.
    - Read-only investigation on the kept VMs (2026-12-20, approved by the user). Nothing was restarted, changed or
      loaded. Scripts and output are in the session scratchpad, m335-deploy/ (investigate_*.sh, ctrl-*.txt).
      - Configuration: `web_server_master_timeout = 120` and `reload_on_plugin_change = False`. The env sets
        `AIRFLOW__WEBSERVER__WORKERS=2`; airflow.cfg says 4, and the env wins.
      - The source in the image (airflow/cli/commands/webserver_command.py) shows the mechanism:
        - Gunicorn runs with `--preload` (:427), so the master loads the whole app before it forks any workers.
        - `GunicornMonitor.start()` waits up to the master timeout for the workers (:208-213). On timeout it logs
          "No response from gunicorn master within 120 seconds" and calls `sys.exit(1)` (:159, :222-229).
      - Effective CPU: cgroup /ccattler/webserver-f64554f507 has `cpu.max 50000 100000`, i.e. 0.5 CPU. The parent
        is unlimited, and the cpuset is 0-1 on a 2-vCPU VM. The replacement was throttled in 1320 of 2432 periods,
        54.5 s in total, so the cap binds during startup.
      - Timing of the replacement: the main process started 15:05:31 and the Gunicorn master 15:06:08. Workers were
        forked at 15:07:58, 110 s after the master, 10 s inside the 120 s timeout.
      - Timing of the failed instance: each of its three runs lasted 168-170 s (14:52:32→14:55:22,
        14:55:34→14:58:22, 14:58:43→15:01:30). That matches about 40-50 s to start the master plus the 120 s
        timeout.
      - CPU pressure, from the ctrl VM's sar (10-minute averages):

        | Window | Idle | Steal | Run queue |
        |---|---|---|---|
        | 14:50-15:00, the failed starts | 24% | 13.7% | 7 at 15:00 |
        | 15:00-15:10, the replacement | 32% | 8.3% | |
        | 13:20-13:30, M317 run 50630246295, ready about 2 min after init | 60% | 0.1% | |

      - Steal means the physical host m4800 (8 threads) was short of CPU. It runs the 3 deploy VMs, the cca-docs VM
        and the m4800 runner, and keeps no CPU history, so the steal cannot be attributed.
      - Classification: a workload configuration problem, triggered by resource contention.
        - The webserver's startup budget (0.5 CPU, 120 s master timeout, preload) leaves about 10 s of margin even
          when the host is moderately loaded. Under the heavier host load of the failed window it ran out on every
          start.
        - Evidence: the timing and the source code. The "No response from gunicorn master" line itself was lost with
          the crashed instance, so the mechanism is inferred, not observed.
        - The source of the host contention is not established.
      - Diagnosis gap noted: the failure log collection keeps no container logs from instances replaced during the
        run.
    - User decision 2026-12-20 ("File the workload bug milestone now. I do not require the controlled restart
      experiment first"):
      - The webserver's startup margin is filed as M336, a testbed workload bug.
      - The lost logs are filed separately as M337.
      - Sequence: fix and verify M336, then repeat this full closing run as attempt 2, then M317's closing run.
      - Run 50639280033 stays recorded as failed and is never rerun or overwritten.

## Workflow follow-up

- After 5.4 passes, M317's full closing Deploy Testbed run is repeated as M317 task 5.4 (user decision 2026-12-20).
  The two milestones stay separate.
- Release and archive only with the user's approval, through `scripts/release.sh`; sync this change's specs into
  `openspec/specs/deploy-test-runs/`.
