// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package volumetest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	// guardRepositoryRoot is the repository root, seen from this package's directory.
	guardRepositoryRoot = "../.."

	// guardReleaseWorkflow is the workflow whose `go build` lines define the release executables.
	guardReleaseWorkflow = ".github/workflows/release.yml"
)

// testSupportPackages are the untagged test-support packages, by import path with their directory: no production
// code may use one (design/Anti-pattern.md).
var testSupportPackages = map[string]string{
	"github.com/boyadzhievb/ccattler/types/volumetest":   "types/volumetest",
	"github.com/boyadzhievb/ccattler/runtime/egresstest": "runtime/egresstest",
}

// releaseBuildTarget is one `go build` line of the release workflow.
type releaseBuildTarget struct {
	target string // target is the package built, such as ./cmd/cca/.
	tags   string // tags is the -tags value, empty when the build has none.
}

// TestNoProductionFileImportsVolumetest: the untagged test-support exception (M326, design/Anti-pattern.md "No
// Dead Code") holds only while no production file imports such a package. Production means every .go file that is
// not a _test.go file and is outside the package; build tags are ignored, so a tagged file counts too.
func TestNoProductionFileImportsVolumetest(t *testing.T) {
	walkError := filepath.WalkDir(guardRepositoryRoot, func(path string, entry fs.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		if entry.IsDir() {
			if name := entry.Name(); path != guardRepositoryRoot && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		relativePath, relativeError := filepath.Rel(guardRepositoryRoot, path)
		if relativeError != nil {
			return relativeError
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		parsedFile, parseError := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if parseError != nil {
			t.Errorf("cannot parse %s: %v", path, parseError)
			return nil
		}
		for _, importSpec := range parsedFile.Imports {
			importPath, _ := strconv.Unquote(importSpec.Path.Value)
			if directory, guarded := testSupportPackages[importPath]; guarded && filepath.Dir(relativePath) != directory {
				t.Errorf("production file %s imports %s: only tests may", path, importPath)
			}
		}
		return nil
	})
	if walkError != nil {
		t.Fatal(walkError)
	}
}

// parseReleaseBuildTargets returns the target and tags of every `go build` line of the workflow text. A line it
// cannot read, such as one without a ./ target or with -tags and no value, is an error, and so is a workflow
// with no `go build` line: a new release binary must be covered by the guard, never skipped.
func parseReleaseBuildTargets(workflowText string) ([]releaseBuildTarget, error) {
	var targets []releaseBuildTarget
	for lineNumber, line := range strings.Split(workflowText, "\n") {
		fields := strings.Fields(line)
		buildIndex := -1
		for index := 0; index+1 < len(fields); index++ {
			if fields[index] == "go" && fields[index+1] == "build" {
				buildIndex = index
				break
			}
		}
		if buildIndex < 0 {
			continue
		}
		var build releaseBuildTarget
		for index := buildIndex + 2; index < len(fields); index++ {
			switch {
			case fields[index] == "-tags" && index+1 < len(fields):
				build.tags = fields[index+1]
				index++
			case fields[index] == "-tags", strings.HasPrefix(fields[index], "-tags="):
				if build.tags = strings.TrimPrefix(fields[index], "-tags="); build.tags == "" || build.tags == "-tags" {
					return nil, &guardParseError{lineNumber + 1, "-tags without a value"}
				}
			case strings.HasPrefix(fields[index], "./"):
				build.target = fields[index]
			}
		}
		if build.target == "" {
			return nil, &guardParseError{lineNumber + 1, "no ./ build target"}
		}
		targets = append(targets, build)
	}
	if len(targets) == 0 {
		return nil, &guardParseError{0, "no go build line"}
	}
	return targets, nil
}

// guardParseError says which line of the release workflow the guard could not read.
type guardParseError struct {
	line    int    // line is the 1-based line number, 0 for the whole file.
	message string // message says what was wrong.
}

// Error describes the unreadable workflow line.
func (parseError *guardParseError) Error() string {
	return guardReleaseWorkflow + ":" + strconv.Itoa(parseError.line) + ": " + parseError.message
}

// TestParseReleaseBuildTargetsRejectsWhatItCannotRead: a build line the guard cannot parse, or a workflow without
// one, fails the guard instead of being skipped.
func TestParseReleaseBuildTargetsRejectsWhatItCannotRead(t *testing.T) {
	good, goodError := parseReleaseBuildTargets("  go build -trimpath -tags ebpf -ldflags \"-s -w\" -o cca-ebpf ./cmd/cca/\n")
	if goodError != nil || len(good) != 1 || good[0].target != "./cmd/cca/" || good[0].tags != "ebpf" {
		t.Fatalf("parsed %v, %v, want ./cmd/cca/ with tag ebpf", good, goodError)
	}
	for name, text := range map[string]string{
		"no_build_line": "run: echo hello\n",
		"no_target":     "go build -o out\n",
		"tags_no_value": "go build -tags\n",
	} {
		if _, parseError := parseReleaseBuildTargets(text); parseError == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestNoReleaseExecutableDependsOnVolumetest: no executable the release workflow builds, with its tags, has this
// package in its dependency graph (`go list -deps`). `go build ./...` compiling the package alone is no breach.
func TestNoReleaseExecutableDependsOnVolumetest(t *testing.T) {
	workflowText, readError := os.ReadFile(filepath.Join(guardRepositoryRoot, guardReleaseWorkflow)) // #nosec G304 -- fixed path of the repository
	if readError != nil {
		t.Fatal(readError)
	}
	targets, parseError := parseReleaseBuildTargets(string(workflowText))
	if parseError != nil {
		t.Fatal(parseError)
	}
	for _, build := range targets {
		arguments := []string{"list", "-deps"}
		if build.tags != "" {
			arguments = append(arguments, "-tags", build.tags)
		}
		arguments = append(arguments, build.target)
		listCommand := exec.Command("go", arguments...) // #nosec G204 -- arguments come from the repository's release workflow
		listCommand.Dir = guardRepositoryRoot
		output, listError := listCommand.CombinedOutput()
		if listError != nil {
			t.Errorf("go %s: %v\n%s", strings.Join(arguments, " "), listError, output)
			continue
		}
		for _, dependency := range strings.Split(string(output), "\n") {
			if _, guarded := testSupportPackages[strings.TrimSpace(dependency)]; guarded {
				t.Errorf("release executable %s (tags %q) depends on %s", build.target, build.tags, dependency)
			}
		}
	}
}
