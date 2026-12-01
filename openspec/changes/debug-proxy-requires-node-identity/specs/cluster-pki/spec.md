## ADDED Requirements

### Requirement: The debug proxy accepts only a node identity as an agent's debug server
The API server's debug proxy SHALL accept an agent's TLS certificate only as a node identity certificate for that
node: it chains to the cluster CA, its CommonName equals the node ID, and it carries the ClientAuth usage. Gate
certificates issued since M280 carry ServerAuth only. Otherwise the proxied request SHALL fail with 502, name the
missing property, and never reach the agent, whichever CA issues gate certificates.

#### Scenario: A gate certificate named like the node, from the cluster CA
- **GIVEN** a server that issues gate certificates from the cluster CA (no gate CA), and a node `worker-1` whose
  debug address points at a server presenting a gate certificate for host `worker-1` from that CA (ServerAuth only)
- **WHEN** a user with the `node.read` capability requests `/api/node/debug/worker-1/containers`
- **THEN** the API answers 502 with a message naming the missing ClientAuth usage, and the request never reaches
  that server
- Test: `TestNodeDebugProxyRefusesGateCertificateAsAgent` (red first: answered 200), the case "ServerAuth only, same
  CA" of `TestVerifyNodeCertificate` (red first: accepted)

#### Scenario: A node identity is accepted in every layout
- **GIVEN** a node `worker-1` whose agent presents its node identity certificate from the cluster CA: either
  ClientAuth only, as enrollment and `cca init` sign it since M280, or ServerAuth + ClientAuth, as the single-CA
  layout's `node.pem`
- **WHEN** a user with the `node.read` capability requests `/api/node/debug/worker-1/containers`
- **THEN** the request reaches the agent and its answer is returned
- Test: `TestNodeDebugProxyAcceptsEnrolledNodeIdentity`, `TestNodeDebugProxyForwardsWithServerIdentityAndStripsCredentials`
  (both usages), the case "ServerAuth + ClientAuth, node's CN" of `TestVerifyNodeCertificate`; check: the full Deploy
  Testbed run's proxy block, both log lines (`cca node-inspect`, `cca exec`, `cca logs`, `cca images pull`,
  test/e2e/cluster_test.sh:992-1008)

#### Scenario: The existing refusals stay
- **GIVEN** an agent certificate for `worker-1` that carries ClientAuth but comes from another CA or has expired,
  or a ClientAuth certificate for another node
- **WHEN** a user with the `node.read` capability requests `/api/node/debug/worker-1/containers`
- **THEN** the API answers 502 and the request never reaches the agent, as before this change
- Test: the rejection cases of `TestVerifyNodeCertificate`, `TestNodeDebugProxyRejectsAgentWithWrongNodeIdentity`
