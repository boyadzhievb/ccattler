# Design

## Context

See proposal.md for the three faults. Call graph: `design/graphs/HA_GRAPH.md` ("release", "stopControllers", "Implicit Ordering Constraints" 1 and 3). There is no flow for a leadership handover yet; this change adds one to `design/runtime-invariant-flows.md` (next free number) before the code.

Constraint: only the leader election's own goroutine takes, renews and gives up the leadership, so a start and a stop of the controllers never overlap.

## Order of a normal stop

| | Today | With this change |
|---|---|---|
| 1 | signal cancels the context; the process begins to exit | the same signal; the process waits (D4) |
| 2 | read the holder with the cancelled context: refused by etcd | stop the controllers, wait at most 10 s and never into the lease's expiry (D1, D3) |
| 3 | return: lease stays, controllers run on | release the lease with a context of its own, at most 5 s (D2) |
| 4 | process gone, whatever was reached | close the store, exit |

## Decisions

**D1. Controllers first, then the lease.** The stop of the controllers no longer depends on any answer of the store. Releasing first, as the code does today when it works, lets another server start its controllers while the old ones may still write for up to 10 s. Constraint 1 in `HA_GRAPH.md` already states this order; the code did not follow it.

**D2. The release has its own context:** the values of the old one without its cancellation, and 5 s (`leaseReleaseTimeout`). The controllers' context is already independent and stays so. *Alternative:* `context.Background()` with a limit; equal here, but it drops the values. *Rejected:* releasing before the cancellation, because the signal cancels the context everywhere at once.

**D3. If the controllers do not end in time, the lease is not released, and the process is gone before the lease can expire** (second half: user, 2026-12-28). Stopping the controllers reports whether they ended.
- The wait ends after 10 s, or 2 s (`leaseExpirySafetyMargin`) before the lease can expire, whichever comes first. The lease can expire 15 s after the time written in the last successful renewal. That renewal is normally up to 5 s old when the signal arrives, so controllers get 8 to 10 s. After failed renewals it is older and they get less, down to nothing.
- The age counts from the moment whose time was written into the lease, not from the moment etcd confirmed it. `lastSuccessfulRenewal` is set to that moment.
- When the wait ends without the controllers, the server exits at once: no release, no closing of the store, nothing else that could block. Only the end of the process ends a hanging controller.
- *Rejected:* a plain 10 s wait: 5 s + 10 s = 15 s, no margin. *Rejected:* renewing the lease once more during the stop: it helps only while etcd answers, and the limit above is needed anyway when it does not.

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
| a controller hangs | D3: lease kept, the process exits at least 2 s before the lease can expire |
| a controller hangs and renewals had failed before the signal | the same, with a shorter wait |
| stop during the preparations before the controllers | their context ends, no controller starts, the lease is released |
| stop while the server is taking the leadership, etcd has written it, the answer is refused | this server does not know that it leads; the lease expires as today. Rare and without controllers; not changed |
| second signal, `kill -9`, crash | no release, the lease expires as today |

## Store keys

| Key | Writers | Fence |
|---|---|---|
| `leader/controlplane`, `leader/controlplane/holder` | the leader election of each server | taking: compare of the lease's revision; renewing and releasing: compare of the holder's revision |

One transaction with two deletes. No controller output and no change budget is affected.

## Risks / Trade-offs

- [A stop takes longer] → upper limit 20 s, second signal ends it. The API answers during the wait as before; the built-in DNS server ends with the signal as today, so a long wait also means a longer pause of its answers until the restart. The API's authorization state is no longer updated after the signal, so a grant revoked during the wait is not applied by the stopping server (named by the security review, 2026-12-28).
- [Clocks of two servers differ] → a standby compares the lease's time with its own clock. The 2 s margin covers a difference of up to 2 s; more is closed only by an etcd lease or fencing (M180).
- [A leader that loses the leadership while it goes on running, not on a stop] → if a controller hangs then, the process stays alive beside the new leader, as today. Not part of this change; noted under M180.
- [Tests with production times are slow] → one test only (`TestStandbyLeadsSoonAfterNormalStopOnEtcd`, about 10 s), in parallel with others; time limits are fields, so all other tests use short ones.

## Migration Plan

Nothing to migrate. A rolling upgrade works in any order: an old server that stops still leaves its lease to expire. Rollback: the previous binary.

## Decisions of the user

1. 2026-12-28: implementation approved with all three additions (the process waits, controllers end before the release, no release while controllers may run).
2. 2026-12-28: after a timeout of the controllers the old process must have ended before another server can take the leadership. D3 was changed for it: the draft's plain 10 s wait left no margin.
3. 2026-12-28: M377 is released with M213, M372 and M373 as v1.121.2-beta. Before the release, the Test workflow and a full Deploy Testbed run must pass on the same new HEAD.
4. 2026-12-28: the handover between several servers on a real cluster stays open for the next HA session. Neither the testbed run with one server nor two runners on one etcd may be described as that test.
