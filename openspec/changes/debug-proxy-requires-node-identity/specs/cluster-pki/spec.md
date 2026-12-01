## ADDED Requirements

### Requirement: The debug proxy accepts only a node identity as an agent's debug server
The API server's debug proxy SHALL accept an agent's TLS certificate only if it chains to the cluster CA, its
CommonName equals the node ID, and its extended key usages include ClientAuth, which node identities carry and gate
certificates never do. Otherwise the proxied request SHALL fail with 502 and never reach the agent, on single-CA
clusters too. (M282, fix option A.)

#### Scenario: A gate certificate named like the node, on a single-CA cluster
- **GIVEN** a cluster whose one CA signs node identities and gate certificates, a node `worker-1` whose debug address
  points at a server presenting a gate certificate for host `worker-1` from that CA (ServerAuth only)
- **WHEN** a user with the debug capability requests `/api/node/debug/worker-1/containers`
- **THEN** the API answers 502 and the request never reaches that server
- Test: `TestNodeDebugProxyRefusesGateCertificateAsAgent` (red first: answered 200), the "ServerAuth only" case of
  `TestVerifyNodeCertificate`

#### Scenario: A node identity is accepted in every layout
- **GIVEN** a node `worker-1` whose agent presents its node identity certificate from the cluster CA: either
  ClientAuth only, as enrollment and `cca init` sign it since M280, or ServerAuth + ClientAuth, as the single-CA
  layout's `node.pem`
- **WHEN** a user with the debug capability requests `/api/node/debug/worker-1/containers`
- **THEN** the request reaches the agent and its answer is returned
- Test: `TestNodeDebugProxyAcceptsEnrolledNodeIdentity`, `TestNodeDebugProxyForwardsWithServerIdentityAndStripsCredentials`
  (both usages), the accept cases of `TestVerifyNodeCertificate`; check: the full Deploy Testbed run's proxy block
  (`cca node-inspect`, `cca exec`, `cca logs`, `cca images pull`, test/e2e/cluster_test.sh:992-1008)

#### Scenario: The existing refusals stay
- **GIVEN** an agent certificate that carries ClientAuth but comes from another CA, has expired, or names another
  node
- **WHEN** the proxy connects to that agent for `worker-1`
- **THEN** the request fails with 502 and never reaches the agent, as before this change
- Test: the rejection cases of `TestVerifyNodeCertificate`, `TestNodeDebugProxyRejectsAgentWithWrongNodeIdentity`
