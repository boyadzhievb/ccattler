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

- [x] 2.1 Revised by user decision (2026-11-30, option A, after the 1.1 finding): the refusal probes use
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
  - Done (2026-11-30, lead-developer): `GATE_TLS_ALERT_PROBE_SH` defines a POSIX-sh `alert_probe`. It runs
    `timeout 5 openssl s_client -CAfile <CA> -verify_return_error -cert -key -quiet -ign_eof </dev/null` as root on
    the node and prints only the peer alert name (`(sslv3|tlsv1|tlsv13) alert …`), else
    `no alert: s_client exit <n>[, verify error:num=N | connect:errno=N]`. `gate_tls_alert_probe` (gate pair,
    via `sudo sh -c`) and the gate-CA mint script share it. `gate_tls_handshake_refused` matches only
    unknown ca / bad certificate / certificate required. The positive controls keep curl (`gate_tls_client_probe`).
  - Green (`t19-alert-harness.sh`, `green.txt`; cca server from d7eeac2, etcd v3.5.36):
    - Refused, as required: "tlsv1 alert unknown ca" for etcd and the API, both with no data and with 20 MB written
      while the alert arrives.
    - Not refused, as required:
      - wrong key "no alert: s_client exit 1";
      - closed port "connect:errno=111";
      - wrong server CA, etcd "verify error:num=20" and API "num=19";
      - timeout "exit 124";
      - successful handshake "exit 124";
      - `non-certificate-alert` "tlsv1 alert protocol version".
    - Full `gate_tls_check_gate_cert_not_client`, gate-CA client part included: T19 PASS.
    - RESULT mismatches=0. No "BEGIN" or "PRIVATE" in the output.
  - Mutation (`mutation-no-verify.txt`): without `-verify_return_error`, both wrong-server-CA cases are judged
    refused (WRONG ×2). So the server check is load-bearing.
  - shellcheck: test/e2e/gate_tls_checks.sh has 1 finding before and after, the existing SC2034 `total_requests`.
    No new findings.
  - design/TESTING.md gate-tls row: refusal judged by the peer certificate alert from `openssl s_client` after it
    verifies the server.

## 3. Checks

- [x] 3.1 Independent review: `code-reviewer` with a patterns review (at most two rounds; the main session stops
  after each and waits for the user's go).
  One round (3a): approve, LOW only. The doc fix (CR-B2) is in f8f99d7; the rest is recorded.
- [x] 3.2 One full Deploy Testbed run (job summary `full run`) in which T19 passes; it may be the M283 closing run.
  Record the run ID.
  **Run 46421105196** (manual, on 6d165eb, 2026-11-30): RUN_KIND full, deploy and replay success.
  - **T19:** "T19 PASS (deploy-run:gate-cert-not-client): etcd and the API refuse tls-auto's gate certificate and a
    ClientAuth certificate from the gate CA at the handshake; the same gate pair loads against the gate listener; the
    node etcd client certificate is accepted".
  - **Gate TLS:** checks T1–T19 passed.

### 3a. Review round 1 (2026-11-30, on ad9c16f..fcba645)

**code-reviewer:** approve (m283-m287-code-review.txt; Codex job review-mx34uq8z-gak9j3).
- **What holds:** the probe passes only on an anchored peer certificate alert, verifies the chain against the
  port's CA, and keeps the key in its root-only file; the quoting works through ssh, the login shell and
  `sudo sh -c` (dash).
- **The harness, re-run:** 11/11 cases right, T19 PASS, no key material. shellcheck shows no new findings.

| ID | Finding | Handling |
|---|---|---|
| CR-B1 (CONFIRMED) | `s_client` verifies the chain but not the server IP (curl did); a local trust failure still cannot count as a refusal | Record (optional `-verify_ip` later) |
| CR-B2 (CONFIRMED, doc) | proposal.md still says "curl still runs as root"; the spec scenario still describes curl exits 55/56 | Proposed: fix the wording (the spec's behaviour is unchanged) |
| Codex | "no deploy-cluster proof" | Rejected: that is task 3.2, the closing full run |
| Residual (PLAUSIBLE) | The probe now needs `openssl` and `timeout` on the agent node it runs on; on Debian, ca-certificates depends on openssl | Recorded; the full run proves it |

## Workflow follow-up

- Release together with M283 (`scripts/release.sh`), then archive (sync `deploy-test-runs`).
