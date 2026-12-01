// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file checks the e2e shell scripts for pipes into a quiet
// grep, which fail under pipefail when SIGPIPE is ignored (M282 task 3.3).
package integration

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// e2eScriptsDirectory is the directory, relative to the project root, whose
// shell scripts (recursively) must not pipe into a quiet grep.
const e2eScriptsDirectory = "test/e2e"

// pipedGrepPattern matches a grep at the start of the text after a pipe and
// captures its leading option words (short clusters such as -qE and long options).
var pipedGrepPattern = regexp.MustCompile(`^\s*grep((?:\s+-[A-Za-z0-9]+|\s+--[a-z-]+)*)`)

// heredocStartPattern matches a here-document operator (not a here-string)
// and captures its terminator word, quoted or not.
var heredocStartPattern = regexp.MustCompile(`^<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)

// shellLexicalContext is the kind of shell text the lexer is inside.
type shellLexicalContext int

const (
	// unquotedShellContext is top-level script text, whose pipes run in this shell.
	unquotedShellContext shellLexicalContext = iota
	// commandSubstitutionContext is the inside of $(...), whose pipes also run in this shell.
	commandSubstitutionContext
	// doubleQuotedContext is the inside of "...": text, except for $(...) in it.
	doubleQuotedContext
	// singleQuotedContext is the inside of '...': plain text.
	singleQuotedContext
	// ansiCQuotedContext is the inside of $'...': plain text with backslash escapes.
	ansiCQuotedContext
)

// shellLexicalFrame is one open quote or command substitution.
type shellLexicalFrame struct {
	context          shellLexicalContext // what kind of text this frame holds
	parenthesisDepth int                 // open parentheses, for commandSubstitutionContext only
}

// pipedQuietGrepFinding is one pipe into a quiet grep that runs in the script's own shell.
type pipedQuietGrepFinding struct {
	lineNumber int    // 1-based line of the pipe
	lineText   string // the whole line, trimmed, for the failure message
}

// TestE2EScriptsHaveNoPipedGrepQuiet fails on any `| grep -q` that runs in an
// e2e script's own shell: under pipefail, with SIGPIPE ignored on the runner, the
// quiet grep exits at its first match and the writer's EPIPE fails the pipeline
// although the pattern matched (run 46703904372). Use `grep -q P <<<"$output"`.
func TestE2EScriptsHaveNoPipedGrepQuiet(testContext *testing.T) {
	testContext.Parallel()
	scriptPaths := listE2EShellScripts(testContext)
	findingCount := 0
	for _, scriptPath := range scriptPaths {
		scriptContents := readProjectFile(testContext, scriptPath)
		for _, finding := range findPipedQuietGreps(scriptContents) {
			findingCount++
			testContext.Errorf("%s:%d: pipe into a quiet grep (use a here-string): %s",
				scriptPath, finding.lineNumber, finding.lineText)
		}
	}
	if findingCount > 0 {
		testContext.Errorf("%d piped quiet greps in %s", findingCount, e2eScriptsDirectory)
	}
}

// TestFindPipedQuietGrepsLexing checks the lexer behind the e2e guard: pipes in
// this shell are found, quoted remote text, comments and here-documents are not.
func TestFindPipedQuietGrepsLexing(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name          string // what the case shows
		scriptText    string // shell text given to the lexer
		expectedLines []int  // lines that must be reported
	}{
		{"echo into grep -q", `echo "$out" | grep -q "A B" || fail "x"`, []int{1}},
		{"combined flags", "cmd | grep -Eq x\ncmd | grep -iq x\ncmd|grep -qxF x", []int{1, 2, 3}},
		{"long option", "cmd | grep --quiet x", []int{1}},
		{"quiet grep after another grep", `cmd | grep "$vip" | grep -q "dpt:$port"`, []int{1}},
		{"inside command substitution", `found=$(cmd | grep -qi x && echo yes)`, []int{1}},
		{"substitution inside double quotes", `log "$(cmd | grep -q x)"`, []int{1}},
		{"grep without q", "cmd | grep -c x\ncmd | grep -A3 x | head -1", nil},
		{"here-string", `grep -q x <<<"$out"`, nil},
		{"logical or", `cmd || grep -q x file`, nil},
		{"remote double-quoted script", `ssh_vm "$vm" "dig +short a 2>/dev/null | grep -q ."`, nil},
		{"remote single-quoted script", `script='a | grep -q b'`, nil},
		{"comment", "# echo x | grep -q x\ncmd # | grep -q x", nil},
		{"escaped quote stays in string", `ssh "echo \" | grep -q x"`, nil},
		{"quote spanning lines", "ssh \"a \\\n | grep -q x\"\necho | grep -q y", []int{3}},
		{"here-document", "cat <<'EOF'\na | grep -q x\nEOF\necho | grep -q y", []int{4}},
		{"arithmetic in quotes", `log "$((1 + 2))"; echo | grep -q y`, []int{1}},
	}
	for _, testCase := range testCases {
		var reportedLines []int
		for _, finding := range findPipedQuietGreps(testCase.scriptText) {
			reportedLines = append(reportedLines, finding.lineNumber)
		}
		if !slices.Equal(reportedLines, testCase.expectedLines) {
			testContext.Errorf("%s: reported lines %v, want %v", testCase.name, reportedLines, testCase.expectedLines)
		}
	}
}

// listE2EShellScripts returns every *.sh below e2eScriptsDirectory, relative to
// the project root, in lexical order.
func listE2EShellScripts(testContext *testing.T) []string {
	testContext.Helper()
	var scriptPaths []string
	walkError := filepath.WalkDir(filepath.Join(projectRoot, e2eScriptsDirectory),
		func(absolutePath string, entry fs.DirEntry, entryError error) error {
			if entryError != nil {
				return entryError
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sh") {
				return nil
			}
			relativePath, relativeError := filepath.Rel(projectRoot, absolutePath)
			if relativeError != nil {
				return relativeError
			}
			scriptPaths = append(scriptPaths, filepath.ToSlash(relativePath))
			return nil
		})
	if walkError != nil {
		testContext.Fatalf("listing %s: %v", e2eScriptsDirectory, walkError)
	}
	if len(scriptPaths) == 0 {
		testContext.Fatalf("no shell scripts found in %s", e2eScriptsDirectory)
	}
	return scriptPaths
}

// findPipedQuietGreps lexes shell text and returns the pipes into a quiet grep
// that run in the script's own shell: unquoted or inside $(...), but not inside
// quoted strings (remote scripts), comments or here-documents.
func findPipedQuietGreps(scriptText string) []pipedQuietGrepFinding {
	var findings []pipedQuietGrepFinding
	frames := []shellLexicalFrame{{context: unquotedShellContext}}
	var heredocTerminators []string
	scriptLines := strings.Split(scriptText, "\n")
	for lineIndex := 0; lineIndex < len(scriptLines); lineIndex++ {
		lineText := scriptLines[lineIndex]
		var lineHeredocs []string
		var pipeFound bool
		frames, lineHeredocs, pipeFound = lexShellLine(lineText, frames)
		if pipeFound {
			findings = append(findings, pipedQuietGrepFinding{lineIndex + 1, strings.TrimSpace(lineText)})
		}
		heredocTerminators = append(heredocTerminators, lineHeredocs...)
		for len(heredocTerminators) > 0 && lineIndex+1 < len(scriptLines) {
			lineIndex++
			if strings.TrimLeft(scriptLines[lineIndex], "\t") == heredocTerminators[0] {
				heredocTerminators = heredocTerminators[1:]
			}
		}
	}
	return findings
}

// lexShellLine advances the lexer over one line. It returns the open frames at
// the line's end, the here-document terminators the line started, and whether a
// pipe into a quiet grep runs in this shell on the line.
func lexShellLine(lineText string, frames []shellLexicalFrame) ([]shellLexicalFrame, []string, bool) {
	var heredocTerminators []string
	pipeFound := false
	for position := 0; position < len(lineText); position++ {
		character := lineText[position]
		rest := lineText[position:]
		currentFrame := &frames[len(frames)-1]
		switch currentFrame.context {
		case singleQuotedContext:
			if character == '\'' {
				frames = frames[:len(frames)-1]
			}
			continue
		case ansiCQuotedContext:
			switch character {
			case '\\':
				position++
			case '\'':
				frames = frames[:len(frames)-1]
			}
			continue
		case doubleQuotedContext:
			switch {
			case character == '\\':
				position++
			case character == '"':
				frames = frames[:len(frames)-1]
			case strings.HasPrefix(rest, "$("):
				frames = append(frames, shellLexicalFrame{context: commandSubstitutionContext, parenthesisDepth: 1})
				position++
			}
			continue
		}
		var lineEnded bool
		frames, position, heredocTerminators, pipeFound, lineEnded =
			lexUnquotedCharacter(lineText, position, frames, heredocTerminators, pipeFound)
		if lineEnded {
			break
		}
	}
	return frames, heredocTerminators, pipeFound
}

// lexUnquotedCharacter handles one character of text that runs in this shell
// (top level or $(...)): quotes, substitutions, comments, here-documents and
// pipes. It returns the updated lexer state and whether the line ended (comment).
func lexUnquotedCharacter(lineText string, position int, frames []shellLexicalFrame,
	heredocTerminators []string, pipeFound bool,
) ([]shellLexicalFrame, int, []string, bool, bool) {
	character := lineText[position]
	rest := lineText[position:]
	currentFrame := &frames[len(frames)-1]
	switch {
	case character == '\\':
		position++
	case character == '\'':
		frames = append(frames, shellLexicalFrame{context: singleQuotedContext})
	case character == '"':
		frames = append(frames, shellLexicalFrame{context: doubleQuotedContext})
	case strings.HasPrefix(rest, "$'"):
		frames = append(frames, shellLexicalFrame{context: ansiCQuotedContext})
		position++
	case strings.HasPrefix(rest, "$("):
		frames = append(frames, shellLexicalFrame{context: commandSubstitutionContext, parenthesisDepth: 1})
		position++
	case character == '(' && currentFrame.context == commandSubstitutionContext:
		currentFrame.parenthesisDepth++
	case character == ')' && currentFrame.context == commandSubstitutionContext:
		currentFrame.parenthesisDepth--
		if currentFrame.parenthesisDepth == 0 {
			frames = frames[:len(frames)-1]
		}
	case character == '#' && startsShellWord(lineText, position):
		return frames, position, heredocTerminators, pipeFound, true
	case strings.HasPrefix(rest, "<<<"):
		position += 2
	case strings.HasPrefix(rest, "<<"):
		if heredocMatch := heredocStartPattern.FindStringSubmatch(rest); heredocMatch != nil {
			heredocTerminators = append(heredocTerminators, heredocMatch[1])
			position += len(heredocMatch[0]) - 1
		}
	case strings.HasPrefix(rest, "||"):
		position++
	case character == '|':
		pipeFound = pipeFound || isQuietGrepCommand(rest[1:])
	}
	return frames, position, heredocTerminators, pipeFound, false
}

// startsShellWord reports whether the character at position begins a word, so
// that a '#' there starts a comment rather than being part of $# or a URL.
func startsShellWord(lineText string, position int) bool {
	if position == 0 {
		return true
	}
	return strings.ContainsRune(" \t;|&(", rune(lineText[position-1]))
}

// isQuietGrepCommand reports whether text after a pipe starts a grep whose
// options include q (in any short-option cluster) or --quiet/--silent.
func isQuietGrepCommand(textAfterPipe string) bool {
	grepMatch := pipedGrepPattern.FindStringSubmatch(textAfterPipe)
	if grepMatch == nil {
		return false
	}
	for _, optionWord := range strings.Fields(grepMatch[1]) {
		if optionWord == "--quiet" || optionWord == "--silent" {
			return true
		}
		if !strings.HasPrefix(optionWord, "--") && strings.Contains(optionWord, "q") {
			return true
		}
	}
	return false
}
