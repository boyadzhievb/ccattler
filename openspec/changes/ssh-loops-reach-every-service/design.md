# Design

## Context

See proposal.md, "Why". The current state:

- **Two `ssh_vm` copies.**
  - `test/e2e/cluster_test.sh:363` uses `vmherd ssh`, or plain `ssh` when `BAREMETAL=true`.
  - `test/e2e/health_check.sh:120` uses `vmherd ssh` only.
  - Neither closes stdin, and both scripts run code on load, so neither can be sourced by a test.
- **The three loops.**
  - Check 9 (`health_check.sh:418`) reads `done < <(jq …)`.
  - VIP and DNS (`cluster_test.sh:1217`) and HTTP (`cluster_test.sh:1298`) read `done <<< "$VIP_SERVICES"`.
  - Every SSH call in a loop body inherits that stdin: `vm_has_active_agent`, `nc`, `dig`/`getent`, `curl`, and the
    TCP fallback.
- **Callers.** An audit of every `ssh_vm` caller and its wrappers found none that sends local data to the remote side
  through stdin. Every `<` in those calls is inside the remote command string. The audit script is
  scratchpad `m317/audit-read-loops.sh`, and its result is recorded in tasks.md 1.1.
- **Precedent.** `wordpress_checks.sh`, `gate_tls_checks.sh` and `volume_recreation_checks.sh` are already sourced
  check files. They name the caller's functions and variables they use in their header.
- **No self-test runs in CI.** `check_groups_selftest.sh` and the others are run by hand only.
  `integration/e2e_workflow_test.go` already checks testbed workflow files in CI.

## Goals / Non-Goals

**Goals:**

- Fix the defect in the one place every remote call already passes through, so a loop added later is covered too.
- Make the real helper and the real loop bodies testable without a cluster, and run that test on every push.

**Non-Goals:**

- Changing what a check tests, how often it retries, or how it judges the result. The only edit inside the loop bodies
  is a named constant for the VIP retry pause (D3).
- Restructuring the surrounding steps: the data-plane dumps, the cross-node path assertion, and the health check's
  other checks.

## Decisions

### D1. `ssh_vm` closes stdin for the remote call

Both branches redirect the SSH command's stdin from `/dev/null`:

- `vmherd`: `(cd "$VMHERD_DIR" && "$VMHERD_BIN" ssh "$vm_name" -- "$@") < /dev/null`
- bare metal: `ssh … "$@" < /dev/null`

The same redirect works for both commands, and `vmherd ssh` may not accept `ssh -n`.

Alternatives considered:

- **A separate file descriptor per loop** (`read -u 3 … 3<<<"$list"`): it fixes the three loops but leaves the trap
  for the next loop someone writes.
- **Reading the list into an array first** (`mapfile`, then `for`): same drawback, and it touches every loop body.
- **Both the helper fix and one of these:** it adds code without adding protection, because every remote call goes
  through `ssh_vm`.

A caller that ever needs to send data through stdin must use another helper. The header comment of `ssh_vm` says so.

### D2. One sourced SSH helper: `test/e2e/node_ssh.sh`

`ssh_vm` (D1) and `vm_has_active_agent` move into this file.

- **Callers.** `cluster_test.sh` and `health_check.sh` source it instead of defining `ssh_vm` themselves. The sourced
  check files keep using it unchanged.
- **The bare-metal branch in the health check.** The health check gets the branch but never takes it:
  `${BAREMETAL:-false}` keeps it working under `set -u`. The branch's `fail` call for an unknown node can only run in
  `cluster_test.sh`, which defines `fail`.
- **Why.** The self-test (D4) must exercise the real helper. A copy inside the test would pass whatever the scripts
  do.
- **Rejected:** keeping two definitions and adding the redirect to each. Neither definition could be tested, and the
  two copies could drift apart again.

### D3. The three loops move into `test/e2e/service_checks.sh`

Each loop becomes one function that takes the status JSON as its argument:

| Function | Moved from | Called from |
|---|---|---|
| `check_vip_reachability_and_dns` | `cluster_test.sh:1212–1270` | `cluster_test.sh` |
| `check_http_through_vips` | `cluster_test.sh:1286–1365` | `cluster_test.sh` |
| `check_endpoint_reachability` | `health_check.sh:411–446` | `health_check.sh` |

- **Unchanged.** Log lines, pass/fail variables, `fail`/`warn` calls and the closing summaries stay as they are. The
  callers keep fetching the status and logging the step heading.
- **One edit.** The hard-coded `sleep 5` between VIP attempts becomes `VIP_RETRY_PAUSE_SECONDS=5`, so the self-test
  can set it to 0 (anti-pattern rule: no magic numbers).
- **Header.** The file lists what it uses from its caller: `log`, `fail` or `warn`, `ssh_vm`,
  `vm_has_active_agent`, `VM_NAMES` and `ACTIVE_AGENT_NODE`, as the other check files do.

### D4. The self-test: `test/e2e/service_loops_selftest.sh`, run by a Go test

**Setup.** The self-test sources `node_ssh.sh` and `service_checks.sh` and defines `log`, `fail` and `warn` the way
the scripts do. It then runs each case in a subshell, because `fail` exits.

**The fake commands.**

- Two fakes are written to a temporary directory: `vmherd`, set as `VMHERD_BIN`, and `ssh`, placed first on `PATH`
  for bare metal.
- Each fake first reads all of its stdin (`cat > /dev/null`), which is what real `ssh` does with stdin it is given.
- It then appends one line to a call log: node and remote command.
- It answers from the remote command:
  - `systemctl is-active` → `active`;
  - `nc` → `succeeded`;
  - `dig`/`getent` → the service's VIP;
  - `curl -w` → `200`;
  - a body `curl` → a line with `Hostname:`.
- An environment variable names the VIP that must fail. That VIP's `nc` and `/dev/tcp` checks fail, and its `curl`
  answers `000`.

A stub that never reads stdin would hide the defect, as the user noted when setting the scope. The fakes therefore
read stdin on every call.

**The cases.** All use a three-service status, matching the spec scenarios:

| Case | What it asserts |
|---|---|
| `every-service-vmherd` | The call log has the VIP and DNS calls for every service from every agent node, an HTTP call for both HTTP-port services, and three Check 9 calls. |
| `every-service-baremetal` | The same, through the `ssh` fake. |
| `last-vip-unreachable` | The third service is named, and the subshell exits non-zero. |
| `last-endpoint-unreachable` | "1 endpoint(s) unreachable" is logged, and `HEALTHY=false`. |
| `last-fast-start-http-fails` | whoami is last, its failed status is named, and the subshell exits non-zero. |

**How it runs.**

- The self-test prints `PASS`/`FAIL` per case and exits non-zero on any failure, following `check_groups_selftest.sh`.
- `TestE2EServiceLoopsReachEveryService`, in a new file `integration/service_loops_selftest_test.go`, runs it with
  `bash`, and fails with the self-test's output if it exits non-zero.
- It fails rather than skips when `bash` or `jq` is missing, because a skipped check never counts as a pass. CI's
  `ubuntu-latest` has both.
- The `integration` package already runs in the Test workflow, so no workflow change is needed.

### D5. Red first

1. **First commit.** It moves the code (D2, D3) without the redirect and adds the self-test. On that commit the
   self-test must fail: on the `every-service-*` cases only the first service is in the call log, and on the
   `last-*` cases the run passes. Its output is recorded in tasks.md.
2. **Second commit.** It adds the redirect (D1) and nothing else, and the self-test passes.

The reviewer repeats the first step on the first commit. This keeps the test from proving only that code was moved.

## Risks / Trade-offs

- **Services never checked before may now fail.** Airflow, metadata-db and the WordPress services are an example. A
  VIP that is unreachable now fails the cluster test, and a missing DNS name now logs a warning.
  - **Mitigation:** classify the failure under the CLAUDE.md rule.
  - **If it is a product defect:** it gets its own milestone, bugs first, and no check is weakened.
  - **If it blocks the closing run:** M317 cannot close until that defect is fixed or the user decides otherwise.
- **The runs take longer.**
  - **Per service:** one agent check and one `nc` per agent node, one or two DNS calls per node, and up to two
    `curl`s for an HTTP port.
  - **Estimate:** about ten services on three nodes is roughly 100–150 SSH calls, one to three minutes more per
    run.
  - **Mitigation:** the run durations before and after are recorded in tasks.md. No trimming in this milestone.
- **A future caller pipes data into `ssh_vm`.** The data would arrive as `/dev/null`, so the remote command reads
  nothing.
  - **Mitigation:** the helper's header comment says so (D1). Today's callers were audited (tasks.md 1.1).
- **The self-test's fakes drift from the real remote commands.**
  - **Mitigation:** the fakes match commands by their leading word (`nc`, `dig`, `curl`, …), not by full command
    lines.
  - **Effect:** a changed command still fails loudly as an unanswered call, not silently.

## Decisions recorded during apply

- **2026-12-20, the user, at approval:** classifying failures the newly reached services expose. A newly exposed
  unreachable service is not classified as a product bug by default. Its cause is established first, and it may be a
  CCattler defect or a problem with testbed configuration, DNS, deployment or a workload. A separate milestone is
  filed once the cause is known. This refines the first risk above. The extra 1–3 minutes of run time are accepted.

## Migration Plan

None. Only testbed scripts and one Go test change. Rollback is reverting the milestone commits.
