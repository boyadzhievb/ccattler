# Conflicting Desired State

What happens when two desired states compete for the same resource?

CCattler approaches the problem differently. No universal priority engine. No competing writers. No silent
overwrites.

Instead:

- **Facts** represent declared intent and observed reality.
- **Rules** derive the permitted desired state.
- **Single-writer ownership** prevents competing controllers.
- **Compare-and-swap** protects shared resources against concurrent claims.
- **Reconciliation** retries against fresh facts.

The goal is simple: make infrastructure decisions explicit, consistent and auditable.

![How CCattler handles conflicting rules: facts, rules, conditional commit and reconciliation, with three examples](/images/conflicting-desired-state.jpg)

## Multiple sources, one desired state

A user asks for 4 instances, the autoscaler recommends 8, and the policy allows at most 6. Each input is its own
fact, under its own prefix:

| Source | Fact |
|---|---|
| User (`cca apply`) | `intent/user/service/{svc}/instances` |
| Autoscaler | `intent/autoscaler/service/{svc}/instances` |
| Policy | `desired/service/{svc}/scale/horizontal/{min,max}`, `desired/service/{svc}/quota/instances` |

The intent resolver is the only writer of the result, `effective/service/{svc}/instances`. It takes the larger of
the user's count and the autoscaler's recommendation, then clamps it to the scale bounds and the instance quota:

```
effective = min(max(user, autoscaler), policy maximum)
          = min(max(4, 8), 6)
          = 6
```

The rule is explicit and the inputs stay in the store, so any effective count can be traced back to the facts it
came from.

## One owner per key

Every controller declares the key prefixes it writes, and each prefix has exactly one owner. The runner drops any
change a controller proposes outside its own domain. Two controllers therefore never overwrite each other's
decisions; they disagree only through facts that a third, owning rule resolves.

## Competing for the same resource

Two nodes may both want the same exclusive volume. Attaching it is a single etcd transaction that compares the
volume's whole record and the instance's placement before it writes. Only one transaction commits. The other
fails, re-reads the record on its next cycle, and waits while the volume is attached elsewhere. See
[revisions and optimistic concurrency](/concepts/facts#revisions-and-optimistic-concurrency).

## No priority engine, just principles

When two requirements cannot both be satisfied, CCattler does not pick a winner silently. It keeps the facts as
they are, makes no change that would break one of them, and records the condition that is not met. An instance
that no node can take, for example, stays unplaced, and the scheduler records why in
`derived/scheduler/unplaced/{id}/reason`. This streams the reasons as they are recorded:

```bash
cca watch derived/scheduler/unplaced/
```

Conflicts are visible, not hidden.

## Learn more

- [Facts & State](/concepts/facts): the fact-based state model
- [Controllers](/concepts/controllers): rule engines that close the gap
- [Reconciliation](/concepts/reconciliation): how the loop works
