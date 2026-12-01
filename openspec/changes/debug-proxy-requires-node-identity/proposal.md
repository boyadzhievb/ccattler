# Proposal

## Why

Milestone **M282 — The Debug Proxy Accepts an Agent Certificate of Any Usage** (bug from the M280 security audit,
SA-L5; confirmed and reproduced 2026-12-01, milestones.md Phase 282; second in the bugs-first order decided
2026-11-30).

The API server proxies `cca exec`, `cca logs`, `cca node-inspect` and `cca images` to an agent's debug API at the
address in `observed/node/{id}/debug_address` (Flow 24). It accepts the agent's certificate when the certificate
chains to the cluster roots and its CommonName equals the node ID, with **any** extended key usage
(`verifyNodeCertificate`, api/node_debug_proxy.go:172-192).

A gate is a route's TLS endpoint, served by the agent's gate proxy on a node. Its host name comes from the route in
the configuration, so anyone allowed to apply routes chooses it. Since M280, `cca init` sets up three CAs: cluster
identity, etcd access and gate HTTPS (PKI_GRAPH.md).

- **Bug:** the API server issues gate certificates from the cluster CA whenever it has no gate CA
  (`resolveGateCertificateIssuer`, cmd/cca/server_cluster_cas.go:75-80). That happens on three kinds of server:
  - one on a cluster set up before M280 and never re-initialized;
  - one started without `--gate-ca-cert`;
  - a `cca server --tls` server with its in-memory CA (cmd/cca/command_server.go:461-463).

  Node IDs and gate hosts are both lowercase DNS names, so a gate for `app.example.com` and a node with ID
  `app.example.com` collide. The gate certificate (ServerAuth only) then passes as that node's debug server.
  Reproduced at unit level (milestones.md Phase 282): the ServerAuth-only and the old ServerAuth + ClientAuth gate
  certificates were both accepted, and a gate certificate from a separate gate CA was refused.
- **The attacker needs no position on the network path between the API server and the agent.** Until M181 (Store
  Access Isolation), any node's etcd client certificate can rewrite another node's `debug_address` (PKI_GRAPH.md
  §3).
  - A compromised gate node holds the gate key. It can point the victim node's debug address at itself and receive
    that node's `cca exec` and `cca logs` sessions.
  - The operator's commands go to the attacker, and the output comes from the attacker.
  - The proxy strips Authorization headers, so no token leaks.
- **Servers with a gate CA are not affected** (`--gate-ca-cert`, which `cca init` writes since M280). Their gate
  certificates come from a CA the proxy doesn't trust.

**How others do it:**
- **Kubernetes:** the API server checks kubelet serving certificates against `--kubelet-certificate-authority`.
  Kubelet serving and client certificates are separate certificates from separate signers
  (`kubernetes.io/kubelet-serving`, `kubernetes.io/kube-apiserver-client-kubelet`).
- **Consul and Nomad:** the role is in the certificate (`server.<dc>.consul` against `client.<dc>.consul`). With
  `verify_server_hostname`, a client certificate can't pass as a server.

Both tie a peer's role to something only that role's certificates have: a signer in Kubernetes, a name in Consul
and Nomad. CCattler has no separate signer or role name for agent debug servers yet (option B). The one property
its node identity certificates have and gate certificates lack is the ClientAuth usage, so this change checks that.

## What Changes

- **Decision (A), from the confirmation's fix options:** the debug proxy also requires the agent's certificate to
  carry the ClientAuth extended key usage.
  - Every node identity certificate carries ClientAuth in every layout (PKI_GRAPH.md §1). Enrollment signs
    ClientAuth only, `cca init` signs the control-plane node identity with ClientAuth since M280, and the old
    layout's `node.pem` has both usages.
  - Gate certificates issued since M280 don't carry it: they are issued ServerAuth only, and the controller at once
    re-issues a stored one that still carries ClientAuth (cluster-pki spec, "Gate certificates cannot authenticate
    clients").
  - So the agent debug server's own certificate is accepted, a gate certificate for the same name is refused, and
    the 502 answer names the missing usage.
  - What the check can't exclude on a server without a gate CA (other cluster-CA certificates that carry ClientAuth)
    is listed under Risks in design.md.
- **Unchanged:** the chain and CommonName checks, the certificates themselves, enrollment, the agent, the store
  facts, and what the proxy forwards.
- **The docs follow the code:**
  - the doc comments of `buildNodePinnedTLSConfig` and `verifyNodeCertificate`;
  - Flow 24's line on the agent certificate check (design/runtime-invariant-flows.md) and its call tree
    (design/graphs/CALL_GRAPH.md);
  - the note under the PKI_GRAPH.md §2 trust matrix, which covers client certificates. The note gets one sentence on
    the opposite direction: the API checking the agent's serving certificate. Its claim that gate certificates
    don't come from the cluster CA is narrowed to servers with a gate CA.
- **Out of scope:**
  - **Option (B):** a dedicated agent debug serving certificate, the Kubernetes model. It means a new certificate at
    enrollment and in `cca init`, and its renewal. It's a candidate for when M181 reworks node identities.
  - Reserving node IDs that equal gate hosts. Every gate host would then constrain node names. With (A), a gate
    certificate issued since M280 no longer passes for a node with the same name.
  - Who may write `observed/node/{id}/debug_address`. That is M181 (Store Access Isolation).
  - Copies of gate certificates issued before M280, which carry both usages. They stay valid until they expire (at
    most 90 days): that is M280's accepted residual, unchanged here.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `cluster-pki`: adds the requirement that the debug proxy accepts only a node identity certificate (ClientAuth) as
  an agent's debug server.

## Impact

- **Code:** `api/node_debug_proxy.go` (the check in `verifyNodeCertificate`); tests in
  `api/node_debug_proxy_test.go`. Nothing under `security/` changes.
- **Docs:** design/runtime-invariant-flows.md (Flow 24), design/graphs/CALL_GRAPH.md (Flow 24) and
  design/graphs/PKI_GRAPH.md (§2 note).
- **Compatibility:** not breaking for certificates CCattler issues. `cca init` and enrollment always give node
  identities ClientAuth.
  - An agent that talks to the API (secret delivery, gate keys) already needs ClientAuth: the API's TLS server checks
    client certificates for it (cmd/cca/command_server.go:826, :861).
  - Only an agent given an operator-made certificate without ClientAuth, and run without `--api-server`, would lose
    `cca exec` and `cca logs` through the proxy. The 502 answer says why.
- **Operators:** nothing to do. Long term, gate certificates should come from a gate CA (`--gate-ca-cert`, which
  `cca init` writes since M280). That removes the collision at its source.

## Proof

- **Tests that fail first:**
  - `TestNodeDebugProxyRefusesGateCertificateAsAgent`: the stub agent presents a ServerAuth-only certificate for
    the node from the same CA, as a single-CA cluster's gate would. The proxy answers 502 and never reaches the
    agent. Today it answers 200.
  - The case "ServerAuth only, same CA" in `TestVerifyNodeCertificate`.
- **Guards that pass before and after:**
  - the new `TestNodeDebugProxyAcceptsEnrolledNodeIdentity` (ClientAuth only, as enrollment signs it);
  - the case "ServerAuth + ClientAuth, node's CN" in `TestVerifyNodeCertificate`, as the single-CA layout's
    `node.pem` has;
  - the existing fixture tests, whose agent certificate keeps both usages.
- **Deploy check:** the closing full Deploy Testbed run on the final commit. Its `cluster_test.sh` block
  (test/e2e/cluster_test.sh:992-1008) runs `cca node-inspect`, `cca exec`, `cca logs` and `cca images pull` through
  the proxy, against agents with enrolled (ClientAuth-only) certificates. The run log must show both lines:
  - "cca node-inspect, exec and logs OK through the API proxy";
  - "cca images pull OK through the API proxy".

  The first block is skipped when the run has no worker instance.
- **Review:** `code-reviewer` and `security-audit` (TLS and authentication change), at most two rounds.
