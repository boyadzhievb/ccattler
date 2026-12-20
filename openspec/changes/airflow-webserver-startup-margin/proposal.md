# Proposal

Milestone **M336: Airflow Webserver Startup Has Insufficient CPU-Contention Margin**. It is a testbed workload bug
(milestones.md Phase 336). The user filed it on 2026-12-20, ahead of M335's closing run, and approved writing this
proposal the same day ("Write the M336 OpenSpec proposal for review. Planning only"). M335's closing run stays
blocked until M336 is resolved, and M317's closing run follows M335's.

## Why

M335's closing Deploy Testbed run **50639280033** (commit 6e067fc6) failed because the Airflow `webserver` in
`test/e2e/workloads/airflow.cca` never became ready. That run stays recorded as failed; it is never rerun or
overwritten. A read-only investigation on the kept VMs (M335 tasks.md, task 5.4) found the following.

**Established from the workload and the running container:**

- **The webserver has a fixed startup deadline of its own.** Airflow 2.10.5 starts Gunicorn with `--preload`, so the
  master loads the whole app before it forks a worker. Airflow then waits `web_server_master_timeout` (120 s, the
  image default; the workload does not set it) for the workers. When they are late, it exits with code 1
  (airflow/cli/commands/webserver_command.py, :208-229 and :427 in the image).
- **It gets half a CPU.** The workload declares `cpu 500m`, which the container receives as `cpu.max 50000 100000`
  on a 2-vCPU VM.
- **That leaves almost no margin.** The healthy replacement instance was throttled in 54% of its CPU periods. Its
  workers came up 110 s after the master started, 10 s inside the 120 s timeout.
- **The failure was a startup crash loop, not a memory problem.** The first instance exited with code 1 three times.
  Each run lasted 168-170 s (14:52:32-14:55:22, 14:55:34-14:58:22, 14:58:43-15:01:30 UTC). After 60 failed startup
  probes the instance was replaced, and M335's 720 s readiness wait then failed as specified. There was no
  out-of-memory kill.
- **The host was busier than in the last good run.** During the failures, the ctrl VM had 24% idle CPU and 13.7%
  steal. During M317's run 50630246295, where the same webserver started normally, it had 60% idle and 0.1% steal.

**Inferred, not observed:** the 168-170 s lifetimes match about 45 s of Airflow start-up plus the 120 s master
timeout. The Gunicorn timeout message itself ("No response from gunicorn master within 120 seconds") was **not
captured**: the logs went with the replaced instance (that gap is M337). Two things are unknown: the exact mechanism
of this run's failure, and what caused the host steal.

The established problem does not depend on those details. The workload's startup configuration leaves about 10 s of
margin under ordinary load, so a moderately busier host makes the webserver fail. It is a test-workload
configuration problem, not a CCattler defect: the agent, the probes and the endpoint controller behaved as designed.

## What Changes

- **The webserver's startup configuration is re-chosen from measurements, not guessed.**
  - Both parameters are evaluated: the CPU allocation (above 0.5 CPU) and `web_server_master_timeout`.
  - A longer timeout alone is not accepted as the fix. It would hide too little CPU instead of providing it, and the
    webserver would keep running throttled.
  - The design recommends a larger CPU allocation (1000m) and keeps the timeout at 120 s, declared explicitly in the
    workload. The measurement decides; design.md D1 gives the rule.
- **A repeatable CPU-contention check proves the margin.**
  - A script restarts the webserver on the deploy cluster while a CPU load keeps the node at least as busy as in the
    failed window (ctrl VM idle 25% or less).
  - It measures how long the Gunicorn master takes to boot its workers, and requires every start to be ready with
    no exit, within half of the master timeout.
  - It runs by hand, not in CI. It restarts a workload and loads the deploy VMs, so it is part of what this proposal
    asks the user to approve.
- **The startup budget guard accounts for Airflow's own timeout.**
  - M335's guard (`integration/endpoint_ready_deadline_test.go`) adds up only probe timings.
  - The agent's startup-probe window runs across in-place restarts: every Airflow crash and crash-loop back-off uses
    up the same window.
  - A new Go test therefore reads the application startup timeout declared in the workload. It requires the startup
    window to hold two full Airflow attempts: pre-master start, master timeout and the first back-off.
  - It fails when the timeout is missing, or so large that the probes would have to grow past M335's 720 s
    deadline.
- **The fix is proven end to end.** The webserver's readiness endpoint must appear, and M336 closes only on a full
  Deploy Testbed run.

**Out of scope:**

- Keeping the logs of replaced instances (M337).
- M335's readiness wait and its 720 s deadline: unchanged, and M336 must fit inside them.
- The other Airflow services (scheduler, workers), which started normally in both runs.
- Finding the source of the host steal on m4800, which keeps no CPU history.
- CCattler product code: no defect was found.
- The WordPress-inclusive workload option already requests 6450m of the cluster's 6000m before this change. That is
  recorded in design.md as an observation, not fixed here.

This is a workload-configuration change, not an architectural one. Kubernetes handles the same problem the same way:
CPU requests and limits sized for start-up, plus a startup probe long enough for the application's own start-up
deadline. Kubernetes' guidance is to size the startup probe from the application's worst start, not to stretch the
application's timeouts.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`: adds two requirements.
  - Airflow's webserver in the test workload starts within its own startup timeout, with margin, under CPU
    contention.
  - The workload startup budget accounts for the application's own startup timeout.

## Impact

- **Changed:** `test/e2e/workloads/airflow.cca`, the webserver's `cpu` and an explicit
  `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT`.
- **New:**
  - `test/e2e/airflow_startup_contention.sh`, the manual contention check.
  - A Go test in `integration/` for the application-timeout budget, next to M335's guard.
- **Docs:** design/TESTING.md, the contention check and when to run it.
- **Unchanged:** product code, the APIs, store keys, M335's readiness wait and deadline.
- **Proven done:**
  - The new Go test fails on the base commit, because the workload declares no application timeout, and passes on
    the fix.
  - Against the current 500m configuration, the contention check is recorded failing its margin before the fix.
    After the fix it passes three starts in a row.
  - Lint and the unit tests pass.
  - A full Deploy Testbed run passes, with the webserver's endpoint ready inside M335's deadline. It closes M336 and,
    if the user agrees (design.md, open questions), M335 as well.
