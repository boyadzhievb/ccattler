# Design

## Context

Flows: 41 (exclusive volume ownership on one node) is changed by this; 34 (rollout), 40 (volume gate) and 43 (incarnation) are
touched. The agent has one reconcile loop per node. It starts missing instances first and removes the undesired ones afterwards
(`executeReconciliationCycle`). A restart under the same ID already stops in one cycle and starts in a later one. A new ID does not.

Checked on 2026-12-25 by reading the code; nothing here was run:

- `ContainerdRuntime.Stop` ignores every error, waits at most 10 s after the kill and returns success. `Status` answers "not
  found" for *any* error of the container lookup, so an unreachable containerd can look like a removed container.
- Without `termination_grace_period` a stop sends SIGKILL at once. With it, it always sends SIGTERM and ignores the image's stop
  signal. The PostgreSQL image asks for SIGINT; on SIGTERM PostgreSQL waits for its clients to leave.
- Stopping the agent stops all containers with SIGKILL (`StopAll`), so the testbed's node-failure test kills the databases.
- Setup (`init`) containers mount no volumes.

## Goals / Non-Goals

**Goals:** the invariant on every path; no weaker availability where no exclusive volume is involved; every wait visible.

**Non-Goals:** to choose names after a loss (M356); to keep a single-instance database available during its own replacement.

## Decisions

**D1. The runtime's mounts decide, not records.** Before a start, the agent asks the runtime which containers have the volume's host
path mounted. Any container other than an exited one counts, also paused or half-created ones and those of an earlier version, of
another service, or whose store facts are gone. The volume record stays the lock between nodes; it cannot be the lock between
containers, because it is written before the old one has stopped. A failed query means "in use".
*Rejected:* deciding by declarations (they can change after the start) or by the recorded instance (bookkeeping only).

**D2. Wait at the start, no global stop-first.** The cycle's order stays. An instance whose exclusive volume is in use does its
preparation (image, volume checks), then waits with a reason. The old container is removed in the same cycle if it is undesired, and
the next cycle starts the new one. The record is claimed only once the volume is free.

| Situation | Order | Availability | If it goes wrong |
|---|---|---|---|
| No exclusive volume, or shared storage | new first, as today | unchanged | unchanged |
| Restart or replacement, volume on this node | image, stop, confirm, start | interrupted for the shutdown and the start | stop unconfirmed: the new one waits |
| Rollout | in place, one at a time (D4) | the same | the image fails: today's rollback, also in place |
| Machine unreachable | no start elsewhere | interrupted until it returns or the loss is confirmed | never forced |

*Rejected:* stop first for everything. It would add an outage to every service to protect the few with an exclusive volume.

**D3. A stop is finished when the runtime says so.** After the kill, the runtime deletes the task and the container and looks again. Only
"not found" is success; every other error, and a container still there after the wait, is a failed stop. It keeps its tracking, its
volume record stays `detaching`, and the next cycle tries again. The reason is shown on the waiting instance.
There is no time after which the new one starts anyway: an unavailable database can be repaired, a corrupted one perhaps not.

**D4. Rollouts replace in place when the service mounts an exclusive volume.** Its extra instance would wait for the volume while the rollout
waits for the extra instance: a deadlock until the progress deadline. Such a service is therefore treated like a stateful one: no
extra instance, one at a time. The volume's access mode decides, not the `stateful` keyword. `max_unavailable 0` cannot be met with
one instance; the rollout stays put and says so. A rollback runs the old program on files the new one may have changed. That is true
today for stateful services and is not solved here.

**D5. Graceful shutdown.** For a container with an exclusive volume: the image's stop signal (SIGTERM if it names none), then
`termination_grace_period`, 30 s if not set, then SIGKILL. The same when the agent stops, in parallel for all containers, inside
systemd's default stop limit of 90 s (our unit file sets none); a longer configured period is cut there and logged.
Other services keep today's immediate kill: one loop does all stops, so a default wait would delay every start on a node.

**D6. Consequence of the strict meaning (needs the user's confirmation).** A second instance or service on the same exclusive volume waits, with a
reason naming the container that has it. For a stateful service with several instances, only one runs.

- *Recommended:* accept this. For databases, today's behaviour is the damage this change prevents. File two milestones: mount each
  ordinal's own volume, and let a user declare that a local volume may be shared.
- *Alternative:* add that declaration in this change, so shared local content keeps working. Larger, and it adds DSL syntax.

**D7. Upgrade.** The new agent stops no container because of this change. Where two already run on one exclusive volume, both keep running, a
warning names them, and the invariant holds from the first stop of one of them. *Alternative:* stop all but one, which makes the
agent choose which database to end.

**D8. Between machines.** An exclusive volume of an unreachable machine is no longer moved automatically: the machine may still be running
the container, and only its power state could tell. It moves after the loss is confirmed (M356). `local` volumes never move. NFS
volumes are shared, so this change does not protect two databases on one NFS volume; keeping one instance per ordinal does (M356).

## Failure cases

| Case | What the system does |
|---|---|
| containerd does not answer | the stop fails, nothing starts, retried |
| the process survives SIGKILL (stuck on a disk) | the stop fails, the reason is shown, the new one waits; no force |
| the agent crashes between stop and start | the next agent reads the mounts and goes on |
| the agent was killed, its containers still run | the same; they are listed again |
| the machine returns after a long absence | its agent removes what is not placed there; the new instance waits for that |
| the machine returns after its loss was confirmed | its container may still run until its agent acts: the confirmation states that the machine is off |
| the exclusive volume becomes shared, or the reverse | the storage provider decides at each start |

## Store keys

No new key. `observed/instance/{id}/status_reason` (agent, guarded by placement and incarnation) carries the wait.
`observed/volume/{name}/*` keeps its writers: the agent of its node with a compare over the whole record, and the storage controller,
which now writes `migrating` only after a confirmed loss. Claim and release keep their transaction size.

## Risks / Trade-offs

- **Longer interruption.** Up to the grace period plus a start, in which M357's hanging connections occur. → Both durations are measured on
  cca-iso and written in the release notes.
- **A graceful stop blocks the node's loop** for up to 30 s per container. → Only for containers with an exclusive volume; measured. If it delays
  other services, stop and ask the user.
- **Order with M356.** Until M356, a network-backed exclusive volume of a lost machine stays there. → No production backend has one.
- **The specs of M326 and a test required the overlap.** → Those tests are rewritten because the requirement changed; each is listed in tasks.md.
