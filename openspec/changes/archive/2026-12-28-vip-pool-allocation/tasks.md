# Tasks

## 1. Tests first
- [x] 1.1 Write the tests the spec names; record each failing on the old code (or say why it guards old behaviour)
  Files: `controllers/service_address_pool_test.go`, `api/status_service_address_test.go`,
  `cmd/cca/service_address_pool_cli_test.go`, `cmd/cca/command_status_networking_test.go`. Run on 8ee95ce4 code:
  - fail: `TestServiceAddressReuseAfterManyCycles` (cycle 254: 10.200.0.255), `TestServiceAddressPoolBounds` (all four
    pools), `TestServiceAddressKeptWhenPoolChanges` (10.50.0.3, not .1), `TestImpossibleStoredServiceAddressIsReplaced`
    (both), `TestReleasedServiceAddressIsReusedAfterItsRemoval` (.3, not the released .1),
    `TestFullServiceAddressPoolIsReported` (.3 in a /30, no reason), `TestStatusShowsServiceWithoutAddress` (not
    listed), `TestNetworkingTableShowsServiceWithoutAddress` (no reason), `TestUnusableServiceAddressPoolIsRefused`
    (all ten subtests: server started, init wrote files)
  - pass, guards of old behaviour: `TestFullServiceAddressPoolKeepsExistingAddresses` (the old code never changed an
    existing address), `TestServiceAddressAllocationWritesOnlyItsOwnFacts` (it wrote only VIP keys)
  - later change to the tests: only the body of the helper `newNetworkControllerForPool` (old constructor
    `NewNetworkControllerWithCIDR` removed, now parse and `NewNetworkControllerWithPool`); no assertion changed
  - existing test updated: `TestNetworkControllerWatchPrefixes` expects also `network/vip/unassigned/service/`; the
    controller reads the stored reasons to not rewrite them and to remove them

## 2. Implementation
- [x] 2.1 Pool type and bounded allocation (D1-D3), `determineNextVIPFourthOctet` removed
  `controllers/service_address_pool.go`, `service_address_assignment.go`; controller tests pass with `-race`.
- [x] 2.2 `cca server` and `cca init` refuse an unusable `--vip-cidr`
  `parseServiceAddressPoolFlag`; `TestUnusableServiceAddressPoolIsRefused` passes (10 subtests).
- [x] 2.3 Reason fact, attribution, status API, `cca get networking` (D4)
  `network/vip/unassigned/service/{svc}`; `TestFullServiceAddressPoolIsReported`,
  `TestStatusShowsServiceWithoutAddress`, `TestNetworkingTableShowsServiceWithoutAddress` pass; REASON column only
  when a service has no address.
- [x] 2.4 Impossible stored values (D5)
  `TestImpossibleStoredServiceAddressIsReplaced` passes (both).
- [x] 2.5 Check of the fences between two leaders, recorded here
  **Finding (2026-12-27): yes, it is possible; not fixed, needs a decision.**
  - Two leaders can overlap: the lease lasts 15 s and is renewed every 5 s (`controllers/leader.go:72,76`), expiry
    compares the holder's written clock with the taker's (`leader.go:165`), and a stalled leader learns of the loss
    only at its next renewal (`leader.go:242`). No controller transaction compares the lease.
  - A commit compares only the keys it writes (`controllers/runner.go:717`) and the scanned facts in the
    controller's write domain (`runner.go:760`). A key that did not exist at the scan is not compared, and nothing
    covers "no other service holds this address".
  - So two commits from different snapshots with disjoint change sets both succeed: A plans `x` = .1; then `x` is
    removed (or, with more than one cycle's change budget, is outside B's committed part) and `y` is declared; B,
    scanning before A commits, plans `y` = .1. Shown with a throwaway test (removed): both transactions returned
    true and the store held `x:10.200.0.1 y:10.200.0.1`.
  - A duplicate then stays: existing addresses are kept (D5). The old code had the same race (highest plus one).
- [x] 2.6 Graphs, `design/networking.md`, `design/etcd-schema.md`, `website/` (networking, troubleshooting, upgrading)
  Graphs NETWORK, CONTROLLER_DATA_FLOW, AUTHZ, OBSERVABILITY, SERVICE_KEY; `TestDocCrossCheck*` passes.

## 3. Verification
- [x] 3.1 Lint, unit tests with `-race`, integration package
  `gofmt -l .` empty; `golangci-lint run ./...` 0 issues; `go vet -tags ebpf ./...` clean; `go test -race -count=1`
  controllers, types, tenant, api, cmd/cca, security ok; `go test -count=1 ./integration/` ok (run alone).
- [x] 3.2 Main-session check of code against every requirement
  Read 2026-12-27: bounds, reuse only after the stored removal, kept addresses, reason, refusal at the start: as
  specified. The change-of-leader finding (2.5) confirmed in `leader.go` and `runner.go`; present before M213; goes to
  the user. Known limit: the text status of `cca run` does not list services that wait for an address.
- [x] 3.3 cca-iso with a small pool: full, release, reuse; existing addresses unchanged
  2026-12-27, build 385deb787968, commit 3eb05a93, server only (agents 68b32b73604b), pool `10.196.0.0/24`:
  - old server, 240 services more: `10.196.0.256` to `.268` stored, `ip addr add` refused on the nodes in every pass;
  - new server on that full pool: the 13 impossible values removed with a warning, reason shown and logged once each,
    none of the 242 other addresses changed (also `.255`, which works on an interface);
  - `--vip-cidr 10.196.0.0/31` refused, exit 1; with `/23` the 13 got `10.196.1.0` to `.12`, nothing else changed, no
    more errors on the node;
  - back on the full `/24`: three services waited, two were removed, two of the three got exactly the released `.33`
    and `.228`, no address twice; `whoami` answered 118 of 118 requests during it, server restart included.
  - There is no command that deletes a service (M206), so the test services were removed in the store with a small
    program; the help text "delete a service" was corrected to "a larger pool".
- [x] 3.4 Independent review (correctness, patterns with data structures, security)
  2026-12-27 on be248344: all three approve, no finding. Codex failed once and gave no result. The change-of-leader gap
  (2.5) is worse than first recorded, confirmed with real nft: see the entry under M180 in `milestones.md`.
- [x] 3.5 Full Deploy Testbed run (user) **Passed 2026-12-27: run 52145298232 on a628071a**, run kind `full`, default workloads, no check group skipped, eBPF; replay 22 cases, 51 passed, 0 failed, 0 skipped.
