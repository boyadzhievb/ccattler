# release-bookkeeping Specification

## Purpose
States what the release script writes when it releases one or several milestones under one tag (the changelog entry,
the CLAUDE.md status line, the bookkeeping commit and the annotated tag), and that a release it refuses writes nothing.

## Requirements

### Requirement: One release names every milestone it closes
`scripts/release.sh` SHALL accept one milestone or several separated by commas, and a tag. It SHALL write one
changelog entry for the tag with one bullet per milestone from that milestone's own milestones.md row, and a CLAUDE.md
status line, one commit and one annotated tag that name every milestone, all in the order given.

#### Scenario: Two milestones in one release
- **GIVEN** a clean repository whose milestones.md has rows `M10 — First Fix` (text `Fixes the first bug.`) and
  `M11 — Second Fix` (text `Fixes the second bug.`), and no tag `v1.2.0-beta`
- **WHEN** the release script runs with `M10,M11 v1.2.0-beta`
- **THEN** the changelog's newest entry is headed `v1.2.0-beta` and marked latest, the previous entry is no longer
  marked latest, and the entry has exactly two bullets, `First Fix` (M10) with `Fixes the first bug.` first and
  `Second Fix` (M11) with `Fixes the second bug.` second
- **AND** the CLAUDE.md status line names `M10 — First Fix`, `M11 — Second Fix` and `v1.2.0-beta`
- **AND** one new commit with subject `M10+M11: release bookkeeping for v1.2.0-beta` changes only CLAUDE.md and the
  changelog, and the annotated tag `v1.2.0-beta` on it names both milestones
- Test: `TestReleaseScriptReleasesSeveralMilestones`

#### Scenario: Order given is the order written
- **GIVEN** the same repository
- **WHEN** the release script runs with `M11,M10 v1.2.0-beta`
- **THEN** the changelog bullets, the status line, the commit subject (`M11+M10: ...`) and the tag annotation name M11
  before M10
- Test: `TestReleaseScriptReleasesSeveralMilestones` (sub-case `order given`)

#### Scenario: One milestone, as before
- **GIVEN** a clean repository whose milestones.md has the row `M10 — First Fix`
- **WHEN** the release script runs with `M10 v1.2.0-beta`
- **THEN** the changelog entry, the CLAUDE.md status line, the commit subject and message, and the tag annotation are
  exactly what the script wrote for a one-milestone release before this change
- Test: `TestReleaseScriptKeepsOneMilestoneOutput`

### Requirement: A refused release writes nothing
The release script SHALL check its whole input and the repository before its first write. When a milestone list,
a milestone's row, the tag or the working tree is not fit for release, it SHALL exit non-zero with a message naming
the problem and leave every file, the commit history and the tags unchanged.

#### Scenario: One unknown milestone among known ones
- **GIVEN** a clean repository whose milestones.md has a row for M10 and none for M12
- **WHEN** the release script runs with `M10,M12 v1.2.0-beta`
- **THEN** it exits non-zero naming M12, CLAUDE.md and the changelog are unchanged, and no commit or tag was added
- Test: `TestReleaseScriptRefusesWithoutWriting` (sub-case `unknown milestone`)

#### Scenario: A milestone with two rows
- **GIVEN** a clean repository whose milestones.md has two rows for M11
- **WHEN** the release script runs with `M10,M11 v1.2.0-beta`
- **THEN** it exits non-zero naming M11, and no file, commit or tag changed
- Test: `TestReleaseScriptRefusesWithoutWriting` (sub-case `two rows`)

#### Scenario: Malformed or repeated milestones
- **GIVEN** the same repository
- **WHEN** the release script runs with `M10,,M11`, `M10,`, `m10`, `M10 ,M11` or `M10,M10` as the milestone argument
- **THEN** each run exits non-zero, and no file, commit or tag changed
- Test: `TestReleaseScriptRefusesWithoutWriting` (sub-cases `malformed list` and `duplicate milestone`)

#### Scenario: Repository not ready
- **GIVEN** a repository with rows for M10 and M11
- **WHEN** the release script runs with `M10,M11` and a tag that already exists, a malformed tag, or an uncommitted
  change in the working tree
- **THEN** each run exits non-zero, and no file, commit or tag changed
- Test: `TestReleaseScriptRefusesWithoutWriting` (sub-cases `tag exists`, `malformed tag` and `dirty tree`)
