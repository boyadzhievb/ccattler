# Proposal: Store Contract Suite (M304)

## Why

The fact store has two implementations: `MemoryStore` (tests and `cca run`) and `EtcdStore` (every cluster). They
are meant to behave the same, and nothing checks that they do:
- `store/conformance_test.go` runs only against the memory store.
- The 20 tests in `store/etcd_test.go` need the `etcd_integration` build tag, and no workflow sets it.

The mismatches show up later as bugs. M298 (replay dropped events) and M266 D3 (transactional unchanged puts) were
both the memory store behaving differently from etcd. Reading the code for this proposal found another. The interface
allows a store without leases ("Returns 0 for stores that do not support leases"), and the memory store doesn't
enforce them. Yet its `GrantLease` returns a non-zero lease ID and advances the revision, so it claims a capability it
doesn't have, and the keyring replica reporter then treats that ID as a real lease.

User decision 2026-12-10: this goes next, ahead of bug bundle 3, as a deliberate exception to bugs first. It is
infrastructure that catches mismatches between implementations before they become more bugs.

## What Changes

- **The rule** (CLAUDE.md, `design/TESTING.md`): a component with replaceable implementations has one contract suite.
  It runs against every implementation production can select, not only the test stand-in.
  - The list of implementations comes from the production wiring, never from a hand-kept list or a source grep.
  - The suite checks externally observable guarantees. Two implementations can agree and both be wrong, so agreeing
    with each other is not enough.
  - A known gap is an explicit, strict entry that names its milestone: the case still runs, and the suite fails
    when the gap closes and the entry is still there.
- **One store backend list in production.** The accepted `--store` values (`memory`, `etcd`) become typed constants
  in `store`, read by the server and agent flag checks and by the store selection. Today these are raw strings in
  about 15 places, with two separate validity checks.
- **One store contract suite**, `TestStoreContract`, run against every backend in that list. It covers:
  - reads, writes and their errors, revisions, scans, and snapshot reads;
  - transactions and compares, including unchanged puts, compare-and-swap conflicts between concurrent writers, and
    the operation limit;
  - watches, including ordering under concurrent writers, replay from a revision, overflow, compaction, and
    recovery by rescan (M269 guarantee C8);
  - leases: a backend either supports them fully (TTL expiry, renewal, revocation; etcd) or reports that it has
    none (memory), and each harness declares which;
  - behaviour after `Close`.

  The memory-only tests in `store/conformance_test.go` and the duplicated cases in `store/etcd_test.go` move into it.
  A coverage test fails when a backend in the list has no contract harness, or when a harness names a backend
  production does not accept.
- **One etcd test harness**: a real single-member etcd, started per test from the `ETCD_BIN` binary (or `etcd` on
  `PATH`), on loopback ports and a temporary data directory. A missing binary fails the test; it never skips.
  - The harness replaces today's three setups: `security/` and `cmd/cca/` each start their own etcd, and
    `store/etcd_test.go` and `integration/snapshot_read_size_test.go` expect one already running at `ETCD_ENDPOINT`.
  - M270 reuses it later.
- **CI**: the required `test` job installs a pinned etcd release (SHA-256 checked) and runs
  `go test -race -short -tags etcd_integration ./...`. This makes `etcd_integration` part of a required check
  without changing branch protection. The `lint` job also lints the tagged files, which no job lints today.
- **The memory store says it has no leases** (user decision 2026-12-10, D7): `GrantLease` returns 0 without
  advancing the revision. The keyring replica reporter writes its report as a plain fact on such a store, and never
  renews a lease the store didn't grant.
- **Known gaps found by the suite** are recorded as strict entries, and none is fixed silently:
  - The idle-store overflow marker, on both stores, is M305.
  - Anything else the suite finds stops the work at a recorded point (task 1.7), and the user decides what
    production code changes.

Out of scope:
- System-level real-etcd tests (server restart recovery, several controllers together, the full lifecycle): M270,
  which keeps them.
- The other replaceable components: the network data plane (M306), storage (M307), cloud (M308) and key providers
  (M309).
- Retrofitting the runtime conformance suite (hand-kept list, skips without containerd) to the new rule.
- Fixing the M305 gap.
- Lease expiry in the memory store: a possible parity enhancement later, only if a concrete need appears. It is not
  filed as a bug, because the interface allows a store without leases.
- Decorators that wrap a store (`AuthorizedStore`, `PartitionedStore`, the job-marker guard): they are not backends
  `--store` can select.
- HA and multi-member etcd.

## How others do it

- **Kubernetes:** `k8s.io/apiserver/pkg/storage/testing` holds one storage test suite (`RunTestGet`, `RunTestList`,
  watch tests and more), run against both the etcd3 store and the watch cache. Integration tests need a real etcd
  binary, installed at a pinned version by `hack/install-etcd.sh`, and start it themselves.
- **Vault:** `sdk/physical` exports `ExerciseBackend` and `ExerciseBackend_ListPrefix`. Every storage backend's tests
  call them against a real instance of that backend.
- **Container ecosystem:** CRI implementations are validated by `critest` (cri-tools) and CSI drivers by `csi-sanity`.
  These are shared suites that every implementation must pass, the role the runtime conformance suite plays here.

All three keep the shared suite in a package that tests import, and run it against the real backend, not a fake. The
same applies here: the etcd harness lives in a tagged package (see design D3), and CI runs a real etcd.

## Capabilities

### New Capabilities
- `fact-store-contract`: the guarantees every fact store backend gives its callers (reads and writes, revisions,
  transactions, watches, compaction, leases, closing), and that every backend production can select is proven
  against them by one suite.

### Modified Capabilities
- `fact-store-writes`: the requirement "The memory store treats unchanged puts in transactions as etcd does" moves
  into `fact-store-contract`, where it holds for every backend and is proven on both (no requirement is weakened).
- `secret-keyring`: adds that the keyring replica report relies only on a lease the store granted.

## Impact

- **Code:**
  - `store/` gets typed backend names and a list of them, plus contract test files (untagged for the memory store,
    tagged for etcd) and the etcd harness. `store/memory.go`: `GrantLease` returns 0 without advancing the revision.
  - `security/envelope_codec.go`: the keyring replica reporter handles a store without leases.
  - `cmd/cca/` (`daemon_flags.go`, `command_server.go`, `command_agent.go`, `helpers.go`, `store_config.go`,
    `server_secret_keys.go`): the backend names are read from that list.
  - The tests in `security/`, `cmd/cca/` and `integration/` that start or expect an etcd move to the harness.
- **CI:** `.github/workflows/test.yml` (`test` and `lint` jobs). It downloads the etcd release from GitHub.
- **Docs:** CLAUDE.md (the rule, one bullet); `design/TESTING.md` (contract suites, how to run the etcd tier
  locally); `design/graphs/CI_GRAPH.md` and `EXTENSIBILITY_GRAPH.md`; milestones.md (M304's phase).
- **Dependencies:** none new in `go.mod`. The etcd server binary is a CI and test download, not a module.
- **Proof of done:**
  - Every contract case runs green on both backends in the `test` job of a push run, apart from the strict
    known-gap entries.
  - Each new case is first recorded failing or not compiling on the base commit.
  - The coverage test fails when given a backend without a harness.
  - The full Deploy Testbed run that closes the milestone.
  - There is no deploy-cluster check by hand, because the change does not alter cluster behaviour. The typed backend
    names are covered by the existing flag tests, and the closing run starts every daemon with `--store etcd`.
