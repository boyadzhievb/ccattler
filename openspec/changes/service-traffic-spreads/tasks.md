# Tasks

## 1. Tests first
- [ ] 1.1 Write the Go tests the spec names; record each failing on the old code, or say why it guards old behaviour
- [ ] 1.2 Record E2E run 52145267728 as the failing run of `deploy-run:network-before-init`, the cause strongly supported, not directly proven

## 2. Implementation
- [ ] 2.1 Random choice in the nftables and iptables service rules, and in the iptables sticky first choice (D1)
- [ ] 2.2 `shadow_dataplane.go` compares with the new rule text; existing tests that name `numgen inc` updated, reason recorded
- [ ] 2.3 The E2E check makes up to five connections per round under one shared deadline, then the slow sample (D4); saves rules and answers on failure; its self-tests extended; limit unchanged
- [ ] 2.4 Docs: `design/dsl-reference.md`, `design/TESTING.md`, network graph, website networking and upgrade pages

## 3. Verification
- [ ] 3.1 gofmt, golangci-lint, vet with `ebpf`, unit tests with `-race`, integration package alone, doc tests
- [ ] 3.2 Main-session check of the code against every requirement; findings recorded here; the iptables rewrite gap measured
- [ ] 3.3 cca-iso with nftables and with iptables: connections one or more seconds apart reach every instance
- [ ] 3.4 Independent review: correctness, and patterns against `design/Anti-pattern.md` with data structures and algorithms
- [ ] 3.5 E2E run in which `deploy-run:network-before-init` passes, and a full Deploy Testbed run (user starts both); only then can M372 close
