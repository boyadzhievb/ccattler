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
volume record keeps the node and the instance as holder (`detaching`), and the next cycle tries again. The reason is shown on the waiting instance.
There is no time after which the new one starts anyway: an unavailable database can be repaired, a corrupted one perhaps not.

**D4. Rollouts replace in place when the service mounts an exclusive volume.** Its extra instance would wait for the volume while the rollout
waits for the extra instance: a deadlock until the progress deadline. Such a service is therefore treated like a stateful one: no
extra instance, one at a time. The volume's access mode decides, not the `stateful` keyword. `max_unavailable 0` cannot be met with
one instance; the rollout stays put and says so. A rollback runs the old program on files the new one may have changed. That is true
today for stateful services and is not solved here.

**D5. Graceful shutdown, then confirmation (approved).** For a container with an exclusive volume: the image's stop signal (SIGTERM if it names none), then
`termination_grace_period`, 30 s if not set, then SIGKILL. The same when the agent stops, in parallel for all containers, inside
systemd's default stop limit of 90 s (our unit file sets none); a longer configured period is cut there and logged.
**Mandatory (user):** the replacement starts only after the old container is confirmed stopped (D3). A stop call that returns success is not enough:
the agent looks at the runtime again. If the end cannot be confirmed, the claim stays with the old instance and the blocked replacement is reported.
Other services keep today's immediate kill: one loop does all stops, so a default wait would delay every start on a node.

**D6. A second instance waits (approved).** A second instance or service on the same exclusive volume waits for ownership, with a reason naming the
container that has it. It is never started silently. **This is an intentional compatibility change, not a scheduling delay:** multi-instance stateful
services that share a local directory, and WordPress with two instances on local storage, no longer have all replicas running. It is announced
in the release notes. One volume per instance and explicitly shared storage are separate design work.

**D7. Existing overlap is a migration exception (approved).** The new agent does not choose which of two running containers to stop. Both keep running and the
conflict is reported. This is a transition, not an exception to the invariant:

- no further container gets the volume, also not one of the two after it has ended;
- while the conflict exists, nothing reports the volume as exclusively owned;
- the conflict is a stored fact, not a log line. It is shown by `cca get volumes` and on both instances, survives agent restarts, and is deleted only
  when the runtime confirms that at most one container is left. The end is logged with its cause;
- the resolution is explicit: the administrator scales down, removes the volume from one service and restarts its instance, or restarts the instance that shall give it up.
  If one of the two ends by itself, it waits, and that is shown.

**Limit found on 2026-12-25:** the documented upgrade stops the agent service, and the *old* agent then ends all containers of the node. After that upgrade
nothing overlaps any more. Both keep running only where the containers outlive the agent (a crash or a kill). In both cases the new agent reads the runtime before it
starts anything, may start the instance the volume record names as owner, and keeps the others blocked. **If the record names no owner, it starts none of several
candidates** (user's correction, 2026-12-25: a deterministic choice such as the lowest ID proves no ownership): the conflict stays until an administrator resolves it. The old program cannot be changed, so the server, which is upgraded first, names
volumes wanted by several instances before the agents are upgraded.

**D8. Between machines (approved).** Unreachable does not mean stopped: the machine may still run the container and write to its disk. An exclusive volume therefore
stays claimed by it until the loss is confirmed (M356). The rule does not depend on the storage provider. What differs is the effect:

| Storage | Effect today | Rule |
|---|---|---|
| `local` | the data is on the lost machine, so no other machine can use it | the claim stays |
| network, exclusive | another machine could mount it while the old one writes | the claim stays until the loss is confirmed |
| network, shared (NFS) | several may mount it by design; two databases on it are still unsafe | not exclusive; one instance per ordinal is M356's rule |

**D9. Who decides what (user).** M356 may decide that an instance needs a replacement. This change decides whether that replacement may start. Neither the recovery of a
name nor the confirmation of a loss passes the check in D1.

**D10. Three kinds of state.** *Exclusive:* one running container. *Shared:* only where the storage backend states that it supports concurrent use; no statement means
exclusive. *Conflict:* a state found, never created, by this version (D7).

## Decisions of the user

2026-12-25: D5 to D8 approved with the conditions above; D9 and D10 required by the user. Approved for the proposal text only.

2026-12-25, later: **implementation approved**, M358 first, then M356's naming part, without M356's scale-down. Local commits only; no push, no Deploy Testbed run. Stop and
report if the ownership model cannot keep existing storage semantics safely. Upgrade behaviour accepted with the correction in D7.

**Reading of "names no owner" (main session, to be confirmed at the review):** a record `attached` or `detaching` without an instance has an unknown owner, so several candidates
are blocked; a single candidate may start. A record `available` was written after the last user's container was gone: it states that nobody owns the volume, and one of the
candidates may claim it, as D6 needs when a waiting instance follows one that has ended. A stored conflict blocks new claims in every state.

**Decisions during apply (main session, 2026-12-25, applying the user's correction in D7; to be confirmed at the review):**
- *Hand-over with several remaining containers.* The requirement of M326, copied into this change, chose the lowest instance ID. That is the arbitrary choice the user ruled out, so
  the record is handed over only when exactly one other container uses the volume. With more, nobody is named, the provider stays attached, the release is not finished, and the
  conflict is stored with an unknown owner: it ends only when at most one container uses the volume and at most one instance wants it. An unknown owner is never dropped from a stored conflict.
- *A container without a process.* D1 counted a half-created container as using the volume. One for which containerd confirms that there is no process (after a machine reboot) does
  not: otherwise old containers could block every candidate for good. Created, paused, unknown and unreadable states still count.

- *No release under a running container.* Two cases of M326 released or detached a volume that another container still had mounted (its service no longer declares the volume, or a
  refused hand-over is undone). Another machine could then claim a network volume. The invariant decides: every provider detach and every `available` needs a fresh runtime
  report without a user; an unreadable report keeps the claim. The scenario "The other instance stops qualifying before the commit" and its two tests change accordingly.

2026-12-25, after review round 1: **the four readings and decisions above are confirmed by the user, the five fixes approved**, then the second and last review round and the patterns
review. Local commits only; no push, no Deploy Testbed run; stop before M356; M359 stays a proposal. With these precisions:
- *`available`* is claimed by exactly one instance, atomically.
- *A container without a process:* a live process and a mount are two questions. **Who may start** asks for a live process: a container without one does not block a candidate.
  **Whether a volume may be released or detached** asks for the mount: any container the runtime still has with the volume's path, also one without a process, keeps the claim until a fresh
  runtime report no longer shows it. This changes the third decision above: `mayBeInUse` ignored containers without a process.
- *Stop signal (C/S fixes):* a graceful attempt that fails, for whatever cause, is followed by the forced kill in the same attempt. A signal that is not valid is replaced by SIGTERM with the normal
  grace period. This replaces the earlier rule that an attempt whose signal could not be sent never kills.
- *Heartbeats* continue until the shutdown has ended. *A container of an earlier nerdctl agent* is recognised by its instance label and the name this runtime gives it, both; anything else is never
  adopted, stopped or removed. *A negative grace period* is rejected when the configuration is compiled; one already stored never reaches the runtime.
- Required regressions: a waiting instance gets no traffic; an invalid stop signal still ends in the kill; a shutdown over 30 s causes no machine-loss replacement; an orphaned nerdctl container
  is recovered; negative periods are rejected; a container without a process but with the mount prevents the release; several unowned containers name no owner.

2026-12-25, after review round 2: **the five findings, the three must-fix pattern items and the volume-record snapshot approved**, with one extra correctness and security review limited to these changes and no third full
round. Local commits only; no push, no Deploy Testbed run; stop before M356; M360 is investigated before M356. The user's conditions:
- *Recovery (nerdctl):* metadata an image controls never leads to stopping or deleting an unrelated container; the complete identity is validated, not a prefix. Only a container that is demonstrably this agent's is
  recovered; two CCattler processes never adopt or delete each other's. Recovery needs nerdctl 2.4.0. Unreadable metadata is an explicit unknown state: it blocks the affected volume, not unrelated work.
- *Waiting for the old container's removal* is `pending`, with both runtimes. *Grace periods* are validated and bounded before any conversion or runtime call.
- *The volume records are read once at the agent's stop*, and that snapshot decides no ownership.

How (main session, same day; checked with nerdctl 1.7.7, 2.1.6 and 2.4.5 on a cca-iso VM):
- *Owner ID.* A random ID per node, created once in the fact store (`observed/node/{node}/container_owner`), is a label of every nerdctl container. Another cluster, another node and every `cca run-container` have another
  one. A lock file held for the life of the process keeps a second process with the same owner ID from running. A container without the label (an earlier version's) is left alone; its mount keeps the claim.
- *Acting on the container ID.* The runtime stops, removes, inspects and enters only a container ID it got from its own `nerdctl run` or from a verified recovery, never a name.
- *Mounts come from the container's specification* (`inspect --mode native`), which no label influences, and containers are listed by ID: one without a name was missing from the name list, and so was its mount.
- *An unreadable container* counts as mounting every path for claim and release, and is never written into a stored conflict as a user.
- *Bound of the grace period:* 24 h. The compiler refuses more; a stored longer one is cut to it, with one warning.

2026-12-25, after the limited extra review: **findings R3-1 to R3-4 and the unused constant approved**, then one reviewer for these changes only, then stop. M358 stays open until the ownership invariant is shown on
both runtimes. The containerd owner check becomes its own milestone (M362), M361 stays separate. The user's conditions:
- *A container's name never establishes that it owns an instance's volume*, on both runtimes; only authoritative evidence does.
- *nerdctl 2.4.0 is required for the whole nerdctl runtime*, checked when the runtime is selected, with a clear message. This replaces "recovery needs nerdctl 2.4.0" above.
- *A failed look-up waits*; it never triggers a removal or a replacement. Recovery stays as it is where ownership and state are established.
- *One stable lock directory per user*, with its own permissions, without collisions between users.

How (main session, same day):
- *Evidence.* The mount report names an instance only for a container the runtime has established as its main container. nerdctl: the full container ID from its own start or a verified recovery. containerd: instance label, service label
  and the containerd ID that belongs to both; that ID is unique in the namespace, so no second container can carry it. Every other container is a foreign user, also with a copied label or an equal name.
- *Users of a volume are counted per container*, never merged by name; a foreign one is written as `container/NAME`, a form no instance ID can have.
- *Unreadable own container:* the list reports its instance with an unknown state, so nothing is started, set up, removed or recorded for it. A look-up that fails inside a start leaves the instance `pending`, without a removal owed.
- *Lock directory:* `/run/ccattler` for root, else `.ccattler/locks` in the home directory of the password database, not of the environment; it must belong to the user and be closed to others.

2026-12-25, after the review of 12eb28b8: **findings R4-1 to R4-3 and the version message approved**, then one reviewer for these changes only, then stop. M358 stays open until the check across namespaces passes on cca-iso for
both runtimes. M362 and the heartbeat bug (M363) stay separate. The user's conditions:
- *The whole containerd of the machine is looked at, on both runtimes, not only the namespaces CCattler uses.* A running container that mounts the volume keeps every other instance from starting, whatever its namespace, name, labels or
  runtime. When the view is not known to be complete, the volume stays closed. Containers outside this containerd are not covered, and nothing claims that they are.
- *Any failed query waits*: no stop, removal or replacement; it goes on once the state is established.
- *The real exit reason comes back*; a container that cannot be read for a moment is never taken for an exited one.
- *The version message warns* that existing containers must be removed or dealt with before a switch from nerdctl to containerd.

How (main session, same day):
- The mount report lists the namespaces of the containerd first, then the containers of each. Own containers are established only as before, in the runtime's own namespace; all others are foreign, written `container/NAMESPACE/NAME`.
- A failed list of namespaces or of one namespace's containers fails the report, so every exclusive volume waits; one unreadable container is reported as such, with the same effect. Work without exclusive volumes does not ask.
- Only reading crosses namespaces. List, Status, Stop and recovery stay in the own namespace: the agent never acts on a container of another one.
- *Same directory, other path* (found by the main session, seen on cca-iso: a container that mounted the volume through a symlink was no user, two ran). Two paths overlap when their text does, or when one directory is the
  other or lies in it by device and inode: that covers a symlink and a second bind mount on the host. A directory that does not answer in time counts as unreadable, so the volume stays closed; one that no longer exists is compared by text.
- A mount of a parent directory counts as before (D1), so a container of any namespace that mounts `/` or `/var/lib`, also read-only, keeps an exclusive volume below it closed; the reason names it.

2026-12-25, after the review of d6642dd0: **findings R5-1 to R5-4 approved**; the reviewer's four reproductions stay as regression tests, and the same reviewer confirms only these four. M358 stays open until the four regressions pass and
R5-1 is verified against containerd 2.3 or newer, in a temporary installation beside the cluster's 2.2.2, which is not touched. The user's conditions:
- *An empty or unavailable status is unknown*, never evidence of an exit. A healthy instance keeps its traffic and is not restarted after an agent restart.
- *Container IDs are compared exactly*, never by their beginning.
- *An exited container does not block a start for ever because its mount path does not answer*; before the volume is released, its mount is still accounted for.
- *An unknown observation keeps the last recorded serving state*; it never moves a serving instance to `starting`.
- The limit for a second mount of only a directory inside the volume stays documented and is not claimed to be solved. The time of a nerdctl report over many containers is recorded and must not get worse.

2026-12-25, after the review of 9266a077: **R6-1 and the slow nerdctl scan approved, both in M358**. The user's conditions, and how they are met (main session):
- *A failed look-up is no stop attempt and no proof that the container is gone.* An attempt is recorded only when the container was found and the stop command ran. A look-up that fails later keeps the progress made: the first
  attempt sets the deadline (its start plus the grace period), and a retry gets the time left until then, 0 once it has passed. This replaces "a retry kills at once"; the forced kill in the same attempt after a failed graceful one stays.
- *One nerdctl call reads all containers of a namespace.* IDs come from the list and answers are matched by exact ID. A failed or incomplete call lists the namespace again, drops what is gone and asks once more; then the
  containers left are read one by one, as before. A container without an answer stays unreadable, never missing.
- *Adaptive interval.* After a scan that took at least 0.5 s the next one waits 4 times its duration, at most 60 s, also after a failed scan. Until then nothing is decided from an old reading: instances go on waiting with their reason, a release
  stays pending. A confirmed removal by the agent of a container with an exclusive volume, and its own start of one, allow the next scan at once, so a replacement is not slowed down. A grace period is never decided by the interval.
- *Measured beforehand* (200 containers, temporary containerd 2.4.2, 2 CPUs): one call 2.7 s, in chunks 1.9 to 3.1 s; one supervisor that does not answer adds 2 s; one missing ID fails the whole call without output.
- M358 is not closed by these two alone: the nested-directory limit and the evidence gaps (volume release, the short unknown-state window) stay in its final report.

2026-12-25: **implementation closed with five accepted limits** ([implementation-report.md](implementation-report.md)); the milestone waits for the Deploy Testbed run. The user's
qualification: the grace period holds while a graceful stop is in progress. When the stop command itself fails, forced termination is permitted and the period is not started again:
an intentional limitation, not a guarantee of 30 s under every runtime failure.

2026-12-25: **the two testbed checks of task 1.5** (user): the overlap check observes the runtime, not CCattler's records, during rollout, rollback and replacement; the shutdown check uses a
signal of the database itself; both fail the run and run the final implementation. The scenario "Measured on a real container runtime" is worded accordingly: a fresh testbed has no random-ID Redis to migrate.

## Failure cases

| Case | What the system does |
|---|---|
| containerd does not answer | the stop fails, nothing starts, retried |
| the process survives SIGKILL (stuck on a disk) | the stop fails, the reason is shown, the new one waits; no force |
| the agent crashes between stop and start | the next agent reads the mounts and goes on |
| the agent was killed, its containers still run | the same; they are listed again |
| the machine returns after a long absence | its agent removes what is not placed there; the new instance waits for that |
| a machine confirmed as lost was in fact running | the one case the software cannot exclude: its container runs until its agent acts. The confirmation asks the administrator to make sure the machine is off (M356) |
| the exclusive volume becomes shared, or the reverse | the storage provider decides at each start |

## Store keys

New: `observed/node/{node}/volume_conflict/{volume}`, written and deleted only by that node's agent; the value names the containers. An unreadable runtime
leaves it as it is. `observed/node/{node}/container_owner`, created once by that node's agent when it uses nerdctl. `observed/instance/{id}/status_reason` (agent, guarded by placement and incarnation) carries the wait.
`observed/volume/{name}/*` keeps its writers: the agent of its node with a compare over the whole record, and the storage controller,
which now writes `migrating` only after a confirmed loss. Claim and release keep their transaction size.

## Risks / Trade-offs

- **Longer interruption.** Up to the grace period plus a start, in which M357's hanging connections occur. → Both durations are measured on
  cca-iso and written in the release notes.
- **A graceful stop blocks the node's loop** for up to 30 s per container. → Only for containers with an exclusive volume; measured. If it delays
  other services, stop and ask the user.
- **Order with M356.** Until M356, an exclusive volume of a lost machine stays claimed with no way to confirm the loss. → Both ship before the closing run.
- **The specs of M326 and a test required the overlap.** → Those tests are rewritten because the requirement changed; each is listed in tasks.md.
