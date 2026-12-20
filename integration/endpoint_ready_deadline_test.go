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
// readiness initial delay and one readiness period. The agent runs them one
// after the other (agent/probes.go), so they add up; absent probes add 0.
func worstCaseTimeToReady(testContext *testing.T, serviceDecl lang.ServiceDecl) time.Duration {
	testContext.Helper()
	var startupBudget, readinessDelay, readinessPeriod time.Duration
	if startupProbe := serviceDecl.Startup; startupProbe != nil {
		startupBudget = probeDuration(testContext, startupProbe.InitialDelay, 0) +
			probeDuration(testContext, startupProbe.Interval, defaultProbeInterval)*time.Duration(startupProbe.FailureThreshold)
	}
	if readinessProbe := serviceDecl.Readiness; readinessProbe != nil {
		readinessDelay = probeDuration(testContext, readinessProbe.InitialDelay, 0)
		readinessPeriod = probeDuration(testContext, readinessProbe.Interval, defaultProbeInterval)
	}
	return startupBudget + readinessDelay + readinessPeriod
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

	workloadFiles, globError := filepath.Glob(filepath.Join(projectRoot, testWorkloadsDirectory, "*.cca"))
	if globError != nil || len(workloadFiles) == 0 {
		testContext.Fatalf("no workloads found in %s: %v", testWorkloadsDirectory, globError)
	}
	checkedServices := 0
	for _, workloadFile := range workloadFiles {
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
		for _, serviceDecl := range parsedFile.Services {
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
