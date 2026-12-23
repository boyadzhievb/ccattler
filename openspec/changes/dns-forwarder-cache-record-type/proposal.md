# Proposal

Milestone **M342 — Name Lookups in Containers Stall for Seconds** (product bug, milestones.md Phase 342). Position in
the queue: ahead of the rest of M341 (user decision 2026-12-23: "Fix it").

## Why

The DNS forwarder on every node caches replies by name only and ignores the record type. Most resolvers ask for the
IPv4 (A) and IPv6 (AAAA) address together. After the A reply is cached, the AAAA query for the same name gets that A
reply. The resolver discards the mismatch and waits for its timeout.

- Measured on cca-iso on 2026-12-22, in the Airflow worker and scheduler containers: `metadata-db` takes 0.007 s with
  A only, and 5.0–15.0 s with A and AAAA. `redis` takes 5.0 s with both.
- The forwarder answered `metadata-db.cca.local` AAAA with one answer; the control plane's DNS server sends none.
- External names are hit too: `example.com` AAAA got the two cached A answers.
- The code has been this way since M146 (commit c4a8f4f8, 2026-10-26).

It blocks M341: Airflow tasks hold their slots for about 133 s at about 8% of one CPU, so the worker sizing runs are
not representative.

## What Changes

- The forwarder's cache tells queries apart by name, record type and class. A cached reply answers only the same
  question.
- A query that ends before its type and class is dropped, because it has no complete question to answer or cache.
  Today it is passed to the upstream server.
- Unchanged: which upstream a name goes to, the 30 s maximum cache time, the 1000-entry limit, and that replies
  without an answer record are not cached.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `service-discovery`: two new requirements, that a node's DNS answer always matches the record type asked for, and
  that an incomplete query is ignored.

## Impact

- Code: `network/dns_forwarder.go` and its tests; `design/graphs/NETWORK_GRAPH.md` section 5.
- No store key, API, CLI flag or configuration changes. Agents need the new binary and a restart; the server does not.
- AAAA queries for `*.cca.local` now reach the control plane each time, since empty replies are not cached (design.md,
  Risks).

## Out of scope

- Caching empty or negative replies.
- IPv6 addresses for services.
- The control plane DNS server (`network/dns.go`), including its crash on a truncated query, found while writing this
  proposal. That is a separate bug, waiting for the user's decision.
- The rest of M341 (repeating 2.3 and 2.4), and re-measuring M336's startup times.

## Proven done by

- The Go tests named in the spec, which use real UDP sockets and fail on the base commit.
- A live check on cca-iso with the fixed agent: the lookups that took 5–15 s finish in under 1 s in the same two
  containers, and Airflow's task slot time is recorded again.
- A full Deploy Testbed run. It can be the shared closing run already planned for M336 and M341.

Not architectural: this is standard resolver behaviour (a DNS cache is keyed by name, type and class, RFC 1034/1035;
CoreDNS, which Kubernetes uses, does the same).
