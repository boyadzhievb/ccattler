// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file checks that the E2E workflow always runs the cluster
// test: no condition on it or its job, and nothing that ends it early (M292).
package integration

import (
	"fmt"
	"regexp"
	"sort"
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
	Condition *string              `yaml:"if"`    // the job's `if:`, nil when absent
	Steps     []githubWorkflowStep `yaml:"steps"` // the job's steps in order
}

// githubWorkflowFile is the part of a workflow file this test reads.
type githubWorkflowFile struct {
	Jobs map[string]githubWorkflowJob `yaml:"jobs"` // jobs by job id
}

// githubWorkflowDispatchInput is one workflow_dispatch input.
type githubWorkflowDispatchInput struct {
	Options []string `yaml:"options"` // the choices of a choice input
}

// githubDispatchWorkflowFile is the workflow_dispatch part of a workflow file.
// The `on` key is read as a string key because yaml.v3 does not turn it into a
// boolean.
type githubDispatchWorkflowFile struct {
	Triggers struct {
		Dispatch struct {
			Inputs map[string]githubWorkflowDispatchInput `yaml:"inputs"` // inputs by name
		} `yaml:"workflow_dispatch"` // the manual trigger
	} `yaml:"on"` // the workflow's triggers
}

// e2eWordPressWorkloadChoice is the workload menu entry that deploys WordPress
// next to whoami on the LAN cluster (M312).
const e2eWordPressWorkloadChoice = "whoami,wordpress"

// findClusterTestStep returns the id and the job that hold the cluster-test
// step and the step's index in the job, or found=false when no job has it.
// Job ids are visited in sorted order so the result is deterministic.
func findClusterTestStep(workflow githubWorkflowFile) (jobID string, workflowJob githubWorkflowJob, stepIndex int, found bool) {
	sortedJobIDs := make([]string, 0, len(workflow.Jobs))
	for candidateJobID := range workflow.Jobs {
		sortedJobIDs = append(sortedJobIDs, candidateJobID)
	}
	sort.Strings(sortedJobIDs)
	for _, candidateJobID := range sortedJobIDs {
		for candidateIndex, candidateStep := range workflow.Jobs[candidateJobID].Steps {
			if candidateStep.Name == e2eClusterTestStepName {
				return candidateJobID, workflow.Jobs[candidateJobID], candidateIndex, true
			}
		}
	}
	return "", githubWorkflowJob{}, 0, false
}

// matchingScriptLines returns the trimmed lines of a step's `run:` script that
// match the given pattern.
func matchingScriptLines(workflowStep githubWorkflowStep, linePattern *regexp.Regexp) []string {
	var matchedLines []string
	for _, scriptLine := range strings.Split(workflowStep.Run, "\n") {
		if linePattern.MatchString(scriptLine) {
			matchedLines = append(matchedLines, strings.TrimSpace(scriptLine))
		}
	}
	return matchedLines
}

// earlyEndProblems lists, for one step before the cluster test, every shell
// line that writes a skip output or runs `exit 0`.
func earlyEndProblems(precedingStep githubWorkflowStep) []string {
	var problems []string
	for _, matchedLine := range matchingScriptLines(precedingStep, skipOutputLinePattern) {
		problems = append(problems, "step "+precedingStep.Name+" writes a skip output: "+matchedLine)
	}
	for _, matchedLine := range matchingScriptLines(precedingStep, successfulExitPattern) {
		problems = append(problems, "step "+precedingStep.Name+" ends early with success: "+matchedLine)
	}
	return problems
}

// findClusterTestSkipProblems parses a workflow and lists every way its cluster
// test can be skipped: a missing step, an `if:` on the step or its job, an
// `exit 0` in the step, or an earlier step that writes a skip output or exits 0.
func findClusterTestSkipProblems(workflowContents []byte) []string {
	var workflow githubWorkflowFile
	if parseError := yaml.Unmarshal(workflowContents, &workflow); parseError != nil {
		return []string{fmt.Sprintf("workflow does not parse: %v", parseError)}
	}
	jobID, workflowJob, clusterTestIndex, found := findClusterTestStep(workflow)
	if !found {
		return []string{fmt.Sprintf("no step named %q", e2eClusterTestStepName)}
	}
	var problems []string
	if workflowJob.Condition != nil {
		problems = append(problems, fmt.Sprintf("job %q has an if: %q; it must always run", jobID, *workflowJob.Condition))
	}
	clusterTestStep := workflowJob.Steps[clusterTestIndex]
	if clusterTestStep.Condition != nil {
		problems = append(problems, fmt.Sprintf("step %q has an if: %q; it must always run",
			e2eClusterTestStepName, *clusterTestStep.Condition))
	}
	for _, matchedLine := range matchingScriptLines(clusterTestStep, successfulExitPattern) {
		problems = append(problems, fmt.Sprintf("step %q ends early with success: %s", e2eClusterTestStepName, matchedLine))
	}
	for _, precedingStep := range workflowJob.Steps[:clusterTestIndex] {
		problems = append(problems, earlyEndProblems(precedingStep)...)
	}
	return problems
}

// TestE2EWorkflowAlwaysRunsClusterTest fails when the committed E2E workflow
// can skip its cluster test (M292, design.md D2 and the CR-M2 apply decision).
func TestE2EWorkflowAlwaysRunsClusterTest(testContext *testing.T) {
	testContext.Parallel()
	workflowContents := readProjectFile(testContext, e2eWorkflowPath)
	for _, problem := range findClusterTestSkipProblems([]byte(workflowContents)) {
		testContext.Errorf("%s: %s", e2eWorkflowPath, problem)
	}
}

// TestE2EWorkflowOffersWordPressChoice fails when the `workload` input of the
// E2E workflow does not offer whoami plus WordPress (M312, design.md D8).
func TestE2EWorkflowOffersWordPressChoice(testContext *testing.T) {
	testContext.Parallel()
	var workflow githubDispatchWorkflowFile
	workflowContents := readProjectFile(testContext, e2eWorkflowPath)
	if parseError := yaml.Unmarshal([]byte(workflowContents), &workflow); parseError != nil {
		testContext.Fatalf("%s does not parse: %v", e2eWorkflowPath, parseError)
	}
	for _, offeredChoice := range workflow.Triggers.Dispatch.Inputs["workload"].Options {
		if offeredChoice == e2eWordPressWorkloadChoice {
			return
		}
	}
	testContext.Errorf("%s: the workload input does not offer %q (offers %v)", e2eWorkflowPath,
		e2eWordPressWorkloadChoice, workflow.Triggers.Dispatch.Inputs["workload"].Options)
}

// guardTestWorkflowTemplate is a small workflow in the shape of e2e.yml; the
// placeholders take a job-level line, a step-level line, the step name and a
// line inside the step's script.
const guardTestWorkflowTemplate = `name: E2E Cluster Test
jobs:
  e2e:
    runs-on: [self-hosted, e2e]
%s    steps:
      - uses: actions/checkout@v7
      - name: Clear existing workloads
        if: ${{ inputs.clear_first == true }}
        run: ./test/e2e/cluster_test.sh --env lan --clear-workloads
      - name: %s
%s        run: |
%s          ./test/e2e/cluster_test.sh --env lan --workload whoami
`

// TestE2EWorkflowGuardCatchesSkips runs the guard over in-memory workflows:
// each way to skip the cluster test is refused and the e2e.yml shape passes.
func TestE2EWorkflowGuardCatchesSkips(testContext *testing.T) {
	testContext.Parallel()
	guardCases := []struct {
		caseName          string // what the workflow variant does
		jobLevelLine      string // line inserted at job level (with newline), or empty
		stepName          string // name of the cluster-test step
		stepLevelLine     string // line inserted at step level (with newline), or empty
		inScriptLine      string // line inserted into the step's script (with newline), or empty
		expectedSubstring string // a reported problem must contain this; empty means no problems
	}{
		{"current e2e.yml shape passes", "", e2eClusterTestStepName, "", "", ""},
		{"job-level if", "    if: ${{ github.event_name != 'push' }}\n", e2eClusterTestStepName, "", "",
			`job "e2e" has an if`},
		{"exit 0 inside the cluster-test step", "", e2eClusterTestStepName, "",
			"          if pgrep -f vm-ha-lan; then exit 0; fi\n", "ends early with success"},
		{"step if", "", e2eClusterTestStepName, "        if: false\n", "", "has an if"},
		{"renamed step", "", "Run e2e cluster tests", "", "", "no step named"},
	}
	for _, guardCase := range guardCases {
		testContext.Run(guardCase.caseName, func(caseContext *testing.T) {
			caseContext.Parallel()
			workflowContents := fmt.Sprintf(guardTestWorkflowTemplate, guardCase.jobLevelLine, guardCase.stepName,
				guardCase.stepLevelLine, guardCase.inScriptLine)
			problems := findClusterTestSkipProblems([]byte(workflowContents))
			if guardCase.expectedSubstring == "" {
				if len(problems) != 0 {
					caseContext.Fatalf("expected no problems, got %q", problems)
				}
				return
			}
			if !strings.Contains(strings.Join(problems, "\n"), guardCase.expectedSubstring) {
				caseContext.Fatalf("expected a problem containing %q, got %q", guardCase.expectedSubstring, problems)
			}
		})
	}
}

// healthCheckWorkflowPath is the hourly health-check workflow (M312).
const healthCheckWorkflowPath = ".github/workflows/health-check.yml"

// pushClusterRunnerLabel is the runner label of testbed-100.77, which hosts the push cluster.
const pushClusterRunnerLabel = "e2e"

// deployRunnerLabel is the runner label of the m4800 deploy host.
const deployRunnerLabel = "deploy"

// quotedLiteralPattern matches one single-quoted literal in a workflow expression.
var quotedLiteralPattern = regexp.MustCompile(`'([^']+)'`)

// e2ePushWorkloadDefaultPattern matches the workload fallback of the cluster-test step
// (`${{ inputs.workload || '<default>' }}`) and captures the default.
var e2ePushWorkloadDefaultPattern = regexp.MustCompile(`inputs\.workload\s*\|\|\s*'([^']*)'`)

// githubConcurrencyWorkflowFile is the concurrency and runner part of a workflow file.
type githubConcurrencyWorkflowFile struct {
	Concurrency struct {
		Group            string `yaml:"group"`              // concurrency group, possibly an expression
		CancelInProgress any    `yaml:"cancel-in-progress"` // false, true or an expression
	} `yaml:"concurrency"` // the workflow-level concurrency setting
	Jobs map[string]struct {
		RunsOn []string `yaml:"runs-on"` // runner labels of the job
	} `yaml:"jobs"` // jobs by job id
}

// quotedLiterals returns every single-quoted literal of a workflow expression.
func quotedLiterals(workflowExpression string) []string {
	var literals []string
	for _, match := range quotedLiteralPattern.FindAllStringSubmatch(workflowExpression, -1) {
		literals = append(literals, match[1])
	}
	return literals
}

// TestE2EWorkflowPushDefaultIncludesWordPress fails when the workload a push run
// uses does not name both whoami and wordpress (M312 part 2, design.md D5, D8).
func TestE2EWorkflowPushDefaultIncludesWordPress(testContext *testing.T) {
	testContext.Parallel()
	var workflow githubWorkflowFile
	workflowContents := readProjectFile(testContext, e2eWorkflowPath)
	if parseError := yaml.Unmarshal([]byte(workflowContents), &workflow); parseError != nil {
		testContext.Fatalf("%s does not parse: %v", e2eWorkflowPath, parseError)
	}
	clusterTestJobID, clusterTestJob, clusterTestIndex, found := findClusterTestStep(workflow)
	if !found {
		testContext.Fatalf("%s: no step named %q", e2eWorkflowPath, e2eClusterTestStepName)
	}
	defaultMatch := e2ePushWorkloadDefaultPattern.FindStringSubmatch(clusterTestJob.Steps[clusterTestIndex].Run)
	if defaultMatch == nil {
		testContext.Fatalf("%s: job %q has no push default (inputs.workload || '...')", e2eWorkflowPath, clusterTestJobID)
	}
	workloadNames := make(map[string]bool)
	for _, workloadName := range strings.Split(defaultMatch[1], ",") {
		workloadNames[strings.TrimSpace(workloadName)] = true
	}
	for _, requiredWorkload := range []string{"whoami", "wordpress"} {
		if !workloadNames[requiredWorkload] {
			testContext.Errorf("%s: the push default %q does not name %q", e2eWorkflowPath, defaultMatch[1], requiredWorkload)
		}
	}
}

// TestHealthCheckRunsOnPushClusterRunner fails when a health-check job is not on
// the e2e runner, or when its concurrency group is missing, equals a group of
// e2e.yml, or cancels a run in progress (M312 part 2, design.md D7, D8).
func TestHealthCheckRunsOnPushClusterRunner(testContext *testing.T) {
	testContext.Parallel()
	var healthWorkflow, e2eWorkflow githubConcurrencyWorkflowFile
	if parseError := yaml.Unmarshal([]byte(readProjectFile(testContext, healthCheckWorkflowPath)), &healthWorkflow); parseError != nil {
		testContext.Fatalf("%s does not parse: %v", healthCheckWorkflowPath, parseError)
	}
	if parseError := yaml.Unmarshal([]byte(readProjectFile(testContext, e2eWorkflowPath)), &e2eWorkflow); parseError != nil {
		testContext.Fatalf("%s does not parse: %v", e2eWorkflowPath, parseError)
	}
	if len(healthWorkflow.Jobs) == 0 {
		testContext.Fatalf("%s has no jobs", healthCheckWorkflowPath)
	}
	for jobID, healthJob := range healthWorkflow.Jobs {
		runnerLabels := make(map[string]bool)
		for _, runnerLabel := range healthJob.RunsOn {
			runnerLabels[runnerLabel] = true
		}
		if !runnerLabels[pushClusterRunnerLabel] {
			testContext.Errorf("%s: job %q runs on %v; it must include %q", healthCheckWorkflowPath, jobID, healthJob.RunsOn, pushClusterRunnerLabel)
		}
		if runnerLabels[deployRunnerLabel] {
			testContext.Errorf("%s: job %q runs on %v; it must not use %q", healthCheckWorkflowPath, jobID, healthJob.RunsOn, deployRunnerLabel)
		}
	}
	healthGroup := healthWorkflow.Concurrency.Group
	if healthGroup == "" {
		testContext.Errorf("%s: no workflow-level concurrency group", healthCheckWorkflowPath)
	}
	e2eGroups := quotedLiterals(e2eWorkflow.Concurrency.Group)
	if len(e2eGroups) == 0 {
		testContext.Fatalf("%s: found no group literal in %q", e2eWorkflowPath, e2eWorkflow.Concurrency.Group)
	}
	for _, e2eGroup := range e2eGroups {
		if healthGroup == e2eGroup {
			testContext.Errorf("%s: group %q is an E2E group; it must have its own", healthCheckWorkflowPath, healthGroup)
		}
	}
	if healthWorkflow.Concurrency.CancelInProgress != false {
		testContext.Errorf("%s: cancel-in-progress is %v; it must be false", healthCheckWorkflowPath, healthWorkflow.Concurrency.CancelInProgress)
	}
}
