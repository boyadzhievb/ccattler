# Design

## Context

See proposal.md for the motivation. Call tree: design/graphs/NETWORK_GRAPH.md section 5. `handleForwardedQuery`
reads the name with `parseDNSQuestionName`, which also returns the offset where the type and class begin, and ignores
that offset. `dnsCache.entries` is a map keyed by the lowercase name. The control plane DNS server already answers
AAAA correctly (no error, no records), so the fault is only in the forwarder.

The change adds or alters no flow in design/runtime-invariant-flows.md. It reads and writes no store key.

## Goals / Non-Goals

**Goals:** a cached reply can only answer the question it was given for.

**Non-Goals:** a different cache policy (times, size, eviction, negative replies), IPv6 service addresses.

## Decisions

**D1. The cache key is a struct of name, type and class.** `dnsCacheKey{queryName, queryType, queryClass}` replaces
the string key in `get`, `put` and `entries`. It is comparable, so the map lookup stays O(1).
- Alternative: a string such as `name|type`. Rejected: it hides the parts and needs formatting per query.
- Alternative: do not cache AAAA, or answer AAAA locally with no records. Rejected: it fixes one type only, and would
  be wrong for external names that have IPv6 addresses.

**D2. One helper reads the question.** `parseDNSCacheKey(queryPacket) (dnsCacheKey, bool)` returns the key, or false
when the name is empty or the packet ends before the type and class. False drops the query, as an empty name already
does today.

**D3. The upstream choice stays by name only.** Every type for `*.cca.local` goes to the control plane.

## Failure cases

| Case | What happens |
|---|---|
| The upstream does not answer one type | As today: that query gets no reply, a warning is logged, nothing is cached; the other type is unaffected |
| The control plane is unreachable | Cached A replies still answer for up to 30 s, but AAAA queries get no reply, so lookups that ask for both can stall. After 30 s all service names fail, as today |
| Query cut off after the name | Dropped (D2) |
| Cache full | As today: expired entries go first, then one arbitrary entry |

## Risks / Trade-offs

- [More queries to the control plane] Each AAAA query for a service name is now forwarded, because empty replies are
  not cached. → One small UDP exchange per lookup on the cluster network, answered without a store read. Task 3.2
  records the measured lookup time. Caching empty replies would be a separate change.
- [A name can use two cache entries] → The 1000-entry limit still bounds memory.

## Migration Plan

Replace the agent binary and restart the agent, node by node. The cache is in memory, so nothing is migrated. Rolling
back restores the old behaviour.

## Decisions recorded during apply

None yet.
