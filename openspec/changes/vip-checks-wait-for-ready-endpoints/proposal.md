# Proposal

Milestone **M335: VIP Checks Start Before All Service Endpoints Are Ready** (a testbed bug; milestones.md Phase 335).
The user filed it on 2026-12-20 and placed it immediately before M317's closing run. The user approved this proposal
on the same day, with the investigation and failure rules quoted in design.md. M335 and M317 stay separate
milestones. M317's repeated closing run waits until M335 is implemented and verified.

## Why

M317's fix made the VIP check reach every service, and the next full Deploy Testbed run failed on a race that the
old loop had hidden. In run **50630246295** (commit f3771e57, a planned full run with no check group skipped):

- The `webserver` VIP 10.176.0.3:8080 was unreachable from cca-deploy-ctrl (13:23:19–13:23:45 UTC) and from
  cca-deploy-worker-1 (until 13:24:13).
- It became reachable from worker-2 at 13:24:14.
- Airflow's webserver failed its startup probe until 13:23:47, and its readiness probe has a 30-second initial
  delay. The endpoint controller created its endpoint at 13:24:12.
- The other eight VIPs passed, and DNS was correct for all nine services.

The VIP step (Step 5.6, cluster_test.sh:1066) waits at most 60 seconds, and only until *some* instance is running
with an IP. It never waits for each tested service to have a ready endpoint. A VIP exists before its endpoints do,
because the network controller allocates it for every service with an exposed port. So the check probes services
that cannot answer yet, and it reports the failure as missing DNAT rules. That message is wrong, and every full run
that deploys Airflow is exposed to the race.

## What Changes

- **The VIP checks wait for actual endpoint readiness.** Before any VIP probe, the test polls the cluster status it
  already reads (`/api/status`). It waits until every service in the VIP test list has at least one endpoint on its
  VIP port.
  - The endpoint controller writes endpoints only for instances that are running, routable, and passing their
    readiness probe, so an endpoint means a ready instance.
  - The test infers nothing from container state. No API is added, and no fixed sleep is used.
- **The deadline is bounded and fits the slowest workload.** The test polls at a fixed interval up to a named
  deadline. The deadline covers the worst-case probe budget of every test workload; Airflow's webserver is the
  largest at about 660 s. A Go test enforces that the deadline still covers every workload.
- **Two separate failures, each with a diagnosis and a non-zero exit status:**
  - *Readiness timeout:* the test names each service whose endpoint never became ready, with its desired and
    running counts and its instances' state and probe results. No VIP probe runs.
  - *VIP unreachable after readiness:* the service's endpoint is ready, but its VIP stays unreachable from a
    required node. The test names each such service and node.
- **Every VIP is still probed from every required node** (every node with an active agent), using the existing
  retries. Those retries now only cover the data plane catching up after the endpoint appears.
- **Regression tests** cover:
  - an endpoint that appears late;
  - an endpoint that never becomes ready;
  - a VIP that stays unreachable after its endpoint is ready;
  - a scaled-to-zero service that has no endpoint.

  They extend M317's no-cluster self-test, so CI runs them on every push.

**Out of scope:**

- Health check Check 9 (it runs against a cluster that has settled).
- The convergence step's `running`-only wait.
- The HTTP-through-VIP check's soft-fail rule for slow services.
- Any change to the endpoint or network controllers: no product defect was found.

This is a test-harness change, not an architectural one. It follows the common practice of waiting for service
endpoints before testing connectivity (Kubernetes' e2e framework waits for a Service's EndpointSlices before its
connectivity checks).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`: adds three requirements.
  - The VIP checks start only once every tested service has a ready endpoint.
  - A readiness timeout and a VIP failure after readiness are separate, explicit failures.
  - The readiness deadline covers every test workload's probe budget.

## Impact

- **Changed:**
  - `test/e2e/service_checks.sh`: a new readiness wait, its named deadline and poll interval, and the VIP check's
    final failure message.
  - `test/e2e/cluster_test.sh`: Step 5.6's 60-second `ENDPOINT_COUNT` wait is replaced by the readiness wait.
- **Tests:**
  - New cases in `test/e2e/service_loops_selftest.sh`, run by `TestE2EServiceLoopsReachEveryService`.
  - A new Go test in `integration/` that checks the deadline against the probes in `test/e2e/workloads/*.cca`.
- **Docs:** design/TESTING.md, the VIP step's description.
- **Unchanged:** product code, the APIs, store keys, and the health check.
- **Proven done:**
  - The self-test cases and the budget test fail on the base commit and pass on the fix.
  - Lint and the unit tests pass.
  - A push E2E run (whoami, wordpress) logs the readiness wait and every VIP.
  - M335's own closing full Deploy Testbed run (default workloads, including Airflow) logs the readiness wait for
    every service, then passes every VIP from every agent node.
  - Only after that, M317's full closing Deploy Testbed run is repeated as M317 task 5.4.
