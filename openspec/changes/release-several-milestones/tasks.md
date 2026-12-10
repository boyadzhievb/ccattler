# Tasks

Milestone M303. Design: [design.md](design.md). Spec delta:
[specs/release-bookkeeping/spec.md](specs/release-bookkeeping/spec.md).

## 1. Tests first (record each result on the base commit before section 2)

- [x] 1.1 `integration/release_script_test.go`: a fixture-repository helper (D4: copy of `scripts/release.sh`,
  CLAUDE.md, milestones.md, `website/changelog.md`, `git init` and one commit, isolated `HOME` and git identity) and
  `TestReleaseScriptReleasesSeveralMilestones` (sub-case `order given`). Record it failing on the base commit
  (`go test -count=1 ./integration/ -run TestReleaseScript`): the base script refuses `M10,M11` as a malformed
  milestone.
  Result: on base f8acc77 both sub-cases (`two_milestones`, `order_given`) FAIL with "Error: milestone must be in
  format M<number> (e.g. M89), got: M10,M11" (and `M11,M10`).
- [x] 1.2 `TestReleaseScriptKeepsOneMilestoneOutput`: the changelog entry, status line, commit subject and body and
  tag annotation of a one-milestone release, compared exactly (date by pattern). Record it passing on the base commit
  as a regression guard.
  Result: PASS on base f8acc77 (whole changelog and CLAUDE.md compared, commit message `%B`, `diff-tree` file list,
  annotated tag on HEAD and its `%(contents)`).
- [x] 1.3 `TestReleaseScriptRefusesWithoutWriting`, sub-cases `unknown milestone`, `two rows`, `malformed list`,
  `duplicate milestone`, `tag exists`, `malformed tag`, `dirty tree`: non-zero exit, the message names the problem,
  files, HEAD and tags unchanged. Record each sub-case's result on the base commit (those that use a list fail the
  base's format check, so they pass there for the wrong reason; note which).
  Result on base f8acc77: `malformed list` (M10,,M11 / M10, / m10 / "M10 ,M11") PASS (the base format check refuses
  them, for the right reason). The six list-using sub-cases `unknown milestone`, `two rows`, `duplicate milestone`,
  `tag exists`, `malformed tag`, `dirty tree` FAIL: each refuses without writing, but only at the base's format check,
  and the test requires the message to name the actual problem (`M12`+"not found", `M11`+"rows", `M10`+"more than
  once", "already exists", "tag must be", "dirty"), so the wrong-reason refusal is caught instead of passing. The
  snapshot (files, HEAD, `git tag -l`, `git status --porcelain`) was unchanged in every sub-case.

## 2. Script

- [x] 2.1 `scripts/release.sh`: parse the comma-separated list (D1), look up exactly one row per milestone and refuse
  a duplicate, a missing row or two rows, all before the first write (D2). Verify: 1.3 passes.
  Result: list regex `^M[0-9]+(,M[0-9]+)*$`, `IFS=, read -a`, duplicate scan, `grep -c` per milestone (0 and >1
  refuse naming it); format, tag, row, dirty-tree and tag-exists checks all run before the first `sed_in_place`.
  `go test -count=1 ./integration/ -run TestReleaseScript -v`: all 7 refusal sub-cases PASS.
- [x] 2.2 Write the changelog entry, status line, commit subject and tag annotation for every milestone in the order
  given (D3), with one code path for one and several milestones. Verify: 1.1 and 1.2 pass.
  Result: per-milestone arrays joined by `join_with` ("; " for date line, status, annotation; "+" for the subject;
  newline for bullets), no one-milestone branch; SC2001 line replaced by `${MILESTONE_TITLE#"${MILESTONE} — "}`.
  `TestReleaseScriptReleasesSeveralMilestones` (both sub-cases) and `TestReleaseScriptKeepsOneMilestoneOutput` PASS.
- [x] 2.3 Usage text and header comment of the script show both forms; CLAUDE.md Release Process gains the bundle
  example (`scripts/release.sh M266,M298 v1.111.0-beta`); the bug-bundles note in milestones.md says how a bundle is
  released. Verify: `grep -n 'M266,M298' scripts/release.sh CLAUDE.md milestones.md`.
  Result: the grep shows scripts/release.sh:9 (header) and :60 (usage), CLAUDE.md:125 (Release Process),
  milestones.md:1266 (bug-bundles note: `scripts/release.sh <M1>,<M2> <tag>`).

## 3. Checks and review

- [x] 3.1 `shellcheck scripts/release.sh` clean (SC2001 included); `gofmt -l integration/` empty; `golangci-lint run
  ./integration/...` clean. Record the output.
  Result: shellcheck no output, exit 0 (SC2001 was reported on base f8acc77 at line 99); `gofmt -l integration/`
  empty; golangci-lint "0 issues."
- [x] 3.2 `go test -count=1 ./integration/ -run TestReleaseScript -v` and `go test -short -count=1 ./...`. Record the
  results.
  Result: all 3 tests and 9 sub-tests PASS (`ok .../integration 0.147s`); `go test -short -count=1 ./...` exit 0,
  every package `ok` or no test files, no FAIL.
- [x] 3.3 By-hand check on a scratch clone of this repository (never the real one): `scripts/release.sh
  M266,M298,M303 v0.0.0-m303check`, then read back `git show --stat HEAD`, the new changelog entry, the CLAUDE.md
  status line and `git tag -n9 v0.0.0-m303check`. Record what each shows.
  Result (2026-12-10, main session, scratchpad `m303check/run_check.sh` on a `git clone` of b706cc6; the real
  repository stayed clean, no `v0.0.0*` tag): one commit `M266+M298+M303: release bookkeeping for v0.0.0-m303check`
  touching only CLAUDE.md (1 line) and website/changelog.md; the changelog entry has the header with the `latest`
  badge (one badge left in the file), the date line naming the three titles in order, and three bullets (M266, M298,
  M303), each with its own row text; the CLAUDE.md status line names `M266 — …; M298 — …; M303 — …
  (v0.0.0-m303check)`; the tag is annotated, on HEAD, with the annotation naming the three milestones in order.
  First attempt in another clone stopped at `git commit` (a clone has no repo-local identity): CLAUDE.md and the
  changelog were modified and staged, nothing committed or tagged, as design "Failure cases" states for a write that
  fails half way. The check then set a placeholder identity in the clone.
- [x] 3.4 Push runs after the user pushes (Test, CodeQL, Trivy; E2E if the push starts one). Record run IDs.
  Result: the user pushed f94f6de (2026-12-10); all on f94f6de, all `success`: Test 48588965549, CodeQL 48588965641,
  Trivy 48588965568, Pages 48588965585, E2E Cluster Test 48588965655.
- [x] 3.5 Independent review: `code-reviewer` (correctness, with the Codex adversarial review) and a patterns review
  against design/Anti-pattern.md; each finding recorded as fixed or rejected with one line of reasoning. At most 2
  rounds; stop after each for the user.
  Round 1 (2026-12-10, diff f8acc77..cf56ecf; notes in the session scratchpad, m303-review1-code.md and
  m303-review1-patterns.md):
  - Correctness (`code-reviewer`, Opus high): APPROVE, no admitted finding. Base-commit results match 1.1-1.3. All 3
    tests and 9 sub-tests pass at HEAD with `-race`. The base and new scripts gave byte-identical one-milestone output
    for each of the 83 real milestones.md rows (CLAUDE.md, changelog, commit message, tag annotation, exit code).
    `M266,M298,M303` on a scratch repo was as specified. Not run: bash 3.2 (building it was denied); `join_with` with
    one item expands an empty `"$@"`, which `set -u` exempts.
  - Codex adversarial review (`--base f8acc77 --scope branch`): "approve ... No material findings". A second run hit
    Codex's usage limit (until 2026-12-18).
  - Patterns (`code-reviewer`, Opus high), all checked in the code: should fix P1
    `integration/release_script_test.go:110-113` repeats `readProjectFile` (doc_crosscheck_test.go:32); P2 the default
    rows `{releaseFixtureFirstRow, releaseFixtureSecondRow}` are written 4 times (:276, :331, :358, :383). Optional
    P3 `fixture.writeFile` and its 3 mode constants partly repeat `writeFixtureFile` (tls_fixture_test.go:79); P4 the
    two older-entry constants (:64-70) repeat one body; P5 `STATUS_NAMES` equals `MILESTONE_TITLES` for a normal row
    (carried over from the one-milestone code); P6 milestones.md is grepped twice per milestone.
  - User decision 2026-12-10: P1-P4 fixed by lead-developer (P3: reuse `writeFixtureFile`). P5 and P6 rejected: the
    byte-for-byte comparison over all 83 rows is the evidence for the script as it is, and neither is worth an
    unrelated refactor or a saved read of a small file. Then a patterns-only round 2 on the rework diff only; no Codex
    (usage limit is unavailable review infrastructure, not a review), correctness already approved.
  - Rework P1-P4 (test file only, scripts/release.sh untouched): `readProjectFile` for the script, one
    `defaultReleaseFixtureRows()`, `writeFixtureFile` with the 3 mode constants removed (script copy runs as `bash
    <path>`, no exec bit needed), one shared `releaseFixtureOlderEntryBody`; assertions unchanged. gofmt empty,
    golangci-lint "0 issues", `-run TestReleaseScript -v` 3 tests and 9 sub-tests PASS, `go test -short -count=1
    ./integration/` ok. Verified in the main session: the only removed lines are helper error handling now inside
    `readProjectFile` and `writeFixtureFile`; tests and lint re-run, same results.
  Round 2 (last; patterns only, rework diff 7547b9b..4e5a3ff, no Codex): APPROVE, no new finding. P1 fixed (:108),
  P2 fixed (`defaultReleaseFixtureRows()` :71-75, fresh slice per call, used at :265, :320, :347, :372), P3 fixed
  (:111-117, :362; HOME still isolated at :144-146; script run as `bash <path>` :180-182), P4 fixed (:55-63, texts
  byte-identical); no assertion weakened; tests pass. Review complete.
- [x] 3.6 Closing run: a full Deploy Testbed run (job summary `full run`) on the commit that holds M303, dispatched by
  the user. Record the run ID.
  Result: Deploy Testbed 48589007245 on f94f6de (workflow_dispatch by the user, `success`): `run_kind=full`, workloads
  `airflow,whoami,whoami-multiport,gate-tls`, `skip_checks` empty, adversarial replay with every case ("Results: 44
  passed, 0 failed, 0 skipped"), DEPLOY_OUTCOME and REPLAY_OUTCOME `success`, so the summary reads "full run ... can
  close a milestone". It holds bundle 2 as well (its own closing run stays 48537796957).

## Workflow follow-up

- Release M303 with bundle 2: update the M266 and M298 rows to their final text (task 3.6 of
  `agent-unchanged-state-writes`), then `scripts/release.sh M266,M298,M303 v1.111.0-beta`; the user pushes with
  `--tags`.
- Archive both changes (syncing `release-bookkeeping`, `fact-store-writes`, `fact-store-watches`), move Phases 266, 298
  and 303 and their rows to milestones-archive.md.
