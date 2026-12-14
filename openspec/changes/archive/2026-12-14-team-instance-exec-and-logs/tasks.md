# Tasks

Milestone M311. Design: [design.md](design.md). Spec deltas:
[specs/service-ownership/spec.md](specs/service-ownership/spec.md) and, from task 3.4,
[specs/exec-output-capture/spec.md](specs/exec-output-capture/spec.md).

The user approved the discovery plan on 2026-12-12 (design.md "Decisions with the user"). Implementation is
approved only after the user's go on this proposal and the stop point (1.13). Base commit: the commit that records
the go.

The API tests use the proxy fixture of `api/node_debug_proxy_test.go` with a fake agent that records every path,
query and body it receives. "The agent receives no request" is asserted on that record. A test that only guards
unchanged behaviour (1.5, 1.6) is recorded as passing on the base, with that reason. Every other test fails there.
The refusal tests (1.2, 1.3) include the allowed own-instance request as their positive control, and assert the new
403 body exactly.

## 1. Tests first (record each result on the base commit before section 2)

- [x] 1.1 Write `api/TestTeamMemberExecsAndReadsLogsOfOwnInstance`: `checkout` (owner `payments`), `checkout-a1`
  on `worker-1`, and a user with `workload.read` and `workload.exec` at `team/payments`. Sub-cases: exec, logs,
  logs `follow=true`, logs `previous=true`. Each must reach the fake agent with instance `checkout-a1` and return
  its answer.
  Verify on the base: every sub-case fails with 403 from the cluster-scope check.
  - Result (tests in ff5e549, on base f06bf38): `go test -race -count=1 -run
    '^TestTeamMemberExecsAndReadsLogsOfOwnInstance$' ./api/` FAIL, all 4 sub-cases, e.g. `POST
    /api/node/debug/worker-1/exec: HTTP 403 {"error":"forbidden: api: principal \"user:paydev\" denied capability
    \"workload.exec\" at scope \"cluster\""}` (logs, follow, previous: the same for `workload.read`).
- [x] 1.2 Write `api/TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn`. Sub-cases for exec and logs on:
  - `web-b2` (owner `frontend`);
  - a platform-owned service's instance;
  - a job instance whose job is named `checkout`;
  - an instance without a mapping;
  - an unknown ID.

  Each must answer 403 with the body "forbidden: <capability> is not granted for instance <id>", and the agent must
  receive nothing. The positive control is 1.1's own-instance exec.
  Verify on the base: it fails on the positive control and on the body.
  - Result: `go test -race -count=1 -run '^TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn$' ./api/` FAIL.
    Positive control: `HTTP 403 ... denied capability \"workload.exec\" at scope \"cluster\"`. All 10 refusal
    sub-cases (web-b2, admin-c3, checkout-j1, orphan-o1, ghost-u9 × exec/logs) fail on the body, e.g. `403 message
    "forbidden: api: principal \"user:paydev\" denied capability \"workload.exec\" at scope \"cluster\"", want
    "forbidden: workload.exec is not granted for instance web-b2"`. No agent request in any refusal.
- [x] 1.3 Write `api/TestOnlyAnExactTeamGrantAllowsInstanceDebug`. Exec on `checkout-a1` by users holding
  `workload.exec` only at `team/payments/sub`, only at `node/worker-1`, or only as members of team `payments`. Each
  must answer 403 with no agent request. The positive control is a user with exactly `team/payments`, who is
  allowed.
  Verify on the base: it fails on the positive control.
  - Result: `go test -race -count=1 -run '^TestOnlyAnExactTeamGrantAllowsInstanceDebug$' ./api/` FAIL. Positive
    control (`exact-team`): `HTTP 403 ... denied capability \"workload.exec\" at scope \"cluster\"`. The three
    refusals (sub-team, node-scope, member-only) also fail, on the exact 403 body only (the refusal note above
    requires the new body for 1.3); none reached the agent.
- [x] 1.4 Write `api/TestInstanceDebugLookupFailureIsRefused`. `serviceOwnerStore` is wrapped in a store that fails
  the read of `observed/instance/checkout-a1/service` (sub-case `mapping`) or of `desired/service/checkout/owner`
  (sub-case `owner`). A payments member's exec and logs must answer 503, with no agent request.
  Verify on the base: it fails with 403.
  - Result: `go test -race -count=1 -run '^TestInstanceDebugLookupFailureIsRefused$' ./api/` FAIL, all 4
    sub-cases (mapping/owner × exec/logs): `HTTP 403 {"error":"forbidden: api: principal \"user:paydev\" denied
    capability ... at scope \"cluster\""}, want 503`. The failing store is the existing `scriptedStore`
    (`failKey`), set with `SetServiceOwnerStore`.
- [x] 1.5 Write `api/TestClusterScopeInstanceDebugIsUnchanged`. A user with both capabilities at cluster scope sends
  exec and logs for a platform-owned instance and an unmapped instance, while the store fails mapping reads. Each
  must reach the agent.
  Verify on the base: it passes. It guards that the cluster path stays free of lookups.
  - Result: `go test -race -count=1 -run '^TestClusterScopeInstanceDebugIsUnchanged$' ./api/` PASS (guard): the
    base checks cluster scope only and reads no mapping, so admin-c3 and orphan-o1 reach the agent while the
    mapping keys and the `observed/instance/` scan fail.
- [x] 1.6 Write `api/TestNodeDebugEndpointsRefuseTeamScope`. A user with `node.read`, `node.manage`,
  `workload.read` and `workload.exec`, all at `team/payments`, calls `containers`, `images`, `stats` and
  `images/pull`. Each must answer 403, with no agent request.
  Verify on the base: it passes. It guards that the node-level endpoints stay cluster-only.
  - Result: `go test -race -count=1 -run '^TestNodeDebugEndpointsRefuseTeamScope$' ./api/` PASS (guard): the base
    checks every endpoint at cluster scope, so all four answer 403 and the agent records no request.
- [x] 1.7 Write `api/TestProxyForwardsTheInstanceItChecked`, with the sub-cases below.
  - Exec bodies with `checkout-a1` and `web-b2`, as two `instance_id` keys in both orders, and as `instance_id`
    with `INSTANCE_ID` in both orders. Each must be refused, or reach the agent with a body holding exactly one
    `instance_id`, `checkout-a1`. `web-b2` must never reach the agent, and at least the orders that decode to
    `checkout-a1` must be forwarded.
  - Logs with `instance=checkout-a1&instance=web-b2` must answer 400.
  - An empty ID, `../x`, `a/b` and `-x`, for exec and logs, by a payments member and by a cluster-scope user, must
    answer 400.

  Verify on the base: the forwarded-order and invalid-ID cluster sub-cases fail. The base forwards the original
  body and an unchecked exec ID.
  - Result: `go test -race -count=1 -run '^TestProxyForwardsTheInstanceItChecked$' ./api/` FAIL.
    - Forwarded orders (`web-b2 first`, `INSTANCE_ID then instance_id`): `a body that decodes to checkout-a1 must
      be forwarded: HTTP 403 ...`. The two orders that decode to web-b2 pass (refused with 403, as allowed).
    - Invalid-ID cluster sub-cases (8, opsdev): e.g. `agent received [{path:/debug/exec ...
      body:{"args":["hostname"],"instance_id":"../x"} instance:../x}], want no request` and `HTTP 200`.
    - Also failing, not listed above: the repeated logs parameter and the 8 invalid-ID payments-member sub-cases
      answer 403 (cluster check) instead of 400. Same cause: the base's cluster check runs before any validation.
- [x] 1.8 Write `api/TestLogStreamEndsWhenInstanceAccessEnds`, on a real `httptest` server with a short
  re-authorization interval. A payments member follows `checkout-a1`'s logs while the fake agent streams lines.
  Sub-cases:
  - `grant revoked`;
  - `owner moved` (`checkout`'s owner fact becomes `frontend`);
  - `unchanged`: several intervals pass, and the stream stays open and keeps delivering lines;
  - `cluster grant revoked`: a cluster-scope follower.

  For each ended stream, assert:
  - the client's body read fails within one interval plus margin;
  - no bytes arrive after the change and no `event: closed` line arrives;
  - a `stream.close` deny audit entry names the principal.

  Verify on the base: the team sub-cases fail at open with 403, and `cluster grant revoked` fails because the
  stream never ends.
  - Result: `go test -race -count=1 -v -run '^TestLogStreamEndsWhenInstanceAccessEnds$' ./api/` FAIL. `grant
    revoked`, `owner moved`, `unchanged`: `open logs follow: HTTP 403 {"error":"forbidden: api: principal
    \"user:paydev\" denied capability \"workload.read\" at scope \"cluster\""}`. `cluster grant revoked`: lines
    stream through the proxy, then `log stream still open 2.12s after the change`. Harness: the M216 stream harness
    (interval 100 ms) plus a loopback recording agent; the agent's lines are paused before the change, so any byte
    after it would come from the server.
- [x] 1.9 Write `cmd/cca/TestLogsReportsAStreamCutByTheServer`. Against a test server, `cca logs -f` on a stream
  that the server aborts mid-body must print "log stream ended unexpectedly; reconnect" and exit 1. On a stream that
  ends cleanly it must exit 0.
  Verify on the base: the cut stream exits 0 without the message.
  - Result: `go test -race -count=1 -v -run '^TestLogsReportsAStreamCutByTheServer$' ./cmd/cca/` FAIL: `cut
    stream`: `stderr "", want "log stream ended unexpectedly; reconnect"` and `exit 0, want 1`; `clean end` PASS.
- [x] 1.10 Extend `api/TestTeamReaderCanaryMatrixOverEveryRoute`.
  - Add `canaryDebugEndpointClassification` over `nodeDebugEndpointRules`: logs and exec team-visible, the rest
    cluster-only. An endpoint without a class fails.
  - The fake agent echoes the instance in its answer.
  - For every canary instance, the payments reader must get logs and exec for `cnry-pay` instances only, and 403
    for `cnry-front` and `cnry-plat` ones. No answer may hold a frontend or platform canary.

  Verify on the base: it fails, because the payments instances answer 403.
  - Result: `go test -race -count=1 -run '^TestTeamReaderCanaryMatrixOverEveryRoute$' ./api/` FAIL, only on
    `POST /api/node/debug/node-1/exec` and `GET .../logs?instance=cnry-pay-svc-0`: `the payments reader got 403
    ... denied capability ... at scope \"cluster\"`. Job instances (`cnry-pay-job-0` too) are expected 403
    (not attributed, M296). The reader's `workload.exec` at `team/payments` is granted after the route sweep, so
    the sweep's `probe-node/exec` probe still meets a reader without it.
  - Stability: all new tests together with `-race -count=3`: each of the 56 api sub-tests and both CLI sub-tests
    had the same result in all three runs. Full logs: `handoff/m311/section1_results.md`.
- [x] 1.11 Add the step field `retry_seconds` to `test/e2e/adversarial/run.sh`: the step is re-run every 5 s until
  its assertions pass or N seconds have passed, and each attempt is written to the transcript. Add self-test cases
  to `run_selftest.sh`: one that passes on the third attempt, and one that never passes and fails at the deadline.
  Verify: `test/e2e/adversarial/run_selftest.sh` passes. ShellCheck is clean.
  - Result (a6272e9): `test/e2e/adversarial/run_selftest.sh` exit 0, 13/13 PASS (the 6 new ones: pass on the third
    attempt, three attempts, three transcript lines, never-passing step fails, stops after 3 attempts at 7 s, the
    deadline line). `shellcheck run.sh run_selftest.sh` clean. The retry cases run the real `run.sh` with a fake
    `vmherd` first on PATH (new `TRANSCRIPT_OVERRIDE` keeps the transcript out of the repo).
  - Also in run.sh, needed by 1.12: `capture_token` takes a list of users as well as one name; the two new users
    are in `cleanup_identities`.
- [x] 1.12 Add the replay case `team-member-debugs-own-instance` to `cases.yml`, written out in design D5 and the
  spec scenario "A team member debugs its own instance on a real cluster".
  - Revised by the user's decision of 2026-12-12 (fix A, design.md "Decisions with the user"), after the first base
    run below.
  - Users: `adv-teamdebug`, with `workload.read` and `workload.exec` at `team/payments`, and `adv-teamexec`, with
    only `workload.exec` there.
  - Services: `adv-tdx-pay` (owner `payments`) and `adv-tdx-front` (owner `frontend`), 1 instance each, image
    `"{{registry}}/nginx:1.27"`, no `stateful`. The names are new because the old `adv-td-*` carry a stale
    `stateful` flag (user decision 2026-12-12, fixture isolation; the old services stay untouched).
  - Runner, in `run.sh` with `run_selftest.sh` cases (design D5):
    - `{{registry}}` is filled in from the environment's values file, and a missing value fails the run;
    - the step field `capture: {name, pattern}`: exactly one match, otherwise the step fails; it is used as
      `${name}` in later commands and patterns.
  - Steps:
    - The admin only discovers: `get instances`, with `retry_seconds: 180`. It captures `PAY_CONTAINER` with a
      pattern that matches only an `adv-tdx-pay-<10 hex>` line that is `1/1` and `running`. A second step captures
      `FRONT_CONTAINER` the same way. Ordinal IDs are not accepted.
    - As `adv-teamdebug`, `logs adv-tdx-pay` must exit 0 and contain `${PAY_CONTAINER}`, with no `forbidden`.
    - As `adv-teamdebug`, `exec ${PAY_CONTAINER} -- echo ok` must exit 0 and print `ok`.
    - As `adv-teamdebug`, `exec ${FRONT_CONTAINER} -- echo ok` must exit 1 with no `ok`.
    - As `adv-teamexec`, `exec ${PAY_CONTAINER} -- echo ok` must exit 1 with no `ok`.
    - No admin exec step. Every exec and logs step runs with the named user's own credentials.
  - Cleanup scales both to 0 and deletes both users.
  - Verify: `run_selftest.sh` passes and ShellCheck is clean. The main session then re-runs the case on the base,
    as below, **twice in a row** on the persistent deploy cluster. Both runs must capture both instances, so the
    case does not depend on a clean cluster.

  Verify on the base: the main session runs only this case, through `ssh bojan@localhost`, against the deploy
  cluster as the last full Deploy run left it (base code). The own-instance steps fail with 403 from the debug
  proxy. Record the transcript lines.
  - Written (5b689b9); base run by the main session. One step added beyond the list above: `exec adv-td-front-0 --
    echo ok` as `adv-admin` (retry 120 s, exit 0, `ok`), the positive control that the frontend instance runs.
    `ok` is matched as the line `^ok[[:space:]]*$`, so "token" or "lookup" in an error cannot match.
  - Base run (2026-12-12, main session, through `ssh bojan@localhost`: `run.sh --env deploy --case
    team-member-debugs-own-instance` on the deploy cluster's `dev` build of 8e96d3b): 3 passed, 3 failed.
    - Step `exec adv-td-pay-0` (adv-teamdebug) failed for the expected reason: `API error: forbidden: api:
      principal "user:adv-teamdebug" denied capability "workload.exec" at scope "cluster"`.
    - The frontend exec (adv-teamdebug) and the exec-only user's exec failed as required (passed).
    - **The case itself is broken (test bug, two causes), so two steps failed for other reasons:**
      - `logs adv-td-pay`: "no running or restarting instances found" for 120 s. `nginx:1.27` never pulls on the
        deploy cluster (`parse "dummy://nginx:1.27": invalid port`): short names do not pull with containerd (M252,
        open), and the deploy cluster's images come only from its registry `192.168.124.1:5000`.
      - The admin's `exec adv-td-front-0` positive control: "has no placement" for 120 s. `adv-td-front` got the
        random ID `9b02e45499` although `desired/service/adv-td-front/stateful = true` was stored; `adv-td-pay` got
        `adv-td-pay-0`. The instance controller reads `effective/service/{svc}/stateful`, so ordinal IDs are not
        reliable on a first apply. That is the open M214 finding "Stateful `ledger` got random instance IDs"
        (milestones.md), reproduced, and a product bug outside M311.
    - The case needs a fix before it can prove anything. Spec scenario text (stateful, `adv-td-pay-0`) is
      involved, so it waits for the user at the stop point (1.13).
  - Fix A rework (lead-developer, 2026-12-12), base run again by the main session:
    - `run.sh`: `{{registry}}` in case file content is filled from the env's values file (`deploy.ccv`,
      `e2e-lan.ccv`); a missing file, missing value or a value that is not `host[:port][/path]` stops the run
      naming the file. Step field `capture: {name, pattern}`: `grep -E -o` must match exactly once (the count is
      named otherwise), checked with the assertions so a retry goes on until it holds; the value is the match, or
      its first group when the pattern has one (so a pattern can require `1/1 running` on the line and keep only
      the name). `${NAME}` is substituted in later commands and patterns; an unknown one fails the step. Each
      capture is written to the transcript (`- Captured NAME=value`).
    - Case rewritten as listed above: no `stateful`, image `"{{registry}}/nginx:1.27"`, the admin's two `get
      instances` steps (retry 180 s) capture with
      `^[[:space:]]*(adv-td-pay-[0-9a-f]{10})[[:space:]]+1/1[[:space:]]+running([[:space:]]|$)` (and the same for
      `adv-td-front`), no admin exec step. Checked against the example output (only the `1/1 running` line matches,
      value = name) and `cca lint` of the configuration with the deploy registry: ok.
    - `test/e2e/adversarial/run_selftest.sh`: exit 0, 30/30 PASS (the 13 earlier ones plus 17 new: capture used
      later, group captured, no match, two matches, match only on the third attempt, unknown `${NAME}`, registry
      filled into a staged file, missing registry value, missing values file). `shellcheck run.sh run_selftest.sh`:
      clean.
    - Second base run (2026-12-12, main session, same command): 1 passed, 6 failed. The image now pulls: both
      instances were `1/1 running` within 5 s. But both came up with ordinal IDs (`adv-td-pay-adv-td-pay-0`,
      `adv-td-front-adv-td-front-0`), so both captures matched 0 times and every later step failed on the missing
      capture.
      - Cause: residue from the first base run. It stored `desired/service/adv-td-{pay,front}/stateful = true`.
        `cca apply` never removes a field dropped from a configuration (M244, open). The DSL has no `stateful
        false`, and the CLI has no service delete. The deploy cluster is never torn down, so the stale flag stays,
        in CI too.
      - Nothing about M311 was exercised. The case needs service names that never carried `stateful`, which changes
        the spec scenario's names. That waits for the user.
  - Renamed to `adv-tdx-pay` and `adv-tdx-front` (5d17542, user decision 2026-12-12). Two back-to-back base runs
    showed both captures working with fresh IDs. But the `adv-teamexec` step passed vacuously: its output was
    `FATAL: no token for adv-teamexec (would run as admin)` with exit 1. Two runner bugs caused it, both fixed in
    91f637e (lead-developer):
    - In the `capture_token` list loop, `vmherd ssh` in `mint_token` swallowed the loop's stdin, so only the first
      user got a token. The names are now read on fd 3, and every `vmherd ssh` gets `</dev/null`.
    - `fatal` inside a step's `$(…)` only left the subshell (pre-existing). `require_identity_token` now stops the
      run in the main shell before any non-admin step runs.
    - Self-test 35/35: 5 new checks that fail on the old runner, using a fake `vmherd` that reads stdin like ssh.
      ShellCheck is clean.
  - **Final base runs** (2026-12-12, main session, two in a row on the persistent deploy cluster, `dev` build of
    8e96d3b, `run.sh` of 91f637e). Both runs: 5 passed, 2 failed, and every step's output checked:
    - The admin captures fresh running instances each run: `adv-tdx-pay-1387eefd29` and
      `adv-tdx-front-df223a4e31`, then `adv-tdx-pay-e4af3347ce` and `adv-tdx-front-46744b0781`.
    - FAIL as required on the base, adv-teamdebug's own logs: `logs error: {"error":"forbidden: api: principal
      \"user:adv-teamdebug\" denied capability \"workload.read\" at scope \"cluster\""}`.
    - FAIL as required on the base, adv-teamdebug's own exec: `API error: forbidden: api: principal
      "user:adv-teamdebug" denied capability "workload.exec" at scope "cluster"`.
    - PASS (refused), adv-teamdebug's frontend exec: `instance "<id>" has no placement — is it scheduled?`.
    - PASS (refused), adv-teamexec with its own token: `API error: forbidden: no workload.read grant at any
      scope`.
- [x] 1.13 Stop point and implementation gate. Report every result of section 1 to the user, with commands and
  output. Section 2 starts only after the user's go, which is recorded in design.md.
  - Reported 2026-12-12. Main-session check of every section 1 result (`scratchpad/m311/verify-section1.sh` on HEAD,
    production code = base f06bf38):
    - FAIL: 1.1, 1.2, 1.3, 1.4, 1.7, 1.8, 1.9 and 1.10;
    - PASS (guards): 1.5 and 1.6;
    - `go test -race -skip <new tests> ./api/` ok;
    - `run_selftest.sh` 35/35, ShellCheck clean;
    - two base replay runs as recorded under 1.12.
  - The user's go for section 2 came the same day ("go"), recorded in design.md. Base for section 2: the commit
    that records it.

## 2. Implementation (`lead-developer`; each task ends with its tests passing)

- [x] 2.1 Move `DebugExecRequest` to `types`. `agent/debug_api.go` and `cmd/cca/command_exec.go` use it. No
  behaviour change.
  Verify: `go test -race ./agent/ ./cmd/cca/` pass, and so do the existing proxy tests.
  - Result (4c45a49): `types/debug_exec.go` holds the type; the agent, `cmd/cca/command_exec.go` and three test
    files use `types.DebugExecRequest`. `go test -race -count=1 ./agent/ ./cmd/cca/ ./types/`: agent ok, types ok,
    cmd/cca FAIL only on `TestLogsReportsAStreamCutByTheServer` (1.9, expected until 2.6); `go test -race -run
    NodeDebugProxy ./api/` ok.
- [x] 2.2 Generalize `resolveWorkloadVisibility` into `resolveCapabilityTeams(authorizer, principal, capability)`
  (design D1 step 2). Visibility and `watchStreamAccess` call it with `workload.read`.
  Verify: `go test -race -run 'Visib|TeamReader|TeamWatch|Canary' ./api/` passes unchanged, before the 1.10
  extension.
  - Result (81321e9): `resolveCapabilityTeams` in `api/visibility.go`; `requireWorkloadVisibility` and
    `watchStreamAccess` pass `workload.read`. `go test -race -count=1 -run 'Visib|TeamReader|TeamWatch|Canary'
    ./api/`: every test passes except `TestTeamReaderCanaryMatrixOverEveryRoute`, which fails only on the two 1.10
    lines (payments exec and logs 403), the same as on the base.
- [x] 2.3 Add the D1 decision function and wire it into `handleNodeDebugProxy` for `exec` and `logs`, before
  `debug_address` is read. This covers: the cluster path with no lookup; fresh attribution and owner memos on
  `serviceOwnerStore`; one 403 body; 503 on a lookup error. The node-level endpoints keep the cluster check.
  Verify: 1.1 to 1.6 pass.
  - Result (b484ac6, together with 2.4: D1 needs the instance the request names, so the binding lands with it):
    `authorizeInstanceDebug` in `api/instance_debug_access.go`; the rule's typed `authorization` field sends exec and
    logs there, the node-level endpoints to `requireCapability(cluster)`. `go test -race -count=1 -run` 1.1 to 1.6:
    all PASS.
  - **Deviation to review:** a request that names no valid instance is 400 only for a caller holding the
    capability at cluster or exact team scope; any other caller gets 403 "forbidden: <capability> is not granted at
    any scope" (`decideInstanceDebugAccess`). Literal "400 before D1 for every caller" would answer 400 to a
    principal without grants, which fails `TestEveryRouteRefusesPrincipalWithoutGrants` (spec
    api-route-authorization) and the fixed 1.10 sweep (`probe-node/exec` by the reader without `workload.exec`).
    1.7's callers (team member, cluster user) get 400 as written.
- [x] 2.4 D2 binding:
  - exec: decode once, check, forward the re-encoded body with `ContentLength`;
  - logs: exactly one `instance` value, and the outgoing query re-encoded;
  - `runtime.InstanceIDPattern` for both endpoints, before D1.

  Verify: 1.7 passes.
  - Result (b484ac6): `bindExecRequestBody` (decode once within 64 KiB, required rule, `runtime.InstanceIDPattern`,
    re-encoded body with `ContentLength`), `parseLogsInstance` (exactly one `instance`, pattern; `RawQuery`
    re-encoded). `go test -race -count=1 -run '^TestProxyForwardsTheInstanceItChecked$' ./api/` PASS; full `./api/`
    then failed only on 1.8 (expected until 2.5).
- [x] 2.5 D3, in this order:
  1. Wrap the debug route in `withStreamReauthorization` with `instanceLogStreamAccess`.
  2. `isStreamRequest` treats only `logs` with `follow=true` as a stream on this route.
  3. A per-route option ends the stream without an SSE frame.
  4. At open, the D1 answer is written unchanged (403 body or 503).

  Verify: 1.8 passes, and so do the existing re-authorization tests (`go test -race -run 'Reauthori|StreamClose'
  ./api/`).
  - Result (dc2bb10): route wrapped with `withStreamReauthorization(instanceLogStreamAccess, streamEndsByCut, …)`;
    `isStreamRequest` → `isLogFollowRequest` (GET logs, `follow` read as the agent does); typed `streamEndStyle`,
    `endReauthorizedStream` aborts with `http.ErrAbortHandler` for `streamEndsByCut` and never writes a frame;
    `writeStreamOpenRefusal` writes an `instanceDebugRefusal` unchanged. `go test -race -count=1 -v -run
    '^TestLogStreamEndsWhenInstanceAccessEnds$' ./api/` PASS (4/4).
  - The named regex `'Reauthori|StreamClose'` matches no test (`[no tests to run]`); ran `-run 'Stream|AuditFollow'`
    instead: 35 tests PASS, and the full `./api/` package ok.
- [x] 2.6 `streamContainerLogs` reports a read error after the 200 and makes `cca logs` exit 1.
  Verify: 1.9 passes, and the existing logs tests in `cmd/cca/` pass.
  - Result (24dab20): `io.Copy` error after the 200 → stderr "log stream ended unexpectedly; reconnect", false (exit
    1). `go test -race -count=1 -v -run '^TestLogsReportsAStreamCutByTheServer$' ./cmd/cca/` PASS (cut stream, clean
    end); `-run Logs` ok; full `./cmd/cca/` ok.
- [x] 2.7 Make the canary matrix extension of 1.10 pass. Change no assertion; 1.10 is green only from the
  implementation.
  Verify: `go test -race -run '^TestTeamReaderCanaryMatrixOverEveryRoute$' ./api/` passes.
  - Result: passes from b484ac6 on, no code of its own; the section 1 test files are unchanged since 64f4ef0 (`git
    diff 64f4ef0 --stat` on them is empty). `go test -race -count=1 -run '^TestTeamReaderCanaryMatrixOverEveryRoute$'
    ./api/` PASS.
- [x] 2.8 Docs and graphs (design "Flow"):
  - Flow 24: the scope column and the "What must hold" rules. Flow 25: the list of re-authorized streams.
  - `AUTHZ_GRAPH.md`: the `/api/node/debug/` row, and `resolveCapabilityTeams` in the visibility line.
  - `CALL_GRAPH.md` Flow 24 and `OBSERVABILITY_GRAPH.md`'s logs read path, with line references.
  - `design/multi-tenancy.md`: the `--node` sentence, and a paragraph on team exec and logs.
  - `design/threat-model.md` T12.

  Verify: `go test -run 'TestDocCrossCheck' ./...` passes, and every changed graph line reference matches the
  source.
  - Result (this commit): `design/runtime-invariant-flows.md` (Flow 24 scope column, three "What must hold" rules,
    two "must NOT"; Flow 25 stream list), `AUTHZ_GRAPH.md` (visibility line, route row, "Instance debug access"
    block, stream re-authorization with `endStyle`), `CALL_GRAPH.md` (Flow 24 and `cca logs`),
    `OBSERVABILITY_GRAPH.md` (logs read path; its stale refs :258/:390/:445/:314/:409 now :254/:386/:441/:310/:404),
    `CONTROLLER_DATA_FLOW_GRAPH.md` (command_status.go refs moved by 2.6), `design/multi-tenancy.md`,
    `design/threat-model.md` T12. Every changed line reference checked against `grep -n '^func'`. `go test -count=1
    -run 'TestDocCrossCheck' ./...`: api ok, integration ok.
  - Before the last commit: `go test -race -count=1 ./api/ ./cmd/cca/ ./tenant/ ./agent/ ./types/` all ok; section 1
    tests with `-race -count=3` all PASS every run (log: `handoff/m311/section2_results.md`). `gofmt -l` clean,
    `golangci-lint run` and `--build-tags etcd_integration`: 0 issues.
- [x] 2.9 Write `api/TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup`. This was added by the
  user's decision of 2026-12-12 (authorization before input validation, design.md), and covers the two new spec
  scenarios for an invalid instance ID.
  - Authorized callers, a payments member and a cluster-scope user: every instance mapping and service owner read
    fails. Exec and logs with each of `""`, `../x`, `a/b` and `-x` must answer 400, not 503, with no agent request.
  - Callers without the capability, a user with no grant and a user with only `node.read` at cluster scope: the
    same requests must answer 403, with no agent request.

  Verify on the base production code: a temporary worktree at 64f4ef0 with only this test file added. It must fail
  on the authorized-caller sub-cases; the no-grant sub-cases may pass there, which is recorded. Remove the worktree
  with `git worktree remove`. On HEAD it must pass, with `-race -count=3`.
  - Written in `api/node_debug_invalid_instance_test.go` (32 sub-cases: 4 callers × exec/logs × 4 IDs). The lookup
    store fails the mapping key of every invalid and seeded instance, the owner key of checkout, web and admin, and
    scans of `observed/instance/` and `desired/service/`.
  - Base (worktree at 64f4ef0 with only this file, `go test -race -count=1 -v -run
    '^TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup$' ./api/`): FAIL, 16 failed, 16 passed.
    - All 16 authorized sub-cases fail: paydev (8) `HTTP 403 ... denied capability "workload.exec" at scope
      "cluster"`; opsdev (8) reach the agent with the invalid ID, e.g. `agent received [{path:/debug/exec ...
      body:{"args":["hostname"],"instance_id":""} ...}], want no request`, and answer 200.
    - All 16 no-grant and node.read-only sub-cases pass there (403, nothing forwarded), as allowed.
    - The worktree was removed with `git worktree remove --force` (forced because of the untracked test file).
  - HEAD (56456d9 production code): `-race -count=3` PASS on all three runs. `gofmt -l` clean; `golangci-lint run`,
    with and without `--build-tags etcd_integration`: 0 issues. No production code changed.

## 3. Close

- [x] 3.1 Lint: `gofmt -l` clean; `go vet` and `golangci-lint run`, with and without `--build-tags
  etcd_integration`, 0 issues; ShellCheck clean on the changed scripts.
  - Result (main session, 2026-12-12, on b33dc04; run.sh again on b17c368):
    - `gofmt -l` over every Go directory: 0 files.
    - `go vet ./...`: exit 0.
    - `golangci-lint run` and `golangci-lint run --build-tags etcd_integration`: 0 issues each.
    - `shellcheck run.sh run_selftest.sh`: clean.
- [x] 3.2 Main-session check:
  - every section 1 test fails on the base (as recorded) and passes on HEAD, with commands and results;
  - full `go test -race -short -count=1 -timeout=15m -tags etcd_integration ./...` with `ETCD_BIN` (etcd 3.5.16,
    SHA-256 checked);
  - `run_selftest.sh`;
  - the replay case run through `ssh bojan@localhost` against a Deploy run of HEAD passes;
  - the CI push runs on the last commit are green.
  Main-session results so far (2026-12-12):
  - **Section 1 tests on HEAD** (`scratchpad/m311/verify-section1.sh` on 56456d9): all 10 PASS. The base failures
    are recorded under 1.1–1.10. Also `go test -race -skip <new tests> ./api/` ok, and the existing proxy tests ok.
    The 2.9 test passes on HEAD (b33dc04) and fails on the base for its 16 authorized sub-cases, as recorded under
    2.9.
  - **Full suite** on b33dc04 with `ETCD_BIN` (etcd 3.5.16, SHA-256 b414b27a…ccc checked): exit 1. Every package
    ok except `integration`, with two failures:
    - `TestE2EScriptsHaveNoPipedGrepQuiet` is an M311 defect: `run.sh:203` piped `yq` into `grep -qF '{{registry}}'`.
      Fixed in b17c368 (lead-developer, here-string plus bash string replacement). `go test -count=1 -run
      '^TestE2EScriptsHaveNoPipedGrepQuiet$' ./integration/`: ok.
    - `TestStatefulServiceThreeInstancesOrderedStartup` ("timed out waiting for: postgres-0 created", 25.06 s) is
      the known test bug M293, which fails without a code change. M311 touches no controller, store, runtime or
      integration code (`git diff --stat f06bf38..HEAD` on those paths: empty). Recorded in milestones.md (d2428b1,
      with a possible link to M313), not rerun.
  - **`run_selftest.sh`** on b17c368: 35/35 PASS.
  - **Closed 2026-12-14 on 0c9d44c** (the last commit; 9c57db1 is the last code commit):
    - CI push runs, all success: Test 49261040382, E2E Cluster Test 49261040418, CodeQL 49261039912, Trivy
      49261040007, Pages 49261040193.
    - The replay case ran inside the full Deploy Testbed run 49261112568 (3.6): `team-member-debugs-own-instance`
      PASS on all 7 steps; replay 51 passed, 0 failed, 0 skipped.
    - The full suite on the final code is in 3.5 ("Lint and suite", 9c57db1): exit 0, 21 packages ok. M293 did not
      fail there.
    - `run_selftest.sh` again on 0c9d44c, because d7f5169 (3.4) changed `run.sh` after the b17c368 run: 35 PASS,
      0 FAIL, "all passed". `shellcheck run.sh run_selftest.sh`: clean.
- [x] 3.3 Independent review (CLAUDE.md):
  - `code-reviewer` for correctness against this design: D1's decision and its single body, D2's binding, D3's end
    with no frame, no change on the cluster path;
  - a patterns review of the diff against `design/Anti-pattern.md`;
  - `security-audit`, since this is authorization on a network-facing route: the cross-team boundary, request
    binding, existence oracles and stream ends.

  Each finding is recorded as fixed or rejected, with one line of reasoning. Stop after each round for the user; at
  most 2 rounds.
  Round 1 (2026-12-12, diff f06bf38..c252a5d; reports in the handoff folder `m311/review1_*.md`; Codex unavailable
  until 2026-12-18, recorded, not treated as a failed review):
  - **Correctness** (`code-reviewer`, effort high): REQUEST CHANGES, one Medium.
    - **M-1:** exec output is unbounded in the node agent.
      - Path: `POST /api/node/debug/{node}/exec` → `agent/debug_api.go:384` → `ContainerdRuntime.execInContainer`.
        Output is collected in `synchronizedOutputBuffer`, a `bytes.Buffer` with no cap
        (`runtime/containerd.go:1012`, `:1061-1071`). The nerdctl runtime does the same (`ContainerRuntime.ExecCapture`,
        a `bytes.Buffer` with `Run()`).
      - Trigger: a team member runs `cca exec <own instance> -- cat /dev/zero`. The agent (root, no MemoryMax) grows
        outside the container's cgroup, and the agent or another tenant's container gets OOM-killed.
      - Attribution: the path existed before for cluster-scope exec holders. M311's D1 opens it to team members,
        which makes it a cross-tenant availability loss.
      - Verified by the main session in both runtimes: no cap, no client timeout, no agent memory limit found.
    - Everything else holds: D1, D2, D3 (the cut is real, no leak), the CLI, and the runner (it cannot turn its own
      failure into a passing refusal).
    - Tests on the base f06bf38: 8 api FAIL, 2 guards PASS, the CLI test FAIL. On HEAD all PASS with `-race`, and
      the self-test passes 35/35.
  - **Security** (`security-audit`, effort high): PASS, no admitted finding.
    - Probes in a scratch copy with a real server and tokens:
      - exec body tricks: trailing JSON value, case-variant keys, NUL, unknown fields;
      - logs query tricks: semicolons, `inst%61nce`, `%2F`, HEAD;
      - the wrong node, and refusal under `follow=true`;
      - follow-parameter tricks: `follow=true&follow=false`, `follow=1`.
    - Read and checked: the team set, fail-closed behaviour, the stream end and its audit entry, existence oracles
      (the timing signal already existed through `/api/state`), a rolling upgrade, and the runner identities.
  - **Patterns** (`code-reviewer`, effort high): APPROVE with 13 Low items, each checked in the code by the main
    session.
    - L1: the cluster-or-team test is repeated (`instance_debug_access.go:78-82`, `:118-119`).
    - L2: with no authorizer, :76 answers 500 but :122 answers 403, and the "authorization not configured"
      literal is now in 3 places.
    - L3: `includesTeam` repeats `tenant.isOwnerOneOfTeams`, with the `""` owner rule at the caller.
    - L4: the `workloadVisibility` name now also holds `workload.exec` teams.
    - L5: a raw `"follow"` in `isStreamRequest`, next to `logsFollowParameter`.
    - L6: the graphs name `endReauthorizedStream` as the cut, but on an established follow the reverse proxy
      aborts the response itself.
    - L7: the `withStreamReauthorization` doc comment is over 4 lines.
    - L8: `DebugExecResponse` is still in `agent`.
    - L9: `run.sh`'s assert and assert_after_teardown loops copy the step runner (`require_identity_token` added in
      3 places).
    - L10: the invalid-ID map is defined twice in the tests.
    - L11: `logStreamAuditCapacity` also sizes the reads channel.
    - L12: raw `"logs"` and `"exec"` strings in the canary test.
    - L13: subtests range over maps.
  - **Both reviewers note a coverage gap (not a finding):** the replay's negative exec steps stop at the CLI's
    placement lookup. On the real cluster they prove the visibility boundary; the proxy's refusal is proven by the
    API tests. This was known from the plan (design "Findings").
  - Handling (user decision 2026-12-12, design.md): fix M-1 and L1–L3, L5–L13 in one rework commit (3.4). L4 is
    kept, with the reason recorded. No second full review round; the main session runs a focused check (3.4).
- [x] 3.4 Round 1 rework, one commit by `lead-developer`, then the main session's focused check.
  - **Spec first (main session), done 2026-12-13:** the approved M-1 requirement (verbatim) and the probe rule of
    the user's option C (design.md, 2026-12-13) are in a new capability, `specs/exec-output-capture/spec.md`. Its
    three requirements name the tests below. `openspec validate --strict` passes.
  - **Tests first:** write every test that spec names, compiling on the base wherever possible so they fail by
    behaviour, and record each result on the pre-rework code (d3fb046). Where the new runtime API makes a test fail
    to compile on the base, record that and the behavioural part it could not show.
    - the two capture policies: `runtime/TestExecCaptureStopAtLimitPolicy`, `runtime/TestExecCaptureKeepTailPolicy`
      and `runtime/TestExecCaptureRequiresPolicy`;
    - nerdctl: `runtime/TestContainerRuntimeDebugExecStopsAtOutputLimit` and
      `runtime/TestContainerRuntimeProbeCaptureFollowsExitStatus`;
    - containerd: the `TestContainerdRuntimeConformance` sub-cases `DebugExecStopsAtOutputLimit` and
      `ProbeCaptureFollowsExitStatus`. These need root and containerd. The main session runs them on a deploy worker
      VM, on the base and on the rework, from binaries built with `go test -c`;
    - agent, API and CLI: `agent/TestDebugExecReportsTruncatedOutput`,
      `agent/TestExecProbeWithLargeOutputFollowsExitStatus`, `api/TestNodeDebugExecKeepsTruncatedFlag` and
      `cmd/cca/TestExecReportsTruncatedOutput`.
  - **Tests-first results (lead-developer, base b898fa1 = d3fb046 for product code; scratch worktree, a test-only
    shim mapping the new call onto the old `ExecCapture` where the type is missing):**
    - `runtime/TestExecCapture{StopAtLimit,KeepTail}Policy`, `TestExecCaptureRequiresPolicy`: do not compile on the
      base (`execOutputCapture`, the policies and `ErrExecCapturePolicyMissing` do not exist). Hidden: the whole
      cap, tail, stop-once and refusal behaviour.
    - nerdctl `TestContainerRuntimeDebugExecStopsAtOutputLimit`: FAIL (kept 512 MiB, not truncated).
      `...ProbeCaptureFollowsExitStatus`: `exit 0 passes` FAIL (5 MiB held, not 512), `exit 1 keeps tail` FAIL (5 MiB
      tail); `endless output ends at timeout` not run on the base (it would buffer without bound).
    - containerd sub-cases: compile with `go vet ./runtime/`; not run (root and containerd).
    - `agent/TestDebugExecReportsTruncatedOutput`, `agent/TestExecProbeWithLargeOutputFollowsExitStatus`: do not
      compile on the base (`types.DebugExecResponse`, the policy argument). Hidden: the flag and exit code 1, the
      policy each caller names.
    - `api/TestNodeDebugExecKeepsTruncatedFlag`: PASS on the base (the proxy already relays the body unchanged); a
      regression guard, not a failing test. `cmd/cca/TestExecReportsTruncatedOutput`: `truncated` FAIL (no note,
      exit 0), `not truncated` PASS.
  - **After the fix (lead-developer):** all of the above PASS with `-race` (`go test -race ./runtime ./agent ./api
    ./cmd/cca ./types ./tenant`), `go vet ./...`, `golangci-lint run` (also `--build-tags etcd_integration`) 0 issues,
    `gofmt -l` empty, `run_selftest.sh` all passed.
  - **Fix:**
    - **Two explicit capture policies in the runtime API** (design.md, 2026-12-13):
      - stop-at-limit (debug exec): 4 MiB combined as a named constant, stopping the exec process and its
        descendants at the cap;
      - keep-tail (probes): the last `maxProbeOutputLogBytes` bytes, the rest drained, never stopped.
      - Every `ExecCapture` call names its policy as a typed value, and a missing one is refused. Truncation is a
        field of the returned result.
      - One implementation of each policy, shared by containerd, nerdctl and the simulator.
    - `DebugExecResponse` moves to `types` (L8) and gets the truncation flag. The agent, the API proxy and the CLI
      keep it.
    - Debug exec uses the same limit for every caller, cluster scope included. Probes use keep-tail, and their
      timeout still ends a command that does not finish.
  - **Lows:** L1–L3, L5–L13 as listed in 3.3. No unrelated graph corrections.
  - **Focused check (main session):**
    - the new tests fail on the base and pass on the rework;
    - termination and the memory bound are verified independently, not only the flag. For example, on the deploy
      cluster after the Deploy run of the rework: `cca exec <instance> -- yes` ends truncated, and on the worker no
      `yes` process remains and the agent's memory stays bounded;
    - lint, the full suite, and the CI push runs.
  - **Focused check results (main session):** the round 1 rework was superseded by the D6 termination work of 3.5,
    so the checks ran on the final code.
    - Tests on the base and the rework: base failures under "Tests-first results" above and in 3.5 ("Tests-first
      results", base 68ee17b); PASS on the change in 3.5 ("Main-session verification").
    - Lint, the full suite (3.5, 9c57db1), and the CI push runs on 0c9d44c (3.2): all pass.
    - **Live check, 2026-12-14 10:20Z**, on the deploy cluster after the full Deploy run 49261112568 of 0c9d44c.
      The agent runs the default containerd runtime; nerdctl is not installed there. Script:
      `handoff/m311/scratchpad-2026-12-14/m311-live-exec-check.sh`, run as bojan through vmherd; log alongside.
      - `sudo cca exec 00c0d7a02d -- yes` (airflow `webserver`, on the node cca-deploy-ctrl, stdout discarded)
        printed `exec output truncated at 4 MiB: the command was stopped` (cleanup complete), exit 1, after 0.70 s.
      - Three seconds later the node had no `yes` process, zombies included (`ps`; `pgrep -x yes`: 0).
      - The agent's RSS was 36840 KiB before, peaked at 80104 KiB (sampled every 0.25 s for 30 s) and was
        39236 KiB after. That is one bounded peak of about 43 MiB for the 4 MiB capture, which ends within a
        second, with no growth afterwards.
      - Not covered: the nerdctl path (no nerdctl on the cluster; covered by the 3.5 tests and the nerdctl
        measurement above), and a worker node (the first running instance that has `yes` was on the control-plane
        node, which runs the same agent binary).
  - **Detached-process measurement (main session, 2026-12-13, measurement only, user-approved):** containerd 2.2.2
    on the throwaway VM (kernel 7.0.0-38), master 798f490, a scratchpad-only test (`go test -c -overlay`), debug
    exec `StopAtLimitPolicy(4 MiB)` on a busybox container whose PID 1 is `sleep`. Three cases, clean run:
    - `sh -c '(yes &); yes'`: 4194304 bytes, truncated, 12.15 s. The main `yes` is gone within 0.5 s. The detached
      `yes` (reparented to PID 1) blocks in `anon_pipe_write` from 2.5 s, then dies by SIGPIPE (signal 13) when the
      shim closes the exec pipe; it stays a zombie because PID 1 does not reap, until the container stops.
    - `sh -c '(sleep 3600 &); yes'`: 12.14 s; the detached `sleep` survives (S, no CPU), sole holder of its pipe.
    - `sh -c '((trap "" PIPE; while :; do echo y; done) &); yes'`: 12.18 s; the SIGPIPE-ignoring loop survives
      after the pipe closes and runs at its full CPU limit (about 50 ticks/s for 60 s) until the container stops.
    - Every case: `ExecCapture` waits the 2 s copy grace, then 10 s in the deferred `process.Delete`; containerd
      logs `failed to drain exec process … io: context deadline exceeded` (the shim's 10 s drain). When a detached
      writer filled the pipe, the shim keeps four fds on the deleted exec FIFO until the container stops.
    - Agent memory stayed bounded (output exactly 4 MiB, no capture goroutine left).
  - **Same measurement through the nerdctl runtime (main session, 2026-12-13, measurement only, user-approved):**
    nerdctl 2.0.3, containerd 2.2.2, runc 1.4.0, CNI 1.9.1, same VM and kernel, `NewContainerRuntime()` with the
    same three cases. The run was a transient systemd unit with `RuntimeMaxSec=900` and an `ExecStopPost` cleanup, and
    the SIGPIPE-ignoring loop ran under busybox `timeout -s KILL 180`.
    - Every case: 4194304 bytes, truncated, error nil, in 0.13 s, 0.14 s and 0.47 s. The host `nerdctl exec` client
      is gone, and no capture goroutine is left in the agent process.
    - Nothing in the container is terminated. The foreground `yes` (the exec process, child of the shim) and every
      detached writer, including the SIGPIPE-ignoring loop, stay in `anon_pipe_write` with constant CPU ticks for the
      60 s observed. The shim still reads their pipe but cannot write to the exec FIFO, because no reader is left
      outside the shim. The detached `sleep` survives as well.
    - The shim keeps its fds on the exec FIFO (fd15 r, fd17 w, fd18 r, fd19 r and more) until the container stops.
    - After the container stops, no process is left in its PID namespace, the FIFO has no holders, and no nerdctl
      client is left. After the run: no container and no task, and the cleanup unit reported success.
    - So on nerdctl the approved termination does not hold even for the foreground command. The unit test passes
      because its fake nerdctl runs the command on the host (runtime/container_exec_capture_test.go).
- [x] 3.5 Exec termination at the output limit (user decision 2026-12-13, option A with the attribution
  limitation; design D6).
  - **Spec, design and proposal (main session):** the amended requirement and both limitations are in
    `specs/exec-output-capture/spec.md`, D6 and the decision entry in design.md, the capability in proposal.md.
    `openspec validate team-instance-exec-and-logs --strict` passes. Record the commit.
  - **Tests first (lead-developer, test code only, no product code):**
    - the termination suite `runtime/exec_termination_contract_test.go`, run from
      `TestContainerdRuntimeConformance` and a new `TestContainerRuntimeConformanceWithNerdctl` (skips without root,
      containerd and nerdctl), sub-cases `ExecTermination/` `SameSessionWriters`, `NewSessionPipeHolders`,
      `ConcurrentExecIsolation`, `NewSessionRedirectEscapes`, `UnattributableProcessesUntouched`,
      `IncompleteCleanupReported`. Each sub-case creates and removes its own container, checks processes through the
      container's `/proc`, and fails on a leftover capture goroutine. The containerd sub-case
      `DebugExecStopsAtOutputLimit` moves into `SameSessionWriters` with its `sh -c 'yes & yes'` command kept
      (design D6), so no recorded check is dropped;
    - `runtime/TestExecTerminationSetGuards` on a recorded `/proc` fixture;
    - the updated `runtime/TestContainerRuntimeDebugExecStopsAtOutputLimit` (`nerdctl`, `lima`) and
      `cmd/cca/TestExecReportsTruncatedOutput` (`complete`, `incomplete`, `unsupported`, `not truncated`);
      `agent/TestDebugExecReportsTruncatedOutput` and `api/TestNodeDebugExecKeepsTruncatedFlag` carry `cleanup`.
    - Tests that need a new type (the cleanup state) compile on the base through a test-only shim in a scratch
      worktree, as in 3.4; the report names each test that cannot and the behaviour it hides.
  - **Tests-first results (main session):** on base 68ee17b, the termination suite on both real runtimes on the
    Linux VM (`go test -c`, run as root; containerd 2.2.2, runc 1.4.0, nerdctl 2.0.3), the others locally. Record
    each sub-case: FAIL with its cause, or PASS with why it is a guard. `NewSessionRedirectEscapes` and
    `UnattributableProcessesUntouched` record each survivor as the documented limitation, never as a termination.
    **Stop here for the user's review before any product code.**
    - **Recorded 2026-12-13 (main session).**
      - Spec, design and proposal: commit a35f8fc; `openspec validate --strict` valid.
      - Test code was written by lead-developer, uncommitted in the main tree. It was built on base 68ee17b with a
        test-only shim (types and empty stubs, no behaviour) in a scratch worktree; `cmp` shows the main tree's and
        the shim's test files identical.
    - **Main-session verification of the tests.** Three gaps were found and fixed in a lead-developer rework:
      - V1: where cleanup is reported complete, the processes are now checked once right after the return. Before,
        the test polled for up to 5 s, which the replaced containerd check did not.
      - V2: the capture-goroutine check in `UnattributableProcessesUntouched` now runs while the survivor still
        runs. Before, it ran after the test killed the survivor, which hid a blocked reader.
      - V3: `reused pid` and `unanchored session` each gained an associated process that must be killed. Before,
        they passed on a routine that signals nothing.
    - **VM run on base.** Setup:
      - binary built with `CGO_ENABLED=0 GOOS=linux go test -c ./runtime/` from the shim;
      - run as root on cca-containerd-test (containerd 2.2.2, runc 1.4.0, nerdctl 2.0.3), with no cca process
        on the VM;
      - `-test.run 'TestContainerdRuntimeConformance/ExecTermination|TestContainerRuntimeConformanceWithNerdctl'`;
      - result: both tests FAIL (containerd 53.5 s, nerdctl 81.2 s); every sub-case FAILs.
    - **containerd** (cleanup is "" in every sub-case):
      - `SameSessionWriters`: FAIL on the cleanup state only; base's tree kill stops a live root's processes.
      - `NewSessionPipeHolders`: FAIL. `setsid yes & exit 0` also took 12.0 s: the root is gone, so nothing is
        stopped at the limit, and the call ends at the caller's 10 s deadline plus the 2 s copy grace.
      - `ConcurrentExecIsolation`: FAIL. Exec A took 12.2 s. Afterwards A's processes were gone, B kept writing and
        the main process kept logging.
      - `NewSessionRedirectEscapes`: FAIL on the cleanup state only. The foreground `yes` is gone; `yes escaped`
        runs and is not stopped (the documented limitation).
      - `UnattributableProcessesUntouched`, case 1: FAIL. It took 12.1 s, and the unmarked `yes` was gone, which
        contradicts the scenario's "still running". Base has no code that selects it. It most likely died when the
        exec's pipe lost its reader (the copy grace closes the FIFOs, then `execProcess.Delete` runs); this is
        inferred, the exit cause was not recorded. Decided by the user the same day, option A (design.md, last
        decision): the writer may end by SIGPIPE, never by an agent signal; the scenario and the test were amended.
        Rerun of the amended sub-case on base, 2026-12-13 (same shim and VM; log `m311-3.5-base-unattributable`):
        - containerd: case 1 FAILs on the cleanup state and 12.1 s. The writer's recorded status was 141, so it did
          end by SIGPIPE, which confirms the inference above. Case 2 FAILs on the cleanup state only.
        - nerdctl: case 1 FAILs on the cleanup state only; status 141 within the bound. Case 2 FAILs on the cleanup
          state and on "still running after 30s: stuck on a pipe that was never released" (`yes` in state S, wchan
          `anon_pipe_write`). The exec's first process still runs, so the runtime keeps the exec and its pipe, and
          nerdctl gives the agent no way to delete it. The amended scenario cannot pass here after the change;
          that goes to the user before the test is changed again.
        - Main-session verification of the rework: the commands and the 141-only check match the scenario. Two
          gaps are left for the next rework: the `rm -f` of the status file ignores its error (a 141 left over from
          case 1 would pass case 2), and the 30 s bound starts after the first checks rather than at the return.
        - Decided by the user the same day, option A for nerdctl case 2 (design.md, last decision; B2 stays
          rejected); the spec scenario was amended and the two gaps were approved as corrections. Rework 2
          (lead-developer, test code only): the status file's removal must succeed and leave no status; the 30 s
          window starts when the capture returns; on nerdctl, case 2 allows a writer that is never stopped and, at
          the window's end, has either ended with 141 or still waits in `pipe_write`, logged as the documented
          limitation; at the end of case 2 the test records the container's host processes by PID namespace, stops
          the container, and requires that none of them remains and that `Status` returns `ErrNotFound`.
        - Main-session verification of rework 2: matches the amended scenario; the safety-net `removeProcesses`
          after the stop uses the tolerant listing and cannot fail. One gap: the stop check passed vacuously when
          the host scan recorded nothing. Rework 3: fatal on an empty set, the recorded PIDs logged.
        - Rerun on base after rework 3 (log `m311-3.5-base-unattributable-3`; no cca process on the VM): containerd
          case 1 FAILs on the cleanup state and 12.1 s, status 141 in time; case 2 FAILs on the cleanup state. nerdctl
          case 1 FAILs on the cleanup state, status 141 in time; case 2 FAILs on the cleanup state and logs the
          limitation (`yes` in state S, wchan `anon_pipe_write`). The stop check passed on both runtimes with 4 and 5
          recorded host PIDs, none left after the stop. `gofmt`, `go vet` and `golangci-lint` (shim) clean;
          `TestExecTerminationSetGuards` still FAILs.
      - `UnattributableProcessesUntouched`, case 2: FAIL on the cleanup state only; `env -i yes` is stopped as the
        live root.
      - `IncompleteCleanupReported`: FAIL. It took 12.2 s.
    - **nerdctl** (cleanup is "" in every sub-case; base stops only the client):
      - `SameSessionWriters` and `NewSessionPipeHolders`: FAIL. Every `yes` and `sleep 600` remains at the return.
      - `ConcurrentExecIsolation`: FAIL. A's `yes`, `yes A` and the `/proc/1/fd/1` writer remain; B and the main
        process are fine.
      - `NewSessionRedirectEscapes`: FAIL. The foreground `yes` remains.
      - `UnattributableProcessesUntouched` (both cases) and `IncompleteCleanupReported`: FAIL on the cleanup state
        only. The survivors and the bystander run.
    - **Local** (the shim for runtime and agent; the main tree for api and cmd/cca, which compile on base):
      - `go vet`: clean.
      - `TestExecTerminationSetGuards`: all 5 FAIL, because the stub signals nothing.
      - `TestContainerRuntimeDebugExecStopsAtOutputLimit`: `nerdctl` FAILs (no marker); `lima` FAILs (cleanup "",
        no marker).
      - `TestExecCaptureStopAtLimitPolicy`: PASS. It is unchanged and acts as a guard.
      - `agent/TestDebugExecReportsTruncatedOutput`: the 3 truncated cases FAIL (cleanup not carried); `not
        truncated` PASSes as a guard.
      - `api/TestNodeDebugExecKeepsTruncatedFlag`: PASS as a guard (the proxy relays the body).
      - `cmd/cca/TestExecReportsTruncatedOutput`: `incomplete` and `unsupported` FAIL (no state note); `complete`
        (the existing note) and `not truncated` PASS as guards.
  - **Implementation (lead-developer, after the user's go):** D6 on both runtimes; `ExecCaptureResult` and
    `types.DebugExecResponse` carry the cleanup state; the CLI note per state; the 2 s copy grace removed.
    - First hand-back: d60fc20 (tests committed unchanged: byte-identical to the 3.5 backup, checked with `cmp`).
  - **Main-session verification** (CLAUDE.md): the tests above on the change, on the VM and locally; read the code
    against every requirement, both limitations and the four conditions; look for reachable cases the tests miss;
    record findings here.
    - Verification of d60fc20, 2026-12-13:
      - Local: `gofmt -l .` empty, `go vet ./...` clean; the six named local tests PASS (`go test -race -count=1`).
      - VM, log `m311-3.5-change`, no cca process on the VM: nerdctl PASSes every sub-case. containerd PASSes four and
        FAILs two: `UnattributableProcessesUntouched/first process gone` (cleanup `complete` while the unmarked
        writer lives; 10.03 s) and `IncompleteCleanupReported` (10.20 s).
      - Diagnosis, throwaway worktree with phase timestamps (log `m311-3.5-diag`):
        - V1, race: `awaitOutputEnd` runs its own 5 s timer, which fires a few ms before the stop sequence's
          deadline (the sequence polls every 20 ms). The timer releases the streams. The sequence then takes the
          copy end caused by the release for EOF and classifies `complete`. In the diag run `IncompleteCleanupReported`
          also came out `complete`, so the result is flaky. Spec: never `complete` without EOF.
        - V2, time: after the release, `Delete` blocks for its full 5 s bound ("context deadline exceeded") while a
          writer holds the pipe. 5 s cleanup + 5 s delete passes the 10 s return bound.
      - V3, a case the tests miss: `listDescriptorKeys` takes every read-only shim descriptor as an exec pipe, with
        no file-type check. Probe on the VM (`m311-shim-fd-probe`): the shim holds `anon_inode:inotify` read-only,
        key 17:1078. That is the same key as every eventpoll, eventfd and timerfd on the host (systemd's epoll is
        17:1078). It also holds `/dev/null` and its log file read-only.
        - Effect when an associated exec process uses epoll (Go, asyncio): every epoll user in the container
          becomes a writer of a "candidate pipe".
        - If the init uses epoll, the cleanup is reported `incomplete` although it completed.
        - If only processes newer than the exec use epoll (a later exec, an exec probe, a job the init spawned
          later), they are signalled. That breaks the isolation condition.
        - The guards fixture stands in for pipes with regular files, so a FIFO-only filter fails the frozen
          guards test. Decision pending with the user.
    - Rework 1 (V1, V2) by `lead-developer`: fbbf076.
      - V1: a stream release is no longer an EOF (`released` flag, `reachedEOF`). While a stop sequence runs,
        `awaitOutputEnd` neither releases nor records a state.
      - V2: the exec Delete is bounded by `execDeleteTimeout` = 2 s. The stop path's worst case is
        5 s + 20 ms + 1 s + 2 s = 8.02 s.
      - New test `TestContainerdCleanupNeverCompleteWithoutEOF` (fake `cio.IO`, no daemon). The agent reports it
        fails with the old release and classification logic put back. It does not compile on d60fc20 (new field).
    - Verification of fbbf076, 2026-12-13:
      - Code read against V1/V2: `complete` now needs a copy that ended without a release. A real EOF racing the
        release can only yield `incomplete`, never a false `complete`. The non-limit path keeps release +
        `incomplete` after 5 s.
      - Local: `gofmt -l runtime/` empty, `go vet ./runtime/` clean. The new test and the guards and policy tests
        PASS with `-race -count=3`. `go test -race -count=1 ./runtime/ ./agent/ ./api/ ./cmd/cca/` all ok.
      - VM, log `m311-3.5-change2`, no cca process on the VM:
        - every ExecTermination sub-case PASSes on both runtimes;
        - containerd `first process gone` takes 7.80 s and `IncompleteCleanupReported` 7.50 s, both under the
          10 s bound;
        - the nerdctl case 2 limitation was logged: unmarked `yes` blocked in `anon_pipe_write`;
        - afterwards the VM has no cca process and no container.
      - V3 is still open (decision pending).
    - V3 decided 2026-12-13 by the user: option A, fix (design.md decision entry, five requirements). Rework 2 goes
      to `lead-developer` as its own commit and tests, after rework 1 passed on both real runtimes.
    - Rework 2 (V3) by `lead-developer`: 6c9eee4.
      - Candidates are FIFO descriptors only (`readFIFOKey`, stat type `S_IFIFO`), on the shim's side and the
        process's side.
      - A process or descriptor that vanished is skipped. Any other failure to read a process stat, ns link, fd
        stat or fdinfo, or a malformed fdinfo, is never a candidate and sets `snapshot.uncertain`, which makes the
        cleanup incomplete.
      - The guards fixture makes real FIFOs at run time (`buildGuardProcFixture`, `unix.Mkfifo`); the committed
        `pipe-*` stand-ins are removed. In `exec_termination_guards_test.go` exactly one line changed, the fixture
        root in the call; no assertion, case or table entry changed (checked with `git diff fbbf076 6c9eee4`).
      - New tests in `runtime/exec_termination_descriptor_test.go`:
        - `TestExecTerminationAnonymousDescriptorsAreNotPipes` (`newer process`, `init holds the identity`) uses real
          inotify and epoll descriptors of the test process and fails at once unless the two share device and inode.
        - `TestExecTerminationRegularFileIsNotAPipe`.
        - `TestExecTerminationUncertainDescriptorNeverWidensTheSet` (`malformed flags`, `no flags line`, `unreadable
          fdinfo`, `vanished descriptor`).
    - Verification of 6c9eee4, 2026-12-13:
      - Local: `gofmt -l runtime/` empty, `go vet ./runtime/` clean, `golangci-lint run ./runtime/...` 0 issues. The
        new tests, the guards test and `TestContainerdCleanupNeverCompleteWithoutEOF` PASS with `-race -count=3`.
        `go test -race -count=1 ./runtime/ ./agent/ ./api/ ./cmd/cca/` all ok.
      - On fbbf076 (throwaway worktree with a test-only `readFIFOKey` shim; script `m311-rework2-base.sh`):
        - FAIL: `AnonymousDescriptors/newer_process` (signalled [300 310 320], want [300 320]);
          `AnonymousDescriptors/init_holds_the_identity` (false `incomplete`); `RegularFileIsNotAPipe` (310
          signalled); `Uncertain.../malformed_flags`, `no_flags_line`, `unreadable_fdinfo` (incomplete false).
        - PASS, as a guard: `Uncertain.../vanished_descriptor`.
        - `TestExecTerminationSetGuards` also failed there, but only because the script removed the stand-ins
          that fbbf076's own version reads; not a product result.
      - VM, log `m311-3.5-change3`, no cca process on the VM:
        - every ExecTermination sub-case PASSes on both runtimes; containerd `first process gone` takes 7.89 s and
          `IncompleteCleanupReported` 7.55 s;
        - the nerdctl case 2 limitation was logged (unmarked `yes` blocked in `anon_pipe_write`);
        - afterwards the VM has no cca process and no container.
      - Points for the reviewers (not findings):
        - every container descriptor is now stat-ed, not only write descriptors; a hung network or FUSE file
          could block the stat;
        - a non-vanished read failure on any host process's ns link makes the cleanup incomplete; this matters
          only if the agent is not root;
        - an unreadable environ only narrows the set; requirement 5 names descriptor inspection.
  - **Docs:** Flow 24 in `design/runtime-invariant-flows.md`; `EXTENSIBILITY_GRAPH.md` (capture policies
    paragraph); `CALL_GRAPH.md` (Flow 24).
  - **Reviews:** `security-audit` focused on discovery and signalling (PID reuse, namespace checks, cross-exec and
    container isolation, what a tenant command can make the agent signal, no selection without an association);
    `code-reviewer` on correctness and the patterns review against design/Anti-pattern.md. Each finding recorded as
    fixed or rejected with its reason.
    - Round 2, 2026-12-13, on 6911a6c..6c9eee4 (Opus, high; Codex unavailable until 2026-12-18). Reports are in
      `handoff/m311/review2_{security,correctness,patterns}.md`.
      - `security-audit`: PASS, no finding.
        - It reported one precondition, not as a finding: the rule "drop a pipe an older process or the init
          writes" needs every writer's descriptors to be readable. I checked this in the code:
          `selectExecTerminationSet` (exec_termination.go:373) never reads `snapshot.uncertain`. If inspection of
          an older writer or the init fails, that writer is missing from `pipeWriters`, and a newer writer of its
          pipe is signalled. The auditor's scratch test shows it: signalled [300 310], want [300].
        - The new test breaks only a newer process's fdinfo (exec_termination_descriptor_test.go:275), so this
          case is not covered.
        - Not reachable today: the agent runs as root with CAP_SYS_PTRACE, so only a vanished process or
          descriptor fails, and that case is handled correctly. It becomes reachable if M276's capability limits
          remove CAP_SYS_PTRACE.
        - Decision pending with the user.
      - `code-reviewer`, correctness: REQUEST CHANGES, one Medium. Confirmed by code path; not reproduced (no NFS
        or FUSE here).
        - The stop sweep stats every descriptor of every container process (`listDescriptorKeys` →
          `readFIFOKey`, exec_termination.go:240 and :219). The stat follows the fd link to the open file. On a
          hard-mounted NFS volume (`--storage-backend nfs`) with the server unreachable, it blocks without limit.
        - Path: `context.AfterFunc(ctx, requestStop)` (containerd.go:1031), which every containerd capture has,
          probes included → `run` → `terminateProcessSet` → sweep. `awaitOutputEnd` then waits in
          `stopSequence.await()` (containerd_exec_termination.go:130) without limit, and `execProcess.Kill` is
          never reached.
        - Impact:
          - The exec call never returns, which breaks the 10 s return bound.
          - A timed-out exec probe blocks `ExecuteProbePass`, which loops over the node's instances in order
            (agent/probes.go:124), so every probe on the node stops.
          - If the block comes after the first SIGSTOP pass, the processes stopped there stay frozen.
        - Attribution: the base sweep read only `/proc/<pid>/stat`. d60fc20 added the descriptor stats and the
          environ read (`processHasMarker`). Reading environ needs the target's mmap lock, so it carries the same
          class of risk.
      - `code-reviewer`, patterns: APPROVE, eight Lows (recorded, not fixed unless asked).
        1. The sweep setup is repeated in the two terminators, and `func() bool { return false }` appears 3 times.
        2. `readFIFOKey` duplicates `readFileKey` apart from the mode check.
        3. A literal `2` for the /proc/uptime decimals (exec_termination.go:126).
        4. `execProcessSweep` is a middleman, acceptable as written.
        5. `TestContainerdCleanupNeverCompleteWithoutEOF` orders its steps with `time.Sleep`. If the goroutine is
           more than about 60 ms late, the test passes without reaching the path it guards (checked in the code).
        6. Two /proc fixture builders encode the same stat line format.
        7. The graphs leave out `recordRuntimeProcess`/`runningRuntimeProcess`, `finishCleanup`, containerd's
           `Kill` step, and `awaitOutputEnd`'s no-sequence branch.
        8. Style: test struct fields without comments, abbreviated receivers, capitalized fields in
           `execTerminationIdentity`.
    - Rework 3 (the user's go 2026-12-13, design.md decision entry) by `lead-developer`: 8f26357.
      - `listDescriptorKeys` reads the link first (`descriptorReadLink`). Only `pipe:[…]` links reach
        `descriptorStat`, so a file on a hung filesystem is never touched. Type and identity still come from the
        stat, access from fdinfo. Both functions are package variables the tests replace.
      - New `runtime/exec_sweep.go`: the sweep runs in its own goroutine. Every signal goes through
        `execSweepControl` under its mutex.
        - Both terminators wait for it with `awaitTerminated(deadline)`. If it is still running at the
          deadline, `abandon()` sends SIGKILL to what it stopped, then the runtime kill
          (`execRuntimeKillTimeout` 500 ms) and the release, and the cleanup is `incomplete`.
        - The Linux signaller keeps the pidfd it verified for a SIGSTOP and uses it for the SIGKILL.
        - `processesRemain` reads an atomic that the sweep's poll sets.
        - Worst case 8.52 s.
      - New tests in `runtime/exec_sweep_test.go`: `TestExecTerminationStatsOnlyAnonymousPipeLinks` and
        `TestContainerdStopNeverWaitsForABlockedSweep`. Existing tests: assertions unchanged. A setup helper
        `useFixtureDescriptorLinks` makes FIFO links in the recorded trees read as `pipe:[ino]`.
    - Verification of 8f26357, 2026-12-13:
      - Local:
        - `gofmt -l runtime/` is empty, and `go vet ./runtime/` is clean.
        - `golangci-lint run ./runtime/...` reports 0 issues, with and without `--build-tags etcd_integration`.
        - The termination, cleanup and sweep tests pass with `-race -count=3`.
        - `go test -race -count=1 ./runtime/ ./agent/ ./api/ ./cmd/cca/`: all ok.
        - `GOOS=darwin go build ./runtime/ ./cmd/cca/`: ok.
      - Base: the new tests need the new types, so they cannot run on 6c9eee4 itself. Instead, my script
        `m311-rework3-mutations.sh` undoes one part of the fix at a time in a throwaway worktree:
        - no link filter: FAIL, "8 descriptors that are not anonymous pipes were stat-ed";
        - unbounded wait for the sweep: the test hangs (timeout 30 s);
        - abandon kills nothing: FAIL, "process 300 … never received SIGKILL" (also 320);
        - **an abandoned sweep still signals** (abandon check in `execSweepControl.signal` removed): **PASS**.
          The test's "no signal after the sweep wakes" check cannot see this case. When the sweep wakes, the
          fixture holds no new member, so there is nothing new to signal. Test gap; decision pending with the
          user. The product code has the check (exec_sweep.go, `signal`).
      - VM, log `m311-3.5-change4`, every ExecTermination sub-case passes on both runtimes:
        - on containerd, `first process gone` took 7.81 s and `IncompleteCleanupReported` 7.52 s;
        - the nerdctl case 2 limitation was logged (`yes` blocked in `anon_pipe_write`);
        - afterwards the VM has no cca process and no container.
      - Noted, not findings:
        - The abandon block (about 10 lines) is repeated in `completeStop` and the nerdctl `run`.
        - The nerdctl terminator has no blocked-sweep test.
        - `execProcessSweep.exited` is closed in production but read only by the test.
    - Test fix for the gap above (the user's go 2026-12-13, option A, test only) by `lead-developer`: ac4ecbd.
      - In `TestContainerdStopNeverWaitsForABlockedSweep`, the test waits until the sweep blocks in its second
        pass. It blocks at the shim's stat, before any container process is listed.
      - While the sweep is blocked, the test adds process 330, a newer writer of the exec's pipe.
      - After the wake it asserts two things: the woken sweep read 330's descriptors (so the check is not
        vacuous), and no signal at all was sent after the stop returned.
      - `addControlProcess` now returns the pipe path. No other assertion changed, and no product code changed.
    - Verification of ac4ecbd, 2026-12-13:
      - gofmt and vet are clean, and lint reports 0 issues.
      - The sweep, termination and cleanup tests pass with `-race -count=10`; `go test -race ./runtime/` is ok.
      - `m311-rework3-mutations.sh ac4ecbd`: all four mutations now FAIL. `abandoned-signals` fails with "the
        abandoned sweep sent 1 signals after the stop returned: [{processID:330 … signal:19}]". No worktree
        is left behind.
    - Round 3, an exception to the limit of two review rounds (the user's go 2026-12-13, option A): `code-reviewer`
      and `security-audit`, scoped to 8f26357 and ac4ecbd. Rework 3 changed how processes are found (link
      filter) and how they are killed (the pidfd held from SIGSTOP to SIGKILL), and both fall under the required
      focused security review. Reports go to `handoff/m311/review3_{correctness,security}.md`.
      - `security-audit`: PASS, no finding.
        - The link filter only removes descriptors. On the real kernel, the reviewer read the link text of a
          path containing `pipe:[`, a deleted file, a named FIFO, a memfd and a file in another mount namespace.
          Every one starts with `/`. Only anonymous pipes read as a bare `pipe:[N]`.
        - A held pidfd reaches only the process verified at SIGSTOP. Abandonment kills only what the sweep
          stopped. A sweep that wakes after abandonment sends nothing, and every pidfd is closed.
        - I checked in the code that the only callers of `signalProcess` are `execSweepControl.signal` and
          `killStoppedLocked`, both under the control mutex that `abandon` takes.
      - `code-reviewer`: APPROVE, no finding, Codex skipped (unavailable until 2026-12-18).
        - Locks are always taken in the same order. No pidfd leaks. `incomplete` is read only after `terminated`
          is closed. The abandon branch never reports `complete`. The 8.52 s bound is right.
        - The link filter drops no candidate the old code found: the shim gives exec processes anonymous pipes.
        - Noted, not a finding: the nerdctl path has no blocked-sweep test. In the reviewer's throwaway worktree,
          an unbounded wait on that path still passed `./runtime/`. A comment there is also stale:
          container_exec_termination.go:60 says "before the runtime kill below", but that path has no runtime
          kill. I checked both in the code. Decided by the user 2026-12-14, next entry.
    - Nerdctl blocked-sweep test (the user's go 2026-12-14, option A). `lead-developer` adds the test and corrects
      the comment at container_exec_termination.go:60 in one commit. Only tests and documentation comments
      change: no production behaviour change and no new review round. The requirements:
      1. The test exercises the nerdctl stop path with a deliberately blocked sweep.
      2. The stop returns within its documented bound.
      3. The test fails with the reviewer's unbounded wait and passes on the current code.
      4. The test leaves no blocked goroutine or leaked resource.
      5. The corrected comment describes the actual nerdctl path and names no runtime kill.

      The main session checks the test and its regression evidence and records the result here.
      - Done in 9c57db1 (`lead-developer`): `TestNerdctlStopNeverWaitsForABlockedSweep` in runtime/exec_sweep_test.go.
        - It drives the real `requestStop` → `run` → `startProcessSweep`.
        - A fake nerdctl in a temporary directory answers `inspect` with the PID of a `sleep` child, so the test
          process is the shim.
        - A held os.Pipe gives the shim a `pipe:[` link.
        - The first `descriptorStat` call blocks until the test releases it. The test fails if that point is never
          reached.
        - Report: `handoff/m311/nerdctl_sweep_test.md`.
      - Main-session check, 2026-12-14 (script scratchpad/m311-nerdctl-sweep-verify.sh):
        - Scope: 2 files. Outside tests, only the comment line changes, which now reads "SIGKILLs what the sweep
          stopped, before the cleanup wait and the stopClient below" (requirement 5).
        - On 9c57db1: `go test -race -count=5 -run '^TestNerdctlStopNeverWaitsForABlockedSweep$' ./runtime/` passed
          5 of 5 at 5.02-5.03 s each (requirement 2: execCleanupDeadline is 5 s; the bound asserted is 5 s + 3 s).
          The test also asserts cleanup `incomplete` and the client stopped. `go test -race -count=1 ./runtime/`:
          ok, 12.1 s.
        - Mutations in throwaway worktrees at 9c57db1, removed afterwards (requirement 3). Each FAILS on the test's
          own timer, "the stop was still waiting for the blocked sweep 8.00s after it began, want about 5s", and
          the package ends at 8.06 s, with no hang:
          - (a) the reviewer's mutation: `<-sweep.terminated` instead of `sweep.awaitTerminated(deadline)` in the
            nerdctl `run`;
          - (b) the shared sweep wait losing its timer (exec_sweep.go `case <-waitTimer.C`).
        - Safety, read in the code: the test can signal no real process.
          - `findFirstExecProcess` needs a marked child of the shim, and the marker is unique.
          - `anchoredSessionIDs` adds sessions only for marked processes.
          - The stub returns ENOENT on every call, so no process has a written pipe and no candidate pipe exists.
          - Unreadable descriptors only set `uncertain`, which adds no member.
          - The selected set is therefore empty. The test also skips as root.
          - CI runs `go test -race -short` as the runner user, and the test does not check `-short`, so it runs
            in CI.
        - Leaks (requirement 4): the cleanup kills and reaps the `sleep`, and closes the pipe. It waits until no
          `execProcessSweep).run` goroutine is left, and only then restores `descriptorStat` and
          `descriptorReadLink`.
        - Noted, not fixed (Low, test robustness only): the cleanup waits for the stop goroutine without a bound.
          This matters only if a future regression blocked `run` even after the sweep is released. Such a failure
          would surface as a package timeout rather than the test's own message. Both mutations above return.
  - **Lint and suite:** `gofmt -l`, `go vet ./...`, `golangci-lint run` (also `--build-tags etcd_integration`), the
    full suite with `ETCD_BIN`. Record commands and results.
    - Main session, 2026-12-14, on 9c57db1 (script `handoff/m311/scratchpad-2026-12-14/m311-lint-suite.sh`).
      `gofmt -l`: nothing. `go vet ./...` and `go vet -tags etcd_integration ./...`: exit 0. `golangci-lint run`
      and `golangci-lint run --build-tags etcd_integration`: 0 issues.
    - `go test -race -short -count=1 -timeout=15m -tags etcd_integration ./...` with `ETCD_BIN` (etcd v3.5.16,
      downloaded again 2026-12-14 after a host reboot, SHA-256 b414b27a…ccc checked): exit 0 after 100 s, 21
      packages ok, no failure.
- [x] 3.6 The full Deploy Testbed run that closes the milestone, dispatched by the user. Its job summary says `full
  run`, with no check group skipped and every replay case run (including `team-member-debugs-own-instance`, passed).
  Record the run ID and result.
  - Run 49261112568 (workflow_dispatch, 0c9d44c, 2026-12-14 10:05–10:18Z): success.
    - `RUN_KIND: full`, with the default workloads `airflow,whoami,whoami-multiport,gate-tls` and dataplane ebpf.
    - "Skipped check groups: none" in both check passes; `ADVERSARIAL_CASES` empty, so every case was selected.
    - Deploy outcome success; replay outcome success, 51 passed, 0 failed, 0 skipped, including
      `team-member-debugs-own-instance` (7 steps PASS).
    - With `RUN_KIND` full and both outcomes success, the summary step writes "Deploy Testbed: full run" and "This
      is a **full run** and it passed: it can close a milestone." The summary also lists caddy-sync and the external
      route path as SKIP, deferred to M281 (as in every run since M280), not a skipped check group.

## Workflow follow-up

- Release with `scripts/release.sh M311 <tag>`. Archive this change, syncing `service-ownership` and the new
  `exec-output-capture`. Move Phase 311 to `milestones-archive.md`.
