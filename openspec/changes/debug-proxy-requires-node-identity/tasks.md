# Tasks

Milestone M282. See proposal.md; requirements in specs/cluster-pki/spec.md; decisions in design.md.

## 1. Tests that fail first

- [ ] 1.1 `newDebugProxyFixture` gets the agent certificate's usage as a parameter (default ServerAuth + ClientAuth,
  so existing tests are unchanged), plus a variant that signs the agent's certificate with `SignCSR`, as enrollment
  does (design.md D3). Add `TestNodeDebugProxyRefusesGateCertificateAsAgent`: the stub agent presents a
  `security.UsageServer` certificate with CommonName `worker-1` from the fixture's one CA; the request answers 502
  and `agentCallCount` stays 0. Record it **failing** on the current code (it answers 200), with the command and
  output.
- [ ] 1.2 `TestVerifyNodeCertificate` gets the rejection case "ServerAuth only, same CA, node's CN" and the accept
  case "ServerAuth + ClientAuth, node's CN" (the single-CA layout's `node.pem`). Record the rejection case
  **failing** on the current code.
- [ ] 1.3 Add `TestNodeDebugProxyAcceptsEnrolledNodeIdentity` (ClientAuth only, via `SignCSR`; answers 200 and
  reaches the agent). It passes before and after the change; record that, since it guards the accepted case.

## 2. Implementation

- [ ] 2.1 `verifyNodeCertificate` verifies the chain with `ExtKeyUsageClientAuth` and refuses a leaf whose
  `ExtKeyUsage` lacks ClientAuth, with an error naming the missing usage (design.md D1). Update the doc comments
  of `verifyNodeCertificate` and `buildNodePinnedTLSConfig`. Tasks 1.1–1.3 pass:
  `go test ./api/ -run 'NodeDebugProxy|VerifyNodeCertificate' -count=1`.
- [ ] 2.2 Docs: the Flow 24 line about the agent certificate check (design/runtime-invariant-flows.md), the Flow 24
  call tree in design/graphs/CALL_GRAPH.md (`verifyNodeCertificate(chain → cluster CA, ClientAuth, CN == nodeID)`),
  and the agent debug API row and its note in design/graphs/PKI_GRAPH.md §2. Verify with a grep for "any extended
  key usage" in design/ (no hits left that describe the proxy).

## 3. Checks

- [ ] 3.1 `gofmt -l api/` (empty), `golangci-lint run ./api/...` (0 issues), `go test ./api/ -race -count=1` (ok),
  `go test ./security/ ./cmd/cca/ -count=1` (ok), and `openspec validate debug-proxy-requires-node-identity
  --strict`.
- [ ] 3.2 Independent review: `code-reviewer` (correctness, and a patterns review against design/Anti-pattern.md)
  and `security-audit` (TLS and authentication change). The reviewer confirms the 1.1 and 1.2 tests fail on the base
  commit. At most two rounds; the main session stops after each round and waits for the user's go. LOW findings are
  recorded, not fixed.
- [ ] 3.3 A full Deploy Testbed run on the final commit (job summary `full run`). Its proxy block
  (test/e2e/cluster_test.sh:992-1008: `cca node-inspect`, `cca exec`, `cca logs`, `cca images pull` through the API
  proxy) passes. Record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M282 <version>`, archive the change (syncing the cluster-pki spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
