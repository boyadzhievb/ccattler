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
3. Never remove a container that may have started or still has a live process (what this means: below).
4. M360's network ownership and release protections and M358's volume ownership protections stay.
5. Part 1: the cleanup is serialized with the start in flight. If the start does not settle within the five seconds, no container deletion races it; recovery is left to the next agent.

**Confirmed by the user, 2026-12-28 (second message), what a live process means here.** runc's own `runc init`, which waits for the start of the workload, is distinguished from the workload:

- **Allowed:** ending the `runc init` of a container only when its valid, durable, agent-written "not started yet" mark proves that the workload has never started.
- **Not allowed:** ending a workload process, or a container whose workload may have started, because of its current runtime state or because no process is seen.
- **Unknown means retain:** a mark that is missing, invalid, unreadable or ambiguous keeps the container, and it is reported. This includes every leftover of a version before the mark.
- **No race between start and cleanup:** the cleanup is serialized against the start transition. The mark is durably withdrawn before the workload can start, and the cleanup never acts on a stale reading of it.
- **M358:** the exclusive volume stays claimed as long as the leftover container exists or has the volume mounted. Ending `runc init` proves no release: the container's removal and the end of the
  mount are verified before another owner is allowed.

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
**The mark** is a file of its own for each instance, `/var/lib/ccattler/starts/{id}.json`: instance, container name, attempt number. Only a start writes it and only a start or the proven cleanup removes it.
It is written and synced before the container is created, after M360's release has proved that nothing older is left. It is withdrawn (file removed, directory synced) before the workload's start is asked for; if that
fails, it is not asked for. So a mark on disk says: this agent created this container and has never asked for its workload.

**The start lock** `/run/ccattler/container-start.lock` makes that statement hold at the moment it is used. A start holds it, shared, from before the mark is written until the start has settled, that is past the
withdrawal and the answer to the workload's start; an unsettled start (D1) holds it until its process ends. The cleanup needs it exclusively, does not wait for it, and **reads the mark only after it has the lock** and keeps
the lock until it has finished. The kernel drops the lock when its process dies. So lock and mark together mean: no process can still ask for this workload. Lock order: start, network, address.
A start that cleans up after itself already holds the lock and is the only one that acts.

**A mark is bound to one container.** Each start draws a random attempt number, writes it into the mark and into the container's annotations, which `runc state` reports. A container of an older agent, or of any other
start under the same ID, does not carry the number of the mark, so an old mark never speaks for it.

The proof is the mark. The readings below may only contradict it; none of them can replace it. All must hold, each read successfully, under the start lock and M360's exclusive network lock:

1. the mark is valid and names exactly the container of this service and instance; the instance's network record is valid and names this network namespace;
2. a complete containerd reading shows no other container that uses the namespace, and for this instance either no container or its own without a task;
3. every process in the namespace belongs to the cgroup `/{containerd namespace}/{container name}`, and every process of that cgroup is still runc's own init;
4. `runc state` of that name was read, carries the attempt number of the mark, and says either `created` with that process as its PID, or `stopped` with no process left in the cgroup;
5. runc's state is older than 15 s.

Then `runc delete --force {name}`. Everything is read again; only when no process, no cgroup and no runc state are left does the release go on as today. The mark is removed last. An interruption in between leaves
the mark, and the next attempt judges again from the start.

- **Why runc's `created` is no proof:** runc decides it from a file that is removed only after the workload has begun, so an interruption at that moment could show `created` for a workload that runs.
- **Why not a field in M360's network record:** releases read and rewrite that record, also from another CCattler process. One that has read it before the withdrawal would write the mark back.
- **Why a lock of its own:** the network lock is held only until the container is created. Holding it over the whole start would keep every release of the machine waiting.
- **`stopped` alone proves nothing**, since a container that ran and ended looks the same. What makes the removal safe there is the mark, not the missing process.
- **Why not `never_ran`:** it speaks about the address (M360 D16) and is gone at every start after the first. In both reproduced cases it was missing.
- **Why 15 s:** containerd's late cleanup works by ID and ran 5 s after the interruption. On a new container with the same ID it would end the wrong one. 15 s is three times its limit.
- *Rejected, SIGKILL on the process:* tried on cca-iso. The state stays, the next start fails, and the instance loses its ID.
- *Rejected, another container ID for each attempt, as Kubernetes does:* names, logs, volume ownership (M358) and recovery depend on the fixed name. A leftover would also stay for ever.

### D3: Where runc is
The agent runs `runc` from its PATH with the state directory that containerd's runc shim uses by default (`/run/containerd/runc/{namespace}`). If the program or the state is missing, or the answer cannot be
read, the proof fails and the leftover is kept and reported. A machine configured with another runtime or directory loses nothing and gains nothing from D2.

### D4: A leftover keeps its exclusive volume until it is gone and the mount has ended
Today a stop deletes the containerd record of a container without a task and calls it gone. After an interrupted start the process can live on with the volumes mounted. So when containerd reports a container without a
task, or a mark exists, a stop succeeds only when all of this is read and true:

1. no process is left in the container's cgroup and runc has no state for it (else D2; without its proof the stop fails with the reason, and the containerd record stays);
2. the container and its snapshot are removed and containerd confirms it;
3. for an exclusive volume: no mount namespace other than the machine's own still has the volume's directory mounted. This is read from the kernel's mount tables, compared by device and directory, not by path.

Until then the attachment record keeps the volume claimed for this instance (M358), so no other instance starts on it and it is not detached. An answer that cannot be read is no "yes". The same instance starts only
after the same check. Only this case reads the mount tables; every other stop is as today.

- **Why look at the mounts when the process is gone:** ending `runc init` ends its mount namespace only if nothing else holds it.
- *Rejected, only the cgroup:* it says that no process of the container is left, not that no mount is.

## Failure cases

| Case | Result |
|---|---|
| containerd frozen during a stop | given up after 5 s, nothing deleted (D1); the next agent decides (D2) |
| agent killed before the mark is written | nothing was created; as today |
| agent killed between the mark and its withdrawal | D2 |
| agent killed after the withdrawal, before the workload started | no proof: kept and reported, a person has to act. A window of milliseconds, accepted for the sake of the proof |
| agent killed after the workload's start | a running container that the next agent adopts, as today |
| leftover of an earlier version | no mark: kept and reported, as today |
| the withdrawal is cut by a power loss | the mark may be back, but no process survives a power loss, and `/run` with runc's state is empty: nothing to remove |
| a cleanup meets a start in another CCattler process | the start lock is held: nothing is read or removed, tried again after the usual pause |
| an older agent ran in between (rollback) while a mark was there | its containers do not carry the mark's attempt number: kept and reported |
| `runc` hangs | the release's existing time limit; the start waits, others go on |
| the machine restarts | no process and no runc state is left (`/run` is empty); the mark alone removes nothing and is replaced at the next start; the volume's mounts are gone with the machine |
| a person's process in the namespace, for example a shell opened to debug | proof 3 fails; nothing is ended |
| a process ID used again between reading and removal | runc checks the start time of its process; the agent sends no signal itself |
| containers without a network of their own | no network record, so proof 1 fails: kept, as today |

**Store:** no key is read or written that is not today. The reason stays in `observed/instance/{id}/status_reason`, written by this node's agent only; no new writer and no larger transaction. The mark's file is written only by a
start and removed only by a start or a proven cleanup, both under the start lock.

## Risks / Trade-offs

- [The agent, as root, ends a process] → mark, runc state, cgroup and process must agree; a test for each one missing; `security-audit`.
- [D4 keeps a volume claimed for longer] → only while the leftover exists or its mount does; the reason is shown.
- [runc's state format or directory changes] → the proof fails, the leftover is kept; seen by the test on real runc.
- [An instance waits up to 15 s longer after a killed agent] → accepted; today it waits until a person acts.
- [A stop takes longer] → only while a start of the same instance is under way, and usually well under a second. Two limits: the step in flight has 5 s after the agent is asked to stop; a stop then waits up to 10 s for the
  instance's lock, that is for the start and its cleanup, and ends that wait at once when the start is given up. At the end of the wait nothing is removed. An agent's stop stays within 85 s in total, below systemd's 90 s.

## Migration Plan

No step. Containers that run during the upgrade have no mark, which is right: they were started. Rolling back brings back today's behaviour; the older version ignores marks.

## Decisions of the user

- 2026-12-28: both parts, D1 and D2, with the boundaries above. Setup steps are a milestone of their own (M378). The proposal may be committed locally. No implementation and no push.
- 2026-12-28, second message: the meaning of a live process and the safeguards listed under "Boundaries" are **confirmed**, among them that the volume stays claimed until the container is removed and the mount has ended
  (D4). "This approves the proposal boundary only—not implementation."
- Following from it, main session: the mark is a file of its own, the start lock is new, and D4 verifies the mounts.
- 2026-12-28, third message: **the implementation of both parts is approved**, test-first: failing tests shown on the current code, then the fix, then a hand-back for the main session's own check before
  `code-reviewer` and the security review. The boundaries above stay as they are. Local work only: no commit and no push until the user has reviewed the implementation and explicitly approved them. M378 stays separate.
- 2026-12-28, fourth message: **the remaining gap is accepted** as a fail-closed outcome: an agent killed after the mark's withdrawal and before the workload runs (measured 17 to 97 ms, not "milliseconds" as the table says; 2 of 30
  kills on cca-iso) leaves a container that is kept, reported and freed by a person. The proof requirement is not weakened to close it, and the limitation stays explicit in the milestone report and the recovery guide.
  Both reviews are approved. Open for them: what the 10 s limit of a stop's wait for the instance lock covers, and whether it changes the 5 s of boundary 5. No further implementation change, no commit and no push.
- 2026-12-28, fifth message, after review round 1: **R1 to R5 are fixed as recommended** (tasks.md, section 3), then the second and last review round, without Codex; no commit and no push. R1 decides the conflict with M358:
  a start never stops the instance's own created or paused container without proof, also with an exclusive volume; it is kept, reported and freed by a person, a paused one too. Requested stops and the agent's own stop are as
  before. R4: the 10 s wait for the instance lock is accepted, named in proposal and design, and ends at once when the start is given up.
- 2026-12-28, sixth message, after review round 2: the five small items (L1, T1, T2, X1, X2 in tasks.md) are fixed and checked by the main session without another review, then **one local commit, no push**. Named exception of R1:
  the nerdctl runtime has no start marks and cannot tell a container that waits for its start from other uses of "created"; there a start still removes a created container, as before M374. A paused one is kept.
