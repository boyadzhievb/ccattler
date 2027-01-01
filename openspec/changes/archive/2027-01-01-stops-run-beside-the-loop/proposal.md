# Proposal

## Why

Milestone M381 (product bug, found 2026-12-30). While a node's agent stops one instance, it starts, stops and updates no other instance on that machine. The wait lasts as long as the stop: up to the service's `termination_grace_period`,
which may be 24 h (600 s for Airflow's worker). A waiting instance shows no reason.

| Seen | Effect |
|---|---|
| Deploy Testbed run 52979477254 (2026-12-31) | `worker-5e3a6af905` waited 10 min for a worker that did not exit; the run failed, so M376 cannot close |
| cca-iso-worker-2 (2026-12-30, twice) | an instance placed there was not started in more than 3 min |
| Reproduced with the agent's test harness on d9a52b38, stop period 6 s | a new instance started, and a third one was stopped, only after 6.0 s; the same when an instance is replaced and when it is restarted for a new configuration |

In the last case the instance stays recorded as `running` and in service while it shuts down.

## What Changes

- **A long stop runs beside the agent's loop.** The other instances of the machine are started, stopped, updated and reported meanwhile. Several stops run at the same time.
- **Short stops stay as they are:** a stop that ends within 1 s ends in the same cycle.
- **What must wait still waits, and says why.** The same instance, and one that needs the same exclusive volume, start only after the old container is confirmed gone (M358). The reason names the instance being stopped and the time
  it is killed at the latest.
- **Changed behaviour:** an instance that is restarted in place is `pending` and out of service from the beginning of its stop, not only after it.
- **A container whose program provably never started is killed at once** (amendment, user, 2026-12-31): the agent was killed between its creation and its start. It has nothing to shut down.
- **Unchanged:** otherwise how long a stop may take, the signals, `pre_stop`, the retries of a stop that is not confirmed, and the agent's own stop.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `instance-stop`: a stop holds up no other instance; what waits for it says so.

## Impact

- Code: `agent/` only (the loop, the stop, the teardown of a stale instance, the reason of a volume that is waited for) and one more reason in `types/pending_reason.go`. No new command, option, fact or store key.
- Code in `runtime/` (amendment, user, 2026-12-31): only the stop of a container whose program provably never started, see design D8.
- Documents: a new flow in `design/runtime-invariant-flows.md`, `CALL_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `design/TESTING.md`.
- Upgrade: nothing by hand, nodes in any order.
- **More overlap on a machine:** the scheduler stops counting an instance when its stop is asked for (accepted in `service-rollout`, to be changed by M246). Until now this bug often delayed the replacement; it now runs beside the
  old container for up to the whole stop period, and the machine needs memory for both.

**Compared with others:** Kubernetes' kubelet has one worker per pod, so a pod that is terminating holds up only itself; its scheduler counts the pod until it is gone. Nomad stops each task in its own runner with a `kill_timeout`. An ECS agent
also handles each task on its own.

## Out of scope

- **M359**, a setup step or an image download that holds up the machine. It is the same kind of fault in the same loop, but in the start, which has other rules (secrets, volumes, back-offs).
- **M246**, counting an instance until its container is gone.
- **M364**, one owner for the whole life of an instance. This change does not stand in its way.
- Why Airflow's worker does not exit after it lost Redis.

## Proven done by

- The tests named in the spec, recorded failing on the present code first.
- On cca-iso, before and after: a service that ignores its stop signal, with another instance placed, one scaled away and one restarted meanwhile; the memory of the machine during the overlap with two Airflow workers.
- A new testbed check, `deploy-run:long-stop-holds-up-nothing`, shown failing with the present build.
- Independent reviews: `code-reviewer` (correctness, then patterns with data structures and algorithms).
- The Test workflow and one full Deploy Testbed run, started by the user. The same run can close M376.
