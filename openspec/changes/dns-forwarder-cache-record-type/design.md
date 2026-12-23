# Design

## Context

See proposal.md for the motivation. Call tree: design/graphs/NETWORK_GRAPH.md section 5. `handleForwardedQuery`
reads the name with `parseDNSQuestionName`, which also returns the offset where the type and class begin, and ignores
that offset. `dnsCache.entries` is a map keyed by the lowercase name. The control plane DNS server already answers
AAAA correctly (no error, no records), so M342's fault is only in the forwarder. M343 is in that server:
`handleDNSQuery` checks that the type fits in the packet before reading it, but not before copying the question into a
reply (`queryPacket[12:queryNameEndOffset+4]`).

The change adds or alters no flow in design/runtime-invariant-flows.md. It reads and writes no store key.

## Goals / Non-Goals

**Goals:** a cached reply can only answer the question it was given for, and no query can stop a DNS process by being
too short.

**Non-Goals:** a different cache policy (times, size, eviction, negative replies), IPv6 service addresses.

## Decisions

**D1. The cache key is a struct of name, type and class.** `dnsCacheKey{queryName, queryType, queryClass}` replaces
the string key in `get`, `put` and `entries`. It is comparable, so the map lookup stays O(1).
- Alternative: a string such as `name|type`. Rejected: it hides the parts and needs formatting per query.
- Alternative: do not cache AAAA, or answer AAAA locally with no records. Rejected: it fixes one type only, and would
  be wrong for external names that have IPv6 addresses.

**D2. One helper reads the question, for both DNS processes.** `parseDNSQuestion(queryPacket) (dnsQuestion, bool)`
returns the name, type, class and end offset, or false when the packet is shorter than a header, the name is empty, or
the packet ends before the type and class. False drops the query, as an empty name already does today. The forwarder
builds its cache key from it; the server uses its end offset, so every later slice is inside the packet.
- Alternative: a `recover` in the query goroutine. Rejected: it hides the fault instead of rejecting the bad input.

**D3. The upstream choice stays by name only.** Every type for `*.cca.local` goes to the control plane.

**D4 (M346). Only the reply to our own query is accepted.** `forwardToUpstream` sends a copy of the query with a random
transaction ID from `crypto/rand` and reads until the existing 3 s deadline. It accepts a packet only when it is at
least a header long, has the response bit, carries that ID, and repeats the question (wire name without letter case,
type, class; `parseDNSQuestion`). Other packets are skipped, not treated as an error, so a wrong packet cannot make a
lookup fail. The client's ID is put back before replying, as today.
- The client's ID is not reused upstream: whoever starts a lookup would know it.
- Alternative: fail on the first mismatch. Rejected: one stray packet would then fail the lookup.

**D5 (M346). Replies are read whole.** The upstream read buffer is the largest UDP payload (65535 bytes); the client
query buffer stays as it is. The upstream already limits its reply to what the client's query allows.

**D6 (M346). A cached reply answers the same query.** The cache key becomes everything in the query that can change the
reply: the header after the ID, the folded wire name, type and class, and the bytes after the question (EDNS options).
A reply marked as cut (TC) or larger than 4096 bytes is relayed but not cached, so the 1000 entries hold at most 4 MiB.
- Alternative: parse EDNS and add presence, size and DO flag to the key. Rejected: more parsing of untrusted bytes, and
  the other header flags and options would still be shared by mistake.
- Cost: clients with different options use separate entries. Containers on a node normally send the same few forms.

## Failure cases

| Case | What happens |
|---|---|
| The upstream does not answer one type | As today: that query gets no reply, a warning is logged, nothing is cached; the other type is unaffected |
| The control plane is unreachable | Cached A replies still answer for up to 30 s, but AAAA queries get no reply, so lookups that ask for both can stall. After 30 s all service names fail, as today |
| Query cut off after the name | Dropped by the forwarder and by the server (D2) |
| Only wrong or malformed replies arrive | No reply to the client, a warning after 3 s, nothing cached; the agent keeps running (D4) |
| An upstream answers an error without repeating the question | Treated as no reply (D4), as Go's own resolver does |
| Cache full | As today: expired entries go first, then one arbitrary entry |

## Risks / Trade-offs

- [More queries to the control plane] Each AAAA query for a service name is now forwarded, because empty replies are
  not cached. → One small UDP exchange per lookup on the cluster network, answered without a store read. Task 3.2
  records the measured lookup time. Caching empty replies would be a separate change.
- [A name can use two cache entries] → The 1000-entry limit still bounds memory.

## Migration Plan

Replace the binary, restart `cca server`, then the agents node by node. The cache is in memory, so nothing is migrated. Rolling
back restores the old behaviour.

## Decisions recorded during apply

- **2026-12-23, user: approval and deployment order.** "I approve implementing M342 and M343 now, including deployment
  to `cca-iso`." The sequence on cca-iso, also from the user: preserve the current binary and configuration for
  rollback; install and restart the server; verify server health and DNS behaviour before going on; restart each agent
  individually, checking reconnection and health before the next; run the DNS regression tests, including incomplete
  queries and record-type variations; verify ordinary workloads and service discovery. The deploy cluster is not used
  for this validation.
- **2026-12-23, user: no publishing.** No push until the tests pass, the cca-iso verification passes, the
  security-sensitive changes are reviewed, and the release and disclosure sequence is agreed. Passing on cca-iso is the
  gate to resume M341, not an approval to publish.
- **2026-12-23, main session: the cache key holds the name in wire form** (refines D1; the requirement is unchanged).
  D1's dotted lowercase name is ambiguous. A query with a dot inside a label, or with a character that Unicode
  lowercasing folds to a letter (the Kelvin sign for `k`), got the key of a normal service name, so its reply was served
  to normal clients for up to 30 s. Reproduced in a test on the first version of the fix. The key is now the name's
  wire bytes with only ASCII A-Z lowercased. Both DNS processes compare names in ASCII only (RFC 4343), so a
  Kelvin-sign name no longer resolves to a service. A dot inside a label still resolves as the dotted name, but it is
  cached only under its own key. New tests: `TestDNSForwarder_LookAlikeNamesDoNotShareReplies` and
  `TestDNSServerMatchesNamesInASCIIOnly`.
- **2026-12-23, user: M346 joins this change** ("Go", to: "file the three bugs as one milestone, fix them in the
  M342/M343 change, and then update the agents on the three cca-iso nodes one at a time"). D4-D6 and their requirements
  were added then. The commits up to a2985074 were already pushed by the user, so the fix is to be released soon.
- **2026-12-23, main session: a waiting query holds no reply buffer** (refines D5; the requirements are unchanged). With
  one 65535-byte buffer per waiting query, about 900 queries/s to a silent upstream took a test process to 394 MB; the
  code before M346 stayed at 47 MB. A query now waits until its socket has a packet, then takes a buffer from a shared
  pool, reads, copies the accepted reply and returns the buffer. The number of waiting queries stays unlimited, as
  before M346.
