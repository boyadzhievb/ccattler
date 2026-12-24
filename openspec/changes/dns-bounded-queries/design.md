# Design

## Context

Call trees: design/graphs/NETWORK_GRAPH.md sections 4 and 5. `Start` in both files reads packets in a loop and runs
`go handle...(packet)`. The forwarder's handler parses, looks in the cache, asks the upstream (up to 3 s) and replies.
The server's handler reads the store and replies. No store key and no flow in runtime-invariant-flows.md changes.

## Goals / Non-Goals

**Goals:** work and memory per DNS process are bounded whatever one client sends; one client cannot take the service from
the others; one waiting question is one upstream query.

**Non-Goals:** the ones in proposal.md, "Out of scope".

## Decisions

**D1. One admission limiter, used by both processes** (`network/dns_limiter.go`). `acquire(clientAddress) bool` and
`release(clientAddress)`, a mutex, a total count and a map from client IP (`netip.Addr`, unmapped, without the port) to
its count; an entry is removed at zero, so the map never outgrows the total. Over a limit: the packet is dropped, counted,
and logged at most once per 10 s with the number dropped since the last line.
- A total alone is not enough: one client asking a silent upstream would hold every slot for 3 s each.
- Alternative: a fixed pool of workers with a queue. Rejected: a slow upstream fills the queue for everyone.

**D2. Limits**, as named constants:

| Process | Per client | Total |
|---|---|---|
| Node forwarder, for the control plane | 128 | 512 |
| Node forwarder, for the external resolver | 128 | 4096 |
| `cca server` (its clients are mostly the nodes' forwarders) | 512 | 2048 |

The two totals are counted separately, so a silent external resolver cannot block service names. The external total contains
the work; it does not share it fairly: enough client addresses together can still use all of it, and then other clients'
uncached external names are dropped. Keeping clients apart needs checked source addresses (M349). A forwarder at its total
for the control plane still fits in the
server's limit for one client. Only when the store takes longer than 1 s can the packets sent again (D7) exceed it, with
more than 256 different names waiting on one node; the server drops the excess.

**D3. The forwarder answers from the cache in the read loop.** Parse, cache lookup and the reply happen without a
goroutine and without a slot. What the loop cannot keep up with is dropped by the kernel. Only a query that needs the
upstream takes a slot, released on every way out.

**D4. One upstream query per cache key.** A map from `dnsCacheKey` to the clients waiting for it (address and transaction
ID), under one mutex. The first query starts the goroutine that asks the upstream; an identical one only adds itself and
starts nothing. When the reply is there it is cached first, then the entry is removed and every waiting client gets the
reply with its own ID. On failure the entry is removed and nobody gets a reply, as today. Each waiting client holds a
slot (D1) until then.
- The cache is checked again under that mutex before a new upstream query starts, so a query that arrives while the reply
  is being stored does not ask twice.
- The key is M346's: queries that differ in type, class, flags or options do not join.
- Alternative: `golang.org/x/sync/singleflight`. Rejected: every waiting query would keep a goroutine.

**D5. `cca server` keeps one goroutine per admitted query.** Its work is a store read, so merging gains nothing. The read
gets a 3 s limit, the time after which a forwarder has given up; without it a hanging store would keep every slot.

**D6. A reply never waits.** Every reply of both processes is sent without blocking (`MSG_DONTWAIT`); when the socket's
send buffer is full, the reply is dropped. A blocking send can stop for seconds when the receiver's address does not
resolve, and with D3 it would stop the read loop.
- Replies to other clients can be dropped meanwhile, as they share the buffer; before this change they waited.
- Alternative: a write deadline. Rejected: it belongs to the whole connection, and a short one still stops the loop for
  its length on every packet.

**D7. One lost packet does not fail a shared query.** An upstream query has a 3 s limit. After 1 s without a matching reply
the same packet is sent once more on the same socket, with the same port and ID. If the time runs out, the clients that joined before the last packet was sent get no reply. Those that joined after
it were never asked for: they stay on the list, and one new upstream query (new port and ID) starts for them at once. Its
limit is 3 s after the first of them asked, so no client waits longer than 3 s. This repeats while such clients exist.
- Only a query that ran out of time is repeated. A refused connection or another error ends it for everybody, as today.
- There is still at most one upstream query per question at any time.
- Alternative: no sharing for clients that ask again. Rejected: it brings Problem B back.

**D8. Messages marked as answers are ignored.** Both processes check the QR bit of an incoming packet before they take a
slot, look in the cache or parse further. A DNS service answers questions only (RFC 1035 4.1.1).

## Failure cases

| Case | What happens |
|---|---|
| A client over its limit | Its extra queries get no reply; other clients are unaffected |
| All slots of one upstream in use | New uncached names for that upstream are dropped; cached names and the other upstream still work |
| One packet to or from the upstream is lost | It is sent again after 1 s and everybody who waits is answered (D7) |
| The upstream does not answer | No client gets a reply, and none waits longer than 3 s; clients that joined after the last packet get a new upstream query first (D7) |
| The store hangs | `cca server` gives up a query after 3 s and gets its slot back (D5) |
| The send buffer is full | The reply is dropped; the resolver asks again (D6) |
| The process stops while queries wait | The socket closes, the goroutines end within 3 s, as today |
| Very many client addresses at once | The total still holds; uncached lookups over it are dropped |

## Risks / Trade-offs

- [A limit drops real queries on a busy node] → 128 uncached lookups waiting at once for one container is far above what
  the workloads did; the drop is logged with its count.
- [Inline replies slow the read loop] → A UDP send takes microseconds and never waits (D6).
- [Containers whose traffic is translated to the node's address share that address's limit] → On a node, containers reach
  the forwarder with their own address; checked in the rollout (tasks.md 4.2).

## Migration Plan

`cca server` first, then the agents one at a time. Nothing is stored; rolling back restores the old behaviour.

## Decisions recorded during apply

- **2026-12-23, user: approved as one milestone** ("DNS — approved as one milestone"), "with separate tasks and regression
  tests for each", after the 45-minute worker load. No push or publishing until the tests, the isolated verification and
  the security review have passed and the disclosure sequence is agreed. This change stays uncommitted until both fixes
  are ready.
- **2026-12-23, main session, after the first hand-back:** D5's time limit and D6 were added (both raised by the
  `lead-developer`, D6 confirmed by measurement). M346's `TestDNSForwarder_WaitingQueriesHoldNoReplyBuffer` keeps 200
  queries of one client waiting, more than D2 allows for one upstream. It now sends 100 to each of the two upstreams; the
  number of queries, the measurement and the limit it checks are unchanged. This corrects tasks.md 2.3, which asked for an
  unchanged test.
- **2026-12-23, user, after review round 1: both added to M348.** D7: "resend the same query packet once after one second
  when the upstream exchange fails due to packet loss. Preserve the three-second overall limit and ensure concurrent
  clients can recover rather than inheriting a failed in-flight lookup." D8: "both DNS services must ignore packets marked
  as answers". The two tests that count upstream packets are adjusted for the second packet, "without weakening their
  assertions". The new query for late clients in D7 is the main session's reading of the second sentence.
- **2026-12-24, user, after review round 2: external total 512 -> 4096**, "a containment adjustment, not a complete fix for
  client fairness or DNS-flood degradation", with a test for the record of which clients a packet was sent for, the resource
  costs measured at the new total, and the main session's own checks. Both review rounds were used; these checks are not a
  review. Source addresses are M349.
- **2026-12-24, user: committed locally, released from a branch.** The branch starts at `v1.121.0-beta` and carries only the
  DNS fixes (M342, M343, M346, M348) and their tests, so the release does not wait for M336. Pushing, publishing, the
  disclosure and the Deploy Testbed run each need a separate approval. The log lines and the connection-tracking headroom
  are M350.
