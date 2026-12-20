// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/lang"
)

// serviceChecksScriptPath is the sourced checks script, relative to the project root.
const serviceChecksScriptPath = "test/e2e/service_checks.sh"

// testWorkloadsDirectory holds the workloads the cluster test deploys, relative to the project root.
const testWorkloadsDirectory = "test/e2e/workloads"

// defaultProbeInterval is the probe period when a probe sets none (agent/probes.go).
const defaultProbeInterval = 10 * time.Second

// defaultSuccessThreshold is the success threshold when a probe sets none (agent/probes.go).
const defaultSuccessThreshold = 1

// endpointReadyDeadlinePattern extracts the deadline constant from the checks script.
var endpointReadyDeadlinePattern = regexp.MustCompile(`(?m)^ENDPOINT_READY_DEADLINE_SECONDS=(\d+)`)

// probeDuration parses a probe duration, returning fallback when the text is empty.
func probeDuration(testContext *testing.T, durationText string, fallback time.Duration) time.Duration {
	testContext.Helper()
	if durationText == "" {
		return fallback
	}
	parsedDuration, parseError := time.ParseDuration(durationText)
	if parseError != nil {
		testContext.Fatalf("bad probe duration %q: %v", durationText, parseError)
	}
	return parsedDuration
}

// worstCaseTimeToReady returns the longest time the service's probes allow
// before it can first pass readiness (design D4): the startup budget, then the
// readiness initial delay and one readiness period, each probe plus (success
// threshold - 1) periods for its consecutive passes. The agent runs them one
// after the other (agent/probes.go), so they add up; absent probes add 0.
func worstCaseTimeToReady(testContext *testing.T, serviceDecl lang.ServiceDecl) time.Duration {
	testContext.Helper()
	var startupBudget, readinessDelay, readinessPeriod, readinessSuccessWait time.Duration
	if startupProbe := serviceDecl.Startup; startupProbe != nil {
		startupPeriod := probeDuration(testContext, startupProbe.Interval, defaultProbeInterval)
		startupBudget = probeDuration(testContext, startupProbe.InitialDelay, 0) +
			startupPeriod*time.Duration(startupProbe.FailureThreshold) + consecutiveSuccessWait(startupProbe, startupPeriod)
	}
	if readinessProbe := serviceDecl.Readiness; readinessProbe != nil {
		readinessDelay = probeDuration(testContext, readinessProbe.InitialDelay, 0)
		readinessPeriod = probeDuration(testContext, readinessProbe.Interval, defaultProbeInterval)
		readinessSuccessWait = consecutiveSuccessWait(readinessProbe, readinessPeriod)
	}
	return startupBudget + readinessDelay + readinessPeriod + readinessSuccessWait
}

// consecutiveSuccessWait returns the extra time a probe needs for its success
// threshold: (threshold - 1) periods after the first pass. An unset threshold
// means defaultSuccessThreshold, as in the agent (agent/probes.go).
func consecutiveSuccessWait(probeDecl *lang.ProbeDecl, period time.Duration) time.Duration {
	successThreshold := probeDecl.SuccessThreshold
	if successThreshold < defaultSuccessThreshold {
		successThreshold = defaultSuccessThreshold
	}
	return time.Duration(successThreshold-defaultSuccessThreshold) * period
}

// deadlineViolations returns one message for each service whose worst-case time
// to ready exceeds the readiness deadline. The CI test and its regression cases share it.
func deadlineViolations(testContext *testing.T, serviceDecls []lang.ServiceDecl, deadline time.Duration) []string {
	testContext.Helper()
	var violations []string
	for _, serviceDecl := range serviceDecls {
		if budget := worstCaseTimeToReady(testContext, serviceDecl); budget > deadline {
			violations = append(violations, fmt.Sprintf(
				"service %s: worst case to ready %s exceeds ENDPOINT_READY_DEADLINE_SECONDS %s", serviceDecl.Name, budget, deadline))
		}
	}
	return violations
}

// webserverLikeService declares the probes of the Airflow webserver: startup
// 60 s + 60 x 10 s, then readiness initial delay readinessDelay and period 10 s.
func webserverLikeService(readinessDelay string) lang.ServiceDecl {
	return lang.ServiceDecl{
		Name:      "webserver-like",
		Startup:   &lang.ProbeDecl{Interval: "10s", FailureThreshold: 60, InitialDelay: "60s"},
		Readiness: &lang.ProbeDecl{Interval: "10s", FailureThreshold: 10, InitialDelay: readinessDelay},
	}
}

// webserverWithSuccessThresholds is webserverLikeService("30s") with the given
// success thresholds (0 = unset) on its startup and readiness probes.
func webserverWithSuccessThresholds(startupThreshold, readinessThreshold int) lang.ServiceDecl {
	serviceDecl := webserverLikeService("30s")
	serviceDecl.Startup.SuccessThreshold = startupThreshold
	serviceDecl.Readiness.SuccessThreshold = readinessThreshold
	return serviceDecl
}

// TestWorstCaseTimeToReadyAddsStartupAndReadiness checks the budget is
// sequential: the readiness delay starts after startup completes (agent/probes.go).
func TestWorstCaseTimeToReadyAddsStartupAndReadiness(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name        string
		serviceDecl lang.ServiceDecl
		want        time.Duration
	}{
		{"both probes add up", webserverLikeService("30s"), 700 * time.Second},
		{"startup only", lang.ServiceDecl{Startup: &lang.ProbeDecl{Interval: "10s", FailureThreshold: 60, InitialDelay: "60s"}},
			660 * time.Second},
		{"readiness only", lang.ServiceDecl{Readiness: &lang.ProbeDecl{Interval: "5s", InitialDelay: "30s"}},
			35 * time.Second},
		{"no probes", lang.ServiceDecl{}, 0},
		{"readiness success threshold 6", webserverWithSuccessThresholds(0, 6), 750 * time.Second},
		{"startup success threshold 3", webserverWithSuccessThresholds(3, 0), 720 * time.Second},
		{"both thresholds add independently", webserverWithSuccessThresholds(3, 6), 770 * time.Second},
		{"success threshold 1 is the default", webserverWithSuccessThresholds(1, 1), 700 * time.Second},
		{"success threshold 0 means 1", webserverWithSuccessThresholds(0, 0), 700 * time.Second},
	}
	for _, testCase := range testCases {
		if got := worstCaseTimeToReady(testContext, testCase.serviceDecl); got != testCase.want {
			testContext.Errorf("%s: worst case %s, want %s", testCase.name, got, testCase.want)
		}
	}
}

// TestDeadlineViolationsFlagOversizedReadinessDelay checks that CI fails when a
// workload's budget exceeds the 720 s deadline: readiness delay 120 s gives 790 s.
func TestDeadlineViolationsFlagOversizedReadinessDelay(testContext *testing.T) {
	testContext.Parallel()
	const productionDeadline = 720 * time.Second
	if violations := deadlineViolations(testContext, []lang.ServiceDecl{webserverLikeService("30s")}, productionDeadline); len(violations) != 0 {
		testContext.Errorf("webserver-like 700 s must fit 720 s, got %v", violations)
	}
	violations := deadlineViolations(testContext, []lang.ServiceDecl{webserverLikeService("120s")}, productionDeadline)
	if len(violations) != 1 || !strings.Contains(violations[0], "13m10s") {
		testContext.Errorf("want one violation naming 13m10s (790 s), got %v", violations)
	}
}

// TestDeadlineViolationsFlagOversizedSuccessThreshold checks that CI fails when
// consecutive successes push a budget past 720 s: readiness threshold 6 gives
// 750 s, startup threshold 4 gives 730 s, startup threshold 3 (720 s) still fits.
func TestDeadlineViolationsFlagOversizedSuccessThreshold(testContext *testing.T) {
	testContext.Parallel()
	const productionDeadline = 720 * time.Second
	testCases := []struct {
		name        string
		serviceDecl lang.ServiceDecl
		wantText    string // the duration the one violation must name; "" for none
	}{
		{"readiness threshold 6", webserverWithSuccessThresholds(0, 6), "12m30s"},
		{"startup threshold 4", webserverWithSuccessThresholds(4, 0), "12m10s"},
		{"startup threshold 3 fits", webserverWithSuccessThresholds(3, 0), ""},
	}
	for _, testCase := range testCases {
		violations := deadlineViolations(testContext, []lang.ServiceDecl{testCase.serviceDecl}, productionDeadline)
		if testCase.wantText == "" && len(violations) != 0 {
			testContext.Errorf("%s: want no violation, got %v", testCase.name, violations)
		}
		if testCase.wantText != "" && (len(violations) != 1 || !strings.Contains(violations[0], testCase.wantText)) {
			testContext.Errorf("%s: want one violation naming %s, got %v", testCase.name, testCase.wantText, violations)
		}
	}
}

// globTestWorkloadFiles returns every test workload file (*.cca), failing the test when there is none.
func globTestWorkloadFiles(testContext *testing.T) []string {
	testContext.Helper()
	workloadFiles, globError := filepath.Glob(filepath.Join(projectRoot, testWorkloadsDirectory, "*.cca"))
	if globError != nil || len(workloadFiles) == 0 {
		testContext.Fatalf("no workloads found in %s: %v", testWorkloadsDirectory, globError)
	}
	return workloadFiles
}

// parseTestWorkloadFile reads, renders (templates use the test registry) and
// parses one test workload file, returning its services.
func parseTestWorkloadFile(testContext *testing.T, workloadFile string) []lang.ServiceDecl {
	testContext.Helper()
	return parseTestWorkloadFileAST(testContext, workloadFile).Services
}

// parseTestWorkloadFileAST reads, renders and parses one test workload file,
// returning the whole parsed file (services, volumes, gates) for compilation.
func parseTestWorkloadFileAST(testContext *testing.T, workloadFile string) *lang.File {
	testContext.Helper()
	fileContent, fileReadError := os.ReadFile(workloadFile) //nolint:gosec // test reads known fixture files
	if fileReadError != nil {
		testContext.Fatalf("read %s: %v", workloadFile, fileReadError)
	}
	dslContent := string(fileContent)
	if strings.Contains(dslContent, "{{") {
		rendered, renderError := lang.RenderTemplate(dslContent, map[string]any{"registry": "localhost:5000"})
		if renderError != nil {
			testContext.Fatalf("render %s: %v", workloadFile, renderError)
		}
		dslContent = rendered
	}
	parsedFile, parseError := lang.Parse(dslContent)
	if parseError != nil {
		testContext.Fatalf("parse %s: %v", workloadFile, parseError)
	}
	return parsedFile
}

// TestE2EEndpointReadyDeadlineCoversWorkloadProbes fails when any test
// workload service's worst-case time to readiness exceeds the readiness
// deadline in service_checks.sh, and when that constant is missing (M335).
func TestE2EEndpointReadyDeadlineCoversWorkloadProbes(testContext *testing.T) {
	testContext.Parallel()
	scriptContent, readError := os.ReadFile(filepath.Join(projectRoot, serviceChecksScriptPath)) //nolint:gosec // fixed project script path
	if readError != nil {
		testContext.Fatalf("read %s: %v", serviceChecksScriptPath, readError)
	}
	deadlineMatch := endpointReadyDeadlinePattern.FindStringSubmatch(string(scriptContent))
	if deadlineMatch == nil {
		testContext.Fatalf("constant missing: ENDPOINT_READY_DEADLINE_SECONDS is not set in %s", serviceChecksScriptPath)
	}
	deadlineSeconds, convertError := strconv.Atoi(deadlineMatch[1])
	if convertError != nil {
		testContext.Fatalf("ENDPOINT_READY_DEADLINE_SECONDS %q: %v", deadlineMatch[1], convertError)
	}
	deadline := time.Duration(deadlineSeconds) * time.Second

	checkedServices := 0
	for _, workloadFile := range globTestWorkloadFiles(testContext) {
		for _, serviceDecl := range parseTestWorkloadFile(testContext, workloadFile) {
			checkedServices++
			for _, violation := range deadlineViolations(testContext, []lang.ServiceDecl{serviceDecl}, deadline) {
				testContext.Errorf("%s: %s", filepath.Base(workloadFile), violation)
			}
		}
	}
	if checkedServices == 0 {
		testContext.Fatal("no service found in the test workloads")
	}
}
