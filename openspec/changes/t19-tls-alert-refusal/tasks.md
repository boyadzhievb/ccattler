# Tasks

Milestone M287. Spec: [deploy-test-runs](specs/deploy-test-runs/spec.md).

## 1. Test first

- [x] 1.1 A local harness (`t19-alert-harness`, in the scratchpad) runs the T19 probe logic against a real etcd
  v3.5.36 and API refusing a certificate, including a case that yields curl exit 55. Record it failing on
  d3da97f's `gate_tls_handshake_refused` (exit 55 judged "not refused"). Also record that the wrong-key, closed-port
  and successful-handshake cases fail.
  - Harness (2026-11-30, lead-developer): `t19-alert-harness/stack.sh` (etcd v3.5.36, tarball SHA-256 2733753e…
    as pinned in website/installation.md, binary 9027d254…; `--client-cert-auth`; `cca server` built from ad9c16f;
    `cca init` three-CA files) and `t19-alert-harness.sh`, which sources the real gate_tls_checks.sh and runs
    `gate_tls_client_probe` + `gate_tls_handshake_refused` locally (ssh_vm and sudo shimmed). Exit 55 is forced
    with a 20 MB `--data-binary` body against etcd (10/10 runs); without a body etcd and the API give 56.
  - Red on d3da97f (`red-d3da97f.txt`): `etcd-refusal-send-55` "000 55" judged not-refused (WRONG);
    `non-certificate-alert` (API with `--tls-max 1.2`, alert protocol version) "000 35" judged refused (WRONG).
    Wrong key "000 58", closed port "000 7", timeout (stopped listener) "000 28" and the successful handshake
    "200 0" are judged not-refused, as required.
  - Finding (needs a decision before 2.1): curl's exit-55 error text is `curl: (55) Send failure: Broken pipe`,
    with no alert name (also none in `curl -v`), because OpenSSL never reads the alert record when the send fails.
    A check that passes only on curl's alert text therefore still fails the exit-55 refusal (`exit55-text.txt`).

## 2. Fix

- [ ] 2.1 Revised by user decision (2026-11-30, option A, after the 1.1 finding): the refusal probes use
  `openssl s_client`, not curl's error text; the spec is unchanged.
  - **The probe:** run as root on the node, with the test certificate and key, sending no application data, with a
    bounded timeout, and capturing stdout and stderr. The probe returns only the peer alert name.
  - **Server verification:** verify the server against the right CA (`etcd-access-ca.pem` for 2379,
    `cluster-identity-ca.pem` for 9770), so a local trust failure cannot pass for a refusal.
  - **What passes:** only a peer certificate alert (unknown ca, bad certificate, certificate required).
  - **What fails:** a connection failure, a timeout, a generic TLS error, or a `protocol version` alert.
  - **Positive controls** keep curl with valid credentials.
  - **Proof:** the harness from 1.1 passes both refusal cases and fails every other case, including the
    `non-certificate-alert` case. shellcheck shows no new findings. Update design/TESTING.md if the gate-tls wording
    changes.

## 3. Checks

- [ ] 3.1 Independent review: `code-reviewer` with a patterns review (at most two rounds; the main session stops
  after each and waits for the user's go).
- [ ] 3.2 One full Deploy Testbed run (job summary `full run`) in which T19 passes; it may be the M283 closing run.
  Record the run ID.

## Workflow follow-up

- Release together with M283 (`scripts/release.sh`), then archive (sync `deploy-test-runs`).
