// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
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
// before it can first pass readiness (design D4): the larger of the startup
// budget and the readiness initial delay, plus one readiness period.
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
	return max(startupBudget, readinessDelay) + readinessPeriod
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
			if budget := worstCaseTimeToReady(testContext, serviceDecl); budget > deadline {
				testContext.Errorf("service %s (%s): worst case to ready %s exceeds ENDPOINT_READY_DEADLINE_SECONDS %s",
					serviceDecl.Name, filepath.Base(workloadFile), budget, deadline)
			}
		}
	}
	if checkedServices == 0 {
		testContext.Fatal("no service found in the test workloads")
	}
}
