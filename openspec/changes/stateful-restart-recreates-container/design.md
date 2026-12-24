# Design

## Context

Call trees: design/graphs/INSTANCE_LIFECYCLE_GRAPH.md sections 1 and 4. `createNextStatefulInstance` re-creates an ordinal and
`buildInstanceIncarnationChanges` clears the earlier run's facts. The agent compares images only
(`replaceContainerOnAnotherImage`). A state publish is refused while the state is `stopped`; once the ID is `pending` again,
the agent may publish `running` for the old container.

## Goals / Non-Goals

**Goals:** a re-created ID always gets a new container; nothing of the old one is reported for it.

**Non-Goals:** see proposal.md, "Out of scope".

## Decisions

**D1. A re-created ID carries a counter.** `createNextStatefulInstance` writes `derived/instance/{id}/incarnation` = the known
number + 1, in the creation group, only when facts of that ID already exist. New IDs get none, so stateless and per-node
services are unchanged. The number is read from the instance's merged fields, so it still grows if only the observed copy is
left.
- Alternative: a random value. Rejected: a counter gives the same output for the same input and is easier to read.
- Alternative: the agent watches states to catch `stopped`. Rejected: a component would depend on seeing a passing state.
- Alternative: the API waits until the agent has stopped the container. Rejected: a dead node would block the command, and
  components react to facts only.

**D2. The agent records what it started.** `observed/instance/{id}/incarnation` joins the start facts that are already written
in one transaction with the state. The agent also keeps the number in memory, so a failed store write does not cause a second
replacement.

**D3. One replacement rule.** `replaceContainerOnAnotherImage` becomes the check "earlier incarnation or another image", with
the same steps: pre_stop hook, stop with the grace period, forget the crash back-off, start in the next cycle. The crash
back-off check uses the same rule, so an exited old container does not delay the new one.

| Recorded (`derived`) | Started (memory, else `observed`) | Action |
|---|---|---|
| none | any | none |
| n | n | none |
| n | less, or none | replace |
| read error | any | none, retried next cycle |

**D4. Every agent write names its incarnation.** The number and its revision are read with the placement at the start of the
cycle. `placementGuard`, which all guarded instance writes already use, also compares that revision. A re-creation in between
refuses the write; the next cycle replaces the container. Start facts kept for a later write are dropped when the incarnation
changed.

## Store keys

| Key | Writer | Fence |
|---|---|---|
| `derived/instance/{id}/incarnation` | instance controller (leader only) | creation group, as the image |
| `observed/instance/{id}/incarnation` | the agent of the instance's node | placement and incarnation revision (D4) |

Both are removed with the instance's other facts. Worst case per cycle: one more change per re-created ordinal, at most one per
stateful service; one more fact and one more compare per agent transaction. Both limits are checked in task 2.4.

## Failure cases

| Case | What happens |
|---|---|
| The agent never sees `stopped` | It sees the higher number and replaces the container |
| The agent does see `stopped` | It stops the container, then starts the new incarnation, as today |
| Restart during a start | The start's publish is refused; the next cycle replaces the container |
| Stopping the old container fails | Retried every cycle; no second container, no `running` published |
| The agent restarts in between | The observed number decides; at worst one more replacement |
| The node is down | The instance stays `pending`; the agent replaces the container when it is back |
| The store cannot be read | The container keeps running; retried next cycle |
| Old agent, new server | As today: the container is kept until the agent is updated |
| New agent, old server | No number is written, so nothing changes |

## Risks / Trade-offs

- [A database is now really stopped by `cca restart`] → That is what the command says. It gets its grace period first.
- [A long grace period delays the agent's cycle] → As for an image change today; not made worse.
- [One more read per instance and cycle] → Read together with the placement; measured in task 2.4.

## Migration Plan

`cca server` first, then the agents one node at a time. No data is migrated. A rollback leaves two unused keys.

## Decisions recorded during apply

- **2026-12-24, user: approved for implementation, with two requirements.** (1) "Fence stale observations at the store
  boundary. Suppressing observations in the node agent is not sufficient": D4 is mandatory for every agent write of an
  instance fact, and has its own tests for delayed observations. (2) "Keep restart semantics distinct from ordinary
  reconciliation": the number grows "only for an intentional instance recreation".
- **Main session's reading of (2):** an intentional re-creation is `createNextStatefulInstance` re-creating an ID that is
  stopped or failed: `cca restart`, `cca rollout restart`, a rollout to another image, scaling down and up again, and the
  replacement after a node failure. Nothing else writes the number.
- **2026-12-24, user: approved after review round 1.** When the recorded number is lower than the one the agent remembers (the
  store was restored from an older snapshot, or the ID was garbage-collected and re-created within one agent cycle), the agent
  adopts the recorded number and keeps the container. The next re-creation replaces it. Replacing at once was rejected: a
  restored backup would recreate healthy databases, against requirement (2). Accepted limit: if an ID is deleted, re-created
  and restarted within one agent cycle, that one restart can keep the old container.
- **Consequence of that fix, main session, 2026-12-24:** the agent also remembers the observed number it first reads, and its
  running publish keeps the observed copy equal to the adopted number, so probes and telemetry are not left off after a reset.
  A stale read cannot trigger it: the store's reads are linearizable.
