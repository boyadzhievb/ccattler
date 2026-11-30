# Tasks

Milestone M287. Spec: [deploy-test-runs](specs/deploy-test-runs/spec.md).

## 1. Test first

- [ ] 1.1 A local harness (`t19-alert-harness`, in the scratchpad) runs the T19 probe logic against a real etcd
  v3.5.36 and API refusing a certificate, including a case that yields curl exit 55. Record it failing on
  d3da97f's `gate_tls_handshake_refused` (exit 55 judged "not refused"). Also record that the wrong-key, closed-port
  and successful-handshake cases fail.

## 2. Fix

- [ ] 2.1 T19's probes return curl's alert text (never key or token material), and `gate_tls_handshake_refused`
  passes only on a certificate alert. The harness from 1.1 then passes for exits 55 and 56, and still fails every
  other case. shellcheck shows no new findings. Update design/TESTING.md if the gate-tls wording changes.

## 3. Checks

- [ ] 3.1 Independent review: `code-reviewer` with a patterns review (at most two rounds; the main session stops
  after each and waits for the user's go).
- [ ] 3.2 One full Deploy Testbed run (job summary `full run`) in which T19 passes; it may be the M283 closing run.
  Record the run ID.

## Workflow follow-up

- Release together with M283 (`scripts/release.sh`), then archive (sync `deploy-test-runs`).
