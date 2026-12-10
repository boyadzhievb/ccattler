// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file runs scripts/release.sh on temporary fixture
// repositories and checks what it writes for one or several milestones, and
// that a refused release writes nothing (spec release-bookkeeping, M303).
package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// releaseFixtureDirectoryMode is the permission of directories the fixture creates.
const releaseFixtureDirectoryMode = 0o750

// releaseFixtureFileMode is the permission of the fixture's text files.
const releaseFixtureFileMode = 0o600

// releaseFixtureScriptMode is the permission of the fixture's copy of release.sh.
const releaseFixtureScriptMode = 0o700

// releaseFixtureDatePlaceholder stands for the release date in expected texts;
// the comparison matches it against a YYYY-MM-DD pattern.
const releaseFixtureDatePlaceholder = "RELEASEDATEPLACEHOLDER"

// releaseFixtureDatePattern is the regular expression a release date must match.
const releaseFixtureDatePattern = `[0-9]{4}-[0-9]{2}-[0-9]{2}`

// releaseFixtureTag is the tag every fixture release creates.
const releaseFixtureTag = "v1.2.0-beta"

// releaseFixtureStatusSuffix is the fixed text after the "(tag)." of the
// CLAUDE.md status line that release.sh writes.
const releaseFixtureStatusSuffix = " Milestones ship in priority order, not number order; " +
	"open ones are in milestones.md. Gates A–I resolved."

// releaseFixtureClaudeTemplate is the fixture CLAUDE.md; STATUSLINE marks the status line.
const releaseFixtureClaudeTemplate = "# Fixture Project\n\n## Current Status\n\nSTATUSLINE\n\n" +
	"**In progress:** None.\n"

// releaseFixtureInitialStatus is the status line of the fixture before any release.
const releaseFixtureInitialStatus = "**Latest release:** M9 — Old Thing (v1.1.0-beta)." + releaseFixtureStatusSuffix

// releaseFixtureMilestonesHeader is the top of the fixture milestones.md, above its rows.
const releaseFixtureMilestonesHeader = "# Milestones\n\n| Milestone | Phase | Description |\n|---|---|---|\n"

// releaseFixtureFirstRow and releaseFixtureSecondRow are the milestone rows of the default fixture.
const (
	releaseFixtureFirstRow  = "| M10 — First Fix | 10 | Fixes the first bug. |"
	releaseFixtureSecondRow = "| M11 — Second Fix | 11 | Fixes the second bug. |"
)

// releaseFixtureChangelogHeader is the three header lines of website/changelog.md,
// as in the real file (the script inserts its entry after line 3).
const releaseFixtureChangelogHeader = "# Changelog\n\nAll notable releases of CCattler are documented here.\n"

// releaseFixtureOlderEntryLatest is the older changelog entry, marked latest, before a release.
const releaseFixtureOlderEntryLatest = "## v1.1.0-beta <Badge type=\"tip\" text=\"latest\" /> {#v1-1-0-beta}\n\n" +
	"**2026-12-01** — Old Thing.\n\n- **Old Thing** (M9) — Did the old thing.\n\n---\n"

// releaseFixtureOlderEntryPlain is the older changelog entry after a release removed its latest badge.
const releaseFixtureOlderEntryPlain = "## v1.1.0-beta {#v1-1-0-beta}\n\n" +
	"**2026-12-01** — Old Thing.\n\n- **Old Thing** (M9) — Did the old thing.\n\n---\n"

// releaseFixtureNewHeader is the changelog header a release of releaseFixtureTag writes.
const releaseFixtureNewHeader = "## v1.2.0-beta <Badge type=\"tip\" text=\"latest\" /> {#v1-2-0-beta}\n\n"

// releaseFixtureCommitBody is the body of the bookkeeping commit, unchanged by M303.
const releaseFixtureCommitBody = "Update CLAUDE.md status, generate changelog entry from milestones.md."

// releaseFixtureFiles lists the fixture files a refused release must leave unchanged.
var releaseFixtureFiles = []string{"CLAUDE.md", "milestones.md", "website/changelog.md"}

// releaseFixture is a temporary git repository holding a copy of release.sh.
type releaseFixture struct {
	repositoryDirectory string // root of the temporary repository
	homeDirectory       string // isolated HOME for git and the script
}

// requireReleaseTools fails the test (never skips) when bash or git is missing,
// so a missing tool cannot hide a broken release script.
func requireReleaseTools(testContext *testing.T) {
	testContext.Helper()
	for _, toolName := range []string{"bash", "git"} {
		if _, lookupError := exec.LookPath(toolName); lookupError != nil {
			testContext.Fatalf("release script test needs %s: %v", toolName, lookupError)
		}
	}
}

// newReleaseFixture builds a repository with release.sh, CLAUDE.md, a
// milestones.md holding milestoneRows, and a changelog, committed once.
func newReleaseFixture(testContext *testing.T, milestoneRows []string) *releaseFixture {
	testContext.Helper()
	requireReleaseTools(testContext)
	temporaryRoot := testContext.TempDir()
	fixture := &releaseFixture{
		repositoryDirectory: filepath.Join(temporaryRoot, "repository"),
		homeDirectory:       filepath.Join(temporaryRoot, "home"),
	}
	scriptContents, readError := os.ReadFile(filepath.Join(projectRoot, "scripts", "release.sh"))
	if readError != nil {
		testContext.Fatalf("read scripts/release.sh: %v", readError)
	}
	claudeContents := strings.Replace(releaseFixtureClaudeTemplate, "STATUSLINE", releaseFixtureInitialStatus, 1)
	milestonesContents := releaseFixtureMilestonesHeader + strings.Join(milestoneRows, "\n") + "\n"
	fixture.writeFile(testContext, "scripts/release.sh", string(scriptContents), releaseFixtureScriptMode)
	fixture.writeFile(testContext, "CLAUDE.md", claudeContents, releaseFixtureFileMode)
	fixture.writeFile(testContext, "milestones.md", milestonesContents, releaseFixtureFileMode)
	fixture.writeFile(testContext, "website/changelog.md",
		releaseFixtureChangelogHeader+releaseFixtureOlderEntryLatest, releaseFixtureFileMode)
	if mkdirError := os.MkdirAll(fixture.homeDirectory, releaseFixtureDirectoryMode); mkdirError != nil {
		testContext.Fatalf("create fixture home: %v", mkdirError)
	}
	fixture.runGit(testContext, "init", "-q", "-b", "master")
	fixture.runGit(testContext, "add", "-A")
	fixture.runGit(testContext, "commit", "-q", "-m", "fixture: initial state")
	return fixture
}

// writeFile writes contents to a path relative to the fixture repository.
func (fixture *releaseFixture) writeFile(testContext *testing.T, relativePath, contents string, fileMode os.FileMode) {
	testContext.Helper()
	absolutePath := filepath.Join(fixture.repositoryDirectory, relativePath)
	if mkdirError := os.MkdirAll(filepath.Dir(absolutePath), releaseFixtureDirectoryMode); mkdirError != nil {
		testContext.Fatalf("create directory for %s: %v", relativePath, mkdirError)
	}
	if writeError := os.WriteFile(absolutePath, []byte(contents), fileMode); writeError != nil { //nolint:gosec // fixture path built by the test
		testContext.Fatalf("write %s: %v", relativePath, writeError)
	}
}

// readFile returns the contents of a path relative to the fixture repository.
func (fixture *releaseFixture) readFile(testContext *testing.T, relativePath string) string {
	testContext.Helper()
	fileContents, readError := os.ReadFile(filepath.Join(fixture.repositoryDirectory, relativePath)) //nolint:gosec // fixture path built by the test
	if readError != nil {
		testContext.Fatalf("read %s: %v", relativePath, readError)
	}
	return string(fileContents)
}

// isolatedEnvironment is the environment for git and the script: only PATH is
// inherited, so the developer's git configuration, signing and hooks cannot apply.
func (fixture *releaseFixture) isolatedEnvironment() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + fixture.homeDirectory,
		"XDG_CONFIG_HOME=" + filepath.Join(fixture.homeDirectory, ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Release Fixture",
		"GIT_AUTHOR_EMAIL=release-fixture@example.invalid",
		"GIT_COMMITTER_NAME=Release Fixture",
		"GIT_COMMITTER_EMAIL=release-fixture@example.invalid",
	}
}

// runCommand runs a program in the fixture repository and returns its combined
// output and whether it exited zero.
func (fixture *releaseFixture) runCommand(programName string, arguments ...string) (string, bool) {
	command := exec.Command(programName, arguments...) //nolint:gosec // test runs bash and git with fixture arguments
	command.Dir = fixture.repositoryDirectory
	command.Env = fixture.isolatedEnvironment()
	var combinedOutput bytes.Buffer
	command.Stdout = &combinedOutput
	command.Stderr = &combinedOutput
	runError := command.Run()
	return combinedOutput.String(), runError == nil
}

// runGit runs git in the fixture repository, fails the test on a non-zero
// exit, and returns the output with surrounding whitespace trimmed.
func (fixture *releaseFixture) runGit(testContext *testing.T, arguments ...string) string {
	testContext.Helper()
	commandOutput, succeeded := fixture.runCommand("git", arguments...)
	if !succeeded {
		testContext.Fatalf("git %s failed: %s", strings.Join(arguments, " "), commandOutput)
	}
	return strings.TrimSpace(commandOutput)
}

// runReleaseScript runs the fixture's copy of release.sh with the arguments
// and returns its combined output and whether it exited zero.
func (fixture *releaseFixture) runReleaseScript(arguments ...string) (string, bool) {
	scriptPath := filepath.Join(fixture.repositoryDirectory, "scripts", "release.sh")
	return fixture.runCommand("bash", append([]string{scriptPath}, arguments...)...)
}

// releaseFixtureSnapshot is the repository state a refused release must keep.
type releaseFixtureSnapshot struct {
	fileContents   map[string]string // fixture file path → contents
	headCommit     string            // git rev-parse HEAD
	tagList        string            // git tag -l
	worktreeStatus string            // git status --porcelain
}

// takeSnapshot records the fixture files, HEAD, the tags and the worktree status.
func (fixture *releaseFixture) takeSnapshot(testContext *testing.T) releaseFixtureSnapshot {
	testContext.Helper()
	snapshot := releaseFixtureSnapshot{
		fileContents:   make(map[string]string, len(releaseFixtureFiles)),
		headCommit:     fixture.runGit(testContext, "rev-parse", "HEAD"),
		tagList:        fixture.runGit(testContext, "tag", "-l"),
		worktreeStatus: fixture.runGit(testContext, "status", "--porcelain"),
	}
	for _, relativePath := range releaseFixtureFiles {
		snapshot.fileContents[relativePath] = fixture.readFile(testContext, relativePath)
	}
	return snapshot
}

// assertMatchesWithDate compares actual with expected exactly, except that
// releaseFixtureDatePlaceholder in expected matches any YYYY-MM-DD date.
func assertMatchesWithDate(testContext *testing.T, label, expected, actual string) {
	testContext.Helper()
	quotedPattern := regexp.QuoteMeta(expected)
	fullPattern := "^" + strings.ReplaceAll(quotedPattern, releaseFixtureDatePlaceholder, releaseFixtureDatePattern) + "$"
	if !regexp.MustCompile(fullPattern).MatchString(actual) {
		testContext.Errorf("%s mismatch\n--- expected (date by pattern) ---\n%s\n--- actual ---\n%s", label, expected, actual)
	}
}

// expectedReleaseOutput is what one successful fixture release must write.
type expectedReleaseOutput struct {
	newChangelogEntry string // entry the release inserts, date as placeholder
	statusLine        string // CLAUDE.md status line after the release
	commitMessage     string // full message of the bookkeeping commit
	tagAnnotation     string // annotation of the release tag
}

// assertReleaseWritten checks the changelog, CLAUDE.md, the single new commit
// (touching only CLAUDE.md and the changelog) and the annotated tag on it.
func assertReleaseWritten(testContext *testing.T, fixture *releaseFixture, expected expectedReleaseOutput) {
	testContext.Helper()
	assertMatchesWithDate(testContext, "website/changelog.md",
		releaseFixtureChangelogHeader+expected.newChangelogEntry+releaseFixtureOlderEntryPlain,
		fixture.readFile(testContext, "website/changelog.md"))
	expectedClaude := strings.Replace(releaseFixtureClaudeTemplate, "STATUSLINE", expected.statusLine, 1)
	if actualClaude := fixture.readFile(testContext, "CLAUDE.md"); actualClaude != expectedClaude {
		testContext.Errorf("CLAUDE.md mismatch\n--- expected ---\n%s\n--- actual ---\n%s", expectedClaude, actualClaude)
	}
	if commitCount := fixture.runGit(testContext, "rev-list", "--count", "HEAD"); commitCount != "2" {
		testContext.Errorf("commit count = %s, want 2 (fixture commit + one bookkeeping commit)", commitCount)
	}
	if commitMessage := fixture.runGit(testContext, "log", "-1", "--format=%B"); commitMessage != expected.commitMessage {
		testContext.Errorf("commit message = %q, want %q", commitMessage, expected.commitMessage)
	}
	changedFiles := fixture.runGit(testContext, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD")
	if changedFiles != "CLAUDE.md\nwebsite/changelog.md" {
		testContext.Errorf("commit changed %q, want only CLAUDE.md and website/changelog.md", changedFiles)
	}
	if objectType := fixture.runGit(testContext, "cat-file", "-t", releaseFixtureTag); objectType != "tag" {
		testContext.Errorf("tag %s is a %q object, want an annotated tag", releaseFixtureTag, objectType)
	}
	taggedCommit := fixture.runGit(testContext, "rev-parse", releaseFixtureTag+"^{commit}")
	if headCommit := fixture.runGit(testContext, "rev-parse", "HEAD"); taggedCommit != headCommit {
		testContext.Errorf("tag %s points at %s, want HEAD %s", releaseFixtureTag, taggedCommit, headCommit)
	}
	tagAnnotation := fixture.runGit(testContext, "tag", "-l", "--format=%(contents)", releaseFixtureTag)
	if tagAnnotation != expected.tagAnnotation {
		testContext.Errorf("tag annotation = %q, want %q", tagAnnotation, expected.tagAnnotation)
	}
}

// TestReleaseScriptKeepsOneMilestoneOutput releases one milestone and compares
// every written text with what release.sh wrote before M303, byte for byte.
func TestReleaseScriptKeepsOneMilestoneOutput(testContext *testing.T) {
	testContext.Parallel()
	fixture := newReleaseFixture(testContext, []string{releaseFixtureFirstRow, releaseFixtureSecondRow})
	if scriptOutput, succeeded := fixture.runReleaseScript("M10", releaseFixtureTag); !succeeded {
		testContext.Fatalf("release.sh M10 %s failed:\n%s", releaseFixtureTag, scriptOutput)
	}
	assertReleaseWritten(testContext, fixture, expectedReleaseOutput{
		newChangelogEntry: releaseFixtureNewHeader +
			"**" + releaseFixtureDatePlaceholder + "** — First Fix.\n\n" +
			"- **First Fix** (M10) — Fixes the first bug.\n\n---\n\n",
		statusLine:    "**Latest release:** M10 — First Fix (v1.2.0-beta)." + releaseFixtureStatusSuffix,
		commitMessage: "M10: release bookkeeping for v1.2.0-beta\n\n" + releaseFixtureCommitBody,
		tagAnnotation: "M10 — First Fix",
	})
}

// TestReleaseScriptReleasesSeveralMilestones releases two milestones under one
// tag and checks every text names both, in the order given.
func TestReleaseScriptReleasesSeveralMilestones(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name           string                // sub-test name
		milestoneList  string                // first script argument
		expectedOutput expectedReleaseOutput // what the release must write
	}{
		{
			name:          "two milestones",
			milestoneList: "M10,M11",
			expectedOutput: expectedReleaseOutput{
				newChangelogEntry: releaseFixtureNewHeader +
					"**" + releaseFixtureDatePlaceholder + "** — First Fix; Second Fix.\n\n" +
					"- **First Fix** (M10) — Fixes the first bug.\n" +
					"- **Second Fix** (M11) — Fixes the second bug.\n\n---\n\n",
				statusLine: "**Latest release:** M10 — First Fix; M11 — Second Fix (v1.2.0-beta)." +
					releaseFixtureStatusSuffix,
				commitMessage: "M10+M11: release bookkeeping for v1.2.0-beta\n\n" + releaseFixtureCommitBody,
				tagAnnotation: "M10 — First Fix; M11 — Second Fix",
			},
		},
		{
			name:          "order given",
			milestoneList: "M11,M10",
			expectedOutput: expectedReleaseOutput{
				newChangelogEntry: releaseFixtureNewHeader +
					"**" + releaseFixtureDatePlaceholder + "** — Second Fix; First Fix.\n\n" +
					"- **Second Fix** (M11) — Fixes the second bug.\n" +
					"- **First Fix** (M10) — Fixes the first bug.\n\n---\n\n",
				statusLine: "**Latest release:** M11 — Second Fix; M10 — First Fix (v1.2.0-beta)." +
					releaseFixtureStatusSuffix,
				commitMessage: "M11+M10: release bookkeeping for v1.2.0-beta\n\n" + releaseFixtureCommitBody,
				tagAnnotation: "M11 — Second Fix; M10 — First Fix",
			},
		},
	}
	for _, testCase := range testCases {
		testContext.Run(testCase.name, func(subTestContext *testing.T) {
			subTestContext.Parallel()
			fixture := newReleaseFixture(subTestContext, []string{releaseFixtureFirstRow, releaseFixtureSecondRow})
			scriptOutput, succeeded := fixture.runReleaseScript(testCase.milestoneList, releaseFixtureTag)
			if !succeeded {
				subTestContext.Fatalf("release.sh %s %s failed:\n%s", testCase.milestoneList, releaseFixtureTag, scriptOutput)
			}
			assertReleaseWritten(subTestContext, fixture, testCase.expectedOutput)
		})
	}
}

// TestReleaseScriptRefusesWithoutWriting runs release.sh on inputs and
// repositories unfit for release and checks it exits non-zero, names the
// problem, and leaves the files, HEAD, the tags and the worktree unchanged.
func TestReleaseScriptRefusesWithoutWriting(testContext *testing.T) {
	testContext.Parallel()
	duplicateSecondRow := "| M11 — Second Fix Again | 11 | Fixes the second bug again. |"
	testCases := []struct {
		name             string                            // sub-test name
		milestoneRows    []string                          // rows of milestones.md; nil means the default two
		prepareFixture   func(*testing.T, *releaseFixture) // optional change before the run
		milestoneLists   []string                          // first script argument, one run (fresh fixture) each
		tag              string                            // second script argument
		expectedMessages []string                          // texts the output must contain
		messageNamesList bool                              // the output must also contain the milestone list
	}{
		{name: "unknown milestone", milestoneLists: []string{"M10,M12"}, tag: releaseFixtureTag,
			expectedMessages: []string{"M12", "not found"}},
		{name: "two rows", milestoneRows: []string{releaseFixtureFirstRow, releaseFixtureSecondRow, duplicateSecondRow},
			milestoneLists: []string{"M10,M11"}, tag: releaseFixtureTag, expectedMessages: []string{"M11", "rows"}},
		{name: "malformed list", milestoneLists: []string{"M10,,M11", "M10,", "m10", "M10 ,M11"},
			tag: releaseFixtureTag, messageNamesList: true},
		{name: "duplicate milestone", milestoneLists: []string{"M10,M10"}, tag: releaseFixtureTag,
			expectedMessages: []string{"M10", "more than once"}},
		{name: "tag exists", milestoneLists: []string{"M10,M11"}, tag: releaseFixtureTag,
			prepareFixture: func(subTestContext *testing.T, fixture *releaseFixture) {
				fixture.runGit(subTestContext, "tag", "-a", releaseFixtureTag, "-m", "taken")
			},
			expectedMessages: []string{releaseFixtureTag, "already exists"}},
		{name: "malformed tag", milestoneLists: []string{"M10,M11"}, tag: "1.2.0",
			expectedMessages: []string{"tag must be", "1.2.0"}},
		{name: "dirty tree", milestoneLists: []string{"M10,M11"}, tag: releaseFixtureTag,
			prepareFixture: func(subTestContext *testing.T, fixture *releaseFixture) {
				fixture.writeFile(subTestContext, "milestones.md",
					fixture.readFile(subTestContext, "milestones.md")+"uncommitted line\n", releaseFixtureFileMode)
			},
			expectedMessages: []string{"dirty"}},
	}
	for _, testCase := range testCases {
		testContext.Run(testCase.name, func(subTestContext *testing.T) {
			subTestContext.Parallel()
			milestoneRows := testCase.milestoneRows
			if milestoneRows == nil {
				milestoneRows = []string{releaseFixtureFirstRow, releaseFixtureSecondRow}
			}
			for _, milestoneList := range testCase.milestoneLists {
				expectedMessages := testCase.expectedMessages
				if testCase.messageNamesList {
					expectedMessages = append([]string{milestoneList}, expectedMessages...)
				}
				fixture := newReleaseFixture(subTestContext, milestoneRows)
				if testCase.prepareFixture != nil {
					testCase.prepareFixture(subTestContext, fixture)
				}
				assertReleaseRefused(subTestContext, fixture, milestoneList, testCase.tag, expectedMessages)
			}
		})
	}
}

// assertReleaseRefused runs release.sh and checks it exits non-zero, its output
// contains every expected message, and the repository state is unchanged.
func assertReleaseRefused(testContext *testing.T, fixture *releaseFixture, milestoneList, tag string,
	expectedMessages []string) {
	testContext.Helper()
	snapshotBefore := fixture.takeSnapshot(testContext)
	scriptOutput, succeeded := fixture.runReleaseScript(milestoneList, tag)
	if succeeded {
		testContext.Errorf("release.sh %q %q succeeded, want a refusal:\n%s", milestoneList, tag, scriptOutput)
	}
	for _, expectedMessage := range expectedMessages {
		if !strings.Contains(scriptOutput, expectedMessage) {
			testContext.Errorf("release.sh %q %q: output does not name the problem (%q):\n%s",
				milestoneList, tag, expectedMessage, scriptOutput)
		}
	}
	assertSnapshotUnchanged(testContext, snapshotBefore, fixture.takeSnapshot(testContext))
}

// assertSnapshotUnchanged reports every difference between two snapshots.
func assertSnapshotUnchanged(testContext *testing.T, snapshotBefore, snapshotAfter releaseFixtureSnapshot) {
	testContext.Helper()
	for _, relativePath := range releaseFixtureFiles {
		if snapshotBefore.fileContents[relativePath] != snapshotAfter.fileContents[relativePath] {
			testContext.Errorf("%s changed by a refused release:\n%s", relativePath, snapshotAfter.fileContents[relativePath])
		}
	}
	if snapshotBefore.headCommit != snapshotAfter.headCommit {
		testContext.Errorf("HEAD moved from %s to %s", snapshotBefore.headCommit, snapshotAfter.headCommit)
	}
	if snapshotBefore.tagList != snapshotAfter.tagList {
		testContext.Errorf("tags changed from %q to %q", snapshotBefore.tagList, snapshotAfter.tagList)
	}
	if snapshotBefore.worktreeStatus != snapshotAfter.worktreeStatus {
		testContext.Errorf("worktree status changed from %q to %q", snapshotBefore.worktreeStatus, snapshotAfter.worktreeStatus)
	}
}
