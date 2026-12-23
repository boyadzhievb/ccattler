# Proposal

Three DNS milestones, one change (milestones.md Phases 342, 343 and 346):
- **M342 — Name Lookups in Containers Stall for Seconds**
- **M343 — A Cut-Off DNS Query Crashes the Server**
- **M346 — Node DNS Trusts Any Upstream Reply** (added 2026-12-23, user decision; design.md D4-D6)

Position in the queue: ahead of the rest of M341 (user decision 2026-12-23: "Fix it"). M343 joined on 2026-12-23 (user:
"Plan everything in milestone or milestones"): both bugs are in how a DNS question is read.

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

**M343.** A DNS query that ends right after the name crashes `cca server`: `handleDNSQuery` slices four bytes past the
end of the packet (network/dns.go:150), and nothing recovers the panic. One 27-byte UDP packet is enough and no login
is needed. Anything that reaches UDP 15353 on the control plane can send it; by code reading, so can any container,
because the node's forwarder passes the query on. Reproduced on 2026-12-23 in a local test against the real
`DNSServer`.

**M346.** The security review of M342/M343 found three older faults in how a node handles its upstream's reply. Each was
reproduced in a local test on 2026-12-23:
- a reply shorter than two bytes crashes the agent;
- a reply is relayed and cached for up to 30 s without checking that it belongs to the query, so a forged one could
  send every container on the node to a wrong address (forging was not tried on a cluster);
- a reply over 512 bytes is cut without saying so, and a reply to a client that accepts large replies is cached for
  clients that do not.

## What Changes

- The forwarder's cache tells queries apart by name, record type and class. A cached reply answers only the same
  question.
- A query that ends before its type and class is dropped, because it has no complete question to answer or cache.
  Today it is passed to the upstream server.
- The control plane DNS server ignores such a query too, instead of crashing.
- A node accepts only a reply that matches the query it sent (its own random ID and the same question). Anything else is
  ignored while it keeps waiting for the real reply.
- Replies are passed on whole. A cached reply answers only the same query with the same options; replies marked as cut
  or over 4096 bytes are not cached.
- Unchanged: which upstream a name goes to, the 30 s maximum cache time, the 1000-entry limit, and that replies
  without an answer record are not cached.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `service-discovery`: three new requirements: a node's DNS answer always matches the record type asked for, and an
  incomplete query is ignored, by a node and by the control plane.

## Impact

- Code: `network/dns_forwarder.go`, `network/dns.go` and their tests; `design/graphs/NETWORK_GRAPH.md` sections 4 and 5.
- No store key, API, CLI flag or configuration changes. Agents (M342) and the server (M343) need the new binary and a restart.
- AAAA queries for `*.cca.local` now reach the control plane each time, since empty replies are not cached (design.md,
  Risks).

## Out of scope

- Caching empty or negative replies.
- IPv6 addresses for services.
- Rate limits or authentication for DNS queries.
- The rest of M341 (repeating 2.3 and 2.4), and re-measuring M336's startup times.

## Proven done by

- The Go tests named in the spec, which use real UDP sockets and fail on the base commit.
- A live check on cca-iso with the fixed agent: the lookups that took 5–15 s finish in under 1 s in the same two
  containers, and Airflow's task slot time is recorded again.
- A full Deploy Testbed run. It can be the shared closing run already planned for M336 and M341.

Not architectural: this is standard resolver behaviour (a DNS cache is keyed by name, type and class, RFC 1034/1035;
CoreDNS, which Kubernetes uses, does the same).
