# Design

## Context

Flows: 43 (incarnation) and 44 (first apply). Checked on 2026-12-25 by reading the code:

- After 30 s without a heartbeat, the node-failure controller marks the instances of a node with `node_failure`. The failure controller then calls
  `stopAndReplace`, which always makes a random ID.
- The instance controller can already re-create an ordinal: `createNextStatefulInstance` clears `controller_stopped` and `node_failure`, removes the facts of
  the earlier run and raises the incarnation. A `failed` instance counts as present, so it creates nothing beside it.
- A re-created ID keeps its placement, and the scheduler places only instances without one. Re-creating `db-0` while its node is unreachable would
  therefore mark it failed again, in a loop.
- When a node returns, its `node_failure` markers are deleted. An instance that was not replaced is then started or adopted by its agent.
- No command states that a node is lost.

## Goals / Non-Goals

**Goals:** a stateful ID means one place and at most one running container; scale-down removes what is meant.

**Non-Goals:** automatic failover of stateful services; one container per volume (M358).

## Decisions

**D1. The failure controller stops, the instance controller creates.** For a stateful instance that failed for good, the failure controller only sets
`controller_stopped`. The instance controller then creates the ordinal as it does after `cca restart`. So one place creates ordinals.
*Rejected:* letting `stopAndReplace` write the same ID itself: a second writer with a second copy of the incarnation rules.

**D2. Same node after a failure.** The placement stays, so the old container's agent is the one that starts the new one, and M339's order holds.
A fault of that machine alone does not move the instance; the reason and the back-off make it visible, and the administrator decides.

**D3. Unreachable is not permanent (approved).** For stateful services the failure controller ignores `node_failure` until the loss is confirmed. An unreachable machine may
still run `db-0` and write; no timer can tell. Accepted cost: a stateful service waits for the administrator even when its data is not local, where today it
moves after 30 s, possibly running twice.

**D4. The confirmation is a deliberate transition, not a bypass (approved).** `cca confirm-node-lost` first shows the instances and volumes concerned, then asks for the
node's name. It writes one fact with who and when, and an audit entry. It starts nothing and releases no volume by itself:

1. confirmed: the placements of the node's stateful instances are deleted, and their ordinals are re-created as pending;
2. volumes: the storage controller moves a claim only under M358's conditions, in a write that fails if the node has reported again;
3. start: the target node's agent applies M358's ownership check like for any start.

The scheduler gives the node no new instance while the fact exists. It is deleted when the node reports again and its agent has removed the containers that are not
placed there. The software cannot verify the statement: if the machine in fact still runs, two containers run until its agent acts.

**D5. Scale-down order (approved).** Random IDs first, in ID order; then the highest ordinal; never the only remaining instance unless the wanted count is 0. The same facts always
give the same choice. `{db-0, random}` scaled to 1 removes the random one and keeps `db-0`, also when `db-0` still waits for a volume the random one holds: it then
starts with that data (M358). A count of 0 must be the stored, explicit request. A missing or unreadable count stops nothing.

**D6. Independent parts.** Naming (D1 to D4) and scale-down (D5) are separate commits with separate tests. Naming is needed before the closing run, scale-down is not.

**D7. Relation to M358 (user).** This change decides *that* an instance needs a replacement and *which name* it gets. M358 decides *whether it may start*.

**D8. Checked against M358 and M360 before the implementation (main session, 2026-12-26).** The user: "confirming node loss must not itself release resources or start replacements until the established ownership and cleanup safeguards permit it." D1 to D7 stay. What they left open:

1. **When a confirmation counts.** The fact holds who, when, and the node's last heartbeat (the value of `lease/node/{id}`). It counts only while the node is `unreachable` **and** that heartbeat is unchanged: a node that has reported since is not the one that was
   confirmed, also after a restored backup. The API writes it with compares on the node's state and its lease. Every write that acts on it (stop, placement, re-creation, volume move) compares the confirmation, the state and the lease in the same transaction; the runner
   guards only what a controller itself writes, so a change group needs explicit preconditions.
2. **Order after a confirmation**, one writer per step, each step decided from stored facts, so a restart in between continues: the failure controller stops the old incarnation (`controller_stopped`); the scheduler deletes the placement of an instance that is stopped **and** placed
   on a node whose confirmation counts; the instance controller re-creates an ordinal only when its earlier placement is not on such a node any more. Otherwise a re-created `db-0` still placed on X would be marked failed again, in a loop. If X returns between two steps, the remaining
   ones happen on X as after a normal failure (D2).
3. **Data on the lost machine (M358 D8: "the claim stays").** For a volume whose data is only on X (home node X, or not known to be on the network) the storage controller keeps the claim also after a confirmation; today it would clear the owner. An instance pinned to X by such a volume is not stopped,
   not re-created and keeps its placement: it waits and its reason says that its data is on X. If X returns it goes on there.
4. **Exclusive network volume.** The claim moves by M358's migration only, under the compares of 1. The re-created instance exists and waits; its agent applies M358's check at the start. A record without a clear owner blocks it as before.
5. **M360.** The confirmation releases nothing on X: X's records, addresses and namespaces are X's agent's business. When X returns, a `db-0` placed on Y is "not placed" there: X's agent removes the container and releases the network only after its two readings (M360 D16). A replacement on
   the same node (D2) keeps its address, because its ordinal is below the count.
6. **X gets no new instance until it is clean.** The scheduler excludes X while the fact exists, whether it counts or not. X's agent reports in `observed/node/{id}/loss_cleanup` the confirmation it has worked off, after a cycle in which the runtime was read completely and no container is left of an instance that is not
   placed there. The node-failure controller deletes the confirmation when X has a newer heartbeat and this report names it. A container that cannot be removed keeps X excluded, with the reason in `cca describe node`. An agent of an earlier version never reports it: it has to be upgraded (release notes).
7. **No way around by garbage collection.** instance-gc and `cca gc instances` delete a stopped instance with its placement. For a stateful ID placed on an unreachable node whose loss is not confirmed that would let a later scale-up or re-apply create it elsewhere while X may run it.
   Such an instance is kept until X is back or confirmed.
8. **What cannot be confirmed:** a node that is not `unreachable`. One that is lost while `draining` or `disabled`, or before its first heartbeat (M363), never becomes `unreachable` today; the refusal names its state. Not changed here.

## Decisions of the user

2026-12-25: D3, D4 and D5 approved with the conditions above; D7 required by the user. Approved for the proposal text only. 

2026-12-25, later: **implementation of the naming part (group 2) approved**, after M358. Scale-down (group 3) is not part of it. Local commits only; no push, no Deploy
Testbed run.

2026-12-26: **start of the naming part and `cca confirm-node-lost` approved.** Excluded: scale-down behaviour and any broader lifecycle refactoring. "Preserve the existing M360 implementation and its review-approved state." "Before implementation, check the naming and confirmation paths against the
M358 exclusive-volume and M360 network-ownership rules" (D8). Stop after implementation, verification and the agreed review. No push; the Deploy Testbed run is a separate later step.

## Failure cases

| Case | What the system does |
|---|---|
| the server restarts between stop and creation | the ordinal is missing, the instance controller creates it once |
| `db-0` is lost and `db-2` fails too | ordered start: `db-2` waits until `db-0` runs. Unchanged rule; the reason is shown |
| the machine flaps around the limit | the marker comes and goes; ID, incarnation and placement stay |
| confirmation and return at the same moment | the write compares the node's state; one of the two wins, and a refused confirmation says why |
| a late write of the old container's agent | refused, the incarnation is higher (M339) |

## Store keys

- New: `observed/node/{id}/loss_cleanup`, written by the node's agent (D8.6).
- New: `desired/node/{id}/confirmed_lost`. Written by the API with a compare on the node's state, deleted by the node-failure controller with a compare on its revision.
- `derived/instance/{id}/controller_stopped`: the failure controller already writes it; now without a creation in the same group.
- `placement/instance/{id}` and `placement/node/{node}/{id}`: deleted by the scheduler after a confirmation. It is their only writer;
  instance GC deletes those of removed instances.
- Largest output: one change per lost stateful instance instead of about five, within the failure controller's limit of 58 changes. A confirmed node's
  instances are handled in whole groups over several cycles.

## Risks / Trade-offs

- **Less availability for stateful services without local data** (D3). → Stated in the release notes and the reason text.
- **The back-off resets after each replacement**, for stateless services too (found in M360, filed as M365). → Here a stateful replacement is limited exactly as a stateless one; the growing pauses come with M365. The requirement stays as it is and is open until then.
- **Wrong confirmation.** → Only for an unreachable node, the name asked again, audited, and the text says what can happen.
