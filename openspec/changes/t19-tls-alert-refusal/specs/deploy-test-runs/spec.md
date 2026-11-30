# Spec Delta

## ADDED Requirements

### Requirement: A TLS-refusal check judges the alert, not the exit code
A deploy check that expects a server to refuse a client certificate SHALL pass only when the TLS error names a
certificate alert (unknown CA, bad certificate, certificate required). The pass SHALL NOT depend on whether the
alert arrived while the client was sending or receiving. Every other outcome SHALL fail the check: a timeout,
connection refused, an unloadable key, a successful handshake, or a non-certificate alert.

#### Scenario: The refusal arrives during send or during receive
- **GIVEN** etcd refusing a gate certificate, once while the client is still sending data and once while it receives
  (the two timings that gave curl exit 55 and 56)
- **WHEN** T19 evaluates each probe
- **THEN** both count as refused, and T19 passes
- Check: the local harness `t19-alert-harness` (scratch, recorded in tasks.md); `deploy-run:gate-cert-not-client`
  in the full run

#### Scenario: Not a certificate refusal
- **GIVEN** a probe that times out, hits a closed port, uses a key that does not match its certificate, or completes
  the handshake
- **WHEN** T19 evaluates it
- **THEN** T19 fails, naming the probe's outcome
- Check: the local harness `t19-alert-harness`
