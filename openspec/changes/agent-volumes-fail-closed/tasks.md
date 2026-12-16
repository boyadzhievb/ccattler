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

- [x] 1.1 Test helpers in a new `agent/volume_gate_test.go`:
  - a recording runtime that wraps `runtime.SimulatorRuntime`. It counts `Start` and `Stop` calls per instance ID
    and keeps the `VolumeMounts` of every started spec;
  - a store wrapper that fails reads under a given prefix, or of a given key, until told to stop, and counts
    transaction ops on a given key. Reuse `failingScanStore` or `failingKeyStore` where they fit;
  - log capture as in agent/exec_capture_test.go:116–119.
  - Verify: `go vet ./agent/` is clean.
  - Evidence (lead-developer): `agent/volume_gate_test.go` (commit 84b880c8); `go vet ./agent/ ./cmd/cca/` clean, `golangci-lint run ./agent/... ./cmd/cca/...` 0 issues.
- [x] 1.2 Requirement "An instance with volumes starts only with every volume mounted":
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
  - Evidence (lead-developer): `TestAgentRefusesVolumeInstanceWithoutStorageBackend`, `...DeclarationReadFails`, `...MountPathUnresolved`, `...RefusedVolumeRestartIsNotCounted` in `agent/volume_gate_test.go`; the two existing tests extended in `agent/agent_test.go`. Each refusal test counts runtime Start calls and asserts zero. Results: 1.8.
- [x] 1.3 Requirement "A refused start is retryable and says why":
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
  - Evidence (lead-developer): `TestAgentVolumeRefusalReasonWrittenOnce`, `TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured` (commit 84b880c8). Results: 1.8.
- [x] 1.4 Requirement "Instances without volumes are unaffected":
  - rename `TestAgentWithoutStorageProviderIgnoresVolumes` to `TestAgentWithoutStorageBackendStartsServiceWithoutVolumes`.
    Correct its comment: it never declared a volume. Assertions stay unchanged;
  - `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail`: reads under `observed/volume/` fail, the service has
    no volume, and it starts once.
  - Evidence (lead-developer): renamed in `agent/agent_test.go` (comment corrected, assertions unchanged); `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail` added.
- [x] 1.5 Requirement "Running instances keep running and are named":
  - `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend`, set up as in 1.2's restart test, over 10 cycles:
    - zero `Stop` calls;
    - state `running`;
    - exactly one warning naming the instance, its service and the volume;
  - `TestAgentStorageStartupLine` in `cmd/cca/`. It captures the output of `configureAgentStorageProvider` with
    `captureTopOutput`:
    - no backend: the new line, naming both flags;
    - `local` with `t.TempDir()`: the existing "storage enabled" line, and not the new one.
  - Evidence (lead-developer): `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend`; `TestAgentStorageStartupLine` in `cmd/cca/storage_flags_test.go`. Results: 1.8.
- [x] 1.6 CLI tests (`cmd/cca/`):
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
  - Evidence (lead-developer): `TestAgentRejectsIncompleteStorageFlags`, `TestSetupScriptAgentStorageFlags`, `TestInitRejectsIncompleteStorageFlags` in `cmd/cca/storage_flags_test.go`; `TestShippedUnitFilesPassOnlyKnownFlags` extended in `cmd/cca/daemon_flags_test.go`. Results: 1.8.
- [x] 1.7 Join output (design.md D5), in two commits:
  1. A refactor commit: the three printed lines of `executeJoinCommand` move into
     `printJoinedAgentStartInstructions(nodeID, credentialPaths)`, with byte-identical output. Verify: the existing
     join tests pass, and the function's captured output equals the old three lines.
  2. `TestJoinOutputNamesStorageFlags`: the captured output names `--storage-backend` and `--storage-dir` after the
     agent command.
  - Evidence (lead-developer): refactor commit f3c0e941 (`printJoinedAgentStartInstructions`; same three statements in the same order; `go test ./cmd/cca/ -run Join` ok); `TestJoinOutputNamesStorageFlags` in commit 84b880c8 also pins the old three lines as the output prefix.
- [x] 1.8 Commit the tests of 1.1–1.7 alone, after 1.7's refactor commit, and record the result of each on that
  commit:
  - test name, FAIL or PASS, and the failure line;
  - a test that passes there is a guard of behaviour that stays. Record it as such, with the reason. Expected
    guards: the renamed test, `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail` and the `local` subcase
    of the startup line;
  - every other new test or subcase must fail. One that passes is reported back, not changed.
  - The tests stay unchanged in groups 2–5. A change to one is recorded here with its reason.
  - Results on commit 84b880c8 (each run alone, `go test <pkg> -run '^Name$' -count=1`; logs in the scratchpad
    `run18-agent.txt`, `run18-cli.txt`):
    - FAIL, as required: `TestAgentRefusesVolumeInstanceWithoutStorageBackend` ("runtime Start called 1 times for a
      refused instance, want 0"); `TestAgentRefusesStartWhenVolumeDeclarationReadFails` (both subcases, same line);
      `TestAgentRefusesStartWhenVolumeMountPathUnresolved` (both subcases, same line);
      `TestAgentRefusedVolumeRestartIsNotCounted` ("Start called 1 times for the exited volume instance, want 0";
      "restarts = \"1\", want \"\" unchanged"); `TestAgentVolumeRefusalReasonWrittenOnce` (Start 1; reason written 2
      times; 0 warnings); `TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured` (Start 1 in the first phase);
      `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend` ("0 warnings ... want 1");
      `TestAgentStorageStartupLine/no_backend` (output empty); `TestJoinOutputNamesStorageFlags` (nothing after the
      command); `TestSetupScriptAgentStorageFlags/local` and `/nfs`, `TestInitRejectsIncompleteStorageFlags` (all 8
      cases) and the extended `TestShippedUnitFilesPassOnlyKnownFlags` ("flag provided but not defined:
      --storage-backend"); `TestAgentRejectsIncompleteStorageFlags/directory_only` ("was accepted") and
      `/unknown_backend` (the base message says `unknown storage-backend "ceph"`, without the `--`).
    - PASS, expected guards: `TestAgentWithoutStorageBackendStartsServiceWithoutVolumes` (renamed),
      `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail`, `TestAgentStorageStartupLine/local`.
    - PASS, NOT expected, reported back to the main session, nothing changed or implemented (STOP rule):
      - `TestAgentRejectsIncompleteStorageFlags/backend_only`: the base already rejects it with
        "--storage-dir is required when --storage-backend is set" (agent validation, command_agent.go:152).
      - `TestSetupScriptAgentStorageFlags/without_flags`: the base unit has no storage flag, which stays true.
      - the extended existing `TestAgentAttachesVolumeBeforeStart` and `TestAgentSharedVolumePerInstanceAttachments`:
        with a backend the base starts once with the mount; they are guards of behaviour that stays, not new tests.
  - Changes to tests after 1.8 (lead-developer):
    - `TestLookupVolumeHostMountPathPrefersOwnAttachment` (agent_test.go) calls `lookupVolumeHostMountPath`, whose
      signature D3 changes to `(string, error)`: adapted to `hostMountPath, _ :=`, assertions kept (accepted by the
      main session).
    - The 7 calls of `buildSetupScript(` in `cluster_pki_rework_test.go`, `cluster_pki_test.go`,
      `server_secret_keys_test.go` (2), `daemon_flags_test.go` (2) and `setup_script_etcd_test.go` got the new last
      argument `agentStorageConfiguration{}` (4.2, signature only; no assertion touched).
    - `TestAgentRefusesStartWhenVolumeMountPathUnresolved` (both subcases): the `pending` check became an exact check
      `state == pulling`, through the new `assertNoStartAndState(…, wantState)`. The zero-start and the reason (names the
      volume) checks are kept. Reason: the host path is known only after attach, which follows the image pull, so the
      state is already `pulling` at that refusal. User decision B, 2026-12-16, design.md "Decisions recorded". Every
      other refusal test still asserts `pending` through `assertNoStartAndStatePending`, which now calls the new helper
      with `pending`.
  - Main-session check and decision (2026-12-16, on 6385432f, whose code equals 84b880c8):
    - Re-ran every test above. Each FAIL and PASS was reproduced as recorded. The commands were the
      `go test ./agent/ -run '^(…)$' -v` and `go test ./cmd/cca/ -run '^(…)$' -v` groups of the names above.
    - The four unexpected passes are accepted as guards. Each checks behaviour the specs require and the base
      already has:
      - `backend_only`: the agent's existing pair rule;
      - `without_flags`: "Neither flag given" leaves the unit unchanged;
      - the two extended attach tests: "With a backend, every declared volume is mounted".
      My expected-guard list was incomplete; the tests are not changed.
    - `unknown_backend`: the spec says the error "SHALL name the missing or invalid flag". The flag is
      `--storage-backend`, as the other two messages already spell it. The test stays as is, and 4.1 changes the
      message (command_agent.go:150). No existing test asserts the old text.
    - The adaptation of `TestLookupVolumeHostMountPathPrefersOwnAttachment` is accepted: signature only, assertions
      kept, recorded here when done.
    - `TestAgentRefusedVolumeRestartIsNotCounted` sets `nodeAgent.crashLoopBaseDelay` (an agent field, not a
      global) to 1 ns. Its back-off is over at once, which matches "its crash-loop back-off has passed".
    - Process slip: commits f3c0e941, 84b880c8 and 6385432f carry a `Claude-Session:` line, against the user's
      no-trailer rule. My brief said "no commit trailers" without naming that line. History is not rewritten (user
      rule), and later briefs name the line explicitly.

## 2. Agent: the volume gate (lead-developer; design.md D1–D3)

- [x] 2.1 Make the lookups return errors (D3):
  - `lookupServiceVolumeMountsFromStore`: `(map, error)`;
  - `lookupVolumeHostMountPath`: `(string, error)`, in the order D3 gives;
  - `detachVolumesForInstance`: logs a read error naming the instance.
  - Verify: `go build ./...`.
  - Evidence (lead-developer): commit 59b043f3; `go build ./...` ok. `TestLookupVolumeHostMountPathPrefersOwnAttachment`
    adapted for the new signature only (`hostMountPath, _ :=`), assertions unchanged (accepted in 1.8).
- [x] 2.2 The gate in `reconcileDesiredInstance`, after the config hash and before secrets (D1):
  - `refuseVolumeStart`, with the `volumeStartRefusals` map, its cleanup, and the exact reason texts of D2;
  - the declarations map passed to `ensureVolumesAttachedForInstance` and `resolveVolumeMountsForSpec`;
  - `resolveVolumeMountsForSpec` returns an error; the Warn + `continue` goes.
  - Every function stays within 80 lines (CLAUDE.md); the gate is its own function.
  - Verify: the tests of 1.2–1.4 pass, and `go test ./agent/ -count=1` passes.
  - Evidence (lead-developer): gate in commit 59b043f3 (`agent/volume_gate.go`); the mount-path test change (user
    decision B, see 1.8) in the commit after it. `go test ./agent/ ./cmd/cca/ -count=1` and
    `go test -race ./agent/ -count=1` results are in the report and the scratchpad `m316-lead-dev.md`.
  - Deviation from design.md D1/D2 (lead-developer, for the main session to judge): the `volumeStartRefusals` entry
    is deleted when the start proceeds (just before `startInstanceAndPublishState`), not when the gate passes. A gate
    pass deletes nothing, because the mount-path refusal comes after the gate and would otherwise log a warning on
    every cycle. `refuseVolumeStart` calls `publishStatusReason` on every refusal (an identical value is dropped by
    `dropNoOpChanges`, so no write) and only the warning is deduplicated by the map; with a backend the cycle
    rewrites "waiting for volumes" and "starting" before the mount refusal, so a map-skipped write would leave
    "starting" as the visible reason.
- [x] 2.3 The guarded-write invariant (M267) still holds: the reason is written only through `publishStatusReason`.
  Verify: `go test ./agent/ -run 'TestInstanceWrite' -count=1` passes.
  - Evidence (lead-developer): `go test ./agent/ -run 'TestInstanceWrite' -count=1` → ok. `refuseVolumeStart` writes
    through `publishStatusReason` (now returns the `writeGuarded` result); no other writer was added.
- [x] 2.4 A refused start never shows the instance as running (user decision 2026-12-16 after 7.1, design.md
  "Decisions recorded" and the state rule; spec requirement of the same name):
  - Tests first, in their own commit, each failing on d63c802e (record the failure):
    `TestAgentRefusalTurnsRecordedRunningIntoPending` (recorded `running`, and `starting` as a second case; no
    container; no backend; ten cycles: start called zero times, state `pending`, the storage reason, the state
    written exactly once) and `TestAgentMountRefusalAfterPullKeepsPulling` (with a backend; recorded `running`; the
    cycle pulls and writes `pulling`; a mount path that cannot be resolved: start called zero times, state stays
    `pulling`). If the second one passes on d63c802e, say so; it is then a guard for the fix, not a failing test.
  - Then the fix in `refuseVolumeStart`: a recorded `running` or `starting` becomes `pending` in the same guarded
    write as the reason (M267: only through the guarded writer). The state compared is the one recorded at the
    refusal, not the one read at the start of the cycle. No state churn. Report the store reads it adds per
    refused cycle.
  - Unchanged and passing: `TestAgentRefusesStartWhenVolumeMountPathUnresolved` (state exactly `pulling`), the
    no-backend tests (`pending`), `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend` (a running container
    stays `running`). No existing assertion is loosened.
  - Graphs and flows: the `refuseVolumeStart` entries in `design/graphs/CALL_GRAPH.md` and
    `design/graphs/INSTANCE_LIFECYCLE_GRAPH.md`, and Flow 40 in `design/runtime-invariant-flows.md`.
  - Verify: `go test ./agent/ -count=1`, `go test -race ./agent/ -count=1`, `gofmt -l agent/`,
    `golangci-lint run ./agent/...`.
  - Evidence (lead-developer, not ticked): tests in commit f4e638c1, run on the code of d63c802e (agent/ and cmd/
    unchanged since): `TestAgentRefusalTurnsRecordedRunningIntoPending` FAILS in both cases (`state = "running"` /
    `"starting"`, want `"pending"`; state written 0 times, want 1). `TestAgentMountRefusalAfterPullKeepsPulling`
    PASSES on d63c802e: it is a guard for the fix, not a failing test. Fix in the next commit: `refuseVolumeStart`
    adds `pendingStateChangeForRefusal` (one `store.Get` of the state key per refusal; a put of `pending` only when
    the state read is running or starting) to the same `publishStatusReason` write, which now takes extra changes.
    After the fix: `go test ./agent/ -count=1` ok, `go test -race ./agent/ -count=1` ok, gofmt clean,
    `golangci-lint run ./agent/... ./cmd/cca/...` 0 issues. Graphs (CALL_GRAPH, INSTANCE_LIFECYCLE_GRAPH, with the
    line numbers of volume_gate.go corrected) and Flow 40 updated.
  - Rework after verification 6.2 (lead-developer, not ticked): `TestAgentRefusalNeverOverwritesConcurrentStop`
    (commit 1a13661e) FAILS on 22b47246: `state = "pending", want "stopped": the refusal overwrote another
    component's stop`. Fix (next commit): `publishRefusalReason` reads the state (1 Get); a recorded running or
    starting goes through `publishInstanceStateUnlessStopped(pending, [reason])` (CAS on the state revision plus
    placementGuard), any other state writes the reason alone through `publishStatusReason`. The variadic
    `extraChanges` of `publishStatusReason` and `pendingStateChangeForRefusal` are gone. Store reads per refused
    cycle added: 1 Get (steady state, state `pending`); the first refusal of a running/starting instance also pays
    the Gets of the CAS publish (state, node). After the fix: `go test ./agent/ -count=1` ok, `go test -race
    ./agent/ -count=1` ok, gofmt clean, golangci-lint 0 issues (one staticcheck QF1008 in the test helper of
    1a13661e fixed in the same commit, a selector only). Graphs and Flow 40 updated; the guide's "4. Upgrade" note
    now comes before the commands, and the worker section's "no storage flags" sentence is reworded.
- [x] 2.5 An interrupted exclusive attach is repaired. Source: finding M1 of review round 1, user decision option A
  of 2026-12-16 (design.md "Decisions recorded"); the spec requirement of the same name.
  - Measure first, on b76c08f4 (agent code unchanged since e28369c9). In the half-written state, count the durable
    writes of `observed/instance/{id}/status_reason` per cycle over 10 cycles: the key's revision changes, not the
    calls. Record the number.
  - Tests first, in their own commit, each failing on b76c08f4 (record each failure):
    - `TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure`, the user's sequence:
      1. Begin attaching an exclusive local volume.
      2. The attachment to this node is saved.
      3. Saving the host path fails once.
      4. The instance is not started without its mount.
      5. The next cycle sees the volume attached here without a host path, attaches again and saves the path.
      6. The instance starts with the correct mount.
      Assert: runtime start called exactly once, with the volume at the provider's path; after the start, later
      cycles write no status reason.
    - `TestAgentRepairsHalfWrittenExclusiveAttachment`: the store already records the volume as attached to this
      node without a host path, and the provider's directory exists. The agent attaches again, saves the path and
      starts the instance with the mount.
    - `TestAgentAttachReturnsVolumeRecordWriteError`: when a write of the attachment record fails (state, node or
      host path), the attach returns the error, the volumes are not reported ready, and start is not called.
  - Then the fix, in its own commit:
    - In `ensureVolumesAttachedForInstance`, a volume that is `attached` to this node with a missing or empty
      `mount_path` goes through `attachExclusiveVolumeForInstance` again. A read error of `mount_path` other than
      not-found returns the error (D3).
    - `attachExclusiveVolumeForInstance` returns the `WriteObservedVolume` error instead of only logging it.
    - The attach is repeated only where the provider is idempotent for the same node. Both providers are; say how
      the tests show it.
    - Not option B: `WriteObservedVolume` stays as it is (no transaction refactor).
  - Reason writes, after the fix: count durable writes of the status reason per steady cycle in each lasting
    refusal state:
    - no backend;
    - an unreadable declaration;
    - an attach that waits (state missing, attached to another node);
    - an attach that fails every cycle (provider error, save error);
    - a forced fault on every read of `mount_path`.
    - Any state reachable through supported paths that still writes an unchanged reason durably every cycle:
      fix it in this task, with a test.
    - A state reachable only by a forced fault: report it with its count, do not fix it on your own.
    - If a fix would change which reason a user sees at the end of a cycle, stop and report instead.
  - Graphs and flows: `ensureVolumesAttachedForInstance` and `attachExclusiveVolumeForInstance` in
    `design/graphs/CALL_GRAPH.md` (and INSTANCE_LIFECYCLE_GRAPH if it shows the attach), and Flow 40 or Flow 14 in
    `design/runtime-invariant-flows.md` where they describe the exclusive attach.
  - Verify: `go test ./agent/ -count=1`, `go test -race ./agent/ -count=1`, `gofmt -l agent/ types/`,
    `golangci-lint run ./...`.
  - Evidence (lead-developer, not ticked): base 46d46f3a, half-written state: 30 durable reason writes over 10
    cycles (3 per cycle: "waiting for volumes", "starting", the refusal). Tests commit 253ff64f, each fails on the base
    (Retries: not started in 10 cycles; Repairs: Start 0 times; WriteError: (true, nil) in the state, node and host
    path subcases). Fix commit: `ensureVolumesAttachedForInstance` repeats the attach for "attached here, no/empty
    mount_path" (`isExclusiveVolumeHostPathMissing`); `attachExclusiveVolumeForInstance` returns the write error.
    Idempotency: the retry and repair tests attach twice on the simulator provider (idempotent for the same node);
    storage/local.go and storage/nfs.go document the same contract. A mount_path read error is NOT returned by the
    attach: it is left to `lookupVolumeHostMountPath`, which refuses with the volume named (returning it from the
    attach would change the user-visible reason from "...cannot read the host path of volume X" to "waiting for
    volumes" and break `TestAgentRefusesStartWhenVolumeMountPathUnresolved/read_error`; decision for the main session).
    Reason writes per 10 steady cycles after the fix: no backend 0; unreadable declaration 0; state missing 0;
    attached to another node 0; provider attach error 0; save error (mount_path, state) 0; forced fault on every
    mount_path read 30 (3 per cycle, forced-fault-only, not fixed). Logs: scratchpad m316-2.5/.
    Rework (main-session verification): the three agent tests now use `storage.NewLocalPathStorageProvider(t.TempDir())`
    and assert the mount is the provider's volume directory; the repair test writes a marker file before the repair and
    asserts it is kept after the start. Each still fails on 46d46f3a agent code (Retries: not started in 10 cycles;
    Repairs: Start 0 times; WriteError: (true, nil) x3). Guard tests `TestLocalPathProviderRepeatedAttachKeepsData`
    (also: another node still errors) and `TestNFSProviderRepeatedAttachKeepsData` (storage/reattach_idempotent_test.go)
    pass on the unchanged storage code: same path, no error, file kept. Logs: scratchpad m316-2.5/tests-on-base-local.log.

## 3. Agent: running instances and the startup line (lead-developer; design.md D4)

- [x] 3.1 In the running branch of `executeReconciliationCycle`, add `warnRunningInstanceWithoutStorage`, with the
  `volumeWarningsChecked` map and its cleanup. It runs only when no backend is set.
  - Verify: `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend` passes.
  - Evidence (lead-developer): commit 59b043f3; the test passes (`go test ./agent/ -count=1`, only the mount-path
    test fails, see 2.2).
- [x] 3.2 Add the startup line to `configureAgentStorageProvider`, and remove the "volumes declared in .cca files
  are ignored" comment.
  - Verify: `TestAgentStorageStartupLine` passes.
  - Evidence (lead-developer): commit 3c492232; `go test ./cmd/cca/ -count=1` ok.
- [x] 3.3 Flow 40 in `design/runtime-invariant-flows.md` (design.md "Flow"), plus the pointer from Flow 14.
  Graphs:
  - CALL_GRAPH and INSTANCE_LIFECYCLE_GRAPH (reconcile order, the gate, the new signatures, the running-branch
    warning);
  - BACKUP_GRAPH (`lookupServiceVolumeMountsFromStore` callers);
  - `agent-reconcile-flow.puml` (the `if storageProvider` edge).
  - Verify: each changed function in the graphs carries its new line number and signature (`grep -n`), and
    `go test ./... -run 'TestDoc' -count=1` passes.
  - Evidence (lead-developer): commit 8fd1ca65. Flow 40 and the Flow 14 pointer in
    `design/runtime-invariant-flows.md`; CALL_GRAPH, INSTANCE_LIFECYCLE_GRAPH, BACKUP_GRAPH (its two
    `ensureVolumesAttachedForInstance` lines; the graph never listed `lookupServiceVolumeMountsFromStore`, whose
    callers are now in CALL_GRAPH), `agent-reconcile-flow.puml`. Line numbers match `grep -n "^func" agent/*.go`.
    `go test ./... -run 'TestDocCrossCheck' -count=1` ok.

## 4. Storage flags on `cca agent`, `cca init` and `cca join` (lead-developer; design.md D5)

- [x] 4.1 `cca agent`: `--storage-dir` without `--storage-backend` is rejected in `validateAgentCommandConfig`.
  - Verify: `TestAgentRejectsIncompleteStorageFlags` passes.
  - Evidence (lead-developer): commit 3c492232; the unknown-backend message now names `--storage-backend`
    (command_agent.go, decision 2 of the main session); `go test ./cmd/cca/ -run TestAgentRejectsIncompleteStorageFlags` ok.
- [x] 4.2 `cca init`: `--storage-backend` and `--storage-dir`, validated in `parseInitCommandArgs` (the pair, the
  backend name, an absolute path, the character allowlist). `buildSetupScript` takes an
  `agentStorageConfiguration`.
  - Verify: `TestSetupScriptAgentStorageFlags`, `TestInitRejectsIncompleteStorageFlags` and
    `TestShippedUnitFilesPassOnlyKnownFlags` pass.
  - Update PKI_GRAPH's `buildSetupScript` line.
  - Evidence (lead-developer): commit 3c492232 (`cmd/cca/agent_storage.go`; PKI_GRAPH in 8fd1ca65). The three tests
    pass in `go test ./cmd/cca/ -count=1`. The 7 existing calls of `buildSetupScript` in tests got the new last
    argument `agentStorageConfiguration{}` (signature only, no assertion touched; edited with sed).
- [x] 4.3 `cca join`: add the note line to `printJoinedAgentStartInstructions`.
  - Verify: `TestJoinOutputNamesStorageFlags` passes.
  - Evidence (lead-developer): commit 3c492232; test passes.
- [x] 4.4 `cca init --help` and `cca agent --help` describe both flags.
  - `design/cli-reference.md` (the `cca init` line) and the `website/reference/cli.md` agent and init flag tables
    gain the rows.
  - Verify: `go test ./cmd/cca/ -run 'TestDocCrossCheck' -count=1` passes, and `cca init --help` shows both flags.
  - Evidence (lead-developer): commit 3c492232. `cca init --help` lists both flags. `TestDocCrossCheckCLICommandsExist`
    lives in `integration/`: `go test ./... -run TestDocCrossCheck -count=1` ok (`./cmd/cca/` has no such test).

## 5. Install paths and documentation (lead-developer; proposal "What Changes", design.md D5)

- [x] 5.1 `deploy/lima/lima-deploy.yml`: the agent unit gets `--storage-backend local --storage-dir
  /var/lib/cca/volumes` (A3).
  - Verify: `TestShippedUnitFilesPassOnlyKnownFlags` passes; the playbook's YAML parses
    (`ansible-playbook --syntax-check` or `yq`).
  - Evidence (lead-developer): commit 8fd1ca65; `go test ./cmd/cca/ -run TestShippedUnitFilesPassOnlyKnownFlags` ok;
    `yq '.' deploy/lima/lima-deploy.yml` ok; `ansible-playbook --syntax-check -i localhost, ...` prints the playbook name, no error.
- [x] 5.2 `website/installation.md`:
  - the worker unit stays without storage flags;
  - a new "Persistent volumes on this worker" step follows it: the `local` and `nfs` two-line snippets, the
    mounted-share prerequisite for nfs, and what happens without them;
  - the `cca init` section names the two flags.
  - Verify: `TestShippedUnitFilesPassOnlyKnownFlags` passes, and the step's flags match `cca agent --help`.
  - Evidence (lead-developer): commit 8fd1ca65; the test passes; the step uses `--storage-backend local|nfs` and
    `--storage-dir`, as `cca agent --help` lists. Also added to the `cca init` section (the unit then passes both flags).
  - Reopened 2026-12-16 after 7.1 (main session), two guide fixes:
    1. "Persistent volumes on this worker": `cca get instances` shows the instance as `pending` with the start of
       the reason (the column is cut); `cca describe instance` shows the whole reason, which names both flags.
    2. "Services with volumes on this host?": the `cca init` flags are for the first setup. On a control-plane
       host already set up, add the same two lines to `/etc/systemd/system/cca-agent.service` as in "Persistent
       volumes on this worker", then `sudo systemctl daemon-reload && sudo systemctl restart cca-agent`; do not
       run `cca init` again (it refuses an existing output directory, and a new one means new CAs).
    - Verify: the main session runs the documented commands on `cca-docs`.
    - Evidence (lead-developer): both fixes made in `website/installation.md` (commit "M316: installation guide fixes
      from the real-user check (task 5.2)"); `go test ./cmd/cca/ -run 'TestShippedUnitFilesPassOnlyKnownFlags|TestDocCrossCheck'
      -count=1` and `go test ./... -run TestDocCrossCheck -count=1` results are in the commit report. Not ticked.
    - Verified by the main session on `cca-docs`, 2026-12-16: storage lines removed from the unit, then added back as
      the new control-plane paragraph says (two lines before `--dns-upstream`), `sudo systemctl daemon-reload &&
      sudo systemctl restart cca-agent`: journal `Agent ctrl: storage enabled (local-path: /var/lib/cca/volumes)`,
      `withvolume-8864350093 1/1 running`, `ctr` shows its task RUNNING with the bind mount `/data` ←
      `/var/lib/cca/volumes/data`, and the file holds `Wed Dec 16 16:55:36 UTC 2026`.
  - Reopened again 2026-12-16 (user decision A after 7.1, design.md "Decisions recorded"):
    3. "4. Upgrade": before restarting the agent of a host that runs instances with volumes, put the storage flags
       in its unit. An orderly agent stop ends its containers; without the flags they do not start again and show
       `pending` with the storage reason.
    4. "Persistent volumes on this worker": the same for an agent that already runs volume instances.
    - Verify: the main session runs the upgrade steps on `cca-docs` (7.2).
    - Verified by the main session in 7.2 on f1d77d5a: with the flags in the unit first, the "4. Upgrade" restart
      brings the volume instance back `running`; without them it shows `pending` with the reason; with the lines
      added back as the worker section says, it runs with `/data` mounted.
    - Evidence (lead-developer, not ticked): items 3 and 4 written in `website/installation.md` ("4. Upgrade", with a
      link; "Persistent volumes on this worker", in its own paragraph); `go test ./cmd/cca/ -run
      'TestShippedUnitFilesPassOnlyKnownFlags|TestDocCrossCheck' -count=1` ok; `go test ./... -run TestDocCrossCheck
      -count=1` ok.
- [x] 5.3 `website/reference/dsl.md` `### volume`: the agent needs a storage backend, and without one the instance
  waits with a reason. `design/storage.md`:
  - the no-backend behaviour, linking Flow 40;
  - the `cca init` flags;
  - the line "(empty) — uses the agent's `--storage-backend` default" made accurate.
  - Verify: the docs and the reason texts of design.md D2 agree.
  - Evidence (lead-developer): commit 8fd1ca65. The docs name `--storage-backend` and `--storage-dir`, as the D2
    no-backend reason does; Flow 40 quotes the four D2 reason texts verbatim (they are constants in
    `agent/volume_gate.go` and built in `agent/agent.go`'s resolve error texts).

## 6. Main-session verification after the hand-back (CLAUDE.md, user decision 2026-12-13)

- [x] 6.1 The main session itself:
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
  - Main session, 2026-12-16, on ed057acb:
    - Commands:
      - `go test ./agent/ ./cmd/cca/ -count=1` → both ok.
      - `go test -race ./agent/ -count=1` → ok, no data race.
      - `gofmt -l agent/ cmd/cca/` → empty. `golangci-lint run ./agent/... ./cmd/cca/...` → 0 issues.
      - `go test ./... -run 'TestDocCrossCheck|TestInstanceWrite'` → no FAIL.
    - The tests recorded failing were re-run on 6385432f, whose code equals 84b880c8 (only tasks.md differs). Each
      fails as recorded in 1.8.
    - Diff read against both spec files and D1–D5:
      - reason texts exact;
      - the secret API token revoked on a mount refusal;
      - a declaration read error during detach logged and not detached (design "Risks");
      - startup line, pair rule both ways, `--storage-backend` named in the unknown-backend error;
      - `cca init` checks an absolute, `filepath.Clean`-stable path with safe characters before writing anything;
      - join note;
      - docs claims checked in code: NFS fails at start without the directory (storage/nfs.go:36), local creates
        it (storage/local.go:38).
    - Cases:
      - `nfs` plus the local fallback: a `local` volume goes to `/var/lib/cca/volumes` and is mounted. If the
        fallback fails to create, a `local` volume lands on NFS. That predates M316 and is not in the diff
        (command_agent.go:633). Rejected for M316: the volume is still mounted.
      - Instance moved off the node while refused: `cleanupStaleVolumeGateState` drops both map entries. The new
        node's agent writes its own reason. No finding.
      - Reason changing between two causes (read error, then mount path): the map differs, so one new warning and
        one write. No finding.
      - `runtime.Start`: only agent.go:957, in `startInstanceAndPublishState`. No finding.
    - Deviations of 2.2 accepted. They change no spec behaviour:
      - Clearing the refusal entry when the start proceeds is the only point after every volume check. Clearing at
        the gate would log the mount warning every cycle.
      - Writing the reason on every refusal keeps the visible reason right after the cycle's "starting" write.
    - Write churn, confirmed by a probe and not fixed. The probe was a scratch test in a separate worktree, not
      committed.
      - With a backend, a mount-path refusal writes `status_reason` 3 times every cycle: "waiting for volumes",
        then "starting", then the refusal. That was 30 writes in 10 steady cycles, against design "Output per
        cycle". The warning stays at one.
      - Rejected as a fix, because no supported path holds the state. The attach writes state, node and mount path
        in one write (types/codec.go:503), and the storage controller deletes the mount path only together with the
        node. A failing store fails the writes too.
      - Named for the code-reviewer to try to break.
    - Function length: `executeReconciliationCycle` goes from 112 to 116 lines, already over the 80-line limit
      before M316. Left to the patterns review (8.x). `reconcileDesiredInstance` goes from 72 to 74.
- [x] 6.2 The main session itself, after the hand-back of 2.4 and the 5.2 upgrade step: the 6.1 checks on the new
  commits (tests recorded failing fail on d63c802e; lint; the diff against the new requirement and the decision);
  reachable cases at least: an exited container with a recorded `running`; the recorded state changed by another
  writer between the cycle's scan and the refusal; pull policy `always` with a mount refusal (no churn). Then
  `go test ./... -count=1` again (8.1 is on 05e21e47).
  - Run by the main session on 22b47246 (2026-12-16):
    - In a worktree at f4e638c1 (tests only, pre-fix code): `TestAgentRefusalTurnsRecordedRunningIntoPending` FAILS in
      both cases (`state = "running"` / `"starting"`, want `pending`; state written 0 times, want 1).
      `TestAgentMountRefusalAfterPullKeepsPulling` passes there, as reported: a guard against comparing the state read
      at the scan, not a failing test.
    - On 22b47246: `go test ./agent/ -count=1` ok (34.6s), `go test -race ./agent/ -count=1` ok, `gofmt -l agent/ cmd/`
      empty, `golangci-lint run ./agent/... ./cmd/cca/...` 0 issues.
    - Exited container with a recorded `running`: after an agent restart there is no back-off entry, so
      `isExitedInstanceDueForRestart` restarts once, the gate refuses, and the state becomes `pending`
      (INSTANCE_LIFECYCLE_GRAPH.md §12b). No finding.
    - Pull policy `always`: the no-backend refusal runs before the pull; the mount refusal after a pull sees `pulling`
      and writes no state. No churn. No finding.
    - **Finding, sent back to the lead-developer: the refusal's `pending` can overwrite a concurrent `stopped`.**
      `pendingStateChangeForRefusal` reads the state, and the put goes through `writeGuarded`, which compares only the
      placement. The rollout's stop writes only `observed/instance/{id}/state = stopped` (controllers/rollout.go:330),
      not the placement. A stop that lands between the read and the transaction is overwritten with `pending`. The
      service-rollout spec ("A stop survives the agent's publish…", `TestAgentNeverOverwritesConcurrentStop`, M241
      2i.1) requires that no agent publish overwrite `stopped`. Both other agent writers of the state
      (`publishInstanceStateUnlessStopped`, `markMovedInstancePending`) compare the state revision. Entry point: the
      agent's cycle after a restart without a backend; trigger: a rollout of the volume service stopping that
      instance in the same cycle; window: one cycle per instance (once `pending`, nothing is written). Fix: write
      the state through the CAS publish, with the reason in the same transaction.
  - Rework verified by the main session on f1d77d5a (2026-12-16):
    - `TestAgentRefusalNeverOverwritesConcurrentStop` FAILS in a worktree at 1a13661e (test only): `state =
      "pending", want "stopped": the refusal overwrote another component's stop`. Fixed.
    - Code read: `publishRefusalReason` (volume_gate.go:64) sends a recorded `running`/`starting` through
      `publishInstanceStateUnlessStopped(pending, [reason])` (CAS on the state revision, placementGuard, never over
      `stopped`); any other state, a read error or a missing key writes the reason alone, as before.
    - Move case: a target agent refusing an instance whose recorded node is still the source sets `pending` and its
      own node; the source's `markMovedInstancePending` then sees another node and leaves the state. `pending`
      either way, as before the fix. No finding.
    - `gofmt -l agent/ cmd/` empty; `golangci-lint run ./...` 0 issues; `go test ./... -count=1` exit 0 (output:
      `/tmp/claude-1000/s/059238564573/scratchpad/m316-full-tests.txt`).
    - Guide rework read: the "4. Upgrade" note comes before the commands; the worker section's sentence no longer
      names the restart as its reason.
    - Seen, not a finding: a `pending` instance keeps its last IP in `cca get instances` (7.2). Nothing routes to it
      (the endpoint controller takes only `running`), and before 2.4 the same IP showed as `running`.
- [x] 6.3 The main session itself, after the hand-back of 2.5:
  - the tests recorded failing fail on b76c08f4;
  - lint and the full `go test ./... -count=1`;
  - the diff read against the new requirement and the decision;
  - the reason-write counts checked in the code;
  - reachable cases, at least:
    - a re-attach while the storage controller is detaching the volume;
    - a node-local volume whose home node is another node;
    - an exclusive volume attached here for another instance of the same service;
    - the migration path that also calls `WriteObservedVolume` (agent/agent.go:2156).
  - Result (main session, 2026-12-16):
    - Base failures: run by me in a worktree at 46d46f3a, whose agent and storage code is that of b76c08f4. First
      with the test files of 253ff64f, then with those of 2f216ff1. The three agent tests fail as recorded in 2.5.
      The two provider guard tests pass there, as guards of unchanged code should.
    - On 84dd5916: gofmt clean, `golangci-lint run ./...` 0 issues, `go test ./... -count=1` ok.
    - On e6ef615d: `go test ./agent/ ./storage/ -count=1` ok, `go test -race ./agent/ -count=1` ok, lint 0 issues.
    - Read against the requirement:
      - The re-attach is at agent/agent.go:1956–1964.
      - The write error is returned at agent/agent.go:2005.
      - `WriteObservedVolume` is untouched (not option B).
      - The final gate before the start, `lookupVolumeHostMountPath`, is unchanged, so no start happens without a
        recorded path.
    - Rework (sent back, done in 2f216ff1/e6ef615d):
      - The tests used the simulator provider. The user asked for "an exclusive local volume", and the repeat attach
        was approved "provided the operation is idempotent".
      - Now the agent tests run on the local-path provider, with a marker file kept through the repair.
      - Guard tests show the repeat attach is idempotent on both providers.
    - Deviation ACCEPTED by the main session (2026-12-16; supersedes 2.5's "returns the error (D3)" for reads):
      - A `mount_path` read error is not returned by the attach. The start's own lookup refuses on it and names the
        volume (D3, `TestAgentRefusesStartWhenVolumeMountPathUnresolved/read_error`). The instance stays fail-closed.
      - Returning it would change the visible reason to "waiting for volumes". Reported to the user.
    - Reason writes, checked in the code:
      - A waiting or failed attach returns at agent/agent.go:795 after "waiting for volumes" alone. The same value
        every cycle is dropped as a no-op.
      - Only a lookup that fails after a good attach alternates the reasons: a forced fault on every `mount_path`
        read, 3 writes per cycle. Reported, not fixed (design.md decision).
    - Reachable cases:
      - A storage-controller migration racing the re-attach: on the base the agent already attaches from
        `migrating` (agent/agent.go:1962), so the re-attach adds no new state.
      - A node-local volume homed on another node: it waits, filtered before the attached branch
        (agent/agent.go:1951).
      - A volume attached here for another instance: mounted on the base too when its path is present. The repair
        runs only when the path is missing.
      - The detach path (agent/agent.go:2171): writes `available` only, its error still logged; outside the
        requirement. A failed write there leaves the volume attached here with its path. Not a finding.
      - OPEN, for the user: the cut after `state=attached` but before `node`. The size or node Put fails, or the agent
        dies between them, on a fresh or migrated volume, whose node fact is absent.
        - `ensureVolumesAttachedForInstance` then returns (false, nil) every cycle ("waiting for volumes").
        - The storage controller skips an attached volume without a node (controllers/storage.go:324), so the
          volume is never usable again without manual repair.
        - It fails closed (no start without a mount). It was the same on the base, and it lies outside the approved
          requirement ("attached to this node"). It is the same class as M1. Extend the repair in M316 or file a
          bug: the user's decision.

## 7. Real-user check on the docs test host (main session; checks `install-host:volume-refusal` and `install-host:volume-restart-refusal`)

- [x] 7.1 On the fresh Debian 13 VM 192.168.100.103, following the installation guide as written:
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
  - Main session, 2026-12-16, binary built from 9c6b67c6 with the release flags (`cca version` → `cca
    9c6b67c6-m316`). Full log: `/tmp/claude-1000/s/059238564573/scratchpad/m316-g7/log.txt` (scratchpad).
    - **Host:** .103 unreachable (No route to host) and not fresh (v1.95 cluster). At the user's request a new
      vmherd VM `cca-docs` on m4800: Debian 13 cloud image, 2 CPUs, 4 GB, 192.168.125.10 on its own network
      `cca-docs`, project `~bojan/vmherd/cca-docs`.
    - **Prepare a fresh host (Debian) and Quick install:** run as written; containerd active, `/usr/sbin/nft`,
      `/opt/cni/bin/bridge`, `/usr/bin/etcd` present. One substitution: the unreleased binary installed with the
      guide's own `sudo install -o root -g root -m 0755 cca /usr/local/bin/cca` instead of the download.
    - **Step 1:** `cca init --advertise-address 192.168.125.10 --node-id ctrl -o ~/cca-init`, `sudo
      ~/cca-init/setup.sh` (exit 0), `sudo systemctl enable --now cca-server cca-agent`; `sudo cca status`: node
      `ctrl` alive. The unit has no storage flag. Agent journal line 10: `Agent ctrl: no storage backend:
      instances whose service declares a volume do not start on this node (set --storage-backend and
      --storage-dir)`.
    - **Steps 2–3:** two busybox services, `withvolume` (`volume data /data`, writes `date` to
      `/data/written-by-withvolume.txt`) and `novolume`, `instances 1` each (my first apply lacked `instances`:
      desired 0, my error). After 60 s:
      - `cca get instances`: `novolume-73fb4d78df 1/1 running`; `withvolume-c7807d876f 0/1 pending`, REASON
        `waiting for storage: this node's agent has no storage backend (start cca agent...` (column cut).
      - `cca describe instance withvolume-c7807d876f`: `State: pending`, `Reason: waiting for storage: this node's
        agent has no storage backend (start cca agent with --storage-backend and --storage-dir)`.
      - Journal: exactly one line for the instance at WARN: `instance not started: its volumes cannot be mounted
        ... volumes=data reason="waiting for storage: ..."` (count 1 after 90 s). Alongside it, the INFO line
        `starting instance` every second (72 in 72 s), from `agent/crash_loop_backoff.go:57`, which M316 does not
        change.
    - **Step 4 as written fails:** `cca init ... -o ~/cca-init --storage-backend local --storage-dir
      /var/lib/cca/volumes` exits 1: `error: secret root key /home/vmherd/cca-init/secret-root.key already
      exists; it is never overwritten`. Before refusing, it had rewritten every CA and certificate in `~/cca-init`
      (all 16:45:19; `setup.sh` and the key 16:41:35). My script then ran the old `setup.sh` anyway (not chained
      with `&&`, my error): it installed the new PKI under the running server, the CLI got `bad certificate`, the
      node was marked unreachable after 1m38s and both instances were replaced (new IDs). Expected behaviour after
      that error.
    - **Step 4, as a user who deleted `~/cca-init` (as the guide advises):** the half-written directory moved
      aside, `cca init` into a fresh `~/cca-init` with both flags: `setup.sh` lines 256–257 carry
      `--storage-backend local` and `--storage-dir /var/lib/cca/volumes`; `setup.sh` exit 0; the guide's
      `systemctl enable --now cca-server cca-agent` restarts nothing (both processes still from 16:41:39). After
      `sudo systemctl restart cca-server cca-agent`: journal `Agent ctrl: storage enabled (local-path:
      /var/lib/cca/volumes)`.
    - **Step 5:** `withvolume` stayed `pending`, `waiting for volumes`, `cca get volumes` → `No volumes found`:
      my config lacked the top-level `volume data { size 1Gi  persistent true }` that dsl.md requires (my error;
      `cca apply` accepted the undeclared mount). With it added: `withvolume-8864350093 1/1 running`,
      `cca get volumes` → `data 1Gi exclusive attached ctrl 8864350093 /var/lib/cca/volumes/data`, and
      `/var/lib/cca/volumes/data/written-by-withvolume.txt` holds `Wed Dec 16 16:49:07 UTC 2026`.
    - **Guide wrong or missing (to fix in 5.2):**
      1. "Persistent volumes on this worker" says the status reason in `cca get instances` names both flags: that
         column is cut before them; only `cca describe instance` shows them.
      2. "Services with volumes on this host?" tells only how to set storage at the first `cca init`. On a host
         already set up there is no working path: `cca init` again into the same directory refuses (above), into a
         new one it creates new CAs, and `systemctl enable --now` does not restart running services.
    - **Seen, not caused by M316's diff, for the user to decide (not fixed here):** the failed `cca init` rewriting
      CAs before refusing; `cca apply` accepting a mount of an undeclared volume that then waits forever with a bare
      `waiting for volumes`; the per-second INFO `starting instance` line for an instance that does not start.
    - **Agent restart without storage (main session, 2026-12-16, during the 5.2 check):** with `withvolume` running
      on its volume, the storage lines removed from the unit and the agent restarted. The stop ended both
      containers (containerd `shim disconnected` 16:52:20.78 and .98, `performAgentShutdownCleanup`). The new agent
      started `novolume` again and refused `withvolume` (one WARN, the storage reason). `cca describe instance`
      showed `State: running`, IP 10.100.0.4, and `ctr tasks ls` had no task for it. That contradicted migration
      step 3; the user chose A (design.md "Decisions recorded", task 2.4). Rechecked after 2.4 in 7.2.
- [x] 7.2 Check `install-host:volume-restart-refusal` on `cca-docs` with a binary built from 2.4's fix: with
  `withvolume` running on its volume, remove the storage lines from the agent unit and restart the agent; record
  `cca get instances`, `cca describe instance` (`pending`, the storage reason) and `ctr tasks ls` (no task). Put the
  lines back as the guide's upgrade step says, restart; record the instance `running` with `/data` mounted.
  - Main session, 2026-12-16, binary built from f1d77d5a with the release flags (`cca version` → `cca
    f1d77d5a-m316`). Script `/tmp/claude-1000/s/059238564573/scratchpad/m316-g7/restart-check.sh`, output appended
    to `/tmp/claude-1000/s/059238564573/scratchpad/m316-g7/log.txt` (scratchpad).
    - **Phase 1, "4. Upgrade" with storage first:** the unit holds both storage lines; binary installed, `sudo
      systemctl restart cca-server cca-agent`: both instances `1/1 running` again (`withvolume` IP 10.100.0.9),
      two tasks RUNNING.
    - **Phase 2, storage lines removed, `daemon-reload`, `restart cca-agent`, 30 s:** journal `no storage backend…`
      and one WARN `instance not started: its volumes cannot be mounted … volumes=data reason="waiting for
      storage…"` (17:40:22.206). `cca get instances`: `withvolume-8864350093 0/1 pending … waiting for storage:
      this node's agent has no storage backend (start cca agent...`. `cca describe instance`: `State: pending`,
      `Reason: … (start cca agent with --storage-backend and --storage-dir)`. `ctr tasks ls`: only `novolume`.
      Before 2.4 the same steps showed `State: running` (7.1).
    - **Phase 3, the two lines back before `--dns-upstream` as "Persistent volumes on this worker" says,
      `daemon-reload`, restart:** `Agent ctrl: storage enabled (local-path: /var/lib/cca/volumes)`;
      `withvolume-8864350093 1/1 running` (IP 10.100.0.12), task RUNNING, bind mount `/data` ←
      `/var/lib/cca/volumes/data`, `written-by-withvolume.txt` rewritten at 17:40.
    - Still seen: the per-second INFO `starting instance` line (7.1, for the user to decide).

## 8. Closing checks

- [x] 8.1 Lint and unit tests:
  - `gofmt -l agent/ cmd/cca/` prints nothing;
  - `golangci-lint run ./...` reports 0 issues;
  - `go test ./... -count=1` passes;
  - `openspec validate agent-volumes-fail-closed --strict` passes.
  - Record the commit and the results.
  - Main session, 2026-12-16, on 05e21e47 (code equal to ed057acb):
    - `gofmt -l agent/ cmd/cca/` → empty. `golangci-lint run ./...` → 0 issues.
    - `go test ./... -count=1` → exit 0: 20 packages ok, 2 without tests, no FAIL.
    - `openspec validate agent-volumes-fail-closed --strict` → valid.
    - To repeat if group 7 or a review changes code.
- [x] 8.2 Independent review: `code-reviewer` (Opus, effort high) on the milestone diff, against this change's
  specs, design and checklist. It runs the new tests on the base commit and confirms they fail there.
  `security-audit` (Opus, effort high) runs too, scoped to:
  - the operator input `cca init` writes into the root-run `setup.sh` and the systemd unit (the allowlist of D5);
  - the `cca join` (enrolment) output.
  - At most two rounds. After each round the main session stops and waits for the user's go.
  - Record each finding as fixed or rejected, with one line of reasoning.
  - Round 1 (2026-12-16, range 4bdd4350..e28369c9). The user's go named the scope: one full-diff code review, plus a
    security audit restricted to the storage refusal path and the new instance-state write.
    - Not audited in round 1: the `cca init` input written into `setup.sh` and the unit (D5 allowlist), and the
      `cca join` output, both named above. Raised with the user.
    - `security-audit`: PASS, no finding.
      - Report: scratchpad m316-review-r1-security.md.
      - Evidence: `go test ./agent/ -run 'Volume|Refus|ConcurrentStop|InstanceWrite'` 34 passed.
      - Checked by the main session:
        - `runtime.Start` is called only at agent/agent.go:957;
        - a move deletes `placement/node/{source}/{id}` in the same group (scheduler/scheduler.go:920), so the
          refusal's guarded write fails for an instance that left the node.
    - `code-reviewer`: REQUEST CHANGES, one Medium.
      - Report: scratchpad m316-review-r1-code.md.
      - Codex did not run: usage limit until 2026-12-18.
      - Base runs as recorded: the 84b880c8 tests fail on 4bdd4350 (cmd/cca on f3c0e941), and the 1a13661e test
        fails on 22b47246.
      - `go test ./agent/ ./cmd/cca/` ok on e28369c9.
    - M1 (Medium), CONFIRMED in the code: a half-written exclusive attach refuses the instance for good and rewrites
      its reason 3 times every cycle.
      - Cause, part 1: `WriteObservedVolume` makes separate Puts in a loop (types/codec.go:521), with node before
        `mount_path`.
      - Cause, part 2: `attachExclusiveVolumeForInstance` only logs that error (agent/agent.go:1993).
      - Cause, part 3: once the state is `attached` and the node is this node, the attach is skipped
        (agent/agent.go:1955), so `mount_path` is never written again.
      - Trigger: the `mount_path` Put fails once, or the agent dies between the node Put and the `mount_path`
        Put.
      - Impact: every following start is refused, and each cycle writes "waiting for volumes", "starting" and the
        refusal.
      - Before M316 the same state started the container without the mount.
      - Affected: the local-path backend only. The shared path (NFS) runs every cycle and returns its errors.
      - Both providers can repeat create and attach for the same node (storage/local.go, storage/nfs.go), so
        re-attaching is safe.
      - Reviewer's probe: 51 cycles, 0 starts, 153 reason writes.
      - The 6.1 rejection of the churn was WRONG: it stated that the attach writes state, node and mount path in
        one write, and it does not.
      - Fix: waits for the user's go.
      - User decision 2026-12-16: option A, plus the reason-write measurement → task 2.5.
  - Round 2, scope set by the user on 2026-12-16 (design.md "Decisions recorded"), after 2.5 and 6.3:
    - `code-reviewer`: only the attachment-retry fix and its tests. It checks the recovery path, idempotency,
      error propagation, and that the instance cannot start before the host path and mount are valid.
    - `security-audit` covers three areas:
      - the retry and its error handling;
      - `cca init`'s input into the root-run `setup.sh` and the systemd unit: quoting, injection boundaries, file
        permissions, supplied values;
      - the `cca join` output: credentials, private keys, tokens.
      It separates exploitable findings from theoretical concerns.
    - Codex: record it as unavailable (usage limit), not as a failed review.
    - Then stop. No push, no release.
  - Round 2 results (2026-12-16, HEAD 2d2ec1f0; Codex unavailable (usage limit), not a failed review). Reports:
    scratchpad m316-r2/code-review.md and security-audit.md.
    - `code-reviewer` (Opus high): PASS, no admitted finding.
      - Recovery: agent/agent.go:1955–1967.
      - Idempotency, local-path and NFS: storage/local.go:54–118, storage/nfs.go:97–120.
      - Error propagation: agent.go:2005 → volume_gate.go:78 → agent.go:795.
      - No start without a path: the start's lookup reads the path again, agent.go:2079/2100.
      - Base check: in its own worktree, with agent.go from 46d46f3a, all three new tests fail as recorded.
      - On HEAD: `go test ./agent/ ./storage/ -count=1` ok, `-race -count=3` on the new tests ok, `go vet` ok.
      - The known items of 6.3 are not worse than recorded.
      - Notes, not findings, checked by the main session:
        - (n1) three stale line numbers in design/graphs/CALL_GRAPH.md: :145 `attachSharedVolumeForInstance` :1731,
          really :2057, stale before M316; :168 :2077, really :2079; :169 :2098, really :2100. Confirmed; to fix after
          the user's go.
        - (n2) NFS reports `SupportsSharedAttach` true, so the exclusive repair runs only on the local-path backend
          in production. Its NFS guard test covers the shared attach, which repeats every cycle anyway. Confirmed
          (storage/nfs.go:124). No change.
    - `security-audit` (Opus high): FINDINGS, one Medium, pre-existing. Nothing exploitable in the M316 diff.
      - Area 1 (the retry): no finding.
      - Area 3 (`cca join` output): no finding. Only paths, the node ID, the server URL, the principal and the
        storage note reach stdout; no token in errors or logs; keys are written at 0600.
      - Area 2, M316 part: the `--storage-dir` allowlist holds (cmd/cca/agent_storage.go:39–58).
      - Area 2, whole surface, MEDIUM pre-existing, CONFIRMED by the main session in the code:
        - The Ansible control-plane roles run `cca init -o /tmp/cca-init` with
          `creates: /tmp/cca-init/setup.sh`, then run that script as root
          (deploy/ansible/roles/controlplane/tasks/main.yml:5–17; ha-controlplane/tasks/main.yml per the report).
        - A local user who creates /tmp/cca-init first can plant setup.sh: init is skipped, and root runs the
          planted script.
        - Or they can pre-own the directory and plant files or symlinks: `MkdirAll` keeps an existing directory's
          mode (cmd/cca/command_init.go:328), and `os.WriteFile` follows symlinks and keeps an existing file's mode
          (:588). The CA keys then become readable or replaceable.
        - The auditor reproduced the second path without root.
        - Not in the M316 diff: the guide uses `-o ~/cca-init` (website/installation.md:390), and M316 does not
          touch the output path.
        - Rejected for M316 (not attributable to the diff). It is a confirmed security bug, to be filed as its own
          milestone; priority is the user's decision.
      - Theoretical, recorded only:
        - `--advertise-address`, `--cluster-cidr`, `--vip-cidr` and `--output` reach setup.sh unvalidated; only the
          operator who runs it as root writes them (D5 reasoning).
        - The D5 allowlist accepts `/` or /var as `--storage-dir`: an operator mistake, same as before M316.
        - The join token is visible in ps and shell history: single-use, TTL.
        - Any node can rewrite another volume's facts (security/rbac.go:154, until M181).
        - Two nodes race on a free local volume with no CAS: pre-existing, unchanged by the retry.
- [x] 8.3 Patterns review: a separate `code-reviewer` run on the diff, against design/Anti-pattern.md and its
  references. Record each finding as fixed or rejected.
  - Closed 2026-12-16 (ticked at the closing run, records below): R1–R3 were fixed in 8.3.1 and A1 and A3 rejected
    as pre-existing. A2 was left out by the user's decision. The re-check of the fix diff (8.3.3) approves.
  - Run 2026-12-16 (code-reviewer, Opus high, range 4bdd4350..6dc87c7b). Verdict FINDINGS: three rule violations and
    three advisory points. No architectural drift: the refusal path writes facts and only observed/ keys. Codex:
    unavailable (usage limit until 2026-12-18), not a failed review. Report:
    `/home/bozhan/ccattler-handoff/m316/m316-patterns.md`.
  - Main-session check of each finding in the code (2026-12-16). Every one is confirmed as stated. None is a
    behaviour defect: the code works today. M316 is closed to code changes except for genuine defects in its scope
    (user decision 2026-12-16), so each fix waits for the user's decision:
    - **R1 confirmed** (typed enums, duplication): `cca init`'s new validator spells out its own backend set and
      flag-pair check (cmd/cca/agent_storage.go:41–48). The agent already has both (cmd/cca/command_agent.go:148–157),
      and the diff extended the agent's pair check. Today they agree. A backend added to only one of them would let
      `cca init` write a unit the agent refuses, or the reverse. Fix: one typed backend set and one shared pair check.
    - **R2 confirmed** (duplication): `cleanupStaleVolumeGateState` (agent/volume_gate.go:109–120) adds two more
      copies of the "drop entries no longer placed" loop, making five. The same file already uses `maps.DeleteFunc`
      for this (agent/agent.go:2354). Fix: `maps.DeleteFunc` for both new maps.
    - **R3 confirmed** (doc comments of at most 4 lines): `publishRefusalReason` (agent/volume_gate.go:58–63, 5
      lines), `resolveVolumeMountsForSpec` (agent/agent.go:2073–2078, 5), `ensureVolumesAttachedForInstance`
      (agent.go:1929–1934, 6), and three test comments (agent/volume_gate_test.go:523, :576; agent/agent_test.go:872).
      Fix: shorten them.
    - **A2 confirmed, advisory** (duplication): `reconcileDesiredInstance` had three copies of the 3-line token
      revoke block at base (4bdd4350) and has four now (59b043f3 adds the one at agent.go:815). Fix: one small helper.
    - **A1 rejected for M316, pre-existing:** `executeReconciliationCycle` was 112 lines at base and is 116 now (the
      diff adds 4). It was over the 80-line limit before M316. Splitting it refactors cycle logic M316 does not own.
    - **A3 rejected for M316, pre-existing:** `ensureVolumesAttachedForInstance` attached in map order at base too
      (`for volumeName := range volumeMounts`, 4bdd4350 agent.go:1926). It still converges.
  - User decision 2026-12-16 (design.md "Decisions recorded"): R1–R3 are fixed in M316, A2 stays advisory, and
    the closing evidence gains `deploy-run:volume-survives-recreation`.
- [x] 8.3.1 Fix R1, R2 and R3 as recorded above, with no behaviour change. Unit tests, gofmt and golangci-lint pass.
  Done in 45d840c9: `gofmt -l` empty, `golangci-lint run ./cmd/cca/ ./agent/` 0 issues, `go test ./agent/` ok,
  `go test ./cmd/cca/` ok (in the CI-style unshare with a tmpfs /etc/ccattler); error texts unchanged.
- [x] 8.3.2 Add the check `deploy-run:volume-survives-recreation` (design.md, decision after the patterns review):
  a sourced script under `test/e2e/`, called from `cluster_test.sh` whenever airflow is in the workload set, plus
  its entry in design/TESTING.md and in any graph that lists the deploy steps. Run it on the deploy VMs before it
  is committed, and record the result.
  - Runs on the deploy cluster, 2026-12-16, by the main session. The cluster runs an older `dev` build. The harness
    copies cluster_test.sh's environment (`/home/bozhan/ccattler-handoff/m316/run_volume_check_on_deploy.sh`):
    - Probe 1 (read only): two script defects. The containerd ID is `<service>-<id>`, and an exclusive volume's
      JSON has top-level `node`/`instance`/`mount_path`, not `attachments[]`. Sent back and fixed.
    - Run 1: `vmherd ssh` quotes each argument on its own, so the two-argument `cca exec` failed with exit 127
      before the restart. Sent back and fixed (one command string per call).
    - Run 2 (log: `/home/bozhan/ccattler-handoff/m316/volume-check-run2.log`): the bind check before the restart
      passed, and the marker was in the host path. `cca restart 20868ddb18` gave replacement `b4bdb5a1c1` on the same
      node within 5 s. The check then failed with "no redisdata attachment for instance b4bdb5a1c1".
      - By hand afterwards: the new container `redis-b4bdb5a1c1` binds `/var/lib/cca/volumes/redisdata` at `/data`,
        and `dump.rdb` is still there. But the volume record says state `available`, instance `20868ddb18`.
      - Agent log on worker-1: the new instance started at 19:58:46.433. The volume was still recorded as
        attached to this node with a host path, so the attach was skipped (agent.go:1955–1959) and the record kept
        the old instance. About 0.4 s later the old container's removal ran `detachVolumesForInstance`
        (agent.go:2136, called at :1113). That wrote state `available` without checking that another instance on
        the node still uses the volume.
      - Pre-existing: the skip and the detach are both at base 4bdd4350, and M316 changed neither for this case. Not
        in M316's diff. Reported to the user with options; the check stays uncommitted until the user decides.
    - The user filed M326 and asked for the lookup by name. The lead developer reworked the lookup: an exclusive
      volume's recorded node and host path, which must equal the instance's node. Probe 3 resolved the stale record
      to `cca-deploy-worker-1 /var/lib/cca/volumes/redisdata`.
    - Run 3, 22:21 (log: `/home/bozhan/ccattler-handoff/m316/volume-check-run3.log`): PASS.
      - Before: `b4bdb5a1c1` binds the host path. The marker was written and found on the host.
      - After the restart: replacement `310e7a282f`, on the same node within 5 s, binds the same path and reads the
        marker back.
      - Checked by hand afterwards:
        - only `redis-310e7a282f` exists, and its `/data` is a bind of `/var/lib/cca/volumes/redisdata`;
        - the marker is removed;
        - the record reads `attached`, node worker-1, instance `310e7a282f`.
      - The correct record came from timing (agent log): it was `available` from run 2, so the new instance really
        attached it. Then the old instance's detach stopped early because its service fact was gone, and wrote
        nothing. Added to M326.
    - Main-session reading of the script and of Step 5.19: it follows the five approved steps, every `ssh_vm` call
      passes one string, and the step runs whenever airflow is in the workload set. The user's next message asked
      for a strict instance match, which conflicted with the lookup by name (design.md, "Open, 2026-12-16").
    - Resolved by the user the same day (design.md, "Resolved 2026-12-16"): option A, the lookup by name. Run 3 is
      the check's verification, and the strict match belongs to M326.
  - Done: the check is committed with the lookup by name, and run 3 above is its verification on the deploy VMs.
- [x] 8.3.3 Main-session verification of 8.3.1 and 8.3.2, then a patterns re-check (`code-reviewer`) of their diff
  only.
  - Patterns re-check, 2026-12-16 (code-reviewer, Opus high; no Codex pass, unavailable until 2026-12-18): APPROVE
    for `git diff 610763f1 3bef17ec`. Report: `/home/bozhan/ccattler-handoff/m316/m316-patterns-recheck.md`.
    - R1, R2 and R3 are resolved, with no new finding. The reviewer also ran go build, go vet and the targeted
      tests, shellcheck and the doclen/funclen tools.
    - Advisories, checked in the code and not acted on (M316 takes no further code changes except for a genuine
      defect, user decision 2026-12-16):
      - A1, confirmed: Step 5.19's workload loop is one more copy of a loop that cluster_test.sh already has
        8 times (lines 205, 757, 770, 1372, 1670, 1843, 1961, 1979), next to the one-line form at :876. It
        extends an existing duplication; a `workload_selected` helper would replace all of them.
      - A2, confirmed: another hand-written deadline loop. No shared waiter is loaded at Step 5.19, and none
        removes the marker on failure.
      - A3, confirmed: the backend list `"local" or "nfs"` is still written out in two error texts, and one shell
        doc comment has 5 lines. The 4-line rule is written for Go functions.
  - Main-session verification, 2026-12-16:
    - 8.3.1 (45d840c9):
      - The error texts and the order of the checks are unchanged: the typed constants equal the old literals.
      - `gofmt -l` is empty, and `golangci-lint run ./cmd/cca/ ./agent/` reports 0 issues.
      - `go vet` passes, and `go test ./agent/` passes.
      - `go test ./cmd/cca/ -count=1` passes, run in a user and mount namespace with a tmpfs over
        `/etc/ccattler`, because of the CA-file gotcha on m4800.
    - 8.3.2: `bash -n` passes on both scripts. `shellcheck -x` is clean on the check and adds no warning in
      cluster_test.sh. The three script defects were found by probe 1 and run 1 on the cluster, and run 3 passed.
      Reading the code against the approved steps is recorded under 8.3.2 above.
- [x] 8.4 Closing run: a full Deploy Testbed run (M231 rule) on the final commit. Its job summary says `full run`,
  no check group skipped, every replay case. Record its run ID, that the whoami, wordpress (where the workload set
  includes it) and airflow volume instances reach `running`, and that `deploy-run:volume-survives-recreation`
  passed. Correction (2026-12-16): airflow's volumes are `type local` (the local-path backend). Only whoami's and
  wordpress's volumes are on the NFS backend.
  - Closing run, 2026-12-16: Deploy Testbed run 49897325108 (workflow_dispatch, 20:28–20:41Z), success, on
    8242fe17. The runner checked out that commit and built the binary from source.
    - Summary step inputs: `RUN_KIND=full`, deploy and replay both `success`, so the summary reads "Deploy
      Testbed: full run … it can close a milestone".
    - Workloads: `airflow,whoami,whoami-multiport,gate-tls`, the workflow default. WordPress is not in the set.
    - Skipped check groups: none, logged twice. Adversarial replay: all cases, 22 cases, "Results: 51 passed,
      0 failed, 0 skipped".
    - Volume instances in the final status: redis (`redisdata`, local) 1/1 running on worker-1, metadata-db
      (`pgdata`, local) 1/1 running, whoami (NFS) 2/2 running. No "waiting for volumes" or refusal in the log.
    - `PASS (deploy-run:volume-survives-recreation)`: `redisdata` at `/var/lib/cca/volumes/redisdata` survived the
      recreation of `6842769445` as `cd5ca0ff1d`.
    - Commits after the run: 021c552f and 57c52572, CALL_GRAPH line numbers only (the user's request while the run
      was in progress). No code changed.

## Workflow follow-up

- Release with `scripts/release.sh M316 <version>`. Then archive the change, syncing its specs into
  `openspec/specs/persistent-volumes/` (new) and `openspec/specs/host-setup/`.
