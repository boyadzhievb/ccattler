# Design

## Context

See proposal.md for the three faults. Call graph: `design/graphs/HA_GRAPH.md` ("release", "stopControllers", "Implicit Ordering Constraints" 1 and 3). There is no flow for a leadership handover yet; this change adds one to `design/runtime-invariant-flows.md` (next free number) before the code.

Constraint: only the leader election's own goroutine takes, renews and gives up the leadership, so a start and a stop of the controllers never overlap.

## Order of a normal stop

| | Today | With this change |
|---|---|---|
| 1 | signal cancels the context; the process begins to exit | the same signal; the process waits (D4) |
| 2 | read the holder with the cancelled context: refused by etcd | stop the controllers, wait at most 10 s (D1) |
| 3 | return: lease stays, controllers run on | release the lease with a context of its own, at most 5 s (D2) |
| 4 | process gone, whatever was reached | close the store, exit |

## Decisions

**D1. Controllers first, then the lease.** The stop of the controllers no longer depends on any answer of the store. Releasing first, as the code does today when it works, lets another server start its controllers while the old ones may still write for up to 10 s. Constraint 1 in `HA_GRAPH.md` already states this order; the code did not follow it.

**D2. The release has its own context:** the values of the old one without its cancellation, and 5 s (`leaseReleaseTimeout`). The controllers' context is already independent and stays so. *Alternative:* `context.Background()` with a limit; equal here, but it drops the values. *Rejected:* releasing before the cancellation, because the signal cancels the context everywhere at once.

**D3. If the controllers do not end within 10 s, the lease is not released.** Stopping the controllers therefore reports whether they ended. Expiry then gives the old process time to go away. This costs up to 20 s without controllers in a case that is a fault anyway, instead of inviting a second writer.

**D4. The server process waits for the election to return,** at most 20 s (`controllerHandoverTimeout`, above 10 s + 5 s), then closes the store and exits. The start of the controllers returns a channel that is closed when the election has ended; a server without controllers has none to wait for. systemd's default limit for a stop is 90 s and our units set no other.

**D5. After the first signal the process gives the signal handling back,** so a second Ctrl+C or SIGTERM ends it at once. Without this it would look stuck for up to 20 s.

**D6. The log names the real outcome:** released; held by another server (with its name); could not be released (with the error); controllers did not end, lease kept. "no longer holder" is no longer printed for a read error.

## Failure cases

| Case | What happens |
|---|---|
| etcd does not answer | controllers end, the release gives up after 5 s, the lease expires |
| the read works, the delete fails | the same; the error is logged and "released" is not |
| the delete was done but its answer was lost | logged as failed; the lease is gone, which is harmless |
| another server took over meanwhile | the delete compares the holder's revision and changes nothing |
| a controller hangs | D3 |
| stop during the preparations before the controllers | their context ends, no controller starts, the lease is released |
| stop while the server is taking the leadership, etcd has written it, the answer is refused | this server does not know that it leads; the lease expires as today. Rare and without controllers; not changed |
| second signal, `kill -9`, crash | no release, the lease expires as today |

## Store keys

| Key | Writers | Fence |
|---|---|---|
| `leader/controlplane`, `leader/controlplane/holder` | the leader election of each server | taking: compare of the lease's revision; renewing and releasing: compare of the holder's revision |

One transaction with two deletes. No controller output and no change budget is affected.

## Risks / Trade-offs

- [A stop takes longer] → upper limit 20 s, second signal ends it. The API answers during the wait as before; the built-in DNS server ends with the signal as today, so a long wait also means a longer pause of its answers until the restart.
- [Controllers use most of the 10 s, and the last renewal was up to 5 s earlier] → the lease can expire at about the moment they end. Another server could then take over slightly early. This is today's margin (15 s = 5 s + 10 s) and is closed only by fencing (M180).
- [Tests with production times are slow] → one test only (`TestStandbyLeadsSoonAfterNormalStopOnEtcd`, about 10 s), in parallel with others; time limits are fields, so all other tests use short ones.

## Migration Plan

Nothing to migrate. A rolling upgrade works in any order: an old server that stops still leaves its lease to expire. Rollback: the previous binary.
