// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file checks that the E2E workflow always runs the cluster
// test: no condition on it and no earlier step that ends the job early (M292).
package integration

import (
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// e2eWorkflowPath is the workflow whose cluster-test step must always run.
const e2eWorkflowPath = ".github/workflows/e2e.yml"

// e2eClusterTestStepName is the name of the step that runs cluster_test.sh.
const e2eClusterTestStepName = "Run e2e cluster test"

// skipOutputLinePattern matches a shell line that writes a skip output
// (for example `echo "skip=true" >> "$GITHUB_OUTPUT"`).
var skipOutputLinePattern = regexp.MustCompile(`\bskip\w*=.*GITHUB_OUTPUT`)

// successfulExitPattern matches a shell `exit 0`, which ends a step early
// with success.
var successfulExitPattern = regexp.MustCompile(`\bexit\s+0\b`)

// githubWorkflowStep is the part of a workflow step this test reads.
type githubWorkflowStep struct {
	Name      string  `yaml:"name"` // step name shown in the run
	Condition *string `yaml:"if"`   // the step's `if:`, nil when absent
	Run       string  `yaml:"run"`  // shell script, empty for `uses:` steps
}

// githubWorkflowJob is the part of a workflow job this test reads.
type githubWorkflowJob struct {
	Steps []githubWorkflowStep `yaml:"steps"` // the job's steps in order
}

// githubWorkflowFile is the part of a workflow file this test reads.
type githubWorkflowFile struct {
	Jobs map[string]githubWorkflowJob `yaml:"jobs"` // jobs by job id
}

// findClusterTestStep returns the steps of the job that holds the cluster-test
// step and the step's index in them, or found=false when no job has it.
func findClusterTestStep(workflow githubWorkflowFile) (jobSteps []githubWorkflowStep, stepIndex int, found bool) {
	for _, workflowJob := range workflow.Jobs {
		for candidateIndex, candidateStep := range workflowJob.Steps {
			if candidateStep.Name == e2eClusterTestStepName {
				return workflowJob.Steps, candidateIndex, true
			}
		}
	}
	return nil, 0, false
}

// earlyEndProblems lists, for one step before the cluster test, every shell
// line that writes a skip output or runs `exit 0`.
func earlyEndProblems(precedingStep githubWorkflowStep) []string {
	var problems []string
	for _, scriptLine := range strings.Split(precedingStep.Run, "\n") {
		if skipOutputLinePattern.MatchString(scriptLine) {
			problems = append(problems, "step "+precedingStep.Name+" writes a skip output: "+strings.TrimSpace(scriptLine))
		}
		if successfulExitPattern.MatchString(scriptLine) {
			problems = append(problems, "step "+precedingStep.Name+" ends early with success: "+strings.TrimSpace(scriptLine))
		}
	}
	return problems
}

// TestE2EWorkflowAlwaysRunsClusterTest fails when the E2E workflow can skip
// its cluster test: the step is missing or has an `if:`, or an earlier step
// writes a skip output or runs `exit 0` (M292, design.md D2).
func TestE2EWorkflowAlwaysRunsClusterTest(testContext *testing.T) {
	testContext.Parallel()
	var workflow githubWorkflowFile
	if parseError := yaml.Unmarshal([]byte(readProjectFile(testContext, e2eWorkflowPath)), &workflow); parseError != nil {
		testContext.Fatalf("%s does not parse: %v", e2eWorkflowPath, parseError)
	}
	jobSteps, clusterTestIndex, found := findClusterTestStep(workflow)
	if !found {
		testContext.Fatalf("%s has no step named %q", e2eWorkflowPath, e2eClusterTestStepName)
	}
	if condition := jobSteps[clusterTestIndex].Condition; condition != nil {
		testContext.Errorf("step %q has an if: %q; it must always run", e2eClusterTestStepName, *condition)
	}
	for _, precedingStep := range jobSteps[:clusterTestIndex] {
		for _, problem := range earlyEndProblems(precedingStep) {
			testContext.Errorf("%s: %s", e2eWorkflowPath, problem)
		}
	}
}
