# Proposal

**M348 — DNS Hardening, Second Part** (milestones.md Phase 348). Two problems in the DNS service of the nodes and of
`cca server`, older than M342, M343 and M346, found on 2026-12-23 by M346's security review and reproduced.

## Why

**Problem A: no limit on queries handled at once.** Both DNS processes start a goroutine for every packet, so one client
can make their memory use grow without a bound.

**Problem B: identical waiting queries each ask the upstream.** A node should have one upstream query waiting per question,
as resolvers usually do (RFC 5452, section 5).

**Problem C: messages marked as answers are handled as questions.** Found in review round 1; older than this change.

The measurements for all three are kept outside the repository until the fixes are released.

## What Changes

- Both DNS processes handle a limited number of queries at once, in total and per client address. A query over a limit
  is dropped without a reply; resolvers retry.
- A node answers from its cache without using that limit, so cached names keep working under load.
- Identical queries that wait at the same time share one upstream query.
- A node sends an upstream query again once after 1 s, so one lost packet does not fail everybody who waits for it.
- Both DNS processes ignore messages that are marked as answers.
- Unchanged: what is answered, cached and forwarded, the 3 s time limit, and all requirements of M342, M343 and M346.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `service-discovery`: five new requirements.

## Impact

- Code: `network/dns_forwarder.go`, `network/dns.go`, one new file for the limit, tests, NETWORK_GRAPH.md sections 4-5.
- No store key, API, CLI flag or configuration changes. `cca server` and the agents need the new binary and a restart.

## Out of scope

- DNS over TCP on the nodes. Changes to what containers may send. Rate limits by time. Merging queries in `cca server`.

## Proven done by

- The Go tests named in the spec, over real UDP sockets; those for the two problems fail on the base commit.
- The rollout on cca-iso with M342's and M346's live checks, and a full Deploy Testbed run (may be shared).

Not architectural: both are usual resolver behaviour (dnsmasq and unbound limit concurrent queries; unbound and CoreDNS
merge identical ones).
