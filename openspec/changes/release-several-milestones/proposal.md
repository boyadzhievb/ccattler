# Proposal

Milestone: **M303 — Release Several Milestones at Once** (milestones.md Phase 303, tooling; user decision 2026-12-10,
"do b", when bug bundle 2 was ready for release).

## Why

The bug bundles (user decision 2026-12-09) ship several milestones in one change and one release, and the bundle rule
says the changelog lists each one. `scripts/release.sh` takes exactly one milestone (`^M[0-9]+$`) and builds the
changelog entry, the CLAUDE.md status line, the commit and the tag from that milestone's row alone. The only earlier
two-milestone release (M283 + M287, v1.100.0-beta) worked around it by writing M287 into M283's row text, so M287 has
no changelog line of its own. Bundle 2 (M266 + M298) is the first of ten bundles that each close two or three
milestones, so the script should release them as they are.

## What Changes

- `scripts/release.sh <milestones> <tag>` takes one milestone (`M89`, unchanged) or several separated by commas
  (`M266,M298`). Every named milestone must have its own row in milestones.md.
- One release still makes one changelog entry under one `## <tag>` header, with one bullet per milestone, each from
  its own row (title and column 3), in the order given.
- The CLAUDE.md status line, the bookkeeping commit's subject (`M266+M298: release bookkeeping for <tag>`) and the
  tag's annotation name every milestone, in the order given.
- All checks (format, duplicates, every row present, clean tree, tag not taken) run before the first write; a refused
  release changes no file and makes no commit or tag.
- A release of one milestone produces exactly today's output (changelog entry, status line, commit, tag).
- A Go test in `integration/` runs the script on a fixture repository (several milestones, one milestone, every
  refusal). Today no test covers `release.sh`.
- The usage text in the script and the Release Process section of CLAUDE.md show the several-milestone form.

Release plan (part of this proposal): M303 is released together with bundle 2, as the first several-milestone
release: `scripts/release.sh M266,M298,M303 v1.111.0-beta`, after M303's closing run.

Out of scope:
- **M268** (a Status column in the milestone table, set and checked by `release.sh`) and **M274** (`release.sh`
  refuses a release without ticked tasks and passing closing runs). Both build on this script later; this change keeps
  the checks they will add separate from the argument parsing it changes.
- Moving phases to milestones-archive.md and `openspec archive`: they stay manual steps after the release.
- Rewriting M287's 2026-11-30 changelog entry.

## Capabilities

### New Capabilities
- `release-bookkeeping`: what `scripts/release.sh` writes for a release of one or several milestones (changelog
  entry, CLAUDE.md status line, commit, tag) and that a refused release writes nothing.

### Modified Capabilities
None.

## Impact

- `scripts/release.sh` (argument parsing, changelog entry, status line, commit subject, tag annotation, usage text).
- New test `integration/release_script_test.go` (needs `bash` and `git`, both on the CI runners and the dev host).
- CLAUDE.md Release Process section; milestones.md (Phase 303, its row, the bug-bundles note on releasing a bundle).
- No product code, store keys, API or deploy changes. The released binaries and GitHub release notes do not depend
  on the changelog format (`release.yml` uses GitHub's generated notes).

## How proven done

- The new tests, recorded failing on the base commit before the script changes (the several-milestone test fails
  there; the one-milestone and refusal tests are regression guards that pass on both, recorded as such).
- `shellcheck scripts/release.sh` clean, gofmt and golangci-lint on the test, `go test -short ./...`.
- By-hand check: the new script on a scratch clone of this repository, `M266,M298,M303` and a test tag, with the
  resulting commit, changelog entry, status line and tag annotation read back; the real repository is not touched.
- Reviews: `code-reviewer` (correctness, with the Codex adversarial review) and the patterns review; at most 2 rounds.
  No security review: no auth, secrets, enrollment or network surface.
- Closing run: a full Deploy Testbed run on the commit that holds M303 (M231 rule). The deploy cluster never runs
  `release.sh`, so that run shows only that nothing else broke; the script's live proof is the v1.111.0-beta release.
