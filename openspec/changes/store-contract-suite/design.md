# Design: Store Contract Suite (M304)

## Context

See proposal.md (Why). Current state the approach depends on:

- **Backends.** `store.StateStore` has two backends: `MemoryStore` (`store/memory.go`) and `EtcdStore`
  (`store/etcd.go`); `design/graphs/EXTENSIBILITY_GRAPH.md` §State Store lists both.
  - `cca server` and `cca agent` pick one with `--store memory|etcd`. The flag is defined in
    `cmd/cca/daemon_flags.go:111`; an `--endpoints` value implies `etcd`.
  - The value is checked twice, at `command_server.go:247` and `command_agent.go:133`, and acted on in
    `createStateStoreFromServerConfig` (`cmd/cca/helpers.go:161`). Any value other than `etcd` falls through to
    memory there.
  - `"memory"` and `"etcd"` are raw strings in about 15 places in `cmd/cca/`.
- **Decorators.** `AuthorizedStore`, `PartitionedStore` and the job-marker guard wrap a backend. They are not
  selectable backends.
- **Existing etcd tests**, all behind `etcd_integration` and run by no workflow, use three different setups:
  - `store/etcd_test.go` and `integration/snapshot_read_size_test.go` expect a running etcd at `ETCD_ENDPOINT` or
    `localhost:2379`.
  - `security/token_signing_key_etcd_test.go` and `cmd/cca/cluster_pki_etcd_test.go` each start their own etcd from
    `ETCD_BIN` (or `etcd` on `PATH`) and fail when there is none.
- **Precedent.** The runtime conformance suite (`runtime/conformance_test.go`) has a case table run per
  implementation through a factory. Its list of implementations is kept by hand, and containerd's run skips when
  containerd is missing. Both are things the new rule forbids.
- **CI.** `test` is a required status check on `master` (also `lint`, `audit` and others). Its job runs
  `go test -race -short -count=1 -timeout=5m ./...`. `lint` runs `golangci-lint run` without build tags, so the
  tagged files are never linted.
- **Clusters.** They install etcd from distribution packages (`deploy/ansible/roles/common/tasks/main.yml:136`). The
  Go client is `go.etcd.io/etcd/client/v3` v3.7.2.

No flow in `design/runtime-invariant-flows.md` changes. The suite proves guarantees that Flow 38 (a reconcile reads
one snapshot) and every watch consumer rely on.

## Goals / Non-Goals

**Goals:**
- One store contract, stated in `fact-store-contract` and proven by one suite on every backend production can select.
- The backend list in one place, read by the daemons, the store selection and the suite.
- One etcd test harness for the whole module, run in a required CI check.

**Non-Goals:**
- Changing any backend's behaviour beyond D7, which the user decided. Other mismatches the suite finds are recorded
  and go to the user (D8), not fixed here.
- A generic contract framework shared with M306–M309: each component builds its own suite to the same rule.

## Decisions

### D1. The backend list is typed and lives in `store`

`store/backends.go`:
- `type Backend string`, with constants `BackendMemory = "memory"` and `BackendEtcd = "etcd"`.
- `Backends() []Backend` returns them in a fixed order.
- `ParseBackend(name string) (Backend, error)`. Its error names the value and lists the accepted ones
  (`unknown store backend "sqlite" (accepted: memory, etcd)`).

Production reads it:
- Both flag checks call `ParseBackend`, which replaces the two duplicated `!= "memory" && != "etcd"` checks.
- The `--store` help text is built from `Backends()`.
- `createStateStoreFromServerConfig` switches on the typed value and returns an error for any other value, instead
  of falling through to memory.
- The other comparisons in `cmd/cca/` use the constants.

The suite reads the same `Backends()`. A backend the daemons accept therefore cannot go without a contract run, and a
harness cannot outlive its backend.

*Alternative rejected:* a constructor registry (name → factory), like `network/dataplane_registry.go`. Building an
`EtcdStore` needs the PKI and TLS resolution in `cmd/cca`. A registry would have to move that into `store` or pass a
configuration bag through, and the coverage check needs only the names.

*Alternative rejected:* finding implementations by scanning source for types that implement `StateStore`. The user
excluded this explicitly. It would also count decorators and test fakes.

### D2. The suite: a case table, one harness per backend

`store/contract_test.go` (untagged):
- `storeContractCases`: a list of named cases, each a function of a case context `contractT` and a harness. The case
  names are the ones the spec cites.
- `storeContractHarnesses`: a map from `Backend` to a harness. A harness can:
  - `open` a fresh, isolated store;
  - `compactThrough` a revision;
  - declare `supportsLeases`, and when true its `shortestLeaseTTL` (D7);
  - fill a watch past its channel.
- `TestStoreContract` runs every case on every registered harness as `TestStoreContract/<backend>/<case>`.
- The memory harness registers itself in this file.

`store/contract_etcd_test.go` (tagged) registers the etcd harness:
- `open` starts a real etcd through the D3 harness and returns an `EtcdStore` on it.
- `compactThrough` calls etcd's compaction.

Each case gets its own etcd, so a compaction or a lease cannot reach another case. Startup costs about one second per
case; the time is recorded in task 3.3, and if it is too slow the cases share one etcd per package run, keeping
compaction cases isolated.

Memory's `compactThrough` writes enough events under a scratch prefix to evict the history before the revision. That
is how compaction happens in the memory store: the history ring holds 4096 events.

`TestStoreContractCoversEveryBackend` is tagged, so it runs where both harnesses are compiled, in CI's tagged `test`
job. It compares `Backends()` with the map's keys in both directions, using a check function that takes both lists,
so the failure sub-cases can pass a fake backend or harness.

*Alternative rejected:* passing `*testing.T` to cases, as the runtime suite does. D6 has to run a case and observe
that it failed without failing the test. `testing.TB` cannot be implemented outside the `testing` package, so cases
take a small interface `contractT` (`Helper`, `Errorf`, `Fatalf`, `Logf`, `Cleanup`, `Context`). `*testing.T`
satisfies it, and so does D6's recorder.

### D3. One etcd harness, in a tagged package (an exception to a code rule; approved by the user 2026-12-10)

The user's conditions:
- every source file in `store/etcdtest` carries the `etcd_integration` build constraint;
- only test files import the package;
- ordinary production builds exclude it;
- the tagged CI job exercises it.

Task 2.9 writes these into `design/Anti-pattern.md`, and the patterns review in 3.4 checks each one.

Package `store/etcdtest`, every file tagged `//go:build etcd_integration`:
- `Start(tb testing.TB, options ...Option) *Server` starts one single-member etcd on loopback ports, with a
  `t.TempDir()` data directory, and waits until it answers.
- The `Server` gives its client URL and a client. `t.Cleanup` kills the process and waits for it to exit.
- Options cover what today's callers need: TLS serving and client CA files for `cmd/cca`'s PKI tests, and a name.
- The binary comes from `ETCD_BIN`, else `etcd` on `PATH`. A missing binary fails the test with a message naming
  `ETCD_BIN`; it never skips. `resolveEtcdBinary` takes the lookups as parameters so this can be tested.
- These callers move to it:
  - `store/etcd_test.go`;
  - `store/etcd_snapshot_read_test.go`;
  - `integration/snapshot_read_size_test.go`, which then no longer needs a running etcd;
  - `security/token_signing_key_etcd_test.go`;
  - `cmd/cca/cluster_pki_etcd_test.go`.

  Their own start-up and port helpers are deleted. M270 uses the same package.

**The rule this bends:** `design/Anti-pattern.md` says "Test-only helpers live in `_test.go` files". A `_test.go`
file cannot be imported from another package, and five packages need the harness, so the alternatives are
duplicates or an importable package.
- The build tag keeps the package out of every production build: `go build ./...` and the release builds never
  compile it.
- Kubernetes (`k8s.io/apiserver/pkg/storage/testing`, `etcd3/testserver`) and Vault (`sdk/physical`'s
  `ExerciseBackend`) do the same.
- The exception is narrow and goes in `design/Anti-pattern.md`: an importable package is allowed for a test
  harness only when every file carries a test-only build tag and a test is its only caller.

*Alternatives rejected:*
- One external etcd started by a script, with tests sharing it through `ETCD_ENDPOINT`. Compaction is store-wide,
  and `go test ./...` runs packages in parallel, so one package's compaction case would compact watches other
  packages are using. Local runs would also need manual setup.
- A copy of the harness per package. The user asked for one harness.
- Embedded etcd (`go.etcd.io/etcd/server/v3/embed`). It would add the whole etcd server module graph to `go.mod`
  (more for govulncheck and Trivy to scan, and longer builds), and it tests a build of etcd that clusters do not run.

### D4. CI uses a pinned etcd release, matched to the clusters

- In `test.yml`'s `test` job, a step downloads `etcd-v<version>-linux-amd64.tar.gz` from etcd's GitHub release,
  checks its SHA-256 against a value pinned in the workflow, and exports `ETCD_BIN`.
- The version is the one the deploy cluster's distribution package runs. It is read on the deploy control-plane VM
  in task 1.1 and recorded with the hash. The test step becomes
  `go test -race -short -count=1 -timeout=10m -tags etcd_integration ./...`, a superset of today's run, so nothing
  that ran before stops running.
- The `lint` job adds `golangci-lint run --build-tags etcd_integration`.
- The `test` job is already required, so the etcd tier becomes required with no change to branch protection (the
  user's rule: change CI through workflow files, not admin commands).

*Alternative rejected:* the runner's `etcd-server` package. Its version follows the Ubuntu runner image, not the
clusters, and changes when GitHub updates the image.

### D5. What the suite covers, and what happens to today's tests

The cases are the spec's scenarios (`fact-store-contract`). For each existing test:
- **It moves.** A store-agnostic test becomes a contract case, and its old copy is deleted. This covers the cases in
  `store/conformance_test.go`, `store/memory_test.go` and `store/etcd_test.go` that the spec covers, plus
  `TestMemoryStoreTransactionUnchangedPutBumpsRevision`.
- **It stays.** An implementation-specific test stays where it is, with its reason. Examples: the history ring's
  wraparound, etcd key-prefix isolation, the etcd write limiter and snapshot-read size tests, and the memory replay
  test of `fact-store-watches`, whose requirement is about the memory store.

Task 2.1 records the full mapping. A moved test's contract case must check everything the old test checked, and the
reviewer verifies this.

### D6. Known gaps are strict entries

- `storeContractKnownGaps` lists entries of {backend, case, milestone, reason}.
- For an entry, the runner runs the case against a recorder implementing `contractT`. `Fatalf` ends the case
  through `runtime.Goexit` in its own goroutine, as `testing` does.
  - If the recorder saw a failure, the sub-test passes and logs `known gap (M305): <reason>`.
  - If it saw none, the sub-test fails: `known gap … now passes on <backend>: remove the entry`.
- An entry without a milestone, or naming an unknown case or backend, fails `TestStoreContractKnownGapsAreStrict`.

The entry known before apply is `OverflowMarkerReachesIdleWatcher`, on `memory` and on `etcd`, for M305.

### D7. Leases: full support, or a store that says it has none (user decision 2026-12-10)

**The interface allows a store without leases.** `GrantLease` "Returns 0 for stores that do not support leases"
(`store/store.go`), and `MemoryStore` says it does not enforce expiry. Full lease support is therefore not mandatory
for every backend.

**The memory store claims a capability it doesn't have** (`store/memory.go:577-595`):
- `GrantLease` returns a non-zero ID and advances the store revision.
- `RenewLease` returns 900 for any ID.
- `PutWithLease` ignores the lease.

The keyring replica reporter (`security/envelope_codec.go:257-285`) then treats that ID as a real lease: on the next
tick it renews it, and the renewal "succeeds".

**The user's decision:**
1. `MemoryStore.GrantLease` returns 0 when leases are unsupported, without advancing the revision.
2. The suite covers both kinds of backend. etcd must pass the TTL expiry, renewal and revocation cases, and the
   memory store must correctly report that it has no leases.
   - Each harness declares `supportsLeases`.
   - Case `LeaseSupportMatchesDeclaration` checks the declaration against what `GrantLease` returns, so a backend
     cannot drop to "no leases" unnoticed.
   - The expiry, renewal and revoke cases run on backends declared with leases; `NoLeaseSupportIsReported` runs on
     those declared without.
3. The keyring replica reporter handles a store without leases. On a 0 grant it writes the report as a plain fact,
   never calls `RenewLease` with an ungranted ID, and logs once that the report has no expiry on this store. On a
   memory store, the report cannot outlive its replica, because the store lives in the same process.
4. No lease implementation is added to the memory store in M304, and no bug milestone is filed for it. Full lease
   support in the memory store may come later as an optional parity enhancement, only if a concrete need appears.

**Added by me; the user decides at task 1.7:** case `UngrantedLeaseIsRefused`. `RenewLease` and `PutWithLease` with
a lease ID the store never granted must return an error. etcd does this. The memory store today accepts any ID
(`RenewLease` returns 900, and `PutWithLease` writes without the lease), so it is expected to fail on `memory`. At
the stop point the user decides between changing those two methods and making the case a known gap.

### D8. Anything else the suite finds stops the work

When a case fails on a backend, the failure is classified first (CLAUDE.md, "Classify a failed check").
- A test bug is fixed in the test.
- A product mismatch is recorded in tasks.md, and work stops for the user's decision. The default proposal is a
  strict known-gap entry plus its own bug milestone. No mismatch is fixed silently, and no case is weakened to pass.

## Store keys

The suite writes no production key. Its cases write only under per-case prefixes in a fresh memory store or a
per-case etcd, so there are no other writers to fence.

The keyring replica reporter (D7, point 3) writes `observed/keyring/replica/{node}` as before:
- Only that replica writes its own key, so there is a single writer per key.
- The change only decides whether a lease is attached, so the writers and the fencing are unchanged.
- The output is one put per tick, as before.

## Failure cases

| Case | What happens |
|---|---|
| No etcd binary locally, with the tag | Each etcd test fails with "set ETCD_BIN or put etcd on PATH". Without the tag, the memory cases run. |
| etcd does not answer within the start timeout | The test fails, naming the client URL and etcd's last error. The process is killed in cleanup. |
| Download hash mismatch in CI | The install step fails before any test runs. |
| A case fails on one backend only | It is a contract mismatch, handled by D8. |
| A known gap is fixed (for example by M305) | Its entry fails the suite until it is removed, in the fixing milestone's change. |
| A new backend is added to `Backends()` | The tagged coverage test fails until it has a harness. |
| A port taken between choosing and starting etcd | etcd fails to start, and the harness reports its stderr. A retry with new ports is allowed once, and logged. |

## Risks / Trade-offs

- [Per-case etcd start-up lengthens the `test` job] → measured in task 3.3. The timeout goes to 10 minutes. D2 has
  a fallback: one etcd per package run, with compaction cases isolated.
- [The suite finds many mismatches at once] → D8 stops the work and asks; M304 never turns into a set of store fixes.
- [Lease expiry cases are slow (etcd's minimum TTL is a few seconds)] → one short TTL per case, and the expiry
  cases are few.
- [A pinned etcd version drifts from the clusters'] → the version and hash sit in one place in `test.yml`.
  `design/TESTING.md` says to update them when the clusters' distribution moves.
- [The D3 exception grows into general test-helper packages] → the exception text requires a test-only build tag on
  every file and only test callers, and the patterns review checks it.

## Migration Plan

Mostly tests and CI. The product changes are small:
- typed backend names in `cmd/cca`, which keep the same accepted values;
- the memory store's 0 lease grant;
- the keyring reporter's handling of it.

Clusters run etcd, so their reports stay leased as before and nothing is migrated. On `cca run` (memory store), a
report written by an older build carries no lease either, because the memory store never attached one. Rollback is
a revert.

## Decisions with the user

- **2026-12-10, the user:** D3 approved, with the four conditions listed in D3.
- **2026-12-10, the user:** D7 revised.
  - The memory store reports that it has no leases (0 grant, no revision advance).
  - The suite covers both lease kinds, and the keyring reporter handles the unsupported kind.
  - No lease implementation in M304, and no M310 bug milestone.
  - The stop point at task 1.7 stays: every mismatch on both backends is reported before any decision about other
    production changes.
- **2026-12-10, the user:** the revised proposal is approved ("yes"). Specs and design are frozen for apply.
- **2026-12-10, the user ("In m304"), at the task 1.7 stop point:** the three undecided mismatches are fixed in
  M304, with no known-gap entries and no new milestones.
  - The memory store delivers events in revision order under concurrent writers (task 2.10). The suite found it, it
    fails intermittently, and it cannot be a strict gap.
  - `EtcdStore` returns `ErrTransactionTooLarge` over the total operation limit (task 2.11).
  - The memory store refuses lease IDs it never granted (task 2.3).

  The spec is unchanged: it already requires all three. The product changes beyond D7 are these three.
- **2026-12-10, the user ("Yes"), before the first push of section 2:**
  - `TestSchedulerSnapshotReadSizeAtScale`, the M265 measurement at 10,000 instances, never converges under `-race`
    (305 s; the same on base fe20385) and passes in about 19 s without it. Its file is excluded from race builds
    (`etcd_integration && !race`), and the `test` job runs it in its own step without `-race`. It still runs on every
    push.
  - The etcd case `ResyncAfterCompactionConverges` failed 3 of 10 runs. etcd's forwarder drops events from a
    catch-up burst when the channel is full, and the owed marker never comes once the writer stops: the M305 gap. The
    case's writer now keeps fewer events in flight than the watch channel holds, so the case tests compaction recovery
    alone. Overflow on an idle store stays covered by the M305 gap case on both stores.
  - M305 gains a requirement: once the gap is fixed, the same case with a writer that has no limit converges on both
    stores.
- **2026-12-10, main session (implementation detail, no spec change):** D2's harness map is keyed by the backend's
  name (`"memory"`, `"etcd"`), not the `store.Backend` type. The cases then compile and run on the base commit,
  before D1 exists, which tasks 1.3 and 1.7 need. The coverage test (1.5) compares the names from `store.Backends()`
  with the harness names, so the check in both directions is unchanged.

## Open Questions

- The etcd version and SHA-256 pinned in CI are read on the deploy cluster in task 1.1. They don't change the
  approach.
