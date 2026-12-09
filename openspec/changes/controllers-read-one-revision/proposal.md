# Proposal: Controllers Read Watched Prefixes at One Revision (M265)

Milestone: **M265 — Controllers Read Watched Prefixes at Different Revisions** (milestones.md Phase 265, bug bundle 1,
alone; user decision 2026-12-09). It delivers guarantee C1 of the draft consistency contract
([design/plans/reconciliation-consistency-contract.md](../../../design/plans/reconciliation-consistency-contract.md),
M269) and closes the same item in Phase 180 (HA Correctness).

## Why

`Runner.scanFactsForController` (controllers/runner.go:603) reads each prefix of a controller's `Watch()` list with
its own `ScanWithRevision` call, so one reconcile can combine store revisions and act on a state that never existed.
The M262 testbed check saw it on 2026-11-23: instance GC deleted a stopped instance and its `controller_stopped`
marker in one transaction (revision 4528), yet the scheduler then wrote unplaced facts for it (revision 4532). Its
cycle had read `observed/instance/` before the deletion and `derived/instance/` after it. No guard stops such a
commit, because the runner guards only keys inside the controller's own write domain (`appendInputKeyGuards`). The
scheduler reads 12 prefixes and the endpoint controller 5, so every multi-prefix controller is exposed.

## What Changes

- **One read for all watched prefixes.** The store interface gets a read that returns the facts of several prefixes
  at one store revision:
  - etcd: one read-only transaction with a range per prefix. etcd serves every read in a transaction at the same
    revision, in one round trip;
  - memory store: all prefixes read under one lock.
- **The runner uses it:** each reconcile attempt reads its controller's prefixes with one such read instead of one
  scan per prefix. Guards and commits are unchanged.
- **A limit, checked:** a read with more prefixes than etcd's per-transaction operation limit (128) is refused with
  an error. No controller has more than 12, and a test keeps every registered controller under the limit.
- **Every store implementation provides it:**
  - `security.AuthorizedStore` authorizes and audits each prefix as a scan does, and refuses the whole read if any
    prefix is denied;
  - `chaos.PartitionedStore` refuses it while partitioned;
  - `types.GuardedStore` inherits it;
  - two test doubles that implement the interface field by field get it too.
- **No compaction path:** the read is at the current revision, so no pinned older revision can be compacted between
  two prefix reads. This replaces the milestone text's "first scan, then `WithRev`, rescan when compacted" (design
  D1, approved by the user on 2026-12-09).
- **All or nothing, no fall-back:** the reported revision is the whole read's (etcd: the transaction's header). Any
  failure, including a response too large to deliver, fails the whole read with no facts. It never falls back to one
  scan per prefix.
- **Response size measured:** the scheduler's combined response is measured at 100 nodes and 10,000 instances
  (design D6).
- **Docs:**
  - CONTROLLER_DATA_FLOW_GRAPH and the authorized store's entries in AUDIT_GRAPH;
  - a new flow in design/runtime-invariant-flows.md (a reconcile reads one snapshot);
  - C1 marked done in the contract draft, and the M180 item ticked.

Out of scope:
- **C2 (M269):** a commit is still not failed when a read-only input changes after the read. Agent facts can change
  between the read and the commit, and only the write domain is guarded.
- **C3 absence guards and C6 leader fencing:** M180.
- **C4 unchanged writes:** M266 and M298, bundle 2.
- **Other multi-prefix readers:** `/api/status` reads (M175). Team streams already pin their snapshot (M296 D3/D4).

### How others do it

- **Kubernetes:** informer caches are consistent per resource type, not across types. Controllers tolerate the mix
  because every write is checked against the object's `resourceVersion`, and a stale decision fails with a conflict.
  CCattler guards only the write domain (C2 is open), so it can't rely on that yet.
- **etcd:** etcd itself offers the two snapshot tools named in the contract draft: a transaction's reads all see one
  revision, and `WithRev` reads an older revision until it is compacted.
- **Consul:** offers `consistent` reads per request, but no multi-key snapshot beyond a transaction.

One read-only transaction is the cheaper of the two etcd tools: one round trip instead of up to 12, and no
compaction case.

## Capabilities

### New Capabilities
- `reconciliation-consistency`: what a controller may rely on when it reconciles. M265 adds the first guarantee, a
  snapshot at one revision. M269 adds the rest of the contract.

### Modified Capabilities
None.

## Impact

- **Code:**
  - `store/store.go` (interface), `store/etcd.go`, `store/memory.go`;
  - `security/authorized_store.go`, `chaos/partitioned_store.go`;
  - `controllers/runner.go`;
  - test doubles in `agent/agent_test.go` and `integration/ha_resilience_test.go`.
- **Behaviour:** a reconcile can no longer see half of an atomic change. Each reconcile makes one store round trip
  instead of one per prefix. No store keys, API or CLI change.
- **Upgrade:** none. The read is served by every etcd version CCattler supports.

## How it is proven done

- **Failing tests first** (spec scenarios), recorded failing or not compiling on the base commit:
  - the runner never sees half of an atomic change;
  - the scheduler never writes unplaced facts for an instance GC removed;
  - both stores give one revision under a concurrent writer that changes two prefixes atomically;
  - a response too large to deliver fails the whole read;
  - the operation limit;
  - the authorized store checks every prefix;
  - a failed read commits nothing;
  - every controller fits the limit.
- **etcd:** the etcd store tests and the response-size measurement have the `etcd_integration` build tag, which CI
  doesn't run. The main session runs them against a local etcd binary and records the output and the measured size.
- **Checks:** `gofmt`, `golangci-lint` with both tags, `go test ./... -count=1`, and `-race` for store, controllers
  and integration.
- **Runs:** the push E2E run, and one full Deploy Testbed run on the final commit (job summary `full run`).
- **Review:** `code-reviewer` with its Codex adversarial review, `security-audit` (the authorized store gets a new read
  path), and the patterns review against design/Anti-pattern.md.
