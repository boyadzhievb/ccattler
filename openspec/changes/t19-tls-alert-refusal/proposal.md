# Proposal

## Why

Milestone **M287 — T19 Judges a TLS Refusal by curl's Exit Code** (test bug, found 2026-11-27, user decision "yes").

The full-run check T19 (`deploy-run:gate-cert-not-client`, test/e2e/gate_tls_checks.sh) presents a gate
certificate to etcd and to the API, and must see both refuse it at the TLS handshake. `gate_tls_handshake_refused`
(gate_tls_checks.sh:265-267) counts a refusal only as `000 35` or `000 56`, that is, curl's exit code.

In Deploy Testbed run 45995761994 (an M283 iteration run on 91c9e1e), T19 failed with
"etcd did not refuse the gate certificate at the handshake (000 55)". etcd did refuse:
- **TLS 1.3 timing:** the server's alert can reach curl while curl is still sending (exit 55) or while it receives
  (exit 56). The M280 closing run got 56.
- **So timing, not the product, decided the result:** a test bug by CLAUDE.md's rule.
- **It blocks closing runs:** gate-tls stopped at T19, so later checks (among them M283's
  `deploy-run:user-token-survives-restart`) never ran. Every full run includes T19.

## What Changes

- **T19 recognizes a refusal by the TLS alert itself.** The peer must send a certificate alert (`unknown ca`,
  `bad certificate`, `certificate required`).
  - **Revised by user decision (2026-11-30, option A):** the refusal probes use `openssl s_client`, as root on the
    node, sending no data, with a bounded timeout. They verify the server against the right CA, and pass only on
    the peer certificate alert. The positive controls keep curl.
  - **Why:** M287's harness showed that curl's exit-55 text ("Send failure: Broken pipe") never names the alert,
    because OpenSSL does not read it once a send fails.
  - **This also closes a second weakness:** a `protocol version` alert can no longer count as a refusal.
- **Every other outcome stays a failure:** a timeout, connection refused, a DNS failure, a key curl cannot load, a
  handshake that succeeds, or any non-certificate alert.
- **The probe stays as safe as before:** it runs as root on the node (`openssl s_client` since decision A), and the
  key and token are never printed or put in argv. Only the alert name, or the outcome without one, comes back.

## Capabilities

### New Capabilities
- (none)

### Modified Capabilities
- `deploy-test-runs`: a requirement that TLS-refusal checks judge the TLS alert, not curl's exit code.

## Impact

- test/e2e/gate_tls_checks.sh: `gate_tls_handshake_refused` and the T19 probes' output.
- A local stub harness for the probe; design/TESTING.md's gate-tls row if its wording changes.

## Out of scope

The Go helper `isCertificateRefusalAlert` (cmd/cca tests) already judges by the alert (M280 rework 6); unchanged.

## Proof

- **A local harness,** with a real etcd v3.5.36 and the real API, as the M280 reviewers built:
  - the refusal is counted for exit 55 and exit 56, the latter forced with a delayed client;
  - a wrong-key pair, a down endpoint and a successful handshake still FAIL.
- **shellcheck.**
- **One full Deploy Testbed run** in which T19 passes. It can be the same run that closes M283.
- **Independent review:** `code-reviewer` (at most two rounds; the main session stops after each).
