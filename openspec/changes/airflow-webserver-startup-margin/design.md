# Design

## Context

- **The workload** (`test/e2e/workloads/airflow.cca`, service `webserver`):
  - Airflow 2.10.5, `airflow webserver`, 2 Gunicorn sync workers (`AIRFLOW__WEBSERVER__WORKERS=2`), `cpu 500m`,
    `memory 1024Mi`.
  - Startup probe: `/health`, initial 60 s, every 10 s, failure threshold 60.
  - Readiness probe: initial 30 s, every 10 s.
  - M335's guard computes 700 s for it, against the 720 s deadline.
  - `web_server_master_timeout` is not set, so the image default of 120 s applies.
- **What `cpu` does.** It is both the placement request and the container's CPU limit. The running replacement has
  `cpu.max 50000 100000` and its parent cgroup is unlimited. Each deploy VM has 2 vCPUs and offers 2000m to
  placement.
- **Cluster headroom** (requests, from the workload files and `cca status` on the kept cluster):
  - The default full run (airflow, whoami, whoami-multiport, gate-tls) requests 4450m of 6000m.
  - The ctrl node, where the webserver ran, held 1300m: metadata-db 500m, webserver 500m, whoami 100m,
    whoami-multiport 100m, tls-auto 50m, tls-sticky 50m.
  - The option with WordPress already requests 6450m, more than 6000m, before this change. This is an observation
    only, outside M336's scope; it is reported to the user, not fixed here.
- **The startup-probe window runs across in-place restarts.**
  - The agent keeps one probe tracker per instance ID (`getOrCreateProbeState`, agent/probes.go:502). It drops the
    tracker only when the instance is removed from the node (`CleanupInstance`, agent/agent.go:1140).
  - An exit inside the window is restarted in place by Flow 33 (design/runtime-invariant-flows.md, "In-Place
    Restart With Back-off"), with a back-off of 10 s, then 20 s, then 40 s (`crashLoopBaseDelay`). In run
    50639280033 the restarts came 12, 21 and 41 s after each exit.
  - Every attempt and every back-off therefore spends the same 60 s + 600 s window. When the window ends, the
    instance is replaced, and a replacement cannot become ready inside M335's 720 s deadline.
- **Airflow's own deadline** (webserver_command.py in the image):
  - The airflow CLI starts, then launches the Gunicorn master.
  - `GunicornMonitor` waits up to the master timeout for the master to have all its workers. The master preloads
    the app first, so the preload counts against the timeout.
  - On timeout it exits with code 1.
  - Measured on the replacement (8% steal): 37 s from container start to master start, then 110 s from master start
    to workers booted.

## Goals / Non-Goals

**Goals:**

- Choose the webserver's CPU and master timeout from measured contended starts, with at least a 2× margin on the
  master timeout.
- Make the margin repeatable to check: a script that a later change to the workload can rerun.
- Make the budget guard see the application timeout, so the timeout cannot later be raised past what the probes
  and M335's deadline allow.

**Non-Goals:**

- Keeping the logs of replaced instances (M337).
- Changing M335's readiness wait or its 720 s deadline.
- The scheduler and the workers.
- The cause of the host steal.
- Product code.
- Running the contention check in CI: it restarts a workload and loads the deploy VMs.

## Decisions

### D1: CPU first, timeout explicit; the measurement picks the values

- **Candidates:**
  - (a) CPU 1000m, timeout 120 s;
  - (b) CPU 750m, timeout 120 s;
  - (c) CPU 1000m, timeout 180 s;
  - (d) the current 500m with timeout 240 s, measured only as the timeout-alone baseline.
- **Rule:**
  - Take the smallest CPU in {750m, 1000m} whose three contended starts all boot their workers within half of
    120 s (60 s).
  - If neither does, take 1000m and raise the timeout to twice the slowest measured boot, rounded up to the next
    30 s. The guard of D3 must still pass.
  - If that is not enough either, stop and return to the user.
- **Recommendation:** (a). It removes the cause rather than hiding it, and 1000m still fits every node: the ctrl node
  would hold 1800m of 2000m, and the default run 4950m of 6000m. Keeping 120 s also keeps detection fast: a broken
  webserver still fails its start within about 2.5 minutes.
- **Timeout alone (d) is not a fix.** At 500m the webserver stays throttled for its whole life, not only during
  start-up. A longer timeout only moves the cliff. (d) is measured so that the record shows why it was rejected.
- **The timeout is set explicitly in the workload** (`AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT`), even when it
  stays at 120 s. Then the value the guard checks is the value the container uses, and an image upgrade that changes
  the default cannot shift it silently.
- **Alternatives rejected:**
  - Fewer Gunicorn workers (1). That reduces fork work but not the preload, which dominates the start.
  - `reload_on_plugin_change` to avoid `--preload`. It changes what is tested and adds a file watcher.
  - Moving the webserver to a dedicated node. The testbed has no placement constraint for that, and it would hide
    contention rather than tolerate it.

### D2: The contention check (`test/e2e/airflow_startup_contention.sh`)

- **Run by hand** on the m4800 runner host against the kept deploy cluster, after a normal full deploy. It is not a
  check group of `cluster_test.sh` and is not run by CI. It is a test tool in the repository, so later changes to the
  Airflow workload can rerun it.
- **One start:**
  1. Read the current webserver instance.
  2. `cca rollout restart webserver` (start new, then stop old).
  3. Wait for the new instance to be placed, and start the CPU load on its node over vmherd SSH.
  4. Wait for the endpoint, or a time limit equal to M335's deadline.
  5. Stop the load. The load is always stopped on exit, by a trap.
- **The load:**
  - Plain busy-loop processes on the node VM, outside the CCattler cgroups. Their number and duty cycle are chosen
    so the node's idle CPU, sampled from `/proc/stat` during the start, averages 25% or less. That is at least the
    24% idle of the failed window.
  - The check records the measured idle, and fails a start whose average idle was above 25% (spec: "The contention
    load is not heavy enough").
  - **Limitation:** load inside the guest is not the same as host steal. It takes CPU from the webserver through
    cgroup weights inside the VM instead of pausing the vCPU. Both leave the webserver less CPU per second of wall
    time, and the idle threshold makes the load at least as heavy as observed. The design does not claim it
    reproduces steal exactly.
  - **The 500m baseline passed** (2026-12-20, three attempts at 0.2% idle, workers 36–38 s after master start), so
    the check does not reproduce the failure of run 50639280033, which had 8% host steal. It is kept as a regression
    check: a configuration must pass it. Passing it does not prove that 500m is sufficient under host contention.
    The case for 1000m rests on the failed run's evidence (110 s of the 120 s timeout) and on the extra margin it
    needs (user decision 2026-12-20, third round).
- **What is measured**, from the retained webserver log of the measured run:
  - The master's start time, from the last "Starting gunicorn" line. This is when Airflow's timeout clock starts.
    (The first version read `ps -o lstart` of `pgrep -n -f "gunicorn: master"`, which matched its own ssh shell and
    gave negative times; fixed 2026-12-20, task 2.1.)
  - The time the last worker booted, from Gunicorn's timestamped "Booting worker with pid" lines in
    `cca logs webserver`.
  - The difference must be at most half of the declared master timeout.
- **Also checked:**
  - The new instance's restart count is 0 and it never exits.
  - Its endpoint appears on VIP port 8080 (`/api/status` `endpoints[]`, as M335 reads it).
- **Three consecutive starts** make one result. Output: one line per start with the boot time, the margin, the idle
  CPU and the outcome, then PASS or FAIL. Exit status non-zero on FAIL.
- **Read-only before and after:** it changes no resource limits or Airflow settings. The only state it changes is the
  restarts themselves. The rollout's start-new-then-stop-old keeps the webserver serving during each restart.

### D3: The guard counts the application's attempts

- **A new test, `TestE2EWorkloadStartupWindowHoldsApplicationAttempts`, sits next to M335's guard** and uses the same
  workload glob and parser. A table names the application timeouts the guard knows:
  - Airflow: services whose command is `airflow webserver`, setting
    `AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT`, pre-start allowance 90 s (user decision 2026-12-20, third
    round; was 60 s). The allowance is the time from container start to master start: 37 s at 500m in run
    50639280033, 53 s and 71 s under D2's guest load.
  - A service the table matches must declare the setting; otherwise the test fails.
- **Condition:**
  - attempt = pre-start allowance + application timeout;
  - two attempts = 2 × attempt + first crash-loop back-off (10 s, the agent's `crashLoopBaseDelay`);
  - the requirement: two attempts ≤ startup period × failure threshold. This is the window after the initial delay,
    because the first attempt starts at container start and the initial delay only postpones the first probe. The
    window is taken from the workload's startup probe, the same parse as M335's guard.
  - At 120 s: 2 × 210 + 10 = 430 s ≤ 600 s. The largest timeout that fits today's probes (threshold 60) is 205 s;
    with the threshold grown to 62 and M335's budget at 720 s, it is 215 s.
- **Why two attempts:**
  - With one, a single slow start that times out leads straight to replacement, and replacement cannot meet the
    720 s deadline.
  - With two, one timeout is survivable, which is the margin the failed run lacked: its three attempts each timed
    out.
  - Three or more would force a longer window, and so a probe budget past 720 s.
- **Interaction with M335's guard:** growing the failure threshold to fit a larger timeout raises the probe budget,
  and M335's test then fails above 720 s. The two tests together bound the timeout from both sides. The spec scenario
  "Growing the probes to fit a larger timeout breaks the deadline" covers this.

### D4: Closing evidence

- **M336 closes on a full Deploy Testbed run** (CLAUDE.md, M231) with the fixed workload: the webserver's endpoint is
  ready inside 720 s and every VIP check passes.
- **Open question for the user:** the same full run would also be M335's attempt-2 closing run, since M335's code is
  already on master. Recommendation: one run, cited by both milestones, then M317's closing run. Otherwise M336's run
  is followed by a separate M335 run.

### Recorded decisions (2026-12-20, the user, approving implementation)

The user's words: "Approve M336 for implementation, including the deploy-cluster contention test. Approve D4: one full
Deploy Testbed run can close both M336 and M335." "Implementation and testing are approved. Push and release are not
yet authorized."

- **D1 is decided, not left to the measurement rule.**
  - "Set Airflow webserver CPU to 1000m. Keep `web_server_master_timeout` at 120 seconds, explicitly configured.
    Measure the longer-timeout-on-500m configuration only as a baseline, not as the accepted fix."
  - So candidates (b) and (c) are not measured. If 1000m / 120 s fails the contention check, the work stops and
    returns to the user.
  - Also required: "The resource-budget checks must continue to verify that this configuration fits the actual
    deployment, including required platform overhead."
    - The main session found that no such check exists today, and that placement reserves no CPU for the
      platform: `DetectNodeCapacity` offers NumCPU × 1000m (agent/capacity.go:41) and reserves only memory.
    - Measured on the kept cluster (read-only, 2026-12-20, average since the deploy started about 80 min earlier):
      - ctrl: etcd 414m, agent 130m, containerd 35m, cca server 8m, about 590m in total;
      - worker-1: agent 144m, containerd 34m.
    - This is open with the user. Tasks 3.3 and 3.4 wait for the answer.
- **D2, additional requirements, quoted:**
  - "Three webserver startup attempts."
  - "CPU idle at or below 25% during the test."
  - "Workers available within 60 seconds of master startup on each attempt."
  - "No process exit and a ready endpoint after each start."
  - "Failure logs and CPU measurements retained for all attempts."
  - "Keep the test load bounded and ensure it is cleaned up even after failure or interruption."
  - "Don't restart unrelated workloads."
  - Document the limitation: "VM-level contention is not equivalent to physical-host CPU steal. Passing this test
    demonstrates guest-level contention tolerance, not reproduction of the original host-level contention exactly."
  - In practice:
    - The check saves, for every start, the webserver logs (`cca logs`, plus `--previous` after an exit), the idle
      samples and the measured times into an output directory, whether the start passed or failed.
    - The load has a hard time limit of its own, as well as the trap.
    - Only `cca rollout restart webserver` is used.
- **D3:** approved as written: Airflow's own timeout, sequential attempts and the agent's restart back-off. M335's
  720 s deadline stays, and "Reject future workload configurations whose complete calculated startup budget exceeds
  it."
- **D4: one full run closes both M336 and M335.** "It must:
  - Run all check groups and replay cases.
  - Verify Airflow's webserver becomes ready.
  - Pass M335's endpoint-readiness wait and VIP checks.
  - Pass within the 720-second deadline.
  - Use the corrected workload configuration.

  Do not count a partial run or a run using the old Airflow configuration as closing evidence."

  The run uses the default workload set. WordPress is not included: "The optional WordPress configuration's 6450m
  demand against 6000m capacity remains a separate issue. Do not silently include it in this closing run".
- **Sequence:**
  1. Implement.
  2. The contention check.
  3. Independent verification of the implementation and the budget calculations.
  4. One full closing run.
  5. Close both milestones.
  6. M317's full closing run.

  M337 stays separate.

### Recorded decisions, second round (2026-12-20, the user)

- **D3 boundary corrected.** The original scenario was wrong: it said a larger timeout with grown probes always
  breaks the deadline. The implementer found the error, and the main session checked the numbers.
  - The new scenario, in the user's words: "Application startup timeouts up to and including 245 seconds fit the
    720-second deadline under the specified probe configuration. Values above 245 seconds exceed the deadline and
    must be rejected."
  - Boundary tests at 245 s and 246 s.
  - "The conservative calculation, not the reviewer's tighter estimate, must determine acceptance."
  - The 235 s figure above is the largest timeout for today's unchanged threshold of 60.
  - Superseded by the third round: with the 90 s allowance the boundary is 215 s / 216 s.
- **D5 expected placement: the real scheduler.** "Use CCattler's actual scheduler implementation. Do not create a
  simplified test-only placement algorithm." The guard:
  - loads every default workload declaration;
  - creates the three deploy nodes with their real identities at 2000m;
  - runs the real scheduler with the deploy environment's placement inputs and constraints;
  - sums the CPU requests on each node and checks them against ctrl 1400m, worker-1 1800m and worker-2 1800m;
  - checks the cluster-wide total as well.

  For rollouts, it checks the real peak overlap, using "CCattler's real `max_extra` calculation, including its
  exceptions, rather than hardcoding one extra instance".
- **Airflow workers measured before choosing the fix:** read-only. Actual and peak CPU, throttling, and how close they
  come to 1000m, over representative activity. The measurement is evidence, and requests are not lowered to the
  average. "Do not change the workload configuration yet."
- **The 500m contention baseline proceeds** with D2's safeguards.
- **Sequence:**
  1. Correct D3.
  2. Measure the workers.
  3. Run the 500m baseline.
  4. The scheduler-based guard with rollout surge.
  5. Choose the requests from the evidence.
  6. Independent verification, including the M335 budget integration.

  Nothing is approved for push or release.

### Recorded decisions, third round (2026-12-20, the user, after the 500m baseline)

- **D2 stays a regression check.** The baseline showed the webserver starts under severe guest-level CPU pressure;
  it did not reproduce host CPU steal. The limitation is stated here and in the test documentation. "Do not claim
  that passing this test proves 500m is sufficient under host contention. The case for 1000m still rests on the
  original failure evidence and the need for additional startup margin."
- **D3 pre-start allowance 90 s** (was 60 s; 71 s measured). Boundary: 215 s accepted, 216 s rejected. The
  conservative calculation applies to every workload configuration; the 720 s deadline is unchanged.
- **metadata-db and Redis are declared stateful** (single-instance databases with persistent volumes; concurrent
  replacement copies are not an appropriate rollout). The implementation verifies that:
  - existing volume declarations and data paths stay unchanged;
  - stateful identity and ordinal behaviour are correct;
  - rollouts create no additional database instance;
  - the scheduler-based capacity guard reflects the actual rollout behaviour.

  Then the guard runs again with the 1000m webserver. "Do not lower the Airflow worker requests based on the 449m
  measurement alone": representative job activity and peak CPU are measured first.
- **Task 2.2, the 500m / 240 s experiment, is approved** on the isolated test cluster: only the webserver's
  application timeout changes; not applied to the deploy cluster or committed; logs and CPU kept; 120 s restored
  afterwards; recorded as diagnostic evidence only. 240 s exceeds the 215 s boundary and must never be released.
- **Sequence:** D2 kept; D3 to 90 s and 215/216; the 500m/240 s experiment; the stateful declarations; the
  scheduler guard with rollout surge; whether 1000m fits; independent verification before reviews. No push or
  release approval.

### Recorded decisions, fourth round (2026-12-20, the user, after the stateful-database finding)

- **Redis stays stateful; M316's volume-recreation check is adapted (option A).** "The check should prove container
  recreation and data persistence, not require instance identity to change." It keeps these assertions:
  1. Redis has the same stable instance ID (`redis-0`) before and after.
  2. The container runtime identity changes, proving recreation rather than observing the existing container.
  3. The new container has `/var/lib/cca/volumes/redisdata` mounted at `/data`.
  4. The marker written before recreation is readable afterward.
  5. The volume record is `attached` and names the current instance.

  "Do not weaken the test to merely checking that Redis is running with the same ID."
- **Airflow worker CPU under representative DAG activity is measured** on the isolated test cluster: average and
  peak CPU, throttling, duration of sustained use, and whether both workers execute tasks. The DAG is paused
  afterwards, the measurements kept, and no backlog or continuing workload may remain. "Do not change the worker CPU
  requests until we review the evidence."
- **Task 2.2 runs on the isolated test cluster, never the deploy cluster**, separately from the worker measurement;
  only the webserver timeout changes; logs and CPU kept; 120 s restored. Diagnostic evidence only.
- **The per-ordinal volumes** the stateful declarations generate (`metadata-db-0-pgdata` 10Gi, `redis-0-redisdata`
  1Gi, unmounted) are examined before M336 closes: metadata-only records, or do they affect volume accounting,
  quotas, storage allocation or reconciliation. Not treated as harmless without evidence.
- **Sequence:** Redis stateful with the stronger M316 check; 2.2; worker measurement; worker requests chosen from it
  (user review); capacity guard with surge; independent verification. No push or release; 1000m stays conditional on
  the capacity guard.

### Recorded decisions, fifth round (2026-12-20, the user, after finding F1)

- **F1 is filed as M339** (restarting a stateful instance keeps its old container) and **must close before M336's
  full Deploy Testbed run**, because the adapted Redis recreation check would otherwise correctly fail. It covers
  `cca restart` and `cca rollout restart`. Acceptance: the container runtime identity changes, the instance identity
  stays, the volume stays attached, the data survives, and the replacement becomes healthy and ready.
- **The per-ordinal volume-record leak is filed separately as M340** and is not a prerequisite for closing M336.
- **"The isolated test cluster" is a newly built dedicated cluster.** It is not the deploy cluster and not the E2E
  VMs on testbed-100.77, which CI shares. It matches the deploy environment as closely as practical: three nodes,
  comparable CPU and memory, the same workload configuration. Run in order: 2.2 (500m / 240 s, then restore 120 s);
  check that the cluster is clean and healthy; the worker DAG measurement (2.5: average, peak, throttling for both
  workers, then pause and check cleanup). Keep the logs and measurements of both. Worker CPU requests stay unchanged
  until the user reviews the evidence.
- Sequence: file M339 and M340; build the isolated cluster; 2.2 and 2.5; return with evidence to settle the CPU
  requests and the capacity guard. M336 stays in implementation; no push or release approval.

### Recorded decisions, sixth round (2026-12-20, the user, after task 2.5 found worker OOM kills)

- **M341 (Airflow workers run out of memory under DAG load) takes priority over M336's remaining worker
  measurements**: "task 2.5 must wait until M341 is fixed and verified." Measuring CPU while workers lose task
  processes "would produce misleading evidence." M341 is a workload reliability bug, not, on current evidence, an
  agent or scheduler defect.
- **M336 is blocked by M341 only for task 2.5 and what depends on it** (the worker CPU choice, 3.7). Independent
  work continues: the budget guard, the startup configuration checks and the documentation.
- **After M341 passes:** run representative DAG activity again; measure both workers' CPU and throttling; select the
  final worker CPU requests; re-run the M336 capacity guard, including rollout surge.
- M337 stays separate from M341. M335 still depends on the corrected Airflow workload and a successful full Deploy
  Testbed run.
- The 2.2 result (diagnostic, 240 s not exercised) and the M244 restore are recorded in tasks.md 2.2.

### D5: The per-node CPU capacity guard (user decision 2026-12-20)

The user's words: "Approve A in M336 and file B as a separate product bug milestone." "The guard must reject the
current configuration until its workload allocation or placement is corrected. Do not weaken the reserve to make the
test pass." "The 1000m Airflow configuration is not yet accepted as fitting the deploy cluster until the per-node
capacity check passes."

- **Rule:** for every deploy node, workload CPU requests on the node + platform reserve ≤ node CPU capacity. The
  cluster-wide sum is a supplementary check, never instead of the per-node check.
- **Budgets:** named constants. Their comments say these are measured testbed budgeting assumptions, not guarantees
  (measured read-only on 2026-12-20: ctrl about 590m, workers about 180m).

  | Node | Capacity | Platform reserve | Workload budget |
  |---|---|---|---|
  | Control plane | 2000m | 600m | 1400m |
  | Each worker | 2000m | 200m | 1800m |

- **Complete expected placement: open with the user.**
  - The deploy cluster sets no node labels or restrictions, so placement is the scheduler's choice at runtime. Each
    agent advertises 2000m, because the scheduler does not know about the reserve; that is milestone B.
  - Proposed: the guard runs the production scheduler (`scheduler.NewScheduler().Reconcile`, SCHEDULING_GRAPH.md
    §1) over the compiled default workloads with the three deploy nodes at 2000m each, until nothing more is placed.
    It then checks each node's sum against its budget.
  - It also checks a rollout surge: one extra instance of each service, one service at a time. The default
    `max_extra` is 25%, rounded up, which is 1. A `cca rollout restart webserver`, which the contention check does,
    creates exactly that surge.
- **Arithmetic at the approved D1 (webserver 1000m)**, default workloads:
  - Requests: 4950m, against a workload budget of 1400 + 1800 + 1800 = 5000m. That leaves 50m.
  - A webserver rollout transiently needs another 1000m, so 5950m, over the cluster budget.
  - Run 50639280033's actual placement (at 500m) was ctrl 1300m, worker-1 1450m, worker-2 1700m. With the
    webserver at 1000m on ctrl, ctrl becomes 1800m against 1400m.
  - So the guard is expected to fail on the D1 configuration, as the user anticipated. The correction (allocation
    or placement) is a decision for the user. No reserve is lowered.
- **What B covers instead:** making the scheduler itself respect a platform CPU reserve, like the memory reserve
  (agent/capacity.go). It is filed as its own milestone. 600m and 200m do not become CCattler defaults.

## Recorded decision, 2026-12-24 (user): option G replaces D1's 1000m webserver

- **Settings**, permanent in `test/e2e/workloads/airflow.cca`: webserver 500m; each worker 1000m, updated one at a time
  (`max_extra 0`, `max_unavailable 1`); scheduler 500m and 1152 MiB; metadata-db 500m; Redis 100m;
  `AIRFLOW__SCHEDULER__MIN_FILE_PROCESS_INTERVAL` 300 s. The master timeout stays 120 s and is now declared (D1, unchanged).
- **Why not 1000m for the webserver:** it does not fit the node budgets next to 1000m workers. The reserves are not lowered.
- **Known limitation, not a pass: the scheduler misses its CPU target.** Under the 45-minute DAG load it was throttled in 52 % of
  its CPU periods; the target is 25 %. The user accepts this as a capacity and performance compromise. All 171 runs succeeded,
  with 5 % fewer tasks than the earlier settings (1387 against 1460); that does not remove the limitation.
- **1152 MiB is a deliberate margin** above the tested 1024 MiB (796 MiB used). The whole configuration is the selected
  operating point, not proof that every resource limit has comfortable headroom.
- The CPU miss stays visible in the milestone and in the release notes.
- **Known limitation: a hard capacity boundary, not headroom** (user, 2026-12-24). During a scheduler or webserver update the capacity
  guard puts worker-1 at 1800m of its 1800m budget, and during a whoami update worker-2 at 1800m of 1800m: 0m spare after the
  200m platform reserve. Any larger CPU request, or a further default workload, can make an update impossible to place.

## Failure cases

| Case | What happens |
|---|---|
| A contended start exceeds half the timeout | The contention check fails that result; D1's rule picks the next candidate or returns to the user |
| The new instance exits during a contended start | The check fails the start and reports the restart count; the run's logs are saved before the next start |
| The load is lighter than 25% idle | That start is invalid; the check fails, never passes on a lighter load |
| The check is interrupted | Its trap stops the load processes it started (by PID) |
| A rollout does not place a new instance within M335's deadline | The check fails with the instance's state; the load is stopped |
| The workload lacks the timeout setting | The Go guard fails, naming the service |
| A timeout too large for two attempts | The Go guard fails with the two-attempt time and the window |
| 1000m does not fit a node | Placement leaves the webserver unplaced; the closing run fails in M335's readiness wait with the unplaced reason. Not expected: the ctrl node has 700m left over the new request |

## Store keys

None written by the change. The contention check reads `/api/status` (instances, endpoints) and `cca logs`, and
triggers a rollout through `cca rollout restart`. The rollout writes are the existing rollout path's, fenced as
there (Flow 34). No controller or agent behaviour changes, so there is no per-cycle output to budget.

## Risks / Trade-offs

- **More CPU reserved for Airflow** leaves less room for other test workloads. The default run goes from 4450m to
  4950m of 6000m. The WordPress option is already over capacity (6450m, rising to 6950m) and stays an open
  observation for the user.
- **In-guest load is not host steal** (D2). The idle threshold makes the load at least as heavy as observed. The
  full closing run adds natural host contention.
- **The guard's Airflow table is Airflow-specific.** It is small, and a test workload that adds another application
  with its own startup deadline adds a row. The test documents that.
- **The check restarts the webserver three times** on the deploy cluster. That changes workload state, which is why
  running it is part of this proposal's approval.
- **The inferred mechanism is not proven for run 50639280033.** The fix does not depend on it: the established
  10 s margin is the defect, and the contention check measures the margin directly.
