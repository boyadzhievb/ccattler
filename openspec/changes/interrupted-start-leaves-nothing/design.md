# Design

## Context

See proposal.md for the motivation. Flow 45 in [runtime-invariant-flows.md](../../../design/runtime-invariant-flows.md) describes a start and a release; this change alters both.

**What happens today**, from the code and the runs of 2026-12-28 (evidence: `~/ccattler-handoff/m366-m374-2026-12-28/m374-*.log`):

1. The agent's context ends (SIGTERM), or its connection does (SIGKILL). `NewTask` returns "context canceled".
2. containerd asks the shim to delete the task, waits 5 s, logs "failed to delete task: context deadline exceeded", and forgets the shim. Its last attempt fails because the bundle
   directory is gone already. `runc init`, the shim and runc's state (`created`) stay.
3. After a stop, `Start` runs its cleanup with the same ended context, so it does nothing. The agent's final stop then deletes the container's record.
4. The next agent finds no container and a process in the namespace, and refuses (M360).

The left process was in the cgroup `/ccattler/{container name}`, and `runc list` showed it as `created`.

## Goals / Non-Goals

**Goals:** a normal stop leaves nothing; a killed agent's leftover heals without a person where that is provably safe; M360's and M358's rules hold for everything else.

**Non-Goals:** ending any process whose workload may have run; a general cleanup of old containers; setup steps (M378); repairing containerd.

## Boundaries set by the user (2026-12-28)

1. Cleanup only with affirmative proof that the container belongs to CCattler and was created but never started.
2. Missing runtime metadata, an unreadable status or the absence of a process observation is no such proof. Unknown means keep and report.
3. Never remove a container that may have started or still has a live process.
4. M360's network ownership and release protections and M358's volume ownership protections stay.
5. Part 1: the cleanup is serialized with the start in flight. If the start does not settle within the five seconds, no container deletion races it; recovery is left to the next agent.

**Reading of boundary 3, to be confirmed by the user before implementation:** the leftover itself has a live process, runc's own `runc init`, which waits for the start of the workload. "Live process" is read as
any process that is, or may be, the workload. `runc init` of a proven never-started container is the one process that is ended. Read without this exception, D2 could not act in either reproduced case.

## Decisions

### D1: The agent's stop does not cancel a start; it limits it
From the creation of the container on, `Start` uses a context that ends 5 s **after** the caller's context has ended. Without a stop there is no new limit.

- **The step ends in time:** `Start` looks at the caller's context after the task is created, and again just before it starts the workload. If it has ended, the same goroutine kills the unstarted task, deletes the
  container and releases the network, each call with a context of its own. Nothing else acts on the instance meanwhile: the agent's final stop begins only after the reconcile cycle has returned.
- **The step does not end in time:** `Start` returns "not settled" and deletes **nothing**. The runtime remembers the ID, and the final stop skips it, with one warning. The mark (D2) stays on disk for the next agent.
- **The workload's start was under way:** the mark is gone already. If it settles, it is a running container and is stopped as such, with its grace period. If not, it may run: it is left alone.
- **Why 5 s:** creating a task took well under a second. The final stop may take 80 s, systemd kills after 90 s, and a node without heartbeats is lost after 30 s.
- *Rejected, wait without a limit:* a frozen containerd would hold the stop until systemd kills the agent, and no container would get its grace period.
- *Rejected, only clean up with a fresh context:* containerd has already lost the shim by then (step 2 above).

### D2: A leftover is removed only on affirmative proof
**The mark.** The instance's network record gets a field "created, not started" with the container's name. It is written, synced, in the record that is written anyway before the container is created, under M360's lock
and after its release has proved that nothing older is left. It is taken back, synced, before the workload is started; if that fails, the workload is not started. So a mark on disk says: this agent created this
container and has never asked for its workload.

All of these must hold, each read successfully, under the exclusive lock of the release:

1. the instance's record is valid, names this network namespace, and carries the mark with exactly the container name of this service and instance;
2. a complete containerd reading shows no other container that uses the namespace, and for this instance either no container or its own without a task;
3. every process in the namespace belongs to the cgroup `/{containerd namespace}/{container name}`, and every process of that cgroup is still runc's own init, not the workload;
4. `runc state` of that name was read, and says either `created` with that process as its PID, or `stopped` with no process left in the cgroup;
5. runc's state is older than 15 s.

Then `runc delete --force {name}`. Everything is read again; only when no process, no cgroup and no runc state are left does the release go on as today.

- **Why a mark of our own and not runc's `created` alone:** runc decides it from a file that is removed only after the workload has begun, so an interruption at that moment could show `created` for a workload that runs.
  Mark and state must agree.
- **`stopped` alone proves nothing**, since a container that ran and ended looks the same. With the mark it is proven that its workload was never asked for.
- **Why not `never_ran`:** it speaks about the address (M360 D16) and is gone at every start after the first. In both reproduced cases it was missing.
- **Why 15 s:** containerd's late cleanup works by ID and ran 5 s after the interruption. On a new container with the same ID it would end the wrong one. 15 s is three times its limit.
- *Rejected, SIGKILL on the process:* tried on cca-iso. The state stays, the next start fails, and the instance loses its ID.
- *Rejected, another container ID for each attempt, as Kubernetes does:* names, logs, volume ownership (M358) and recovery depend on the fixed name. A leftover would also stay for ever.

### D3: Where runc is
The agent runs `runc` from its PATH with the state directory that containerd's runc shim uses by default (`/run/containerd/runc/{namespace}`). If the program or the state is missing, or the answer cannot be
read, the proof fails and the leftover is kept and reported. A machine configured with another runtime or directory loses nothing and gains nothing from D2.

### D4: A process in the container's cgroup means the container is not gone
Today a stop deletes the containerd record of a container without a task and calls it gone. After an interrupted start the process can live on with the volumes mounted. So when containerd reports no task,
the stop also reads the container's cgroup. A process there, or a cgroup that cannot be read: first D2; if D2 has no proof, the stop fails with the reason, the record stays, and an exclusive volume stays claimed (M358).
A cgroup that does not exist has no process.

- A proven leftover never ran, so ending it cuts no write to the volume.
- *Rejected, only for exclusive volumes:* "gone" would mean two things.

## Failure cases

| Case | Result |
|---|---|
| containerd frozen during a stop | given up after 5 s, nothing deleted (D1); the next agent decides (D2) |
| agent killed before the mark is written | nothing was created; as today |
| agent killed between the mark and the workload's start | D2 |
| agent killed after the mark was taken back, before the workload started | no proof: kept and reported, a person has to act. A window of milliseconds, accepted for the sake of the proof |
| agent killed after the workload's start | a running container that the next agent adopts, as today |
| leftover of an earlier version | no mark: kept and reported, as today |
| an older agent after a rollback | does not know the mark and drops it when it writes the record: again no proof |
| `runc` hangs | the release's existing time limit; the start waits, others go on |
| the machine restarts | no process and no runc state is left (`/run` is empty); the mark alone removes nothing and is replaced at the next start |
| a person's process in the namespace, for example a shell opened to debug | proof 3 fails; nothing is ended |
| a process ID used again between reading and removal | runc checks the start time of its process; the agent sends no signal itself |
| containers without a network of their own | no record, so no mark: as today |

**Store:** no key is read or written that is not today. The reason stays in `observed/instance/{id}/status_reason`, written by this node's agent only; no new writer and no larger transaction. The record file is written by this
node's agent, under M360's locks.

## Risks / Trade-offs

- [The agent, as root, ends a process] → mark, runc state, cgroup and process must agree; a test for each one missing; `security-audit`.
- [The new rule of D4 keeps a volume claimed for longer] → only while a process of that container lives; the reason is shown.
- [runc's state format or directory changes] → the proof fails, the leftover is kept; seen by the test on real runc.
- [An instance waits up to 15 s longer after a killed agent] → accepted; today it waits until a person acts.
- [A stop takes up to 5 s longer] → only while a start is under way, and usually well under a second.

## Migration Plan

No step. Containers that run during the upgrade have no mark, which is right: they were started. Rolling back brings back today's behaviour.

## Decisions of the user

- 2026-12-28: both parts, D1 and D2, with the boundaries above. Setup steps are a milestone of their own (M378). The proposal may be committed locally. No implementation and no push.
- **Open:** the reading of boundary 3; D4, which the main session added to keep M358's protection; the go for the implementation.
