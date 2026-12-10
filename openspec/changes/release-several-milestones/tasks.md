# Tasks

Milestone M303. Design: [design.md](design.md). Spec delta:
[specs/release-bookkeeping/spec.md](specs/release-bookkeeping/spec.md).

## 1. Tests first (record each result on the base commit before section 2)

- [ ] 1.1 `integration/release_script_test.go`: a fixture-repository helper (D4: copy of `scripts/release.sh`,
  CLAUDE.md, milestones.md, `website/changelog.md`, `git init` and one commit, isolated `HOME` and git identity) and
  `TestReleaseScriptReleasesSeveralMilestones` (sub-case `order given`). Record it failing on the base commit
  (`go test -count=1 ./integration/ -run TestReleaseScript`): the base script refuses `M10,M11` as a malformed
  milestone.
- [ ] 1.2 `TestReleaseScriptKeepsOneMilestoneOutput`: the changelog entry, status line, commit subject and body and
  tag annotation of a one-milestone release, compared exactly (date by pattern). Record it passing on the base commit
  as a regression guard.
- [ ] 1.3 `TestReleaseScriptRefusesWithoutWriting`, sub-cases `unknown milestone`, `two rows`, `malformed list`,
  `duplicate milestone`, `tag exists`, `malformed tag`, `dirty tree`: non-zero exit, the message names the problem,
  files, HEAD and tags unchanged. Record each sub-case's result on the base commit (those that use a list fail the
  base's format check, so they pass there for the wrong reason; note which).

## 2. Script

- [ ] 2.1 `scripts/release.sh`: parse the comma-separated list (D1), look up exactly one row per milestone and refuse
  a duplicate, a missing row or two rows, all before the first write (D2). Verify: 1.3 passes.
- [ ] 2.2 Write the changelog entry, status line, commit subject and tag annotation for every milestone in the order
  given (D3), with one code path for one and several milestones. Verify: 1.1 and 1.2 pass.
- [ ] 2.3 Usage text and header comment of the script show both forms; CLAUDE.md Release Process gains the bundle
  example (`scripts/release.sh M266,M298 v1.111.0-beta`); the bug-bundles note in milestones.md says how a bundle is
  released. Verify: `grep -n 'M266,M298' scripts/release.sh CLAUDE.md milestones.md`.

## 3. Checks and review

- [ ] 3.1 `shellcheck scripts/release.sh` clean (SC2001 included); `gofmt -l integration/` empty; `golangci-lint run
  ./integration/...` clean. Record the output.
- [ ] 3.2 `go test -count=1 ./integration/ -run TestReleaseScript -v` and `go test -short -count=1 ./...`. Record the
  results.
- [ ] 3.3 By-hand check on a scratch clone of this repository (never the real one): `scripts/release.sh
  M266,M298,M303 v0.0.0-m303check`, then read back `git show --stat HEAD`, the new changelog entry, the CLAUDE.md
  status line and `git tag -n9 v0.0.0-m303check`. Record what each shows.
- [ ] 3.4 Push runs after the user pushes (Test, CodeQL, Trivy; E2E if the push starts one). Record run IDs.
- [ ] 3.5 Independent review: `code-reviewer` (correctness, with the Codex adversarial review) and a patterns review
  against design/Anti-pattern.md; each finding recorded as fixed or rejected with one line of reasoning. At most 2
  rounds; stop after each for the user.
- [ ] 3.6 Closing run: a full Deploy Testbed run (job summary `full run`) on the commit that holds M303, dispatched by
  the user. Record the run ID.

## Workflow follow-up

- Release M303 with bundle 2: update the M266 and M298 rows to their final text (task 3.6 of
  `agent-unchanged-state-writes`), then `scripts/release.sh M266,M298,M303 v1.111.0-beta`; the user pushes with
  `--tags`.
- Archive both changes (syncing `release-bookkeeping`, `fact-store-writes`, `fact-store-watches`), move Phases 266, 298
  and 303 and their rows to milestones-archive.md.
