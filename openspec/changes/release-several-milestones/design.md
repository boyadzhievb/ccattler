# Design

Approved by the user on 2026-12-10 ("yes"): the proposal, D1 to D4 as written here, and the release plan (M303 is
released with bundle 2 as `scripts/release.sh M266,M298,M303 v1.111.0-beta`, after its closing run).

## Context

`scripts/release.sh <milestone> <tag>` (174 lines, bash, `set -euo pipefail`) today:
1. checks the milestone (`^M[0-9]+$`) and the tag (`^v[0-9]+\.[0-9]+\.[0-9]+`);
2. finds the row with `grep "^| ${MILESTONE} "` in milestones.md and takes the title (column 2, `M89 — Title`) and the
   row text (column 3);
3. refuses a dirty working tree and an existing tag;
4. rewrites the CLAUDE.md status line (`**Latest release:** M89 — Title (tag). ...`, with `& \ / |` escaped for sed);
5. removes the `latest` badge from the changelog and inserts after line 3 one entry: header `## <tag> <Badge latest>
   {#anchor}`, the line `**<date>** — <Title>.`, one bullet `- **<Title>** (M89) — <row text>`, and `---`;
6. commits CLAUDE.md and the changelog as `M89: release bookkeeping for <tag>` and creates the annotated tag with
   the message `M89 — Title`.

Every check already runs before the first write (steps 1 to 3). No test covers the script; `shellcheck` reports one
style note (SC2001, the `sed` that cuts the milestone prefix off the title). Nothing reads the changelog format
except the website: `release.yml` publishes GitHub's generated release notes.

There is no runtime flow in design/runtime-invariant-flows.md for this change, and it reads and writes no store keys:
it changes a repository tool only.

## Goals / Non-Goals

**Goals:**
- Release a bundle under one tag with one changelog line per milestone, each from its own row.
- A one-milestone release keeps its exact output, so the usual call needs no change.
- A test that runs the real script, so later script changes (M268, M274) have a harness to add their cases to.

**Non-Goals:**
- Status column (M268), evidence gates (M274), archiving phases or OpenSpec changes, editing old changelog entries.

## Decisions

### D1: Several milestones as one comma-separated argument

`scripts/release.sh M266,M298 v1.111.0-beta`. The interface stays `<milestones> <tag>`, so `M89 v1.17.0-beta` is
unchanged. The whole argument must match `^M[0-9]+(,M[0-9]+)*$`, which already refuses empty items, spaces, lower
case and a trailing comma. A milestone named twice is refused.

Alternatives: milestones as separate arguments with the tag last (`M266 M298 v1.111.0-beta`) moves the tag's position,
so a forgotten tag becomes a milestone-parsing error rather than a usage error. `M266+M298` (the commit-subject form)
would work as well; the comma is the usual list separator on a command line, and accepting both would only add a
second spelling to check.

### D2: Check everything, then write

The script first splits the list into an array and, for each milestone, finds exactly one row (`grep -c`; zero rows
and two or more rows both refuse, naming the milestone), keeping its title and row text in arrays in the order given.
Then it runs the existing tag, dirty-tree and tag-exists checks. Only after all of them pass does it write the first
file. This is today's order with a loop around the row lookup.

### D3: What a several-milestone release writes

With titles T1..Tn of milestones M1..Mn, in the order given:
- changelog: one header for the tag (unchanged), the line `**<date>** — T1; T2.`, then one bullet per milestone,
  `- **Ti** (Mi) — <row text of Mi>`, then `---`;
- CLAUDE.md: `**Latest release:** M1 — T1; M2 — T2 (<tag>). Milestones ship in priority order, ...` (the rest of the
  line unchanged);
- commit subject: `M1+M2: release bookkeeping for <tag>` (the form bundle commits already use), body unchanged;
- tag annotation: `M1 — T1; M2 — T2`.

Joined over one milestone, each of these is today's text exactly, so D3 needs no separate one-milestone branch, and
the one-milestone test (`TestReleaseScriptKeepsOneMilestoneOutput`) compares against today's output byte for byte,
except the date, which it matches by pattern.

The order is the caller's, not sorted: a bundle names its lead milestone first (M266 before M298), as its proposal
does.

### D4: The test runs the real script on a fixture repository

`integration/release_script_test.go` (package `integration`, beside the documentation cross-checks, so it runs in
CI's `go test -short ./...`). Each case builds a temporary repository: a copy of `scripts/release.sh`, a CLAUDE.md with
a status line, a milestones.md with a few rows, and a `website/changelog.md` with the three header lines and one older
entry marked latest; it runs `git init` and one commit. The script runs with `HOME` set to the temporary directory,
`GIT_CONFIG_NOSYSTEM=1` and fixed author and committer names and an `example.invalid` address, so the developer's git
configuration (tag signing, hooks, identity) cannot change the result. The test then reads the files, `git log` and
`git tag -n` back. Refusal cases compare the files, `git rev-parse HEAD` and `git tag -l` before and after.

The script is copied, not run in place, because it derives the repository root from its own path
(`$(dirname "$0")/..`).

## Failure cases

| Case | What the script does |
|---|---|
| Malformed list (`M10,,M11`, `M10,`, `m10`, spaces) | Refuses with the usage hint; nothing written |
| Milestone named twice | Refuses naming it; nothing written |
| Milestone without a row, or with two rows | Refuses naming it; nothing written |
| Malformed tag, tag exists, dirty tree | Refuses as today; nothing written |
| A write fails half way (a `sed` error, a commit hook refuses) | As today: `set -e` stops the script; CLAUDE.md or the changelog may be modified but not committed, and since the tree was clean at the start, `git checkout -- CLAUDE.md website/changelog.md` restores it. Not changed here |
| Row text containing `&`, `\`, `/` or `\|` | As today: the status line escapes them for sed; the changelog entry is inserted from a file, not through a sed expression. Column 3 ends at the first unescaped `\|`, as in any Markdown table |

## Risks / Trade-offs

- [Long status line for a three-milestone bundle] → It is one line of CLAUDE.md; readable, and accurate about what
  the release holds.
- [The test depends on `bash` and `git`] → Both are on the CI runners and the dev host; the test fails, not skips,
  when either is missing, so a missing tool cannot hide a broken script.
- [Two releases' worth of milestones in one tag] → The bundle rule already decided one release per bundle; this only
  makes the changelog say so.
