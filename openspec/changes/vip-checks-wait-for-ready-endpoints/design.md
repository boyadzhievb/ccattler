# Design

## Context

The motivation is in proposal.md, "Why". The current state:

- **Step 5.6** (`test/e2e/cluster_test.sh:1066`) polls `fetch_cluster_status` every 3 s for at most 60 s. It stops
  as soon as any instance is `running` with an IP (`ENDPOINT_COUNT -gt 0`). The status JSON it fetched last becomes
  `NET_JSON`, which is passed to Step 5.7 (`check_vip_reachability_and_dns`, `test/e2e/service_checks.sh:14`) and
  Step 5.8 (`check_http_through_vips`).
- **Step 5.7**:
  - Probes each `.networking[]` VIP from every node with an active agent, with up to 3 `nc -zv -w5` attempts per
    node, 5 s apart.
  - On any failure it ends with `fail "Some VIPs unreachable cross-node — DNAT rules may be missing"`.
  - The per-node `NOT reachable` lines name the service and node, but the final message names neither.
- **Who writes readiness** ([Flow 7](../../../design/runtime-invariant-flows.md#7-network-ip-allocation-and-endpoint-chain);
  `design/graphs/CONTROLLER_DATA_FLOW_GRAPH.md`):
  - `EndpointController` (`controllers/endpoint.go`, `buildDesiredEndpoints` :108) writes
    `endpoint/service/{svc}/{instance}/{port}` = `ip:port`.
  - It writes one only for an instance that is `running`, has an overlay IP or a host port with a node address,
    exposes ports, is not marked `drain_readiness=not_ready`, and has `probe/readiness == ready` whenever the service
    defines a readiness probe.
  - An endpoint fact therefore means a ready instance, and nothing else carries that meaning.
- **Who writes VIPs:** `NetworkController` writes `network/vip/service/{svc}` and `/port` for every service with an
  exposed port, whether or not the service has endpoints (`design/graphs/NETWORK_GRAPH.md`, "VIP persists through
  zero-endpoint windows"). A VIP therefore appears before its first endpoint.
- **The supported read interface:**
  - `/api/status` returns `endpoints[]`, built by `collectEndpointStatus` (`api/status.go:623`) from the
    `endpoint/service/` facts. Its fields are `service`, `instance_id`, `port`, `address`, and the host fields.
  - It also returns `networking[]` (`service`, `vip`, `port`, `dns`; one VIP port per service) and `services[]`
    (`name`, `desired`, `running`, `ports`).
  - `cca get endpoints` reads the same data. The test already calls `/api/status` with an admin token through
    `fetch_cluster_status` (cluster_test.sh:665), so no team filtering applies.
- **Probe budgets of the test workloads** (`test/e2e/workloads/*.cca`):

  | Service | Startup probe | Readiness probe | Worst case to ready |
  |---|---|---|---|
  | Airflow webserver | initial 60 s, threshold 60 × every 10 s | initial 30 s, threshold 10 × every 10 s | 60 + 600 + 30 + 10 = 700 s (corrected 2026-12-20, see D4) |
  | Airflow scheduler, worker | same startup probe | none | 660 s |
  | WordPress services | none | threshold 3 × every 10 s, no initial delay | about 10 s |

  In run 50630246295 the webserver's endpoint appeared about 2 min after its init finished.
- **Scale to zero:** `warmzero.cca` (`nginx-warmzero`, `min 0`, `idle_timeout 30s`) can be at zero replicas, with
  no endpoint, when Step 5.6 runs. It is not a default workload; a run with `--workload all` deploys it. Waking it is
  the job of the warm-zero check later in the run.

## Goals / Non-Goals

**Goals:**

- Start the VIP probes only when every tested service can answer, judged from the authoritative endpoint facts.
- Bound the wait with a deadline that a test keeps in step with the workloads' probe budgets.
- Make the two failures distinct, each with a diagnosis: a readiness timeout, and a VIP that stays unreachable
  after readiness.

**Non-Goals:**

- Health check Check 9.
- The convergence wait (Step 4).
- Step 5.8's soft-fail rule for slow services.
- Any product change. No new API or CLI field.
- Waking scaled-to-zero services.

## Decisions

### D1: Readiness comes from `/api/status` `endpoints[]`

The test reads `endpoints[]` from the cluster status it already fetches.

- **Alternatives rejected:**
  - *Instance `readiness`/`state` fields:* this infers readiness from container state and repeats the endpoint
    controller's rules in shell; the user ruled it out.
  - *`cca get endpoints` over SSH:* the same data, but with an extra remote call and table parsing.
  - *A fixed sleep:* the user ruled it out.
- **Effect:** the test waits on exactly the fact the data plane programs VIP backends from.

### D2: The readiness condition, per service

**Tested services** are the entries of `.services[]` that have exposed `ports`. Since every such service gets a VIP,
a service missing from `.networking[]` is not ready yet, not untested. A tested service is **ready** when both hold:

- it has a `.networking[]` entry;
- some `.endpoints[]` entry has `service ==` its name and `port ==` that entry's `port` (its VIP port).

**Exception:** a tested service whose `.services[].desired` is exactly 0 is not waited for and is not reported as
ready. Its endpoint readiness is "not applicable", and the log says endpoint waiting was skipped because its desired
count is 0. Its VIP is still probed in Step 5.7, with the existing check and pass/fail rule. A service with desired
greater than 0 and no running instance is a failure: the wait continues to the deadline and reports a readiness
timeout.

- **Why the port must match:** a multi-port service has one VIP port but an endpoint for each exposed port. Only the
  VIP-port endpoint proves the VIP has a backend.
- **Why scaled-to-zero services are exempt:** a service with desired 0 has no endpoint by design. Waiting for one
  would time out a healthy cluster.
- **Decided with the user (2026-12-20):** "D2 is also approved, with one important qualification": "Zero desired
  replicas is an intentional configuration. Zero observed replicas when desired replicas are greater than zero is a
  failure condition." The skipped service is classified as not applicable, never as ready; the skip is stated in the
  log; the VIP probe still runs. The scaled-to-zero test checks both that the wait is skipped and that the VIP probe
  runs. A service scaled to zero partway through the wait is dropped from the wait at the next poll.

### D3: Where the wait sits

- A new sourced function, `wait_for_ready_service_endpoints`, goes in `test/e2e/service_checks.sh`. It replaces
  Step 5.6's `ENDPOINT_COUNT` loop.
- Each poll fetches the status once, through the caller's `fetch_cluster_status` (named in the file's header, like
  its other caller dependencies), and logs each service the first time it is ready.
- When every service is ready, the function prints the last status JSON. Step 5.6 uses it as `NET_JSON`, so Steps
  5.7 and 5.8 test the same, fresh list.
- **Why here:** the checks are already in this file, and M317's self-test already loads it with fake commands, so
  the new cases need no new test harness.

### D4: Deadline and interval

- Two named constants in `service_checks.sh`:
  - `ENDPOINT_READY_DEADLINE_SECONDS=720`: the worst case of 700 s, plus margin for endpoint reconciliation.
  - `ENDPOINT_READY_POLL_SECONDS=5`.
- The deadline clock starts at Step 5.6, after convergence. Containers have been starting since deployment, so in
  practice the wait is much shorter: seconds when everything is ready, about a minute in the failed run.
- `TestE2EEndpointReadyDeadlineCoversWorkloadProbes` (in `integration/`):
  - It parses every `test/e2e/workloads/*.cca` with `lang.RenderTemplate` and the parser, as
    `TestParseAllWorkloadAndExampleFiles` does.
  - It computes each service's worst case: startup initial delay + startup every × threshold, then + readiness
    initial delay + readiness every. The two terms are added because the agent runs them one after the other
    (corrected 2026-12-20; the decision is below).
  - It reads the constant from `service_checks.sh` and fails when any service's worst case is above it.
  - A workload added later with a longer startup then fails CI, instead of failing a deploy run.
- **Recorded decision (2026-12-20, the user, review round 2, patterns finding P1).** The approved formula
  `max(startup budget, readiness initial delay) + readiness every` assumed that the two waits overlap.
  - They do not overlap. The agent creates the readiness tracker only once startup is complete
    (agent/probes.go:165-169), and `executeReadinessProbe` counts the readiness initial delay from that moment
    (probes.go:309-313).
  - The webserver's worst case is therefore 60 + 600 + 30 + 10 = 700 s, not the 670 s first documented.
  - The user's decisions:
    - The budget adds the startup-probe budget, the readiness initial delay and the readiness period whenever both
      probes exist.
    - A regression case covers a service that declares both probes.
    - The deadline stays at **720 s**.
  - The user's words: "the automated configuration test must fail whenever a future workload's calculated worst case
    exceeds 720 seconds. For example, increasing the readiness delay by 90 seconds must fail CI rather than silently
    making the workload incompatible with the Deploy Testbed deadline."
- **Recorded decision (2026-12-20, the user, final review round 2, finding P2).** The budget also counts
  consecutive successes.
  - Why: the agent writes `StartupProbeSucceeded` and `ReadinessProbeReady` only after `success_threshold` passes in
    a row, one period apart (agent/probes.go:232, :329). The DSL accepts the setting (lang/parser.go:508).
  - Each probe gets T_extra = (success threshold − 1) × its period, startup and readiness each on their own and
    still in sequence:
    - startup: initial delay + every × failure threshold + (success threshold − 1) × every;
    - readiness: initial delay + every + (success threshold − 1) × every.
  - Today's workloads all use 1, so they still come to 700 s, and the deadline stays **720 s**.
  - The user's acceptance conditions:
    - regression coverage for `success_threshold 6` on the webserver's readiness probe;
    - startup and readiness thresholds both covered;
    - the guard rejects anything over 720 s;
    - today's workloads still come to 700 s;
    - every workload file is still covered.
  - The process exception the user approved: no third review round. The main session verifies on its own (red
    without the fix, green with it) and records it in tasks.md.
  - Note on the example: the user's message gave "+30 s, 730 s" for `success_threshold 6`. By the stated formula
    the extra term is (6 − 1) × 10 = 50 s. Under this test's conservative counting the case comes to 750 s. 730 s is
    the reviewer's tighter real-time bound (650 + 30 + 50), which counts one startup interval and one readiness
    period fewer. Both exceed 720 s, so the acceptance outcome is the same. The formula is applied as stated.
    The user confirmed this on 2026-12-20: "My 730-second figure was wrong… record 750 seconds as the conservative
    regression-test expectation, and ensure the workload-budget test rejects it."
- The self-test overrides both constants after sourcing the file, so its cases run in about a second. There is no
  environment-variable override in production.

### D5: Two failure paths, both through `fail` (non-zero exit status)

- **Readiness timeout:**
  - Message: "Endpoint readiness timeout after N s: <service> has no ready endpoint on VIP port P". When the service
    has no VIP yet, the message says so instead.
  - For each such service it also prints `desired`/`running` and each instance's `state`, `startup`, `readiness`
    and `status_reason`, read from the last status.
  - The instance fields are diagnostics only and never decide readiness.
  - No VIP probe runs, because Step 5.7 is never reached.
- **VIP unreachable after readiness:**
  - Step 5.7 keeps its per-node lines and its 3 attempts, which now only cover the data plane catching up after the
    endpoint appears. In the failed run, worker-2 reached the VIP 2 s after the endpoint was created.
  - The final message becomes: "VIP unreachable although its endpoint was ready: <service> from <node>[, …]". It
    lists every failing pair; the per-node lines are unchanged.
  - The old "DNAT rules may be missing" guess is dropped from the final message.
- A failed or empty status fetch counts as "not ready" for that poll and is logged. If every fetch failed by the
  deadline, the timeout message says the status API never answered.

## Failure cases

| Case | What the test does |
|---|---|
| A service's endpoint appears late | Keeps polling; logs it when ready; VIP probes start afterwards |
| A service has no VIP yet | Counts it as not ready; waits |
| An endpoint exists only on a non-VIP port | Counts it as not ready |
| A service has desired exactly 0 | Logs that endpoint waiting was skipped (not applicable, not ready); its VIP is probed as today |
| A service has desired > 0 and no running instance | Waits to the deadline; readiness-timeout failure |
| The deadline passes with services not ready | Readiness-timeout failure naming each one with diagnostics; no VIP probe; non-zero exit |
| All services ready; a VIP is unreachable from an agent node after 3 attempts | VIP-after-readiness failure naming each service and node; non-zero exit |
| The status API fails on some polls | Logged; polling continues until the deadline |
| The status API never answers | Readiness-timeout failure saying the API never answered |
| A service's endpoint disappears after the wait (restart) | Not handled by the wait; Step 5.7's retries apply as today. Out of scope |

## Store keys

The change only reads, through `/api/status`; it never writes:

- `endpoint/service/{svc}/{instance}/{port}`: single writer, `EndpointController`.
- `network/vip/service/{svc}` and `/port`: single writer, `NetworkController`.
- `desired/service/…` (the source of `desired`): written by `cca apply` and the scaler.

No concurrency fencing applies, and no controller output changes, so the change budget and the etcd transaction
limit are unaffected.

## Risks / Trade-offs

- **A genuinely broken service holds a failing run up to 12 minutes longer** (720 s instead of 60 s) before it fails.
  This is accepted: the failure then names the service and its probe results, rather than blaming DNAT.
- **The deadline can fall behind a new workload.** The budget test catches that in CI.
- **The scaled-to-zero exemption could hide a service stuck at desired 0.** Its VIP is still probed, and the
  warm-zero check covers activation.
- **Self-test fidelity:** the fake status is a hand-built JSON in the shape `api/status.go` produces. The closing
  Deploy Testbed run is the check against the real API.
