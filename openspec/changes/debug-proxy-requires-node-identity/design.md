# Design

## Context

See proposal.md (Why). The check is `verifyNodeCertificate` (api/node_debug_proxy.go:172-192), called from the
`VerifyConnection` hook of `buildNodePinnedTLSConfig` (:157-168) for every proxied request to an `https://` debug
address (design/graphs/CALL_GRAPH.md, "Agent debug API through the API server proxy"). The flow is **Flow 24: Agent
Debug API Access** in design/runtime-invariant-flows.md. This change alters its line "this check accepts any
extended key usage". No other flow changes.

Which certificate the agent presents: its node identity certificate (`--cert`, `loadAgentTLSCredentialsIfPresent`,
cmd/cca/command_agent.go:341). The agent also uses that certificate as its mTLS client certificate toward the API,
for secret delivery and gate keys (`buildMTLSClientTLSConfig(agentTLSConfig)`, command_agent.go:515 and :581). The
API's TLS server checks client certificates for ClientAuth, so an agent whose certificate lacked it would already
fail there.

## Goals / Non-Goals

- **Goal:** the debug proxy accepts only a certificate that chains to the cluster CA, carries ClientAuth and names
  the node. On every layout, that excludes gate certificates issued since M280. What it can't exclude is under
  Risks.
- **Non-goal:** changing what may write `observed/node/{id}/debug_address` (M181), or which certificates exist
  (option B, out of scope in the proposal).

## Decisions

### D1: Require ClientAuth in the chain check and on the leaf

`verifyNodeCertificate` runs three checks, in this order:
1. **The leaf's `ExtKeyUsage` list contains ClientAuth.** Otherwise it returns `agent certificate for node %q has
   no ClientAuth usage; it is not a node identity certificate`. A leaf with no extended key usage, or with only
   `ExtKeyUsageAny`, is refused here.
2. **The chain verifies against the cluster roots with `KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}`**
   instead of `ExtKeyUsageAny`. This is the same call `verifyControlPlaneNodeCertificate` makes
   (cmd/cca/server_startup_identity.go:128). The existing error text ("not signed by the cluster CA") stays and now
   fits, because a missing usage has already been reported by check 1.
3. **CN == node ID,** unchanged.

Why both usage checks:
- **Check 1** gives the precise error. It also refuses leaves that Go's `Verify` accepts for every usage: no
  extension, or `Any`.
- **Check 2** keeps the chain verified for the usage the certificate is accepted for, as the control-plane check
  does.

The error reaches the user in the 502 JSON body through the proxy's `ErrorHandler` (api/node_debug_proxy.go:119-121).

Alternative: refuse only a leaf that has ServerAuth and lacks ClientAuth (a deny rule). Rejected: requiring
ClientAuth also refuses certificates without ClientAuth that lack ServerAuth too (for example code signing).

### D2: Option A, not a dedicated serving certificate

Decided with the confirmation's fix options (proposal, What Changes). (A) changes one function, refuses gate
certificates issued since M280 on every layout, and leaves certificates, enrollment and renewal untouched.

Alternatives considered:
- **(B) a dedicated agent debug serving certificate,** with its own signer or usage (the Kubernetes model). It adds
  a certificate to enrollment, `cca init` and renewal. It belongs with M181's node identity work.
- **The deny rule** (D1): rejected.
- **Reserving node IDs that equal gate hosts:** every route would then constrain node names, and it changes
  enrollment.
- **Re-initializing to a gate CA only, with no code change:** it doesn't help a server started without
  `--gate-ca-cert` or a `cca server --tls` server, and every cluster stays exposed until its operator acts.

### D3: Test fixtures

- **The red test's agent certificate** uses `security.UsageServer` and CommonName = node ID, from the fixture's one
  CA: the usage and name a gate certificate gets from `issueSealedGateCertificate` (controllers/route_tls.go:166)
  when the cluster CA is the issuer. It keeps the fixture's `127.0.0.1` IP SAN, which the stub needs. Its other
  fields differ from a controller-issued gate certificate (no DNS SAN, no OU), and the proxy checks none of them.
- **Signatures:**
  - `issueProxyTestKeyPair(t, certificateAuthority, commonName, usage)`. The API server's own client certificate
    keeps `UsageServerAndClient`.
  - `newDebugProxyFixtureWithAgentKeyPair(t, agentKeyPair)`. `newDebugProxyFixture(t, agentCommonName)` stays as a
    wrapper that issues `UsageServerAndClient`, so its six callers don't change.
  - `enrolledNodeKeyPair(t, certificateAuthority, nodeID) tls.Certificate`, signed with `SignCSR` as enrollment
    does. `enrolledNodeCertificate` is built on it, so the key is no longer dropped.
  - `parsedTestCertificate` gains a usage parameter.

## Store keys

- **Reads:** `observed/node/{id}/debug_address`, unchanged. It is written by the node's agent
  (`startAgentDebugServer`) and, until M181, can be written by any etcd client: that is the attack path. This check
  keeps it from yielding a debug session. The proxy reads the key once per request and never writes it, so no write
  needs fencing.
- **Writes:** none.

## Failure cases

| Case | What happens |
|---|---|
| Server without a gate CA; a gate certificate for the node's name is presented at the node's debug address | TLS handshake fails in `VerifyConnection`; the API answers 502 with the check-1 message; the agent stub is never reached |
| Agent on a cluster built since M280 (node identity ClientAuth only) | accepted, as today |
| Control-plane agent on a single-CA cluster (`node.pem`, both usages) | accepted, as today |
| Operator-supplied agent certificate without ClientAuth | 502 with the check-1 message. If that agent talks to the API, its secret delivery and gate keys already fail there for the same reason |
| Certificate from another CA, expired, or naming another node | 502, as today (unchanged checks) |
| Plain `http://` debug address | unchanged: allowed only on loopback (Flow 24) |

## Risks / Trade-offs

- **[On a server without a gate CA, other cluster-CA certificates carry ClientAuth too, and pass for a node whose ID
  equals their CommonName.]** These are:
  - copies of gate certificates issued before M280, which carry both usages until they expire (at most 90 days);
  - on single-CA clusters, `node.pem` and `etcd.pem` (CN `etcd-server-<node>`; node IDs with that prefix aren't
    reserved).

  → Their holders already have full store access on those clusters (etcd root client, PKI_GRAPH.md §3), so passing
  as a node's debug server gives them nothing new. The pre-M280 copies are M280's accepted residual. A gate CA
  removes the gate case at its source, and M181 removes full store access.
- **[A future certificate kind signed by the cluster CA with ClientAuth and a node-like CommonName would pass.]** →
  The PKI_GRAPH.md §1 inventory lists every certificate a CA signs. A new kind is a spec change and gets its review
  there.

## Migration Plan

None. The check takes effect when the API server restarts on the new binary. Rollback is the previous binary.

## Decisions recorded during apply

- 2026-12-01, lead-developer, for the user to confirm: D3's `newDebugProxyFixtureWithAgentKeyPair(t, agentKeyPair)`
  can't work as written, because the fixture creates its own CA and a caller can't issue a key pair from it in
  advance. The helper takes `agentKeyPairIssuer func(*security.CertificateAuthority) tls.Certificate` instead.
  Names and behaviour are as in D3. Test-only; no requirement or decision changes.
- 2026-12-01, main session: design/graphs/OBSERVABILITY_GRAPH.md:564 points at `handleNodeDebugProxy` on line 56.
  The new `slices` import moved it. The file is outside the tasks' file list.
