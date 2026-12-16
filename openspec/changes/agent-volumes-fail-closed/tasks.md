# Tasks

Milestone M316. See proposal.md; requirements are in specs/persistent-volumes/spec.md and specs/host-setup/spec.md,
and decisions in design.md. Each ticked task records its evidence (command and result, commit, or run ID) under its
checkbox.

Who does what (CLAUDE.md):
- The `lead-developer` subagent (Sonnet, effort medium) implements groups 1–5 with `openspec-apply-change`.
- The main session:
  - verifies after each hand-back (group 6);
  - runs the .103 check and the closing checks (groups 7–8);
  - handles reviews and the release.
- The user pushes and dispatches the Deploy Testbed run.

The user's acceptance condition (2026-12-16) applies to every refusal test. Each one counts the runtime's `Start`
calls for the instance and asserts zero. A test that checks only that the state is `pending` does not meet it.

## 0. Records (main session, before apply)

- [x] 0.1 milestones.md:
  - the Phase 316 section links `openspec/changes/agent-volumes-fail-closed/` and records the user's decisions
    D1–D4 (2026-12-16) in one line each;
  - the M316 table row's text becomes the changelog row in design.md "Migration Plan" (BREAKING, D1).
  - Verify: the row reads as in design.md, and `grep -n "agent-volumes-fail-closed" milestones.md` finds the link.
  - Evidence (main session, 2026-12-16):
    - The link and D1–D4 are in the Phase 316 section, and the row text equals the design.md quote.
    - The row splits into the 5 fields `release.sh` expects:
      `grep "^| M316 " milestones.md | awk -F'|' '{print NF}'` → `5`.
    - The first draft had `local\|nfs`, which `release.sh`'s `awk -F'|'` would cut. It is now "(`local` or `nfs`)".

## 1. Tests that fail first (lead-developer)

- [ ] 1.1 Test helpers in a new `agent/volume_gate_test.go`:
  - a recording runtime that wraps `runtime.SimulatorRuntime`. It counts `Start` and `Stop` calls per instance ID
    and keeps the `VolumeMounts` of every started spec;
  - a store wrapper that fails reads under a given prefix, or of a given key, until told to stop, and counts
    transaction ops on a given key. Reuse `failingScanStore` or `failingKeyStore` where they fit;
  - log capture as in agent/exec_capture_test.go:116–119.
  - Verify: `go vet ./agent/` is clean.
- [ ] 1.2 Requirement "An instance with volumes starts only with every volume mounted":
  - `TestAgentRefusesVolumeInstanceWithoutStorageBackend`;
  - `TestAgentRefusesStartWhenVolumeDeclarationReadFails`:
    - with a volume: refused while the reads fail; once they succeed, started once with the mount;
    - subcase without volumes: zero starts while the reads fail, then started once;
  - `TestAgentRefusesStartWhenVolumeMountPathUnresolved`: two volumes, subcases "path missing" and "read error";
  - `TestAgentRefusedVolumeRestartIsNotCounted`. A previous agent with a simulator backend started the instance. The
    agent under test has none and runs on the same store and runtime. The container exits, and after the back-off:
    zero further starts, and `observed/instance/{id}/restarts` is unchanged.
  - Extend `TestAgentAttachesVolumeBeforeStart` and `TestAgentSharedVolumePerInstanceAttachments`:
    - one `Start` per instance;
    - the started spec's `VolumeMounts` maps the volume's host path to the declared path.
  - Verify: each test runs alone with `go test ./agent/ -run '^<name>$' -count=1`.
- [ ] 1.3 Requirement "A refused start is retryable and says why":
  - `TestAgentVolumeRefusalReasonWrittenOnce`, over 10 cycles:
    - one warning naming the instance, the service and the volume;
    - one write of the reason key;
    - state `pending`;
    - zero starts;
    - the reason names `--storage-backend` and `--storage-dir`;
  - `TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured`:
    - an agent without a backend runs several cycles (zero starts), then stops;
    - a new agent on the same store gets a simulator backend;
    - one start with the mount, and the reason no longer names the backend.
- [ ] 1.4 Requirement "Instances without volumes are unaffected":
  - rename `TestAgentWithoutStorageProviderIgnoresVolumes` to `TestAgentWithoutStorageBackendStartsServiceWithoutVolumes`.
    Correct its comment: it never declared a volume. Assertions stay unchanged;
  - `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail`: reads under `observed/volume/` fail, the service has
    no volume, and it starts once.
- [ ] 1.5 Requirement "Running instances keep running and are named":
  - `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend`, set up as in 1.2's restart test, over 10 cycles:
    - zero `Stop` calls;
    - state `running`;
    - exactly one warning naming the instance, its service and the volume;
  - `TestAgentStorageStartupLine` in `cmd/cca/`. It captures the output of `configureAgentStorageProvider` with
    `captureTopOutput`:
    - no backend: the new line, naming both flags;
    - `local` with `t.TempDir()`: the existing "storage enabled" line, and not the new one.
- [ ] 1.6 CLI tests (`cmd/cca/`):
  - `TestAgentRejectsIncompleteStorageFlags`, through `parseAgentCommandArgs`, with three subcases:
    - directory only;
    - backend only;
    - unknown backend.
    Each error names the flag.
  - `TestSetupScriptAgentStorageFlags`, through `runCCA(t, "init", …, "-o", dir)` and the generated `setup.sh`:
    - local and nfs: the unit has both flags;
    - neither flag given: the unit has neither.
  - `TestInitRejectsIncompleteStorageFlags`:
    - covers every case in the host-setup scenario;
    - each case: exit non-zero, the error matches the exact message for that case, and the `-o` directory holds
      no file;
    - a control case: the valid pair succeeds. Today's "unknown flag" error must not let the test pass on the base.
  - Extend `TestShippedUnitFilesPassOnlyKnownFlags` with a `setup.sh` generated by `cca init` with storage flags.
- [ ] 1.7 Join output (design.md D5), in two commits:
  1. A refactor commit: the three printed lines of `executeJoinCommand` move into
     `printJoinedAgentStartInstructions(nodeID, credentialPaths)`, with byte-identical output. Verify: the existing
     join tests pass, and the function's captured output equals the old three lines.
  2. `TestJoinOutputNamesStorageFlags`: the captured output names `--storage-backend` and `--storage-dir` after the
     agent command.
- [ ] 1.8 Commit the tests of 1.1–1.7 alone, after 1.7's refactor commit, and record the result of each on that
  commit:
  - test name, FAIL or PASS, and the failure line;
  - a test that passes there is a guard of behaviour that stays. Record it as such, with the reason. Expected
    guards: the renamed test, `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail` and the `local` subcase
    of the startup line;
  - every other new test or subcase must fail. One that passes is reported back, not changed.
  - The tests stay unchanged in groups 2–5. A change to one is recorded here with its reason.

## 2. Agent: the volume gate (lead-developer; design.md D1–D3)

- [ ] 2.1 Make the lookups return errors (D3):
  - `lookupServiceVolumeMountsFromStore`: `(map, error)`;
  - `lookupVolumeHostMountPath`: `(string, error)`, in the order D3 gives;
  - `detachVolumesForInstance`: logs a read error naming the instance.
  - Verify: `go build ./...`.
- [ ] 2.2 The gate in `reconcileDesiredInstance`, after the config hash and before secrets (D1):
  - `refuseVolumeStart`, with the `volumeStartRefusals` map, its cleanup, and the exact reason texts of D2;
  - the declarations map passed to `ensureVolumesAttachedForInstance` and `resolveVolumeMountsForSpec`;
  - `resolveVolumeMountsForSpec` returns an error; the Warn + `continue` goes.
  - Every function stays within 80 lines (CLAUDE.md); the gate is its own function.
  - Verify: the tests of 1.2–1.4 pass, and `go test ./agent/ -count=1` passes.
- [ ] 2.3 The guarded-write invariant (M267) still holds: the reason is written only through `publishStatusReason`.
  Verify: `go test ./agent/ -run 'TestInstanceWrite' -count=1` passes.

## 3. Agent: running instances and the startup line (lead-developer; design.md D4)

- [ ] 3.1 In the running branch of `executeReconciliationCycle`, add `warnRunningInstanceWithoutStorage`, with the
  `volumeWarningsChecked` map and its cleanup. It runs only when no backend is set.
  - Verify: `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend` passes.
- [ ] 3.2 Add the startup line to `configureAgentStorageProvider`, and remove the "volumes declared in .cca files
  are ignored" comment.
  - Verify: `TestAgentStorageStartupLine` passes.
- [ ] 3.3 Flow 40 in `design/runtime-invariant-flows.md` (design.md "Flow"), plus the pointer from Flow 14.
  Graphs:
  - CALL_GRAPH and INSTANCE_LIFECYCLE_GRAPH (reconcile order, the gate, the new signatures, the running-branch
    warning);
  - BACKUP_GRAPH (`lookupServiceVolumeMountsFromStore` callers);
  - `agent-reconcile-flow.puml` (the `if storageProvider` edge).
  - Verify: each changed function in the graphs carries its new line number and signature (`grep -n`), and
    `go test ./... -run 'TestDoc' -count=1` passes.

## 4. Storage flags on `cca agent`, `cca init` and `cca join` (lead-developer; design.md D5)

- [ ] 4.1 `cca agent`: `--storage-dir` without `--storage-backend` is rejected in `validateAgentCommandConfig`.
  - Verify: `TestAgentRejectsIncompleteStorageFlags` passes.
- [ ] 4.2 `cca init`: `--storage-backend` and `--storage-dir`, validated in `parseInitCommandArgs` (the pair, the
  backend name, an absolute path, the character allowlist). `buildSetupScript` takes an
  `agentStorageConfiguration`.
  - Verify: `TestSetupScriptAgentStorageFlags`, `TestInitRejectsIncompleteStorageFlags` and
    `TestShippedUnitFilesPassOnlyKnownFlags` pass.
  - Update PKI_GRAPH's `buildSetupScript` line.
- [ ] 4.3 `cca join`: add the note line to `printJoinedAgentStartInstructions`.
  - Verify: `TestJoinOutputNamesStorageFlags` passes.
- [ ] 4.4 `cca init --help` and `cca agent --help` describe both flags.
  - `design/cli-reference.md` (the `cca init` line) and the `website/reference/cli.md` agent and init flag tables
    gain the rows.
  - Verify: `go test ./cmd/cca/ -run 'TestDocCrossCheck' -count=1` passes, and `cca init --help` shows both flags.

## 5. Install paths and documentation (lead-developer; proposal "What Changes", design.md D5)

- [ ] 5.1 `deploy/lima/lima-deploy.yml`: the agent unit gets `--storage-backend local --storage-dir
  /var/lib/cca/volumes` (A3).
  - Verify: `TestShippedUnitFilesPassOnlyKnownFlags` passes; the playbook's YAML parses
    (`ansible-playbook --syntax-check` or `yq`).
- [ ] 5.2 `website/installation.md`:
  - the worker unit stays without storage flags;
  - a new "Persistent volumes on this worker" step follows it: the `local` and `nfs` two-line snippets, the
    mounted-share prerequisite for nfs, and what happens without them;
  - the `cca init` section names the two flags.
  - Verify: `TestShippedUnitFilesPassOnlyKnownFlags` passes, and the step's flags match `cca agent --help`.
- [ ] 5.3 `website/reference/dsl.md` `### volume`: the agent needs a storage backend, and without one the instance
  waits with a reason. `design/storage.md`:
  - the no-backend behaviour, linking Flow 40;
  - the `cca init` flags;
  - the line "(empty) — uses the agent's `--storage-backend` default" made accurate.
  - Verify: the docs and the reason texts of design.md D2 agree.

## 6. Main-session verification after the hand-back (CLAUDE.md, user decision 2026-12-13)

- [ ] 6.1 The main session itself:
  - re-runs `go test ./agent/ ./cmd/cca/ -count=1`, `gofmt -l` on the changed packages and `golangci-lint run` on
    `./agent/...` and `./cmd/cca/...`;
  - checks out the 1.8 commit and confirms that the tests recorded failing fail there;
  - reads the diff against every requirement of both spec files and every decision of design.md;
  - looks for reachable cases the tests may miss, at least these:
    - a service with volumes on an agent whose `nfs` provider is set but whose volume type routes to the local
      fallback;
    - an instance moved off the node while refused;
    - a reason that changes between two refusal causes;
    - every `runtime.Start` call site, still only `startInstanceAndPublishState`.
  - Record the findings here, each fixed (by the lead-developer) or rejected with one line of reasoning.

## 7. Real-user check on the docs test host (main session; check `install-host:volume-refusal`)

- [ ] 7.1 On the fresh Debian 13 VM 192.168.100.103, following the installation guide as written:
  1. `cca init` without storage flags, then `setup.sh`;
  2. apply a configuration with one service that declares `volume data /data` and one without volumes;
  3. record:
     - `cca get instances` and `cca describe instance` for the volume instance: not running, with the reason;
     - the agent journal: the startup line and one warning;
     - the instance without volumes: `running`;
  4. run `cca init --storage-backend local --storage-dir /var/lib/cca/volumes` again, then `setup.sh`;
  5. record: the volume instance is `running`, and a file it writes to `/data` is under `/var/lib/cca/volumes` on
     the host.
  - Record each command and its output, and every step where the guide was wrong or missing. Fix such a step in
    5.2.

## 8. Closing checks

- [ ] 8.1 Lint and unit tests:
  - `gofmt -l agent/ cmd/cca/` prints nothing;
  - `golangci-lint run ./...` reports 0 issues;
  - `go test ./... -count=1` passes;
  - `openspec validate agent-volumes-fail-closed --strict` passes.
  - Record the commit and the results.
- [ ] 8.2 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff, against this change's
  specs, design and checklist. It runs the new tests on the base commit and confirms they fail there.
  `security-audit` (Opus, effort high) runs too, scoped to:
  - the operator input `cca init` writes into the root-run `setup.sh` and the systemd unit (the allowlist of D5);
  - the `cca join` (enrolment) output.
  - At most two rounds. After each round the main session stops and waits for the user's go.
  - Record each finding as fixed or rejected, with one line of reasoning.
- [ ] 8.3 Patterns review: a separate `code-reviewer` run on the diff, against design/Anti-pattern.md and its
  references. Record each finding as fixed or rejected.
- [ ] 8.4 Closing run: a full Deploy Testbed run (M231 rule) on the final commit. Its job summary says `full run`,
  no check group skipped, every replay case. Record its run ID and that the whoami, wordpress (where the workload
  set includes it) and airflow volume instances reach `running` on the NFS backend.

## Workflow follow-up

- Release with `scripts/release.sh M316 <version>`. Then archive the change, syncing its specs into
  `openspec/specs/persistent-volumes/` (new) and `openspec/specs/host-setup/`.
