# Proposal

Milestone **M341: Airflow Workers Run Out of Memory Under DAG Load**. It is a testbed workload bug (milestones.md
Phase 341). The user filed it on 2026-12-20 ("yes, file the worker memory milestone") and set its priority the same
day: M341 goes before M336's remaining worker measurements, and "task 2.5 must wait until M341 is fixed and
verified" (M336 design.md, sixth round). The six acceptance criteria in milestones.md are the user's, quoted there
verbatim.

## Why

M336's task 2.5 ran representative DAG activity on the isolated test cluster cca-iso. Nine stock example DAGs ran
3 waves × 3 runs each. Each Airflow worker in `test/e2e/workloads/airflow.cca` (`memory 1536Mi`,
`AIRFLOW__CELERY__WORKER_CONCURRENCY "4"`) reached its memory limit. The kernel's memory-cgroup OOM killer killed
`airflow task supervisor` processes **107 and 121 times**: about 230-250 MB anonymous plus 50 MB file memory each,
between 18:37 and 18:58 UTC, according to the worker VMs' kernel journals. The counts 63 and 75 recorded earlier
were incomplete; this change corrects them in M336's tasks.md and in milestones.md. Of the task instances, 137
failed, 665 were upstream_failed and 109 succeeded. 77 of 85 DAG runs failed.

The worker containers never restarted, so every health check stayed green. The deploy testbed never runs DAGs, so CI
never saw it. The CPU figures that 2.5 measured are therefore only a lower bound. Under the user's decision they
cannot be used to choose M336's worker CPU requests.

**The fix has no free room on the cluster.** The deploy VMs advertise 3142 MiB each to the scheduler. M336's capacity
guard places the default workloads with the production scheduler (`integration/node_cpu_budget_test.go`, M336
work in progress). Even for the committed files, the guard reports that a worker rollout cannot place its extra
1536 MiB instance on any node, and neither can a scheduler rollout. Raising worker memory alone would make that worse.
Lowering concurrency alone, unmeasured, could hide the problem behind fewer task slots. The user ruled out both:
"Do not simply increase memory without checking cluster capacity, or reduce concurrency without measuring the
resulting behavior."

## What Changes

- **A repeatable DAG-load check.** A script triggers representative DAG activity on a running cluster. The DAGs are
  stock Airflow examples, each confirmed to succeed on its own. The script measures both workers independently:
  peak memory, peak working set, OOM kills, CPU average and peak, and throttling. It passes only when:
  - every DAG run succeeds;
  - no worker task process is OOM-killed;
  - each worker actually ran as many tasks at once as its configured concurrency.

  Afterwards it pauses the DAGs and verifies that no backlog remains. It runs by hand, like M336's contention check,
  because it changes workload state and loads the cluster. M336's rerun of task 2.5 reuses it.
- **Worker memory and concurrency are chosen from measurement.** Sizing runs on cca-iso measure worker memory at
  each candidate concurrency. design.md D2 gives the rule:
  - the memory limit covers the measured peak working set with 25% headroom;
  - the highest concurrency wins whose limit still fits the cluster.

  The user approves the final values.
- **The fit is checked under the real placement and rollout rules.** M336's capacity guard is extended to memory: it
  names the node and the resource that does not fit, in the steady state and at the peak of each service's rollout.
  A new Go test ties the worker's declared memory to its declared concurrency, using the measured per-task figures,
  so a later concurrency increase without memory fails the build.
- **The workload is corrected** in `test/e2e/workloads/airflow.cca`, with the declared concurrency and its memory.
  The DAG-load check then passes on cca-iso, and once more on the deploy cluster after the closing run.

**Out of scope:**

- Worker CPU requests. M336 chooses them (task 3.7) after its task 2.5 reruns with the corrected workers. M341
  measures CPU and reports it but decides nothing about it.
- The scheduler service's own rollout, which also fails to place today: it is M336's guard finding (M336 task 3.4).
  M341 must not make it worse.
- The webserver. It reached its 1024 MiB limit during 2.5 (`memory.peak` = `memory.max`), with no kill. This is
  recorded as an observation; whether to file it is the user's call.
- Keeping logs of replaced containers (M337, which stays separate) and the deploy VMs' size.
- CCattler product code. On current evidence the agent and the scheduler behaved as designed: the kernel enforced
  the declared limit.

This is a workload-configuration change, not an architectural one. Kubernetes sizes the same thing the same way: the
memory limit comes from a measured working set (the cAdvisor `container_memory_working_set_bytes` metric, usage
minus inactive file cache) plus headroom. Worker concurrency is chosen so that one pod's limit fits a node with room
for a rolling update's surge pod. Airflow's own Helm chart couples `worker_concurrency` to worker resources the same
way.

## How it is proven done

- The new Go test of worker memory against concurrency, red first on the committed 1536Mi / 4.
- M336's capacity guard with the memory extension: the worker steady state and the worker rollout fit.
- The DAG-load check, first recorded failing on the committed configuration on cca-iso, then passing on the
  corrected one, with both workers' measurements recorded.
- After the closing full Deploy Testbed run, the DAG-load check passes once on the deploy cluster.
- The closing run itself is shared with M336 and M335 (design.md D5, for the user to confirm). Until M336's red
  guard is green, master cannot pass CI on its own.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `deploy-test-runs`: adds the requirement that the Airflow test workers run representative DAG activity without
  out-of-memory kills, with memory sized to their declared concurrency, and that the default workloads fit each
  node's memory in the steady state and during a rollout.

## Impact

- `test/e2e/workloads/airflow.cca` (worker memory and concurrency).
- New `test/e2e/airflow_dag_load.sh` and its self-test. It is derived from the 2.5 scripts in
  `~/ccattler-handoff/m336/iso-cluster/`.
- `integration/node_cpu_budget_test.go` (M336's guard, extended to memory) and a new
  `integration/airflow_worker_memory_test.go`.
- `design/TESTING.md` (hand-run checks) and `design/graphs/CI_GRAPH.md`.
- cca-iso: sizing and verification runs change the worker configuration there. That needs the user's approval
  (tasks.md group 2). The deploy cluster is untouched until the closing run.
