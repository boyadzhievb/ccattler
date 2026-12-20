// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file runs the testbed's service-loop self-test, which
// proves that the cluster test's VIP, DNS and HTTP checks and the health
// check's endpoint check reach every service (M317).
package integration

import (
	"os/exec"
	"testing"
)

// serviceLoopsSelfTestPath is the self-test script, relative to the project root.
const serviceLoopsSelfTestPath = "test/e2e/service_loops_selftest.sh"

// runShellSelfTest runs a testbed self-test script with bash. It fails with the
// script's output when any case fails, and also when a required program is
// missing, because a skipped check never counts as a pass.
func runShellSelfTest(testContext *testing.T, selfTestPath string, requiredPrograms ...string) {
	testContext.Helper()
	for _, requiredProgram := range append([]string{"bash"}, requiredPrograms...) {
		if _, lookupError := exec.LookPath(requiredProgram); lookupError != nil {
			testContext.Fatalf("%s is required to run %s: %v", requiredProgram, selfTestPath, lookupError)
		}
	}
	selfTestCommand := exec.Command("bash", projectRoot+"/"+selfTestPath) //nolint:gosec // fixed project script path
	selfTestOutput, runError := selfTestCommand.CombinedOutput()
	if runError != nil {
		testContext.Fatalf("%s failed: %v\n%s", selfTestPath, runError, selfTestOutput)
	}
}

// TestE2EServiceLoopsReachEveryService runs the service-loops self-test.
func TestE2EServiceLoopsReachEveryService(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, serviceLoopsSelfTestPath, "jq")
}
