# M358 — implementation report (2026-12-25)

**Status:** implementation complete with the qualifications below (user decision 2026-12-25). The milestone stays open until the full Deploy Testbed run.
Nothing is pushed or released. Details and every finding: [tasks.md](tasks.md) 5.2 and 5.3; decisions: [design.md](design.md).

## What holds now

At most one running container has an exclusive volume mounted, whatever the instance's name or the way it was replaced. Every container of the
machine's containerd counts, in every namespace. When the agent cannot tell, nothing starts and nothing is released. Containers outside the
machine's containerd are not covered.

## Evidence

| What | Result |
|---|---|
| Code | 585e3596 is the last code change; cluster binary `cca` sha256 83b215b1, built from that code |
| Tests | full suite, integration, lint, vet, darwin build, `-race` on agent and runtime pass |
| Review | several rounds; the last, limited to the grace period and the nerdctl scan: APPROVE, no finding, invariant holds |
| cca-iso, containerd 2.2.2, last build | foreign containers in `default`, a symlinked path, a frozen supervisor, restart of `pgs-0`: no overlap, endpoints kept, clean PostgreSQL shutdown |
| cca-iso-worker-2, nerdctl 2.4.5 | foreign containers in two namespaces, one failed query at 8 positions, real PostgreSQL with failed look-ups, 200 more containers |
| cca-iso, last build, the new testbed checks | restart, rollout, rollback, kill, restart of Airflow's database with clients: 0 overlaps, every planned shutdown clean |
| containerd 2.4.2, temporary | frozen supervisor (empty status): containers kept, also after an agent restart |
| cca-iso, earlier builds of this change | a machine cut off and back, orderly agent stop, upgrade with an existing overlap: 0 overlaps. Not repeated with the last build |

Old version for comparison: two PostgreSQL servers on one data directory for 36.2 s in a rollout.

## Shutdown: what the 30 seconds mean

The grace period (30 s, or `termination_grace_period`) is given **while a graceful stop is in progress**. It is not a guarantee under every runtime failure.

| Case | What happens |
|---|---|
| The stop signal is delivered and the stop runs | the container has the whole grace period, then it is killed |
| A look-up fails before the stop | no attempt counted; the next one gives the whole grace period |
| The stop is interrupted and the following look-up fails too | the retry gives the time left until the first deadline |
| **The stop command itself fails** and the runtime then answers that the container is still there | **killed in the same attempt**, without a new grace period |

The last row is **intentional** (decided for the review findings on stop signals): a graceful stop that cannot be made must still end. A containerd
restart during a database's shutdown can therefore shorten its time.

## Accepted limits (user, 2026-12-25)

1. A second mount of only a directory inside the volume is not detected.
2. Holding back a volume's release beside an exited container with an unavailable mount is verified by tests, not on the cluster.
3. The short window of an unknown state between two questions to the runtime is verified by tests, not on the cluster.
4. A failed stop command can lead to immediate forced termination (above).
5. nerdctl scans still hold the agent for their duration (3 to 4 s with 200 more containers), a stop of an unrelated container can cause one, and a volume
   freed from outside can take more than a minute to be noticed. Removing the blocking belongs to M359 and M364.

## Outstanding

- **Deploy Testbed run** (tasks 5.4), full run, together with M356's naming part, started by the user. An unchanged Redis name in it is no evidence for M358.
- Its two M358 checks exist since 2026-12-25 (task 1.5). On cca-iso they pass with the final program and fail with the one from before M358. Inside
  `cluster_test.sh` they have not run yet.
