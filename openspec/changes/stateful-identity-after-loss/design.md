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

**D3. Unreachable is not permanent.** For stateful services the failure controller ignores `node_failure` until the loss is confirmed. An unreachable machine may
still run `db-0`; no timer can tell. Cost: a stateful service without local data waits for its machine, where today it moves after 30 s, possibly
running twice. For a local volume nothing is lost: its replacement cannot start elsewhere today either.
*Alternative for the user:* move after a longer time limit, set per service. More available, but two instances can run at once.

**D4. The confirmation.** `cca confirm-node-lost` writes one fact for the node. The controllers then delete the placement of its stateful instances and re-create them.
The scheduler gives the node no new instance while the fact exists; it is deleted when the node reports again and its agent has removed the containers that
are not placed there. It is a statement by the administrator: if the machine in fact still runs, two containers run until its agent acts.

**D5. Scale-down order (needs the user's confirmation).** Random IDs first, then the highest ordinal. The random one may hold the newest data, but only in a
service whose instances do not share it; today all instances of a service mount the same volume. With one instance and a wanted count of 1, nothing is stopped.
If `db-0` waits for a volume the random instance holds (M358), removing the random one lets `db-0` start with that data.

**D6. Independent parts.** Naming (D1 to D4) and scale-down (D5) are separate commits with separate tests. Naming is needed before the closing run, scale-down is not.

## Failure cases

| Case | What the system does |
|---|---|
| the server restarts between stop and creation | the ordinal is missing, the instance controller creates it once |
| `db-0` is lost and `db-2` fails too | ordered start: `db-2` waits until `db-0` runs. Unchanged rule; the reason is shown |
| the machine flaps around the limit | the marker comes and goes; ID, incarnation and placement stay |
| confirmation and return at the same moment | the write compares the node's state; one of the two wins, and a refused confirmation says why |
| a late write of the old container's agent | refused, the incarnation is higher (M339) |

## Store keys

- New: `desired/node/{id}/confirmed_lost`. Written by the API with a compare on the node's state, deleted by the node-failure controller with a compare on its revision.
- `derived/instance/{id}/controller_stopped`: the failure controller already writes it; now without a creation in the same group.
- `placement/instance/{id}` and `placement/node/{node}/{id}`: deleted by the scheduler after a confirmation. It is their only writer;
  instance GC deletes those of removed instances.
- Largest output: one change per lost stateful instance instead of about five, within the failure controller's limit of 58 changes. A confirmed node's
  instances are handled in whole groups over several cycles.

## Risks / Trade-offs

- **Less availability for stateful services without local data** (D3). → Stated in the release notes and the reason text.
- **The back-off may not work as assumed.** The counter is deleted once no instance of the service is `failed`, so it may reset after each replacement. Not checked. →
  Task 1.3 measures it for stateless services first; if it does, that is a separate bug to file, not a rule to weaken here.
- **Wrong confirmation.** → Only for an unreachable node, the name asked again, audited, and the text says what can happen.
