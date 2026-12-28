# Proposal

## Why

Milestone M377 (product bug, found 2026-12-28 in Test run 52190444343, commit 1904e0c5). A server that is stopped normally keeps the leadership lease and does not stop its controllers. No server runs controllers until the lease has expired: up to 15 s, plus up to 5 s until the next try. `design/graphs/HA_GRAPH.md` promises at most 5 s after a normal stop. The early return behind it is in every release since v1.35.0-beta (M71).

Three faults together:

1. **The lease is released with a cancelled context.** The signal cancels the context, and the release uses that same context. etcd refuses the first read. The release then returns early and logs "no longer holder", although this server is the holder.
2. **That early return also skips stopping the controllers.** They keep running until the process ends.
3. **The server process does not wait.** The leader election runs in the background and the process exits as soon as the signal arrives. Correcting only the context would leave a race between the release and the exit.

The normal tests miss it because the memory store ignores a cancelled context. The CI log shows faults 1 and 2 on a real etcd; the controllers left running then collided with a later test. Fault 3 was found by reading the code (`cmd/cca/command_server.go`, `startControllersWithLeaderElection` and `printStartupBannerAndAwaitShutdown`) and has not been reproduced.

## What Changes

- A stopping leader first stops its controllers and waits for them, then releases the lease. Today the order is the opposite, also when the release works.
- The release gets its own time limit and does not depend on the context that the signal cancelled.
- The controllers are stopped and awaited whatever happens to the lease.
- If the controllers do not end in time, the lease is kept and expires by itself. No other server is invited while old controllers may still write.
- The server process waits for all this before it closes the store and exits, with an upper limit. A second signal ends it at once.
- The log says what happened: released, held by another server, or failed with the error.

**Out of scope:** comparing the lease in every controller write (fencing, M180), an etcd lease instead of timestamps (M180), what happens after a crash or `kill -9` (the lease still has to expire), and making the memory store refuse cancelled contexts for all tests.

**Compared with others:** Kubernetes' client-go has the same step as an option (`ReleaseOnCancel`), releases with a context of its own, and warns that the protected work must have ended before the lease is given up. Consul releases the lock when a leader leaves normally, and the session's TTL covers a crash. This change does the same: a quick handover after a normal stop, expiry for everything else.

## How it is proven done

- Go tests with a store that refuses cancelled contexts as etcd does, the same tests on a real etcd (they run in CI), and one with the real server process and a signal. Each one is recorded failing before the change.
- cca-iso: the server is restarted with the old and the new build, and the time until controllers run again is measured.
- Independent reviews, then the Test workflow green on the pushed HEAD that contains the fix (user, 2026-12-28).
- **Not covered:** a handover between several servers on a real cluster. Two runners on one real etcd are tested in Go; the cluster check belongs to the next dedicated HA session.

## Capabilities

### New Capabilities
- `leader-election`: which server runs the controllers, and how the leadership is handed over when a server stops.

### Modified Capabilities

None.

## Impact

- Code: `controllers/leader.go`, `controllers/ha_runner.go`, `cmd/cca/command_server.go`.
- Store keys: `leader/controlplane` and `leader/controlplane/holder`, same names and values. No migration; old and new servers can run side by side.
- Users: a normal stop of a leading server can take up to about 15 s when a controller hangs or etcd does not answer. Normally it is expected to be well under a second; this is measured in task 3.2.
- Release: v1.121.2-beta waits for this change (user, 2026-12-28).
