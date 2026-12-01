# Proposal

## Why

Milestone **M282 — The Debug Proxy Accepts an Agent Certificate of Any Usage** (bug from the M280 security audit,
SA-L5; confirmed and reproduced 2026-12-01, milestones.md Phase 282; second in the bugs-first order decided
2026-11-30).

The API server proxies `cca exec`, `cca logs`, `cca node-inspect` and `cca images` to an agent's debug API at the
address in `observed/node/{id}/debug_address` (Flow 24). It accepts the agent's certificate when the certificate
chains to the cluster roots and its CommonName equals the node ID, with **any** extended key usage
(`verifyNodeCertificate`, api/node_debug_proxy.go:172-192).

- **Bug:** on a single-CA cluster (set up before M280 and never re-initialized), the cluster CA also signs gate
  certificates (`resolveGateCertificateIssuer`, PKI_GRAPH.md §1). Node IDs and gate hosts are both lowercase DNS
  names, so a gate for `app.example.com` and a node with ID `app.example.com` collide. The gate certificate
  (ServerAuth only) then passes as that node's debug server. Reproduced at unit level on 2026-12-01: the
  ServerAuth-only and the old ServerAuth + ClientAuth gate certificates were both accepted. A gate certificate from
  the separate gate CA (the layout since M280) was refused.
- **No network position is needed.** Until M181, any node's etcd client certificate can rewrite another node's
  `debug_address` (PKI_GRAPH.md §3). A compromised gate node holds the gate key. It can point the victim node's
  debug address at itself and receive that node's `cca exec` and `cca logs` sessions: the operator's commands go to
  the attacker, and the output comes from the attacker. The proxy strips Authorization headers, so no token leaks.
- **Clusters on the layout since M280 are not affected:** gate certificates come from the gate CA, which the proxy
  doesn't trust.

**How others do it:**
- **Kubernetes:** the API server checks kubelet serving certificates against `--kubelet-certificate-authority`.
  Kubelet serving and client certificates are separate certificates from separate signers
  (`kubernetes.io/kubelet-serving`, `kubernetes.io/kube-apiserver-client-kubelet`).
- **Consul and Nomad:** the role is in the certificate (`server.<dc>.consul` against `client.<dc>.consul`). With
  `verify_server_hostname`, a client certificate can't pass as a server.

Both bind the certificate's purpose, not only its issuer and name, to the connection. This change does the same
with the purpose CCattler's node identities already carry.

## What Changes

- **Decision (A), from the confirmation's fix options:** the debug proxy also requires the agent's certificate to
  carry the ClientAuth extended key usage.
  - Every node identity certificate carries ClientAuth in every layout (PKI_GRAPH.md §1). Enrollment signs
    ClientAuth only, `cca init` signs the control-plane node identity with ClientAuth since M280, and the old
    layout's `node.pem` has both usages.
  - A gate certificate never carries it since M280: gate certificates are issued ServerAuth only, and the controller
    re-issues a stored one that still carries ClientAuth at once (cluster-pki spec, "Gate certificates cannot
    authenticate clients").
  - So the agent debug server's own certificate is accepted, and a gate certificate for the same name is refused.
- **Unchanged:** the chain and CommonName checks, the certificates themselves, enrollment, the agent, the store
  facts, and what the proxy forwards.
- **The docs follow the code:** the doc comments of `buildNodePinnedTLSConfig` and `verifyNodeCertificate`, the
  Flow 24 line in design/graphs/CALL_GRAPH.md, and the agent debug API row of the PKI_GRAPH.md trust matrix.
- **Out of scope:**
  - **Option (B):** a dedicated agent debug serving certificate, the Kubernetes model. It means a new certificate at
    enrollment and in `cca init`, and its renewal. It's a candidate for when M181 reworks node identities.
  - Reserving node IDs that equal gate hosts. Every gate host would then constrain node names. With (A), the
    collision no longer gives the gate anything.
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
  `api/node_debug_proxy_test.go`.
- **Docs:** design/graphs/CALL_GRAPH.md (Flow 24) and design/graphs/PKI_GRAPH.md (trust matrix).
- **Compatibility:** not breaking. A working agent presents its node identity certificate, which carries
  ClientAuth.
- **Operators of single-CA clusters:** nothing to do. Re-initializing to the three-CA layout stays the long-term
  remedy, as `cca server` already warns at every start.

## Proof

- **Tests that fail first:**
  - `TestNodeDebugProxyRefusesGateCertificateAsAgent`: the stub agent presents a ServerAuth-only certificate for
    the node from the same CA, as a single-CA cluster's gate would. The proxy answers 502 and never reaches the
    agent. Today it answers 200.
  - A new rejection case in `TestVerifyNodeCertificate`.
- **Guards that pass before and after:**
  - `TestNodeDebugProxyAcceptsEnrolledNodeIdentity` (ClientAuth only, as enrollment signs it);
  - the existing fixture tests, whose agent certificate has both usages, as the old layout's `node.pem` has.
- **Deploy check:** the closing full Deploy Testbed run, whose `cluster_test.sh` block (test/e2e/cluster_test.sh:992-1008)
  runs `cca node-inspect`, `cca exec`, `cca logs` and `cca images pull` through the proxy against agents with
  enrolled (ClientAuth-only) certificates.
- **Review:** `code-reviewer` and `security-audit` (TLS and authentication change), at most two rounds.
