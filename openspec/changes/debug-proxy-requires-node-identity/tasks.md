# Tasks

Milestone M282. See proposal.md; requirements in specs/cluster-pki/spec.md; decisions in design.md.

- **Files:** `api/node_debug_proxy.go`, `api/node_debug_proxy_test.go`, `design/runtime-invariant-flows.md`,
  `design/graphs/CALL_GRAPH.md`, `design/graphs/PKI_GRAPH.md`, and this file (evidence). Nothing under `security/`
  changes.
- **Evidence:** each ticked task records its command and result, commit or run ID under its checkbox.
- **Red first:** the tests of section 1 are committed before task 2.1, so the red run is on a real commit.

## 1. Tests that fail first

- [x] 1.1 Test helpers as in design.md D3. Add `TestNodeDebugProxyRefusesGateCertificateAsAgent`: the stub agent
  presents a `security.UsageServer` certificate with CommonName `worker-1` from the fixture's one CA. A
  `node.read` user's GET of `/api/node/debug/worker-1/containers` gets 502 with a body naming the missing ClientAuth
  usage, and `agentCallCount` stays 0. Record it **failing** on the tests-only commit
  (`go test ./api/ -run TestNodeDebugProxyRefusesGateCertificateAsAgent -count=1`: today 200).
  - Red on tests-only commit 58f3431: `go test ./api/ -run 'TestNodeDebugProxyRefusesGateCertificateAsAgent|TestVerifyNodeCertificate|TestNodeDebugProxyAcceptsEnrolledNodeIdentity' -count=1 -v`
    → `node_debug_proxy_test.go:224: gate certificate as worker-1's debug server: got HTTP 200, want 502:
    {"node_id":"worker-1"}`, `--- FAIL`. Green on 1918020.
  - Fixture note: `newDebugProxyFixtureWithAgentKeyPair(t, agentKeyPair)` takes `agentKeyPair` as an
    `agentKeyPairIssuer` (a function of the fixture's CA returning the `tls.Certificate`), because the fixture
    creates its one CA itself; the names are D3's.
- [x] 1.2 `TestVerifyNodeCertificate` gets two cases:
  - the rejection case "ServerAuth only, same CA", which asserts the D1 check-1 error text;
  - the accept case "ServerAuth + ClientAuth, node's CN" (the single-CA layout's `node.pem`).

  Record the rejection case **failing** on the tests-only commit, and the accept case passing before and after.
  - Red on 58f3431 (same command as 1.1): `node_debug_proxy_test.go:389: ServerAuth only, same CA: got error <nil>,
    want "agent certificate for node \"worker-1\" has no ClientAuth usage; it is not a node identity certificate"`,
    `--- FAIL: TestVerifyNodeCertificate`. The accept case runs first with `t.Fatalf`, so reaching line 389 shows it
    passed on 58f3431; it passes on 1918020 (`--- PASS: TestVerifyNodeCertificate`).
- [x] 1.3 Add the new `TestNodeDebugProxyAcceptsEnrolledNodeIdentity`. The agent presents a ClientAuth-only
  certificate from `enrolledNodeKeyPair`; the request answers 200 and reaches the agent. It passes before and after
  the change; record both runs, since it guards the accepted case.
  - `--- PASS: TestNodeDebugProxyAcceptsEnrolledNodeIdentity` on 58f3431 (1.1 command) and on 1918020
    (`go test ./api/ -run 'NodeDebugProxy|VerifyNodeCertificate' -count=1 -v`).

## 2. Implementation

- [x] 2.1 `verifyNodeCertificate` runs the three checks of design.md D1 in their order: the leaf ClientAuth check
  with the exact error text, the chain verified with `ExtKeyUsageClientAuth`, then the CN check.
  - Doc comments:
    - `verifyNodeCertificate`: "checks that the leaf carries ClientAuth (a node identity certificate), that the
      chain verifies against the cluster roots for that usage, and that the CN equals the node ID";
    - `buildNodePinnedTLSConfig`: replace "any extended key usage is accepted because enrolled node certificates
      are client-auth only" with "the agent serves its node identity certificate, so ClientAuth is required (M282)".
  - Tasks 1.1–1.3 pass: `go test ./api/ -run 'NodeDebugProxy|VerifyNodeCertificate' -count=1`.
  - Done in 1918020 (api/node_debug_proxy.go: `slices.Contains` leaf check with the D1 text, then `Verify` with
    `ExtKeyUsageClientAuth`, then CN; both doc comments as written). The command above: all 9 tests PASS, `ok`.
- [x] 2.2 Docs:
  - Flow 24, design/runtime-invariant-flows.md: the line on the agent certificate check becomes "The API server
    verifies the agent certificate against the cluster CA, requires the ClientAuth usage that node identity
    certificates carry (gate certificates issued since M280 have ServerAuth only), and requires its CN to equal the
    target node ID (M282). Hostname verification is not used because the address comes from the store."
  - design/graphs/CALL_GRAPH.md: `verifyNodeCertificate(leaf ClientAuth, chain → cluster CA for ClientAuth,
    CN == nodeID)`.
  - design/graphs/PKI_GRAPH.md §2 note:
    - "on new clusters they do not come from that CA" becomes "on servers with a gate CA (`--gate-ca-cert`) they do
      not come from that CA";
    - add "In the other direction, the API's debug proxy accepts an agent's serving certificate only with ClientAuth
      and CN = node ID (M282)."
  - Check: `grep -rn "any extended key usage\|ExtKeyUsageAny" design/ api/` finds no hit about the proxy.
  - Done in 1918020 with the texts above. The grep finds no hit at all (exit 1).

## 3. Checks

- [x] 3.1 Run:
  - `gofmt -l api/` (empty);
  - `golangci-lint run ./api/...` (0 issues);
  - `go test ./api/ -race -count=1` (ok);
  - `go test ./... -count=1` (ok, nothing else affected);
  - `openspec validate debug-proxy-requires-node-identity --strict` ("is valid").
  - On 1918020 (go1.26.11): `gofmt -l api/` empty; golangci-lint `0 issues.`; `go test ./api/ -race -count=1`
    `ok ... 10.688s`; `go test ./... -count=1` exit 0, 20 packages `ok`, no FAIL; openspec validate
    "Change 'debug-proxy-requires-node-identity' is valid".
- [x] 3.2 Independent review: `code-reviewer` (correctness, and a patterns review against design/Anti-pattern.md)
  and `security-audit` (TLS and authentication change).
  - The reviewer confirms that the 1.1 test and the 1.2 rejection case fail on the tests-only commit.
  - At most two rounds; the main session stops after each round and waits for the user's go.
  - LOW findings (the reviewers' HIGH/MEDIUM/LOW scale) are recorded, not fixed.
  - If HIGH or MEDIUM findings remain after round 2, stop and ask the user.

  Round 1 (2026-12-01, on 9835a97), stopped for the user's go:
  - **code-reviewer: APPROVE, no HIGH or MEDIUM.**
    - D1 is implemented exactly (api/node_debug_proxy.go:173-196), and the 502 body carries the message.
    - Red confirmed on 58f3431, exported with `git archive`: the 1.1 test fails at :224 (got 200), the 1.2 rejection
      case at :389 (got nil), and 1.3 passes (scratchpad m282-red.log).
    - Patterns review against design/Anti-pattern.md is clean; no test was weakened.
    - The Codex adversarial review found nothing material.
    - gofmt, lint and `-race` are clean.
  - **security-audit: PASS, no HIGH or MEDIUM.**
    - Roots never fall back to the system pool. `VerifyConnection` runs on every handshake, and there is no session
      cache.
    - An attacker's CA sent as an intermediate is refused.
    - The 502 body leaks nothing secret.
    - "Not breaking" holds for the certificates CCattler issues.
    - Deleting the leaf check fails both new tests (scratchpad m282-audit-runs.txt).
  - **LOW, recorded and not fixed (each checked in the code or in the audit's runs):**
    - CR-L1: no test builds a leaf with no extended key usage, or with only `Any`. Check 1 refuses both (D1), but a
      later change to the rejected deny rule would pass every test. Checked: no such case in
      api/node_debug_proxy_test.go.
    - SA-L1: no test catches check 2's `KeyUsages` reverted to `Any`. The mutant tree passes every proxy test. A
      scratch test (a ServerAuth-only intermediate over a ClientAuth leaf) tells them apart. No impact today, because
      no CCattler CA signs intermediates.
    - SA-L2: the API server's own certificate (CN `ccattler-server`, both usages) passes as the debug server for
      node ID `ccattler-server`. The proxy checks the node ID's form only (`types.ValidateNodeID`,
      api/node_debug_proxy.go:70), not the reserved IDs. This is missing from design.md Risks. No impact: the API
      serves no `/debug` routes, so the answer is 404, and the key's holder is already cluster-admin.
    - SA-L3 (pre-existing, outside M282): an `http://` loopback debug address is still allowed without an identity
      check, even when the server has agent debug TLS (api/node_debug_proxy.go:145-149). Hardening only: no way was
      found for a non-root attacker to listen on the API host's loopback.
  - User go after round 1 (2026-12-01, "go"): no second round. The LOWs stay recorded.
- [x] 3.3 A full Deploy Testbed run on the final commit (job summary says `full run`). Its log shows both proxy lines
  of test/e2e/cluster_test.sh:992-1008: "cca node-inspect, exec and logs OK through the API proxy" and "cca images
  pull OK through the API proxy". Record the run ID.
  - Run 46702483401 (b8b2bb3, 2026-12-01) failed at step 4, "Install yq", before touching the cluster. It's a CI
    fault, not M282.
    - GitHub's release download returned an XML error page. `curl -sSL` without `-f` saved it, and the step
      installed it as yq ("syntax error near unexpected token `newline'").
    - The same URL returned the binary right after (HTTP 200, ELF, 9.96 MB).
    - Fixed in the infrastructure: release downloads in deploy-testbed.yml and health-check.yml use
      `curl -fsSL --retry 3 --retry-all-errors`. On the runner host, the commands as written fetch yq and vmherd
      v0.4.2, and a 404 now fails with exit 22 after retries.
    - The run is to be repeated.
  - Run 46703904372 (b6f3096, 2026-12-01) got past Install yq (the CI fix works) and failed at step 8 on "FAIL:
    agent debug missing CONTAINERS section" (test/e2e/cluster_test.sh:912), right after "echo: write error: Broken
    pipe". **It's a test bug, not M282 and not the product:**
    - `cca agent debug` inspects the worker's containerd locally and doesn't use the API proxy that M282 changed.
      M282's diff touches only api/.
    - The check is `echo "$AGENT_DEBUG_OUTPUT" | grep -q "CONTAINERS" || fail` under `set -Eeuo pipefail`, with
      SIGPIPE ignored on the runner.
    - `grep -q` stops reading only after a match, so echo's EPIPE shows grep had found CONTAINERS. pipefail then
      turned echo's write error into the pipeline's failure.
    - Reproduced (scratchpad pipefail_race.sh): `echo "$big" | grep -q` fails with the same message although it
      matches. It fails every time at 200 KB, and rarely at 64 KB locally.
    - On the kept VMs the output is 1566 bytes now (6 containers), with CONTAINERS on line 4.
    - The same pattern (`| grep -q` under pipefail) appears in 36 checks in test/e2e (cluster_test.sh 29,
      gate_tls_checks.sh 5, placement_test.sh 2).
    - Earlier full runs passed this check (46633724210 and before). Not rerun until green; the fix is for the user
      to decide.
    - **User decision 2026-12-01: option A.**
      - Every piped `grep -q` in test/e2e becomes a here-string (or an output captured first), without weakening
        any check: a producer failure that failed a check before still fails it.
      - A test in `go test ./...` refuses `| grep -q` in test/e2e scripts.
      - Then a new full Deploy Testbed run.
      - The 19 `| head` pipes are the same early-exit class; they are listed for the user, not changed here.
    - Done (lead-developer, 2026-12-01):
      - The count was 51 in six scripts, not 36: cluster_test.sh 28, gate_tls_checks.sh 5, placement_test.sh 2,
        baremetal_ha_test.sh 8, vm-ha/ha_test.sh 7 and adversarial/run.sh 1. The coordinator extended the scope to
        all six under this decision.
      - Guard fd62964: `TestE2EScriptsHaveNoPipedGrepQuiet` (integration/e2e_script_pipes_test.go) lexes every
        test/e2e/**/*.sh. It skips quoted remote scripts, comments and here-documents. `TestFindPipedQuietGrepsLexing`
        (16 cases) covers the lexer.
      - Red: the guard was written and run on the unfixed scripts before any fix (no stash, scratchpad
        m282-guard-red.log) and gave `--- FAIL`, 51 hits. It was then committed alone.
      - Fixes 230bd1e: here-strings. Where a producer was piped, its output is captured first and its status kept
        (`if out=$(cmd) && grep ...`, `|| return`, `|| fail` with the same message). Messages and patterns are
        unchanged.
      - Left as is: cluster_test.sh's DNS check, `dig ... | grep -q .`. It is inside the ssh_vm string, so it runs
        on the VM, without this shell's pipefail.
      - Checks on 230bd1e:
        - `go test ./integration/ -run 'TestE2EScriptsHaveNoPipedGrepQuiet|TestFindPipedQuietGrepsLexing'
          -count=1 -v`: both PASS.
        - `bash -n` on the six scripts: ok.
        - `shellcheck -S warning`: no new warnings against HEAD.
        - `gofmt -l integration/`: empty. golangci-lint: `0 issues.`
        - `go test ./... -count=1`: exit 0, 20 packages `ok`.
      - Local repro: the agent-debug check runs on a 200 KB output under `set -Eeuo pipefail` with SIGPIPE ignored,
        200 times per form. The piped form failed 200 of 200 runs, the here-string form 0. The here-string form still
        fails when CONTAINERS is missing.
      - **Follow-up for the user (not changed):** 3 of the 19 `| head` pipes can fail the same way. Each is a
        `$(... | head -1)` assignment under set -e: cluster_test.sh:946 (`CONTAINER_COUNT`), :1385
        (`CROSS_NODE_HOST`) and :1818 (`MULTIPORT_CROSS_HOST`). The other 16 are safe: remote, message arguments,
        `|| true`, or `head -n -1`.
  - **Closing run: 46715842480 on f4f3093 (master), 2026-12-01, success in 11.5 minutes.**
    - `run_kind=full`: workloads airflow, whoami, whoami-multiport and gate-tls; every check group on ("skipped check
      groups: none"); the replay ran every case (no case filter).
    - The deploy and replay steps both succeeded.
    - Both proxy lines are in the log: "cca node-inspect, exec and logs OK through the API proxy (instance
      0369456910)" and "cca images pull OK through the API proxy".
    - The converted `cca agent debug` checks passed.

## Proposal review notes

- 2026-12-01, Codex stop-time check, recorded only (stop-hook findings never trigger work): "M282's requirement
  overstates what option (A) guarantees." The same point came up as EGM C2 and was fixed there: the requirement now
  says what the check verifies, and the residuals are in design.md Risks.
- 2026-12-01, Codex stop-time check during the 3.3 test-bug fix, recorded only: "The worktree contains partial
  direct edits, and several local `grep -q` pipelines remain." It ran while the lead-developer was still converting.
  At 01ac4ca the tree is clean, the guard passes, and the only piped quiet grep left is the remote `dig` check
  inside an ssh_vm string, which runs on the VM, not under this shell's pipefail.
- 2026-12-01, trial EGM review of the proposal at 66b6c32. It ran headless and uninterrupted through 5 stages and
  11 reviewer runs: no blockers, 12 majors, 14 nits; 16 minutes, about $6.90. Reports in the session scratchpad
  (egm/ws-m282/egm-reports/). Each finding was checked in the code before it was applied:
  - **Applied:**
    - C1: check order, exact error, message asserted; verified: every `Verify` error was wrapped as "not signed by
      the cluster CA", api/node_debug_proxy.go:186.
    - C2: requirement worded by what it checks.
    - C3: also affected are servers without `--gate-ca-cert` and `cca server --tls`; verified:
      server_cluster_cas.go:75-80, command_server.go:461-463.
    - C4: single-CA `etcd.pem` named under Risks; verified: reserved IDs are only `ccattler-server` and
      `cca-server`.
    - C5: exact doc text, Flow 24 added, grep widened.
    - C6, C17: fixture signatures.
    - C7, C8: file list, evidence, red commit.
    - C10: alternatives listed.
    - C11: prior-art claim corrected.
    - C12: stop after round 2.
    - C13: both log lines required; verified: the block is skipped without `WORKER1_INSTANCE`,
      cluster_test.sh:994.
    - C14: "not breaking" narrowed; verified: the API checks client certificates with Go's ClientAuth check,
      command_server.go:826, :861.
    - C15, C16, C19, C22, C26.
  - **Partly applied:**
    - C9: a gate and M280's layout are defined in one sentence each.
    - C20, C21, C24 and C25 (wording) were applied where they changed meaning; the rest are left.
  - **Declined, as EGM's own Stage 8 also recommended:**
    - reserving `etcd-*` node-ID prefixes (it changes enrollment and gains nothing);
    - raw-x509 fixtures (check 1 plus the message assertion pin the leaf check);
    - a residual scenario for pre-M280 gate certificates (M280's residual, already documented);
    - a new PKI_GRAPH subsection;
    - an agent-initiated tunnel (an M181 input);
    - restructuring headings of the combined review file.
  - **Refuted by EGM's own main context:** the API server certificate passing for a node named `ccattler-server`,
    because that ID is reserved.

## Workflow follow-up

- Release with `scripts/release.sh M282 <version>`, archive the change (syncing the cluster-pki spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row from milestones.md to
  milestones-archive.md.
