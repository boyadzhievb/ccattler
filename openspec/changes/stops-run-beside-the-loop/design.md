# Design

## Context

Why: see proposal.md. The agent has one loop (`Agent.Run`, `runWatchLoop`). A cycle (`executeReconciliationCycle`) goes through the instances one after another and calls the runtime's stop, which returns when the process has ended or its
stop period is over. Two paths lead there:

| Path | Causes | Code |
|---|---|---|
| The instance leaves the machine | scale-down, replacement, move, drain, rollout | `teardownStaleInstance`, reached by `cleanupUndesiredInstance` and `cleanupStoppedStaleInstance` |
| It stays and is restarted | new configuration, new resources, later incarnation, an earlier container that has the volume | `stopAndConfirm`, reached by `removeBeforeRestart` and `volumeHolderReason` |

What helps:
- Runtimes already stop containers in parallel at the agent's own stop (`stopInParallel`). During the stop period containerd's stop holds only the lock of that instance, shared (seen on the live testbed on 2026-12-31), the process
  runtime holds no lock, and nerdctl is a separate process.
- An unconfirmed stop is already remembered between cycles with its deadline (`failedStops`, M358), and the teardown can be entered again (M326).

What limits: about 25 maps and fields of `Agent` have no lock, because only the loop uses them.

## Goals / Non-Goals

**Goals:** only the waiting leaves the loop. Every decision, every store write and every field of the agent stays in the loop.

**Non-Goals:** a worker for each instance; a limit for the number of stops at a time; a new meaning of any grace period.

## Decisions

### D1: The stop runs in a goroutine, the loop keeps the decisions
The loop decides that and how an instance is stopped (period, hook, deadline), notes it in `runningStops` (by instance ID) and starts one goroutine, which runs the hook and then the runtime's stop. The goroutine gets everything it needs as
values, touches no field of the agent and writes nothing to the store. It leaves its result in its own entry and wakes the loop.

Alternatives:
- *Send the signal, return, and look again in each cycle.* No goroutine, but the runtime interface needs a second kind of stop in four runtimes, and M358's proofs (wait registered before the signal, exit confirmed) would have to be made
  again for each.
- *One worker for each instance, as in Kubernetes' kubelet.* The right shape in the end (M364, and it would solve M359), but every field of the agent and every guarded write would need a new owner. Too much for a bug that blocks releases.
- *A shorter stop period.* Changes what the user asked for, and any wait still blocks.

### D2: A finished stop is taken up by a cycle, through the paths there are today
A stop under way looks like an unconfirmed stop whose next attempt is not due: `teardownStaleInstance` and `stopAndConfirm` return before they do anything. When it has ended, the next cycle enters the same path, which takes the result in
place of a new stop and goes on: runtime asked whether the container is gone, volume finished, state, data and address. What may have changed during the stop is thus read again: the placement (moved, or back here), the incarnation, the
volume records.
- A container that is gone is no longer listed, so the cycle also goes through the finished entries of `runningStops`, not only through the runtime's list.
- `forgetUnlistedStops` and the sweeps (volumes, secrets, instance data, networks) leave an instance with an entry alone.

### D3: The cycle waits 1 s in all
After its starts and stops the cycle waits until every stop it began has ended, at most 1 s together, and takes up the finished ones. Most stops have no period and end far below that, so they behave as today: one cycle, no additional
delay of a restart. A stop begun for a restart in place is waited for within the same 1 s before the instance is started again.

### D4: The loop is woken
`runWatchLoop` gets one more case: a channel with room for one signal, written without waiting. A replacement that waits for a volume starts right after the old container is gone and not only at the next tick. Lost or additional signals do no
harm, because the entries say what has ended.

### D5: An instance with a stop under way is neither started nor reported as running
In the pass over the placed instances it comes before every other case. This covers the restart in place and an instance that was placed here again under its ID. It is recorded as `pending` with the reason (D6) when its stop begins.

### D6: Reasons
- In place: "being stopped before its restart, killed at the latest at 14:34:35 UTC", a new `PendingReason`, so that events name it and it is cleared like the others.
- Waiting for a volume: "volume data is still used by db-aaaa, which is being stopped, killed at the latest at …".
- The time is the deadline (hook limit, stop period), so the text does not change between cycles and is written once.

### D7: The agent's own stop
`Run` ends the context of the goroutines and waits for them within the 5 s the loop has already; then `StopAllWorkloads` stops all containers as today. The process runtime ignores its context, so its goroutine may outlive the wait: a second
stop of the same process beside it is harmless, both only signal and wait.

## Store writes

No new key. `observed/instance/{id}/state`, `status-reason` and the readiness: this agent only, by its guarded writes (node, incarnation and placement revision compared). The writes after a stop are the ones of today, with the revisions
read when the result is taken up. Worst case for a cycle: the writes of today, plus one state and one reason for each restart in place; each is its own transaction, so no limit changes.

## Failure cases

| Case | What happens |
|---|---|
| The stop fails or is not confirmed | as today: noted in `failedStops`, repeated with growing pauses, first deadline kept, no second hook |
| containerd does not answer | every call has its limit already; only that goroutine waits |
| The store does not answer when the stop has ended | the teardown returns early as today; the entry stays until a cycle has taken the result up |
| The instance comes back, or its incarnation changes | D5; what follows is decided from fresh reads (D2) |
| The agent is killed | the entry is lost; the new agent stops the container again with a whole period, as today |
| Very many stops at a time | one goroutine each, as at the agent's own stop |

## Risks / Trade-offs

- [Old and new container on one machine for the whole stop period: up to 2 times the requests, memory pressure on a full machine] → accepted in `service-rollout` for every stop; measured on cca-iso with two Airflow workers, result to the
  user before the release; M246 is the real solution.
- [Other code reads "no result yet" as "gone"] → a test runs every cause of a stop with the race detector and checks after each cycle that nothing of the instance was released; the interval test of exclusive volumes runs with long stops.
- [A stop with M374's start mark holds the machine's start lock while it waits] → reachable only if a marked container has a running task; checked in 1.3 before anything is built, and reported to the user if it can happen.
- [Existing tests expect the result in the same cycle] → D3 keeps this. No assertion is changed without a recorded reason.

## Migration Plan

Nothing to migrate. Going back to the earlier version needs no step.

## Flow

New Flow 50 in `design/runtime-invariant-flows.md`: a stop under way, from the decision to what follows it. Flows 41 (exclusive volumes, the agent's stop) and 43 (incarnation) refer to it.

## Decisions of the user (2026-12-31)

All four approved as recommended.
1. Stops run beside the loop (D1), not as a worker for each instance now.
2. M359 stays a milestone of its own.
3. An instance restarted in place leaves service when its stop begins (D5).
4. The replacement starts at once beside the old container, as the scheduler assumes, although the machine may need memory for both (Risks).
