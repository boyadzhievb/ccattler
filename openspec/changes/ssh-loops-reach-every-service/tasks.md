# Tasks

Milestone M317. See proposal.md.
- **Requirements:** specs/deploy-test-runs/spec.md.
- **Decisions:** design.md D1–D5.
- **Base commit:** the commit that adds this change (ccc2db03 plus this proposal).
- **Evidence:** each ticked task records its evidence under its checkbox: command and result, commit, or run ID.

Who does what (CLAUDE.md):
- **The `lead-developer` subagent** (Sonnet, effort medium) implements groups 1–3 with `openspec-apply-change`.
- **The main session:** writes the records (group 0), verifies after each hand-back (group 4), runs the closing
  checks and real runs (group 5), and handles the reviews and the release.
- **The user** pushes and dispatches the Deploy Testbed and health-check runs.

Rules for every test:
- **The fakes read their stdin** on every call (design.md D4). A fake that never reads stdin does not count.
- **Unchanged checks:** the self-test asserts the checks' existing log lines and exit behaviour. No check message,
  retry count or pass/fail rule is changed to make it pass.
- **No rerun until green:** a check that fails and passes without a code change is recorded as a test bug.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md, Phase 317: link `openspec/changes/ssh-loops-reach-every-service/` and the status (proposal
  in review, not approved for implementation). Verify: `grep -n "ssh-loops-reach-every-service" milestones.md` finds
  the link; `openspec validate ssh-loops-reach-every-service --strict` passes.
  - Evidence (main session, 2026-12-20): the link and status are at milestones.md:248;
    `openspec validate ssh-loops-reach-every-service --strict` → "Change 'ssh-loops-reach-every-service' is valid".
- [x] 0.2 The user approves the proposal, specs and design (D1–D5) for implementation. Record the date and the
  user's words here.
  - User decision 2026-12-20: "Approved: D1–D5. Commit the proposal locally and proceed with M317 implementation."
    "M317 is approved for implementation. No push or release is authorized yet."
  - Conditions, quoted from the decision:
    1. "Redirect stdin to `/dev/null` inside `ssh_vm`, preserving stdout, stderr, exit status and argument
       handling."
    2. "Ensure both scripts load the shared helper reliably regardless of the caller's working directory." Both
       scripts already set `SCRIPT_DIR` from `$0` (cluster_test.sh:72, health_check.sh:23), as the existing check
       files do.
    3. "Preserve existing messages, retry behavior and pass/fail semantics when extracting the loops."
    4. "The fake SSH commands must genuinely consume stdin."
    5. "The first commit must fail the self-test specifically because only the first service is reached. The second
       commit should contain the actual stdin fix."
  - Qualification for the closing runs, quoted: "Don't automatically classify every newly exposed unreachable
    service as a product bug. First distinguish a genuine CCattler defect from testbed configuration, DNS,
    deployment or workload problems. File a separate milestone when the underlying cause is established." Recorded
    in design.md, "Decisions recorded during apply".
  - Approved sequence: commit the proposal locally; implement with the two-commit test-first sequence; verify
    independently; push E2E and health-check runs; patterns review; full Deploy Testbed closing run.

## 1. Tests first, recorded failing (lead-developer)

- [x] 1.1 Rerun the stdin audit over `test/e2e/*.sh`, `test/e2e/*/*.sh`, `test/e2e/workloads/*.workload` and
  `deploy/ansible/*.sh`. It must find:
  - every `while … read` loop that calls an SSH helper on the loop's stdin: exactly the three loops of design.md
    Context;
  - every `ssh_vm` caller that pipes or redirects local data into it: none.

  Record the commands and the counts here.
  - Evidence: scratchpad m317/audit-read-loops.sh over test/e2e/*.sh, test/e2e/*/*.sh, test/e2e/workloads/*.workload,
    deploy/ansible/*.sh finds exactly 3 loops (cluster_test.sh:1217, :1298, health_check.sh:418); a grep for pipes, here-strings
    or redirects into ssh_vm finds 0 callers.
- [x] 1.2 Move the shared helper and the loops without changing behaviour (design.md D2, D3):
  - Create `test/e2e/node_ssh.sh` with `ssh_vm` and `vm_has_active_agent`, using `${BAREMETAL:-false}`, and still
    without the stdin redirect.
  - Create `test/e2e/service_checks.sh` with `check_vip_reachability_and_dns`, `check_http_through_vips` and
    `check_endpoint_reachability`. Each takes the status JSON, and `VIP_RETRY_PAUSE_SECONDS=5` replaces the
    `sleep 5`.
  - `cluster_test.sh` and `health_check.sh` source both files and call the functions.

  Verify:
  - `shellcheck -x test/e2e/node_ssh.sh test/e2e/service_checks.sh test/e2e/health_check.sh` reports nothing new
    against the base. Record the base and new counts for `cluster_test.sh`.
  - `bash -n` on every changed script passes.
  - `git diff -M --color-moved` shows the loop bodies as moved, apart from the function wrappers, the status-JSON
    argument and the retry constant.
  - Evidence (commit 459d6e83): shellcheck -x from the repo root: node_ssh.sh 0, service_checks.sh 1 (SC2034 short_name, moved
    unchanged from cluster_test.sh), health_check.sh base 1 → new 1 (SC2001, unchanged); cluster_test.sh base 48 →
    new 47 findings; bash -n passes. Moved loop bodies differ from the base only in the wrappers, status_json
    argument, `sleep "$VIP_RETRY_PAUSE_SECONDS"`, the two constants and `${BAREMETAL:-false}`.
- [x] 1.3 Write `test/e2e/service_loops_selftest.sh` (design.md D4) with the cases `every-service-vmherd`,
  `every-service-baremetal`, `last-vip-unreachable`, `last-endpoint-unreachable` and `last-fast-start-http-fails`.
  - The fakes `vmherd` and `ssh` read all their stdin, log each call and answer by the remote command's leading
    word.
  - Each case runs in a subshell. A call the fakes cannot answer fails the case.
  - Evidence: test/e2e/service_loops_selftest.sh (commit 459d6e83). Fakes `vmherd`/`ssh` run `cat > /dev/null` first, log
    each call, answer by the leading word (systemctl, nc, dig, curl, timeout); anything else is logged UNANSWERED and fails the case.
- [x] 1.4 Write `TestE2EServiceLoopsReachEveryService` in `integration/service_loops_selftest_test.go`. It runs the
  self-test with `bash` and fails with its output on a non-zero exit, or when `bash` or `jq` is missing (no skip).
  - Evidence: integration/service_loops_selftest_test.go (commit 459d6e83); fails on a missing bash or jq.
- [x] 1.5 Commit 1.2–1.4 without the fix, then record the failure here:
  - Run `go test -run TestE2EServiceLoopsReachEveryService -count=1 ./integration/` on that commit. It must fail.
  - `every-service-vmherd` and `every-service-baremetal` must show only the first service in the call log.
  - The three `last-*` cases must report that the check passed or that the service was not named.

  Record the commit, the command and the failing lines.
  - Evidence: red commit 459d6e83. `go test -run TestE2EServiceLoopsReachEveryService -count=1 ./integration/` → FAIL. Failing lines:
    every-service-vmherd and every-service-baremetal: `call not made: worker-1: nc -zv -w5 10.200.0.12 8080`, the same for
    10.200.0.13:80, every `dig +short web.cca.local` / `whoami.cca.local` and the whoami curls (only the first service, db, is in
    the call log); last-vip-unreachable: `exit status 0, want non-zero`, `output lacks: WARNING: VIP 10.200.0.13:80 (whoami) NOT
    reachable from worker-1`; last-endpoint-unreachable: `output lacks: 1 endpoint(s) unreachable`, `output lacks: HEALTHY=false`;
    last-fast-start-http-fails: `exit status 0, want non-zero`, `output lacks: FAIL: Fast-start service HTTP check failed`.
    Full output: scratchpad m317/red-go-A.txt.

## 2. Implementation (lead-developer)

- [x] 2.1 Add the stdin redirect to both branches of `ssh_vm` (design.md D1), with the header comment saying that
  callers cannot send data through stdin. No other change in this commit.

  Verify: `go test -run TestE2EServiceLoopsReachEveryService -count=1 ./integration/` passes, and
  `bash test/e2e/service_loops_selftest.sh` prints `PASS` for all five cases. Record both outputs.

  - Evidence (commit 131f4d5e, only the two `< /dev/null` redirects in node_ssh.sh): `bash test/e2e/service_loops_selftest.sh`
    prints PASS for every-service-vmherd, every-service-baremetal, last-vip-unreachable, last-endpoint-unreachable,
    last-fast-start-http-fails, then `all cases passed`; `go test -run TestE2EServiceLoopsReachEveryService -count=1 -v ./integration/`
    → `--- PASS ... ok`. The header comment of ssh_vm (stdin is /dev/null, callers cannot send data through it) was already
    in commit 459d6e83, so 131f4d5e holds the redirects only.

## 3. Documentation and call graph (lead-developer)

- [x] 3.1 `design/TESTING.md`:
  - Add `service_loops_selftest.sh` to the self-test list (line 235), noting that CI runs it through
    `TestE2EServiceLoopsReachEveryService`.
  - Add a line saying that the testbed's remote calls go through `test/e2e/node_ssh.sh`, which never passes the
    caller's stdin.

  Verify: `grep -n "service_loops_selftest\|node_ssh.sh" design/TESTING.md` finds both.
  - Evidence: design/TESTING.md:235 (self-test list) and :237 (node_ssh.sh never passes the caller's stdin).
- [x] 3.2 Update `design/graphs/CI_GRAPH.md` where it describes `health_check.sh` and the cluster-test VIP, DNS and
  HTTP steps, so that it names the new sourced files and functions. Update the header comments of the sourced check
  files that name `ssh_vm`'s origin.

  Verify: `grep -n "service_checks.sh\|node_ssh.sh" design/graphs/CI_GRAPH.md` finds them, and no doc still says that
  `ssh_vm` is defined in `cluster_test.sh` (check with `grep -rn "ssh_vm" design/ test/e2e/*_checks.sh`).

  - Evidence (lead-developer, 2026-12-20): CI_GRAPH.md section 6 names node_ssh.sh and service_checks.sh
    (`grep -n "service_checks.sh\|node_ssh.sh" design/graphs/CI_GRAPH.md`); `grep -rn ssh_vm design/ test/e2e/*_checks.sh`
    finds no doc or header that says ssh_vm is defined in cluster_test.sh (the check files only list ssh_vm as used).
## 4. Main-session verification after each hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 4.1 The main session itself:
  1. Runs the self-test, the Go test, `shellcheck` and `bash -n`, instead of relying on the report.
  2. Repeats 1.5 on the red commit.
  3. Reads the moved functions against the base loops line by line, and the fakes against D4. The fakes must read
     stdin, and an unanswered call must fail.
  4. Looks for reachable cases the spec and tests may have missed, for example:
     - a service with no VIP in Check 9;
     - a node without an agent in the VIP loop;
     - a status with no `networking` entries.
  5. Records its findings here.
  - Evidence (main session, 2026-12-20, on d27d257e; commits A 459d6e83, B 131f4d5e, C d27d257e):
    - **Red on A.** In a detached worktree of 459d6e83, `go test -run TestE2EServiceLoopsReachEveryService -count=1
      ./integration/` → FAIL on all 5 cases. Both `every-service-*` outputs hold only `db (10.200.0.11:5432): HTTP 200
      — ok`. `last-fast-start-http-fails` lacks the fast-start failure line. That is the condition-5 failure: only the
      first service is reached.
    - **Green on HEAD.** The same command passes (1.24 s). `go test -short -count=1 ./integration/` passes.
    - **Commit B** holds only the two `< /dev/null` redirects in `test/e2e/node_ssh.sh` (`git show 131f4d5e`, 2
      insertions, 2 deletions).
    - **Lint.**
      - `golangci-lint run ./...` → 0 issues; `gofmt -l integration/` prints nothing.
      - `bash -n` passes on all five changed scripts.
      - `shellcheck -x -f gcc`: node_ssh 0, service_loops_selftest 0, service_checks 1 (SC2034 `short_name`, moved
        unchanged), health_check 1 (the old SC2001), cluster_test 62 against 68 on the base.
    - **The move.** I compared the base loops (cluster_test.sh:1211–1365, health_check.sh:411–447 at a30d9872) with
      service_checks.sh after stripping indentation. The only differences are:
      - the three function wrappers;
      - `local status_json` (in place of `NET_JSON` and `STATUS_JSON`);
      - `sleep "$VIP_RETRY_PAUSE_SECONDS"`;
      - `HTTP_PORTS_REGEX` and `FAST_START_SERVICES` moved to the top as commented constants.

      Every log message, retry count and `fail`/`warn` call is unchanged (condition 3). The step headings and the
      status fetch stay in the callers.
    - **Loading.** Both scripts source `node_ssh.sh` and `service_checks.sh` through `SCRIPT_DIR`
      (health_check.sh:122, cluster_test.sh:155), before the first `ssh_vm` use (health_check.sh:133,
      cluster_test.sh:607) (condition 2).
    - **stdin callers.** No caller of `ssh_vm` or its wrappers pipes or redirects local data into it. The only `<`
      found is inside the remote command string (health_check.sh:185), and `local_admin_access.sh`'s `curl -H @-`
      reads a pipe on the remote side.
    - **The fakes** (condition 4).
      - Both `vmherd` and `ssh` run `cat > /dev/null` before anything else.
      - An unknown remote command is logged as `UNANSWERED` and fails the case.
      - The bare-metal fake takes the node only from the arguments before the command, so the `@` in `dig … @ns`
        cannot be mistaken for a node.
    - **Shell options.** The self-test runs its cases without `set -e`, while both scripts use it. A scratch copy that
      runs each case under `set -Eeuo pipefail`
      (`/tmp/claude-1000/s/706682706998/scratchpad/m317/selftest-errexit.sh`) gives the same 5 PASS, so the missing
      option hides nothing today.
    - **Edge cases** (unchanged by the move, so not new findings):
      - a service with no VIP in Check 9 logs "no VIP assigned, skipping";
      - a node without an agent is skipped in the VIP and HTTP loops (the self-test's `ctrl` covers it);
      - an empty `networking` list takes the existing "No networking entries" branches.
    - **F1, open: the every-service cases do not check the per-service result lines.** The spec scenario "Every
      service reached on VMs" ends with "each check reports its result for every service", and names this test.
      - The `every-service-*` cases assert only the call log. They never check that a result line was logged for
        each service: `VIP … (svc) reachable from <node>`, `DNS … (correct) from <node>`, `HTTP 200 from <node> -> svc`
        and Check 9's `svc (vip:port): HTTP 200 — ok`.
      - Today the code that logs follows each call directly, so nothing is wrong yet. But the spec clause is not
        enforced.
      - Proposed rework, test only: assert those lines in both `every-service-*` cases.
      - **Fixed** in 6bd9c40a (rework approved by the user 2026-12-20). The commit changes only
        `test/e2e/service_loops_selftest.sh`: `every_service_expected_output` and `missing_output_lines` require,
        matched with `grep -F` on the exact text in service_checks.sh:
        - the VIP line for every service from each agent node;
        - the DNS line for every service from every node;
        - the HTTP 200 line for both HTTP-port services from each agent node;
        - Check 9's line for all three services.

        The node names are VM names in both modes, because only the call log holds IPs. The VIP line cannot match the
        `NOT reachable` warning.
      - Main-session re-check on 6bd9c40a:
        - The self-test passes all 5 cases, and `go test -run TestE2EServiceLoopsReachEveryService -count=1
          ./integration/` → ok.
        - `shellcheck -x test/e2e/service_loops_selftest.sh` → 0 findings.
        - In a worktree of 6bd9c40a with both redirects removed from node_ssh.sh, all 5 cases FAIL. The
          `every-service-*` cases report the missing result lines, for example `output lacks: DNS web.cca.local ->
          10.200.0.12 (correct) from ctrl` and `output lacks: HTTP 200 from worker-1 -> whoami (10.200.0.13:80)`.
    - **Result:** no open finding. Next are 5.1 (CI Test run after the push), 5.2 (push E2E and health-check runs) and
      5.3 (the reviews).

## 5. Closing checks

- [x] 5.1 Lint and unit tests:
  - `gofmt -l integration/` prints nothing.
  - `golangci-lint run ./...` reports 0 issues.
  - `shellcheck -x` on the changed scripts reports nothing new.
  - CI's Test run on the pushed commit passes, including `TestE2EServiceLoopsReachEveryService`.

  Record the run ID.
  - **4bb39172 (before F2):** Test 50627251364 passed (`ok …/integration` under `-short`; the test has no skip).
    Lint and shellcheck recorded in 4.1.
  - **a6ac9234 (carries the F2 fix d52400e4, checked with `git merge-base --is-ancestor`):** Test 50628993147
    passed: both integration jobs `ok …/integration` (25.7 s, 13.5 s); the test has no skip. shellcheck on the F2
    change: 0 warnings (main-session check in 5.3).
- [x] 5.2 Real runs on the pushed fix (spec scenarios `e2e-run:vip-every-service` and
  `health-check:endpoints-every-service`). Record each run ID, the services named in its log, and the duration of the
  VIP/DNS and HTTP steps before and after:
  - **Push E2E run:** a VIP line and a DNS line for every service in the status, from every node with an active
    agent, and an HTTP line for every HTTP-port service.
  - **Health-check run** (scheduled or dispatched): a Check 9 line for every service.

  Classify any newly exposed failure under the CLAUDE.md rule (design.md, Risks) before anything else.
  - **Push E2E, done:** run 50627251328 on 4bb39172 (success). Every one of the 4 services (mariadb, nginx, whoami,
    wordpress) has a VIP line from both agent nodes (cca-lan-worker-1, -2) and a DNS "(correct)" line from all three
    nodes; nginx, whoami and wordpress have an HTTP 200 line from both workers (mariadb skipped as a non-HTTP port).
    26 lines from 14:54:16 to 14:55:22 (about 66 s). Before: run 50619750441 on a9f4711a reached only the first
    service, mariadb for VIP and DNS and nginx for HTTP: 7 lines from 13:39:35 to 13:39:56 (about 21 s). Job time
    8 m 48 s before, 8 m 23 s after. No failure newly exposed. Logs: scratchpad `m317/e2e-*.log`.
  - **Push E2E on the F2 commit:** run 50628993255 on a6ac9234 (success, job 8 m 39 s). The same 26 lines: VIP from
    both workers and DNS "(correct)" from all three nodes for mariadb, nginx, whoami and wordpress; HTTP 200 from both
    workers for nginx, whoami and wordpress; 15:11:21 to 15:12:28 local time (about 67 s). "All checks passed".
  - **Health check, done:** run 50630320578 on f3771e57 (dispatched, success, "HEALTH CHECK: PASS (0 warnings)").
    Check 9 from cca-lan-worker-1 names every service: mariadb "TCP open (non-HTTP service)", nginx, whoami and
    wordpress "HTTP 200 — ok"; 15:19:17 to 15:19:29 local time (about 12 s). Before: scheduled run 50591143264 on
    e91c6ffb named only mariadb (08:27:21 to 08:27:22, about 1 s). Check 10 unchanged in both (2 and 5 containers on
    the workers). No failure newly exposed. Logs: scratchpad `m317/health-*.log`.
- [x] 5.3 Independent review:
  - **Correctness:** `code-reviewer` (Opus, effort high) on the milestone diff against the spec and design, with the
    Codex adversarial review. It runs the self-test on the red commit of 1.5 and confirms that it fails there.
  - **Patterns:** a separate `code-reviewer` run against design/Anti-pattern.md and its references.
  - **No `security-audit`:** no auth, secrets, enrollment or network-facing change.

  Record each finding as fixed or rejected, with one line of reasoning. Stop after each round for the user's go (at
  most 2 rounds).
  - **Patterns, round 1 (a30d9872..4bb39172): approved, no finding.** All three checklists of Anti-pattern.md were
    applied. Anti-patterns: the longest function is 78 lines; every new function is called; the duplicate `ssh_vm` is
    gone; the retry pause became a named constant. Design patterns: none forced; the moved loops keep their global
    variables, listed in each file's header. Data structures and algorithms: no new structure, sort or lookup, so the
    checklist found nothing to apply; the extra SSH calls (services × nodes) are the accepted run-time cost.
    Codex: approve, no findings. Main-session check: function lengths and the `vm_has_active_agent` caller
    (cluster_test.sh:1641) confirmed. Notes: scratchpad `m317/review-patterns.md`.
  - **Correctness, round 1 (a30d9872..4bb39172): request changes, one Medium (F2).** Move, stdin callers,
    `BAREMETAL` in the health check, loading and red/green checked with no finding; Codex: approve, no findings.
    Notes: scratchpad `m317/review-correctness.md`.
  - **F2 (Medium, round 1), fixed** in d52400e4 ("the self-test counts every-service failures in its
    exit status"; rework approved by the user 2026-12-20). `case_every_service` fed `report_case` through a pipe, so
    its `FAILURES` increment ran in a subshell and was lost. It now uses `report_case ... < <(...)`; the other call
    site already uses a here-string. Test only. Evidence in the scratchpad `m317/f2/`: `clean.out` (5 PASS, exit 0)
    and `clean.go.out` (ok); `baremetal.out` (only the bare-metal redirect removed: every-service-baremetal FAIL,
    exit 1) and `baremetal.go.out` (FAIL); `vmherd.out` (only the vmherd redirect removed: exit 1) and
    `vmherd.go.out` (FAIL); `dns.out` (the "(correct)" log text changed: both every-service cases FAIL, exit 1).
    `shellcheck -x` 0 warnings, `bash -n` passes.
    Main-session check (`m317/verify_f2.sh`, outputs in `m317/f2-main/`): only the bare-metal redirect removed, on
    4bb39172 the case prints FAIL but the script says "all cases passed", exits 0 and the Go test passes (the bug);
    on 337435a6 the same break exits 1 ("1 case(s) failed") and `TestE2EServiceLoopsReachEveryService` FAILs. Only
    the vmherd redirect removed: exit 1, Go test FAIL. Unmodified: 5 PASS, exit 0, Go test ok, both modes reach
    every service with every result line. `git diff --stat 4bb39172..337435a6`: only the self-test and tasks.md,
    no production code.
  - **Correctness, round 2 (final, F2 rework d52400e4): approved, no finding.** `code-reviewer` (Opus, high) broke
    one thing at a time in worktrees: the bare-metal redirect and the DNS "(correct)" line each exit 0 on 4bb39172
    and exit 1 with the Go test failing on HEAD; the vmherd break exits 1; unchanged HEAD gives 5 PASS. Failures from
    both checks inside the process substitution (`case_problems`, `missing_output_lines`) now count. The script runs
    `set -uo pipefail` with no errexit or ERR trap (checked: line 8, trap on EXIT only). Codex: approve, no findings.
    Main-session check: its run table matches `m317/f2-main/`; `git worktree list` shows only master. Notes:
    scratchpad `m317/review-correctness-r2.md`, runs in `m317/r2/`. Patterns review not reopened (user decision
    2026-12-20).
- [ ] 5.4 A full Deploy Testbed run (job summary says `full run`) on the closing commit, dispatched by the user
  (spec scenario `deploy-run:vip-every-service`). Record the run ID, the VIP, DNS and HTTP lines for every service of
  its workloads, and the other push CI runs.
  - **Run 50630246295 on f3771e57 (planned full run, no check group skipped): failed, preserved, not rerun.** Step 5.7
    now reaches all 9 services: 52 passing lines (25 VIP, 27 DNS). It fails on one: VIP 10.176.0.3:8080 (Airflow
    `webserver`) NOT reachable from cca-deploy-ctrl (attempts 13:23:19–13:23:45 UTC) and cca-deploy-worker-1 (up to
    13:24:13), reachable from cca-deploy-worker-2 at 13:24:14. The other 8 services pass from all three nodes, and
    DNS is correct for all 9.
  - **Cause (agent and server journals in the run log):** the webserver runs on cca-deploy-ctrl. Its startup probe
    failed until 13:23:47; the readiness probe (`initial_delay 30s`, test/e2e/workloads/airflow.cca) passed after
    that, and the server logged "endpoint reconciliation created=1" at 13:24:12. Before that the VIP had no backend,
    as designed. The check starts once one instance is running (`ENDPOINT_COUNT -gt 0`, cluster_test.sh Step 5.6),
    then tries each VIP 3 times, 5 s apart.
  - **Classification:** test bug newly exposed by this fix, not a product defect: the check races a slow-start
    service's readiness. Before M317 only the first service (metadata-db) was probed. Waiting for readiness changes
    the check's semantics, which the approval keeps out of M317 (condition 3), so it needs its own milestone. Under
    design.md Risks, M317 cannot close until that is fixed or the user decides otherwise. Filed as M335 (user
    decision 2026-12-20), placed immediately before this closing run; the run is repeated after M335 passes.
  - Push CI on f3771e57, all success: Test 50630206143, CodeQL 50630206211, Trivy 50630206182, Pages 50630206168.

## Workflow follow-up

- Release with `scripts/release.sh M317 <version>` after the user's approval.
- Archive the change with its specs synced (`deploy-test-runs`), and move Phase 317 to milestones-archive.md.
