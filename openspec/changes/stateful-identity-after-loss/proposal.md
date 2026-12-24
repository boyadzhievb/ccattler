# Proposal

## Why

Milestone M356 (product bugs, found 2026-12-24). A `stateful` service promises fixed names: `db-0`, `db-1`. Two bugs break that, each with its
own tests and acceptance:

1. **Lost-instance naming.** After a permanent failure or a lost machine, the replacement gets a random ID. `db-0` then no longer exists, and
   its DNS name and everything that expects the ordinal fail. Seen in 3 of 3 machine losses in tests with the real controllers, and on the
   deploy cluster in run 51556275246, where Redis went from `4b144f1e7f` to `7ef8de9c9e`. That Redis already had a random ID before.
2. **Scale-down.** A service that has a random-ID instance stops a correctly named one, or none. Seen on cca-iso (10 of 10 kept running at 0)
   and with the real controller.

Both come from the same place, the relation between ID and ordinal, but not from one cause: the failure controller ignores `stateful`, and
scale-down counts random IDs without being able to choose them. Fixing one does not fix the other.

The naming part is required before the closing Deploy Testbed run (user, 2026-12-25): that run stops the machine of `redis-0` for longer than
the limit, and its later volume check needs the name to stay.

## What Changes

- The replacement of a stateful instance after a permanent loss keeps its ordinal ID. It is a new incarnation (M339).
- **BREAKING:** a machine that is only unreachable is not a permanent loss. Its stateful instances keep their ID and place and wait for it; today
  they are replaced after 30 s. When the machine returns, they run again under the same ID.
- New command `cca confirm-node-lost <node-id>`: the administrator states that an unreachable machine is off for good. Its stateful instances are then
  re-created elsewhere with the same ID, unless their data is on that machine. The confirmation is audited and releases no volume by itself.
- Scale-down reaches the wanted count and removes random-ID instances before ordinals. The last instance goes only if the wanted count is 0.
- This change decides that an instance needs a replacement; M358 decides whether that replacement is safe to start.
- Stateless and per-node services are unchanged.

## Capabilities

### New Capabilities

- `stateful-identity`: which ID a stateful instance has after a loss, when a loss is permanent, and which instances a scale-down removes.

### Modified Capabilities

None. `service-scaling` (M313, not archived yet) covers the first apply only.

## Impact

- Code: `controllers/failure.go`, `controllers/nodefailure.go`, `controllers/instance.go`, `scheduler/`, `api/`, `cmd/cca/`.
- One new store key for the confirmation, one new API route with a cluster-wide capability, an audit entry.
- M358 uses the confirmation to decide when a volume may move to another machine.

**Compared with others:** a Kubernetes StatefulSet does not replace a pod on an unreachable node until the pod is confirmed gone, the Node object is
deleted, or the administrator sets the `out-of-service` taint. Nomad replaces after a timeout and accepts two copies meanwhile. A name that must be
unique needs the first way.

## Out of scope

- One container per exclusive volume: M358.
- Deciding on its own that a machine is off, from a cloud provider's API or a power switch. It can use the same confirmation later.
- Restoring a volume whose machine is lost for good. The instance waits and says so.
- Giving running random-ID instances their ordinal during an upgrade (M313's rule: they keep their ID).
- `cca drain` of a stateful instance: unchanged, not examined here.

## Proven done by

- The tests named in the spec, recorded failing first, with separate groups for the two bugs.
- cca-iso: a machine lost and returned, one lost and confirmed, and each scale-down case.
- One full Deploy Testbed run together with M358: `redis-0` is still `redis-0` after the node-failure test.
