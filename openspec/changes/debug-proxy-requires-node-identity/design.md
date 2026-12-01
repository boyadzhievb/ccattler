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

- **Goal:** on any cluster layout, the debug proxy talks only to a peer holding a node identity's key for that node.
- **Non-goal:** changing what may write `observed/node/{id}/debug_address` (M181), or which certificates exist
  (option B, out of scope in the proposal).

## Decisions

### D1: Require ClientAuth in the chain check and on the leaf

`verifyNodeCertificate` verifies the chain with `KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}`
instead of `ExtKeyUsageAny`, and also refuses a leaf whose `ExtKeyUsage` list does not contain ClientAuth.
- The chain check alone isn't enough, because Go treats a certificate with no extended key usage extension as valid
  for every usage. CCattler never issues such a leaf, but the proxy shouldn't depend on that.
- The leaf check alone isn't enough either: the chain check with ClientAuth also refuses an intermediate restricted
  to other usages.
- The error names the missing usage, so the 502 answer explains itself ("agent certificate for node X has no
  client-auth usage; it is not a node identity").

Alternative: refuse only a leaf that has ServerAuth and lacks ClientAuth (a deny rule). Rejected. Requiring the
usage that node identities have also refuses certificates made for any other purpose (for example code signing),
and it states the rule positively.

### D2: Option A, not a dedicated serving certificate

Decided with the confirmation's fix options (proposal, What Changes). (A) is one check, closes the gate collision on
every layout, and leaves certificates, enrollment and renewal untouched. (B) is the cleaner model, with a usage and
signer for each purpose, but it adds a certificate to enrollment, `cca init` and renewal. It belongs with M181's
node identity work.

### D3: Tests issue the gate certificate the way the controller does

The red test issues the stub agent's certificate with `security.UsageServer` and CommonName = node ID from the
fixture's one CA. That is how `issueSealedGateCertificate` (controllers/route_tls.go:166) issues a gate certificate
when the cluster CA is the issuer, the single-CA layout. The fixture gains a usage parameter. Today it always issues
ServerAuth + ClientAuth, which stays the default, so the existing tests keep covering the single-CA layout's
`node.pem`. A second fixture variant uses `SignCSR`, as enrollment does, for the ClientAuth-only accept test.

## Store keys

- **Reads:** `observed/node/{id}/debug_address`, unchanged. It is written by the node's agent
  (`startAgentDebugServer`) and, until M181, can be written by any etcd client: that is the attack path this check
  closes the consequence of. The proxy reads it once per request, and no write is fenced, because the proxy never
  writes.
- **Writes:** none.

## Failure cases

| Case | What happens |
|---|---|
| Single-CA cluster; a gate certificate for the node's name is presented at the node's debug address | TLS handshake fails in `VerifyConnection`; the API answers 502 naming the missing usage; the agent stub is never reached |
| Agent on a cluster built since M280 (node identity ClientAuth only) | accepted, as today |
| Control-plane agent on a single-CA cluster (`node.pem`, both usages) | accepted, as today |
| Operator-supplied agent certificate without ClientAuth | 502 naming the missing usage. That agent's secret delivery and gate keys already fail at the API for the same reason |
| Certificate from another CA, expired, or naming another node | 502, as today (unchanged checks) |
| Plain `http://` debug address | unchanged: allowed only on loopback (Flow 24) |

## Risks / Trade-offs

- [A copy of a gate certificate issued before M280, which carries both usages, still passes on a single-CA cluster
  until it expires] → M280's accepted residual (at most 90 days). The controller already re-issues stored ones with
  ServerAuth only. Re-initializing to the three-CA layout removes the cluster CA from gate issuing altogether.
- [A future certificate kind signed by the cluster CA with ClientAuth and a node-like CommonName would pass] → the
  cluster-pki spec's inventory lists every certificate the cluster CA signs. A new kind is a spec change and gets
  its review there.

## Migration Plan

None. The check takes effect when the API server restarts on the new binary. Rollback is the previous binary.
