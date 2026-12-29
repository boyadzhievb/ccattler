# Tasks

Milestone M374. **Implementation approved by the user on 2026-12-28** (design.md, "Decisions of the user"); one local commit approved after review round 2, the push is the user's.

## 1. Tests first

- [x] 1.1 Flow 45 altered: the stop during a start, the mark, the start lock, the leftover's proofs and D4; Flow 41 for the claimed volume. Verify: read against design D1 to D4; `TestDocCrossCheck*`.
  Result (2026-12-28): Flow 45 has the stop during a start, the mark, the lock, the proofs and D4; Flow 41 the claimed volume; `go test ./integration -run DocCross` passes.
- [x] 1.2 The fakes can leave a process, a cgroup and a runc state behind when a task's creation is cancelled, as seen on cca-iso. Verify: with today's code a second start fails in the fake as it did there.
  Result (2026-12-28): the fakes leave the process, cgroup and runc state (`runtime/leftover_fake_test.go`); with the code before the change a second start fails with "a process still lives in" (red run).
- [x] 1.3 The Go tests named in both specs. Verify: recorded failing on the base commit; tests that pass there (`TestSlowStartIsNotCutOff`, `TestSweepKeepsNamespaceWithProcess`, cases of `TestUnprovenLeftoverIsKept`)
  fail with a broken version.
  Result (2026-12-28): red run before the implementation, on the old behaviour with only the seam fields added: behavioural failures. Passing there, each caught by a broken version: `read_after_lock` (mark read before the lock),
  `TestSlowStartIsNotCutOff` (limit without a stop), `TestSweepKeepsNamespaceWithProcess` (no process check), and the stop cases `namespace`, `before-container`, `container` (5 s limit removed).
- [x] 1.4 A test with real runc as root: a container created and not started is recognised and removed; a running one, one that ran and ended, and one with another attempt number, are not; `runc state` reports the annotation. Verify: run on a VM of cca-iso, output recorded here; skipped without root, and
  that is said in the closing note.
  Note (2026-12-28): Test written: `runtime/leftover_linux_test.go` (`TestRealRuncLeftover`), skipped here without root. Not run yet; build with `CGO_ENABLED=0 go test -c ./runtime` and run as root on the VM.

## 2. Implementation

- [x] 2.1 D1. Verify: the tests of `instance-stop`; the existing start and stop tests unchanged.
  Result (2026-12-28): `TestStopDuringStartLeavesNothing`, `TestStopDoesNotRaceAnUnsettledStart`, `TestStopLeavesAHungWorkloadStart`, `TestSlowStartIsNotCutOff` pass; existing tests pass unchanged except one call of `setUpNetwork` in
  `network_proof_test.go`, which got a second context argument.
  Rework (2026-12-28): a stop, of this or another process, takes the instance's lock and waits up to 10 s for a start under way (`TestStopDoesNotRemoveAStartUnderWay`, `TestFinalStopStopsALateSettledStart`,
  `TestStopDoesNotWaitForOtherStarts`); the delete after a failed `task.Start` has the call limit (`TestDeleteAfterAFailedStartIsLimited`).
- [x] 2.2 The mark, the attempt number and the start lock (D2), with the cost per start measured. Verify: `TestMarkIsGoneBeforeWorkloadStarts`, `TestStartNeedsMarkWithdrawn`, `TestCleanupNeverActsOnStaleMark`; time of a start before and after recorded here.
  Result (2026-12-28): the three named tests pass. Cost of a start, measured on ext4 with the fake containerd and network and the real file writes and locks, 200 starts x 5: about 34 ms before, 47.5 ms after (+14 ms).
- [x] 2.3 The removal (D2, D3). Verify: the tests of `container-network`; each proof taken out once makes a test fail.
  Result (2026-12-28): each proof taken out once is caught, except one that another check repeats ("no runtime state" by the status check).
  Rework (2026-12-28): a start ends a created or paused task only as a proven leftover (`TestCreatedTaskWithoutProofIsKept`, `TestCreatedTaskWithItsMarkHeals`, `TestRequestedStopEndsACreatedTask`).
- [x] 2.4 D4. Verify: `TestLeftoverKeepsVolumeClaimed`; the mount tables read on a real machine as root; M358's stop and volume tests unchanged.
  Note (2026-12-28): `TestLeftoverKeepsVolumeClaimed` and M358's tests pass. Open: the mount tables are not yet read on a real machine as root.
  F4 (2026-12-28): the snapshot of a marked container with no user of its key is removed and confirmed before
  the mark (`runtime/leftover_snapshot_test.go`, `TestInstanceStartsAfterInterruptedStart/killed_before_the_container`).
  F5 (2026-12-28): one mount report or listing asks the filter once and reads the mount tables once
  (`runtime/leftover_reading_test.go`). Mutations in the scratchpad; not run on a cluster.
- [x] 2.5 `CALL_GRAPH.md`, `NETWORK_GRAPH.md`, `INSTANCE_LIFECYCLE_GRAPH.md`, `website/operations/troubleshooting.md` (the reason "a process still lives in"). Verify: `TestDocCrossCheck*`.
  Result (2026-12-28): the three graphs and `troubleshooting.md` updated; `TestDocCrossCheck*` passes.

## 3. Verification and closing (main session)

Main-session check of the first hand-back, 2026-12-28 (own run: full `go test ./...`, lint, darwin build pass). Found, to be reworked before the reviews:

- **F1, a stop races a start under way.** `agentLoopStopTimeout` (cmd/cca, 5 s) and the start's limit (5 s) end together, then the final stop goes on "anyway"; the stop skips a start only once it is noted as unsettled, and removes
  containers with a task before it asks for the start lock. Shown with a temporary test: a stop at `task-created` and at `task-start-asked` kills the task of the start under way, and the second one deletes the container and reports
  success. Breaks D1 ("nothing else acts on the instance meanwhile") and boundary 5.
- **F2, a created task without a mark is ended by the next start.** Killed between the withdrawal and the workload's start, with the task known to containerd: `removeExitedContainer` ends it because it is not `Running`. The failure
  table says kept and reported. With a valid mark the same path heals the instance, but outside the start lock.
- **F3, a call without a limit.** After a failed start of the workload `task.Delete` runs on a context without cancellation and without a time limit.

Check of the rework, 2026-12-28: F1 to F3 are fixed (own full test run, lint, race for runtime, darwin build; the two temporary tests now show a waiting stop and a kept container; code read). `TestRealRuncLeftover` passed as root
on cca-iso with real runc 1.4.0, with the first hand-back (worker-2) and with the rework (ctrl). Found on cca-iso, in rework:

- **F4, a snapshot left by a killed creation.** Ended between the snapshot and the container, every later start fails with "snapshot ... already exists" and the instance is replaced under a new ID. Seen with the old build
  (`m370pn-3e299fb84c`); by the code it remains in the new one after a kill. D4 item 2 asks for the snapshot's removal.
- **F5, the mount report became slow.** With 103 containers without a task (old `cca-init-*`) the exclusive-volume instances came back 66 and 86 s after an agent restart, with the old build 15 and 16 s: each such container costs a store
  scan and a reading of all mount tables, and the slow report is then paused.

Old build (v1.121.2-beta) on cca-iso: 30 orderly stops during starts left 6 processes, all 6 instances stuck until freed by hand, and 1 more instance lost its ID (F4's case); 30 kills left 7, all 7 stuck. The exclusive volume was never
mounted twice. A leftover of the old build met by the new one was kept, its process untouched, and reported (`pending`, "no mark shows that it never started").
Evidence: `~/ccattler-handoff/m374-2026-12-28/`.

**Final check, 2026-12-28, after F4 and F5** (own runs): full `go test ./...`, lint, darwin build, `-race` for the runtime's start, stop, mark, mount and snapshot tests pass (`-race` for the whole runtime package before F4 and F5; the
implementer's run on the final code covers runtime, agent and cmd/cca). Every scenario of both specs has an existing, passing test. As root on cca-iso: `TestRealRuncLeftover` 4 of 4 (its fake lacked the snapshot part added
with F4; one line added to the test) and `TestNamespaceIsNeverCreatedOnMainThread`.

- F4 on real containerd: a valid mark and a staged snapshot, back under its ID after 2 s; a snapshot without a mark is not removed, the start fails as today.
- F5: exclusive-volume instances back 16 and 17 s after an agent restart with 103 taskless containers.
- **60 rounds on cca-iso, final build bbff3e6eba12 against v1.121.2-beta:**

  | 30 rounds each | processes left | stuck | lost their ID | rounds with nothing left: median, longest return |
  |---|---|---|---|---|
  | orderly stop, old | 6 | 6 | 1 | 21 s, 37 s |
  | orderly stop, new | 0 | 0 | 0 | 16.5 s, 24 s |
  | kill, old | 7 | 7 | 0 | 19 s, 38 s |
  | kill, new | 4 | **2** | 0 | 13 s, 16 s |

  With the new build the names and addresses were the same before and after, and the volume was never seen mounted in more than one container. Healed leftovers came back after 28 and 29 s.
- **The two stuck ones** (`m374b-32cfcbe927`, `m374b-7babed524a`): killed after the mark was withdrawn and before the workload started, containerd still had the container. Kept and reported, as the failure table asks; freed by hand with
  `runc delete`. An interim build without F4 and F5 had 5 leftovers in 30 kills, none of this kind.
- **The table's "a window of milliseconds" is too low:** measured over 11 starts it is 17 to 97 ms, median 31 ms, about 11 % of a start, most of it runc's own start of the workload. It cannot be shortened without weakening the proof.

Decided during the implementation, for the reviews and the user: a lock file for each instance (`/run/ccattler/instance-start-{id}.lock`), so that a stop waits up to 10 s for a start of the same instance and not for unrelated ones (F1);
the mark also stores the volume directories, for the mount check once containerd and runc have forgotten the container; a damaged mark blocks its instance until a person removes the file; a created container without a network of its own is
kept even with its mark, since no network record proves it.

- [x] 3.1 Lint, `go test -race` for runtime and agent, integration; every requirement read against the code; reachable cases the spec missed. Verify: commands and results here.
- [x] 3.2 cca-iso with the old and the new build: at least 30 orderly stops and 30 kills during container starts, with a stateful instance and an exclusive volume among them. Verify: leftovers, IDs, addresses and
  volume users of every round; the old build leaves some; with the new one every instance runs again under its ID, except a leftover without proof, which is counted and named.
  Also a leftover made by the old build, met by the new one: kept and reported.
- [x] 3.3 `code-reviewer` (correctness with one Codex run, then patterns with data structures and algorithms) and `security-audit`. At most two rounds, stopping after each for the user. Verify: every finding
  recorded here as fixed or rejected.
- [x] 3.4 Pushed by the user; the Test workflow passes. Verify: run ID.
  Result (2026-12-29): Test 52395039551 passed on 3006d822; there also E2E 52395038898, CodeQL 52395039115, Trivy 52395039114, Pages 52395039007.
- [x] 3.5 Full Deploy Testbed run on the same commit, started by the user. Verify: run ID and `full run` in its summary.
  Result (2026-12-29): Deploy Testbed 52395119060 passed on 3006d822, run kind `full`, no check group skipped, replay 51/0/0. Log: `~/ccattler-handoff/m374-2026-12-28/ci-3006d822/`.

### Review round 1, 2026-12-28 (candidate 8423e278fb7093b6, the same before and after both reviews; nothing changed since)

`code-reviewer` with one Codex run: request changes. `security-audit`: needs work. Checked in the code by the main session; what to do is the user's decision. Evidence: `~/ccattler-handoff/m374-2026-12-28/review-1/`.

- **R1, High (code review; Medium in the security review), confirmed:** the volume check before a start stops the instance's own created or paused container without a mark (`agent/volume_ownership.go:312`), so with an exclusive volume an
  unproven container is ended. The line is M358's, on purpose; it conflicts with M374's boundary 3. Shown by both reviewers on the fakes, not on a node.
- **R2, Medium, confirmed:** `unendedContainers` (`runtime/leftover_cleanup.go:180`) drops a failed task look-up, so one unanswered call lets a start end an unproven container.
- **R3, Medium, confirmed in the text:** the recovery guide says that "created" never ran its command (design D2 says it is no proof), tells to end a process without a check, and does not name the damaged mark file.
- **R4, text:** the 5 s for the step in flight is kept. The 10 s is a stop's wait for the instance lock, that is for the start and its cleanup; proposal and design say "up to 5 s longer" and do not name it. A final stop also waits the
  whole 10 s when the start is given up during the wait (measured). The total stays at most 85 s, below systemd's 90 s.
- **R5, tests:** 11 of the reviewer's 14 valid mutations survive, also all at once: protections that are right today and that no test holds.
- **Rejected:** Codex, High, a leftover without a network is missed by a stop: every production command sets the network.

### Rework after round 1, 2026-12-28 (R1 to R5 approved by the user; checked by the main session; evidence: `~/ccattler-handoff/m374-2026-12-28/rework-1/`)

- **R1 fixed:** the volume check and a start remove the own created or paused container only through the proof (`RemoveUnstarted`), else it is kept. With Postgres and its exclusive volume on cca-iso, earlier candidate against new build:
  created without a mark: ended and replaced / kept; paused: ended when its back-off was over / kept, runs on after `tasks resume`; created with a mark: healed by both. The volume was in one container at every reading.
  Limit: nerdctl can tell only paused; its "created" is ambiguous and is handled as before.
- **R2 fixed:** an unanswered look-up fails the reading, in a start and in a stop (`ownContainers`, `hasNoTask`). **R4 fixed:** a stop's wait ends when the start is given up; both limits are named in proposal and design.
- **R3 fixed:** the guide checks what runs before it deletes. Its steps worked on the kept container: `runc init` shown, removed, the instance ran again after 4 s.
- **R5:** the 11 surviving mutations and the 3 that did not compile are each caught by a named test (the implementer's runs).
- **Own runs:** full `go test ./...`, lint, gofmt, darwin build, `-race` on the changed parts pass. No assertion of an existing test changed. cca-iso, build 7d5a85cd9f7a: 10 stops, nothing left, back after 10 to 21 s; 10 kills,
  2 left, both healed after 23 and 29 s, the others back after 11 to 12 s; none stuck.

### Review round 2 of 2, 2026-12-28 (candidate 20c0958e6a09ce80, the same before and after; without Codex)

`code-reviewer`: approve. `security-audit`: no open Critical, High or Medium. R1 to R5 closed. Evidence: `~/ccattler-handoff/m374-2026-12-28/review-2/`. Open, no product defect, for the user to decide:

- **L1, Low, guide:** for about 15 s after a kill a leftover that will heal shows the same reason as one that needs a person; deleting by name right after the healing would end the new workload. Text: act only when the reason is
  unchanged after a minute, and wait while it says `it is only ... old`.
- **T1, test:** no test holds that `RemoveUnstarted` fails when the container is kept. **T2, test:** the durability test uses injected functions; no test holds that production writes and syncs durably.
- **X1, text:** with nerdctl a start still removes a created container, as before M374; Flow 45, the design and the guide do not say so. **X2, comment:** `startGivenUp` is not nil while no stop waits.

**The five items are fixed, 2026-12-28** (user's decision; checked by the main session, no further review): L1 and X1 in the guide, X1 in Flow 41 and design.md, X2 in the comment; T1 `TestRemoveUnstartedReportsAKeptContainer`, T2
`TestMachineWritesMarksDurably`. Each new test fails when its protection is taken out (three mutations). T2 holds the wiring and that a directory sync reaches the kernel; that `writeFileDurably` syncs the file itself is not held by a test.
Full `go test ./...`, lint, gofmt and darwin build pass on the committed state. Not run on cca-iso again: no production code changed but one comment.

Known limits at the closing (2026-12-29):

- An agent killed after the mark's withdrawal and before the workload's start (17 to 97 ms) leaves a container that is kept and reported until a person acts: 2 of 30 kills in the comparison, with the old build 7.
- A paused container waits for a person.
- nerdctl still removes a created container without proof, as before M374.
- Setup steps are not covered (M378).
- No test holds that `writeFileDurably` syncs the file itself.
- That the waiting reason shows in the instance list was seen only in simulated tests.

### CI on 05d0a39f, 2026-12-28 (evidence: `~/ccattler-handoff/m374-2026-12-28/ci-05d0a39f/`)

E2E 52383699172, CodeQL 52383699098, Trivy and Pages passed. Test 52383699104 and Deploy Testbed 52383911814 (replay not run) failed: three test bugs, none in M374's code. Fixed on the user's go, tests only, each first made to fail:

- `deploy-run:database-clean-shutdown` took "ready" of the postgres image's temporary server for the database's and restarted it during the first initialisation, when the container ignores the stop signal; shown with v1.121.2-beta on
  cca-iso. `database_start_verdict` now waits for the end of the initialisation; self-test cases, and the old and the new check compared on a real log.
- `TestStopWaitEndsBeforeLeaseExpiry` (M377): the test replaced the global logger while a controller left running read it. The logger is set once now and only its output is switched: 3 of 3 race runs failed before, 48 rounds without a
  race after.
- `airflow_dag_load_selftest.sh`: the simulated clock also moved with the real time. With a delay of 1.1 s for each slice it failed before and passes now.

No failed run is repeated on the old commit; 3.4 and 3.5 passed on the new one, 3006d822.
