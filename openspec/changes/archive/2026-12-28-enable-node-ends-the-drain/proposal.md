# Proposal

## Why

Milestone M368 (product bug, found 2026-12-26 as finding C2 of M356's review; older than M356). `cca drain` marks each evicted instance with `derived/node/{node}/drain/evict/{instance}`. Nothing ever removes the mark, and the agent runs no instance that has one. A stateful instance keeps its name and
node, so a drained `db-1` stays `pending` on that node for ever, also after `cca enable-node`. `drain/complete` stays too, so a second drain of the node counts as finished from its start.

## What Changes

- When a drained node is enabled again, its eviction marks and its other drain facts are removed. An instance that was only held back by its mark starts again there, under its ID.

## Capabilities

### New Capabilities

- `node-drain`: what the drain of a node leaves behind and what ends it.

### Modified Capabilities

None.

## Impact

- Code: `controllers/drain.go`. No new key, command or option. Marks left by earlier versions on enabled nodes are removed after the upgrade, **so instances that were stuck since an old drain start then**; the release notes say so.
- **Rollback:** the earlier version leaves marks again.

**Compared with others:** Kubernetes records an eviction on the pod itself, which is then deleted, so uncordoning a node has nothing to clean. CCattler keeps a stateful instance's ID and node, so the mark must end with the drain.

## Out of scope

- Moving a stateful instance to another node during a drain: it waits until its node is enabled, as today.
- `cca enable-node` on an unreachable node or one confirmed lost: M356 D9. Disabling or draining a dead node: M366. Errors that the command does not report.

## Proven done by

- The tests named in the spec, recorded failing first.
- On cca-iso: a node with a stateful instance on a local volume is drained and enabled; the instance comes back with its ID, address and data.
- Correctness and patterns reviews (CLAUDE.md).
