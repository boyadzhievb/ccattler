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

// TestE2EServiceLoopsReachEveryService runs the self-test with bash. It fails
// with the script's output when any case fails, and also when bash or jq is
// missing, because a skipped check never counts as a pass.
func TestE2EServiceLoopsReachEveryService(testContext *testing.T) {
	testContext.Parallel()
	for _, requiredProgram := range []string{"bash", "jq"} {
		if _, lookupError := exec.LookPath(requiredProgram); lookupError != nil {
			testContext.Fatalf("%s is required to run %s: %v", requiredProgram, serviceLoopsSelfTestPath, lookupError)
		}
	}
	selfTestCommand := exec.Command("bash", projectRoot+"/"+serviceLoopsSelfTestPath) //nolint:gosec // fixed project script path
	selfTestOutput, runError := selfTestCommand.CombinedOutput()
	if runError != nil {
		testContext.Fatalf("%s failed: %v\n%s", serviceLoopsSelfTestPath, runError, selfTestOutput)
	}
}
