# Design

## Context

Flows: 41 (stop confirmed, start waits; M358) and 43 (re-created ID gets a new container) are used; a new flow "A container's network is released" is
added to design/runtime-invariant-flows.md with the first task. Graphs: NETWORK_GRAPH.md "Container bridge cca0", INSTANCE_LIFECYCLE_GRAPH.md.

Read in the code (585e3596):

- `ContainerdRuntime.Start` creates the namespace file, the container, the network, the task, in this order. `containerCNIStates` is filled last, in memory.
- `cleanupCNIState` returns when that map has no entry. `teardownCNINetwork` returns when this process has not started a container yet, and ignores errors.
- An agent has one reconcile loop; `Start` and `Stop` are called from it one at a time. `cca run-container` is a second CCattler process on the same containerd.

What exists on the machine for ID `X`, all derived from the ID:

| Resource | Where | Survives an agent crash | Survives a power loss |
|---|---|---|---|
| Namespace | `/run/netns/cca-X`, a mount | yes | no |
| Interface pair | `cca0` and the namespace | yes | no |
| NAT rules | iptables, comment names network and `X` | yes | no |
| Address reservation | `/var/lib/cni/networks/cca-net/{IP}`, first line `X` | yes | **yes** |
| The library's stored attachment | `/var/lib/cni/results/cca-net-X-eth0`, with network, `X`, namespace path, address | yes | yes, if it had reached the disk |

On the three machines of cca-iso the first two, the reservation and the stored attachment agree for all 49 IDs, leftovers included; cca-iso-ctrl has one NAT rule more, of `34358a9fd5`, whose namespace was removed by hand in the investigation (counted 2026-12-25).

## Goals / Non-Goals

**Goals:** same ID after every crash; no leak; nothing removed without both proofs. **Non-goals:** see proposal.md, "Out of scope".

## Decisions

All are proposals until the user approves them.

### D1. A durable record before the resources
`/var/lib/ccattler/network/X.json`: ID, network name, namespace path, time. Written and synced before the namespace is created, removed last, after nothing is left.
It closes the gaps the library's file has: that one is written only after the setup succeeded, so an agent killed before leaves a namespace nobody can attribute.
- *Containerd labels instead:* the container is gone when the network has to be released. *A fact in etcd:* the machine must be able to do this without the store, and it is a fact about one machine.

### D2. The names stay derived from the instance ID
- *A new random network ID per start (Kubernetes):* a leftover could then never block a start. Rejected for now: every resource would need a stored mapping to its instance, the leak would
  need the same sweep and the same proofs, and a leftover that cannot be released would be hidden behind a working start. The user asked for repeated container IDs to work.
  It stays the way out if waiting starts turn out to be common.

### D3. Proof of ownership
One of: the record of D1; or the library's stored attachment with network `cca-net`, container `X` **and** namespace path `/run/netns/cca-X` (or `/var/run/...`, the same directory). A reservation belongs to `X`
only by its content, in the directory of a network that such a record names. Damaged or empty files prove nothing. The prefix `cca-` alone is no proof.

### D4. Proof of absence
Both are needed, each complete or it counts as unknown:
1. **containerd**: the machine-wide reading of M358 (`ContainerMounts`: every namespace, a failed list is an error, an unreadable container is reported), extended by each container's network namespace path. No container is `X`, none uses the path.
2. **The kernel**: no process whose `/proc/{pid}/ns/net` is the same namespace. This also covers runtimes that containerd does not know. A process that cannot be read, other than one that has ended, makes it unknown. Without a namespace there is nothing to ask.

An exited container still exists: its removal is confirmed first (M358), then its network is released.

### D5. Order of a release, and when it is done
1. Proofs of D3 and D4 under the lock of D7. 2. The plugins' delete **while the namespace still exists**, because only then the NAT rules go too. 3. Unmount and remove the namespace file. 4. Read again: no
reservation with `X`, no namespace file. 5. Remove the record. The plugins' answer is logged and decides nothing (proposal.md, the four answers).
- *CNI `GC`:* removes all that is not on the list it is given; one incomplete list would take live containers' addresses. Not used.

### D6. Where it is called
- **Confirmed stop:** releases at once. A failure is not a failed stop: the container is gone and its volume is free. The leftover stays recorded and D8 tries again.
- **Start:** if anything exists for `X`, releases first. Not possible or not proven: a `StartError` with a new value of M358's `PreviousContainerProblem` ("network not released"), which the agent already turns into a waiting `pending` instance with its reason. Nothing is
  written as `failed`, so no controller replaces it.
- **Failed start:** releases what it created; the record stays if that fails.

### D7. Starts and releases do not overlap
A lock file `/run/ccattler/container-network.lock`: a start holds it shared from the record until the container exists, a release holds it exclusively for one ID. The kernel drops it when a process dies. So a namespace without a container is never judged while
another CCattler process is between the two steps. Several starts do not block each other; a start waits at most for one release (limited by the runtime's call limit).
An old version's process does not take the lock: D8's second reading covers it.

### D8. The sweep
After the agent's start, in the reconcile loop: first complete reading, a second at least 60 s later; what both show as recorded and absent is released, at most 5 per cycle, each checked again under the lock (the ID's container, the processes, an unchanged record).
It ends when nothing releasable is left, and starts again only for releases that failed, with a pause that grows to 5 minutes. An incomplete reading releases nothing and is repeated. What stays for lack of proof is logged once with its number and paths.
The two readings are an additional guard, for a container that containerd finishes creating after its agent died and for old versions; they are not the proof.

### D9. No other limits
Two agents on one machine (M362) see each other's containers in the reading, so neither takes the other's network. Who owns the *containers* stays M362's question.

## Failure cases

| Case | What the system does |
|---|---|
| containerd does not answer, or not completely | nothing released; starts under IDs with leftovers wait, others start; tried again each cycle |
| No record, or a damaged one | the resource stays, is reported; a start under that ID waits and names the path |
| Agent killed between record and namespace | only a record: nothing to release, the record goes |
| Agent killed between namespace and container, or during the network setup | proven by the record; released by the next start or the sweep |
| Agent killed during a release | what is left is still recorded; every step can be repeated |
| Power loss | the containers still exist without a process; they are removed first, then their addresses; then the same ID starts |
| Power loss before the reservation reached the disk | an empty file: no ID, blocks no start, one address stays reserved and is reported |
| The plugin is missing or fails for good | the start waits with the plugin's error; it could not start without the plugin either |
| The disk is full, the record cannot be written | the start fails as other local file errors do today, before anything is created |
| A process of the old container is stuck in the namespace | the removal is not confirmed or the namespace is not free: waits, reason shown |
| The node has a new subnet | the reservation is released by ID, whatever its range |
| Rollback to the old version | records are ignored; after the next upgrade a record without resources is removed, one with a container is kept |

## Store keys

No new key. `observed/instance/{id}/status_reason`: written by the instance's agent, guarded by placement and incarnation as in M358; no other writer while the instance is `pending` there. The sweep writes no facts, so the output per cycle does not grow.

## Risks / Trade-offs

- **A start can wait where it failed before.** An ID with unprovable leftovers waits until an administrator removes them. → Only possible for a namespace of an earlier version whose attachment file is missing; the reason names
  the path; the troubleshooting page gets the entry. It was replaced under a new ID before, which M356 forbids for stateful instances anyway.
- **NAT rules whose namespace was removed by someone else** stay until the next reboot; their number is reported with the leftovers. → The agent itself always deletes in the right order.
- **The reading costs time** on machines with many containers (M358: containerd is fast, the slow scan was nerdctl). → The start's reading only when leftovers exist; the sweep reads twice. Measured with 200 containers.
- **`iptables` reads** for the report only, not for a decision.

## To decide (user)

1. **D2:** names from the instance ID with a waiting start (recommended), or a new network ID per start.
2. **D3:** a namespace `cca-X` of an earlier version without any record: wait and report (recommended, follows the constraint), or accept a confirmation by the administrator through a command.
3. **D8:** 60 s between the readings and 5 releases per cycle.
