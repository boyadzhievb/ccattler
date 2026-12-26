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

**D9. Node loss, revised (approved 2026-12-26, built after the naming part is reviewed).** Replaces the steps 1 to 3 of D4 and D8.1, .2 and .6. D8.3 to .5, .7 and .8 stay. The user asked for one atomic transition instead of four controllers in sequence, checked against the code first.

*What the code says (read 2026-12-26):*

| Question of the user | Result |
|---|---|
| Does the transaction cover every fact for the loss and the old placement? | The store can: compares on any key, together with the writes, at most 128 in total. **The controller runner cannot yet:** it compares only the changed keys and keys the controller itself writes, as many as fit. A probe with a placement deletion got one compare, on the placement, none on heartbeat or node state. It needs explicit preconditions. |
| Can a returning node invalidate the confirmation concurrently? | Yes, by the revision of `lease/node/{id}`: every heartbeat changes it. etcd orders the two writes: heartbeat first, the transition is refused; transition first, X reads that nothing is placed there. The agent writes a heartbeat before its first cycle, but only logs it if that write fails. |
| Can the identity be re-created as waiting without becoming eligible to start? | **Not in the same transaction as I had proposed.** `pending` without a placement is what the scheduler places at once. So the transition creates nothing: it leaves the ordinal stopped and without placement. |
| Do volume claims and addresses stay until M358 and M360 permit? | Yes. No code releases either because a placement is missing, except X's own agent after removing the container. One gap: after a confirmation the storage controller would also clear the claim of a node-local volume. |
| Is `cca enable-node` safe? | **No, as it is today:** it writes `alive` without looking at heartbeat or state and answers ok also when the write failed. |

*Design:*

1. **The confirmation** (API) writes `desired/node/{id}/confirmed_lost`: who, when, and the node's last heartbeat. Compares: state `unreachable`, the lease. It counts only while the state is `unreachable` and the heartbeat is the recorded one. Agents may not write `desired/`.
2. **One new controller, `node-loss`, makes one transition per instance, in one transaction.** For each stateful instance placed on X whose data is not on X: delete `placement/instance/{id}` and `placement/node/X/{id}`, put `controller_stopped`. Preconditions in the same transaction: the revisions of the confirmation, of the
   node's state and of its lease. Three writes per instance; a refused transaction changes nothing and is evaluated again from new facts. There is no state in between.
3. **The rest is the naming part, unchanged.** The instance controller sees a stopped ordinal and creates its next incarnation, as after any failure (D1). It needs to know nothing about losses. The scheduler places it, not on X: a node with a confirmation is no candidate, in one place of the scheduler.
4. **Volumes.** The storage controller stays the only one that moves a claim, in its own transaction with the same three preconditions. It never moves a volume whose data is on X. Until the claim has moved, `db-0` waits on its new node by M358's check. If X returns before that, its agent removes the container and releases the volume itself (M326).
5. **Data on X.** Such an instance gets no transition: placement, claim and address stay, the reason says that its data is on X, and it goes on there if X returns. Not known to be on the network counts as on X.
6. **An agent that was cut off** writes a heartbeat before it reads its placements when its last successful one is older than the lease limit, and starts nothing while that write fails. Without this, a machine that comes back could read its old placement just before the transition and start `db-0` just after it, with no heartbeat for the
   transaction to see.
7. **Readmission by hand.** X gets no instance while the confirmation exists, also when it reports again. Its agent works as always and removes what is not placed there. `cca enable-node` for such a node deletes the confirmation in one transaction, comparing it and the state `alive`, and refuses, with the reason, unless
   (a) X has a fresh heartbeat newer than the recorded one, and (b) X's agent has reported in `observed/node/X/loss_cleanup` for **this** confirmation that it read the runtime completely and that no container is left that is not placed there; the report names those that are.
   `disable-node` and `drain` refuse on a node with a confirmation. `enable-node` on any other node compares the state it read and never makes an `unreachable` one `alive`.

*Why (b), although I had said the report would go:* the volume check (M358), the incarnation (M339) and the two readings (M360) already keep an old container from a double volume, a mixed-up `db-0` or a shared address, each at the agent. But the server cannot see containers, so without the report `enable-node` would accept on hope, and an agent from before
M358 would pass. The report stays; what goes is the automatic decision made from it.

*What no transaction can do.* The statement "the machine is off" is the administrator's. A machine that is only cut off, or was suspended between reading and starting, can run the old container beside the new one until its agent acts. Its writes are refused (placement and incarnation compares), its volume on the network is not fenced by CCattler. The command says so.

*Compared:*

| | Four controllers (D8) | One controller, creating in the same transaction | **One controller, transition only (D9)** |
|---|---|---|---|
| States in between | three, each with its own check | none | none |
| Writers of ordinals | one | two | one |
| Writes per instance | about 15 in three transactions | about 15 in one, some 3 instances per cycle | 3 in one |
| Ordered start | kept | `db-1` and `db-2` appear at once | kept |

*Price:* preconditions in the runner (also used by the storage controller); a second writer that deletes placements, beside the scheduler; readmission is a manual step; and by the ordered start, a `db-1` that could move waits while `db-0` waits for its data on X.

*Tests beyond the scenarios:* a heartbeat between scan and commit, for the transition and the volume move; a server restart after the transition; preconditions that are never dropped by the 128 limit; X returning at each point; a failing heartbeat write; `enable-node` with no report, an old report, a leftover container and an old agent.

*Decided by the user:* the ordered start stays: `db-1` waits while `db-0` waits for its data on X.

## Decisions of the user

2026-12-25: D3, D4 and D5 approved with the conditions above; D7 required by the user. Approved for the proposal text only. 

2026-12-25, later: **implementation of the naming part (group 2) approved**, after M358. Scale-down (group 3) is not part of it. Local commits only; no push, no Deploy
Testbed run.

2026-12-26: **start of the naming part and `cca confirm-node-lost` approved.** Excluded: scale-down behaviour and any broader lifecycle refactoring. "Preserve the existing M360 implementation and its review-approved state." "Before implementation, check the naming and confirmation paths against the
M358 exclusive-volume and M360 network-ownership rules" (D8). Stop after implementation, verification and the agreed review. No push; the Deploy Testbed run is a separate later step.

2026-12-26, later: **only the naming part is built now** (D1, D2, D3, D8.7), verified and reviewed separately. The node-loss part is redesigned first: one controller and one atomic transition, checked against the store and the controllers. "Do not build the new controller or `cca enable-node` until I approve that design." Manual readmission
is accepted; a returned node gets no new placement until it is enabled, and its agent may clean up. The garbage-collection rule stays. Result: D9.

2026-12-26, night: **D9 approved, including the existing start order** ("Preserving ordered startup is more important than allowing later instances to bypass an unavailable predecessor"). Requirements of the user for the implementation:
(1) the controller verifies the node's failure state and heartbeat inside the transaction, and a new heartbeat invalidates the confirmation; (2) a returning agent writes a heartbeat before it starts **or recovers** containers, so D9.6 also covers recovery and the agent's start; (3) the confirmation leads to a removed placement and a stopped instance, and only the
normal naming logic re-creates the identity as waiting; (4) volumes on the lost machine stay claimed, addresses are released by M360's rules only; (5) `cca enable-node` refuses until the agent reports that the old containers are gone, and the cleanup report stays; (6) the confirmation is stated to be the administrator's assertion, not proof that the machine is off.
M366 stays separate: D9 only makes `disable-node` and `drain` refuse on a node with a confirmation; what they do to any other dead node is not changed here. Order: naming finished, verified and reviewed, then D9; local commits only; then stop and report.

2026-12-26, after the naming review: C1, C3, N2, P1 and P2 are fixed in this change, nothing else. N1 becomes M367 and C2 becomes M368, each its own milestone; both and the second (last) naming review come before D9 is built. After that review: stop and report. In the user's words: C1 "restore prompt client recovery for instances behind sticky gates without allowing duplicate stateful instances"; C3 "avoid restarting a healthy waiting container unnecessarily when its node returns". How:

- C1: the data plane leaves instances on nodes without a heartbeat out of a sticky route, as it does for the service address. Endpoint facts stay as they are, nothing is replaced or moved.
- C3: the agent no longer reads `node_failure` as "do not run" for a stateful instance that is placed on it. The instance is never replaced while it waits, so the placement says who runs it; `controller_stopped`, a removed placement and a drain mark count as before.
- N2: the API says in a field of its own which node an instance waits for, and the command shows that first.

2026-12-26, after the last naming review: **P3 is fixed in this change** (user: "narrowly scoped to avoiding sequential instance lookups in the gate listener and data plane. Preserve the existing routing and failover semantics").
- The fact that decides stays `observed/instance/{id}/node`; it is read for many instances in one request (`ScanPrefixesAtOneRevision` with the exact keys, split at `MaxPrefixesPerSnapshotRead`).
- The data plane keeps the result for one cycle, for the service addresses and all routes. The gate listener reads all missing instances of a request at once; its lock stays, other services wait for one read instead of one per instance.
- Not used: the placements of the silent node, as the reviewer offered. While an instance moves, placement and observed node differ, and other backends would be left out than today.
- A read that fails keeps the backends, as today. The reads of container addresses and host ports are older and stay.

## Failure cases

| Case | What the system does |
|---|---|
| the server restarts between stop and creation | the ordinal is missing, the instance controller creates it once |
| `db-0` is lost and `db-2` fails too | ordered start: `db-2` waits until `db-0` runs. Unchanged rule; the reason is shown |
| the machine flaps around the limit | the marker comes and goes; ID, incarnation and placement stay |
| confirmation and return at the same moment | the write compares the node's state; one of the two wins, and a refused confirmation says why |
| a late write of the old container's agent | refused, the incarnation is higher (M339) |

## Store keys

- With D9: the `node-loss` controller deletes the two placement keys and puts `controller_stopped`; `confirmed_lost` is deleted by `cca enable-node` only. The lines below on their writers describe D4 and D8.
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
