// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/lang"
)

// applicationStartAttempts is how many full application start attempts the
// startup-probe window must hold: one timed-out start, then one restart (M336 D3).
const applicationStartAttempts = 2

// firstCrashLoopBackoff is the agent's wait before the first in-place restart of
// an exited container. It mirrors crashLoopBaseDelay in agent/crash_loop_backoff.go
// (unexported there); keep the two in step.
const firstCrashLoopBackoff = 10 * time.Second

// productionReadinessDeadline is M335's ENDPOINT_READY_DEADLINE_SECONDS (service_checks.sh).
const productionReadinessDeadline = 720 * time.Second

// applicationStartupRule names an application with its own startup timeout: the
// command that identifies its services, the setting that declares the timeout
// and the time from container start to the start of that timeout's clock.
type applicationStartupRule struct {
	commandText       string        // commandText is the service command that selects the rule
	timeoutSetting    string        // timeoutSetting is the env var that declares the application's startup timeout
	preStartAllowance time.Duration // preStartAllowance is the time from container start to the timeout clock's start
}

// airflowWebserverPreStartAllowance is the time from container start to the
// Gunicorn master's start. Measured 37 s in run 50639280033, and 53 s and 71 s
// under the contention check's guest load; 90 s is the user decision of
// 2026-12-20 (M336 design D3, third round).
const airflowWebserverPreStartAllowance = 90 * time.Second

// airflowWebserverStartupRule is the Airflow webserver's rule (M336 design D3).
var airflowWebserverStartupRule = applicationStartupRule{
	commandText:       "airflow webserver",
	timeoutSetting:    "AIRFLOW__WEBSERVER__WEB_SERVER_MASTER_TIMEOUT",
	preStartAllowance: airflowWebserverPreStartAllowance,
}

// declaredEnvValue returns the value of an env var in the service's config block.
func declaredEnvValue(serviceDecl lang.ServiceDecl, settingName string) (string, bool) {
	if serviceDecl.Config == nil {
		return "", false
	}
	for _, envVar := range serviceDecl.Config.EnvVars {
		if envVar.Name == settingName {
			return envVar.Value, true
		}
	}
	return "", false
}

// startupWindowViolations returns one message per service that a rule selects
// and whose startup-probe window cannot hold applicationStartAttempts attempts
// plus the first crash-loop back-off. A service without the timeout setting is
// also a violation. The window is period x failure threshold (the initial delay
// only postpones the first probe, not the container start).
func startupWindowViolations(testContext *testing.T, serviceDecls []lang.ServiceDecl, rule applicationStartupRule) []string {
	testContext.Helper()
	var violations []string
	for _, serviceDecl := range serviceDecls {
		if serviceDecl.Command != rule.commandText {
			continue
		}
		timeoutText, declared := declaredEnvValue(serviceDecl, rule.timeoutSetting)
		if !declared {
			violations = append(violations, fmt.Sprintf("service %s: %s is not set; declare the application startup timeout",
				serviceDecl.Name, rule.timeoutSetting))
			continue
		}
		applicationTimeout := probeDuration(testContext, timeoutText+"s", 0)
		if serviceDecl.Startup == nil {
			violations = append(violations, fmt.Sprintf("service %s: no startup probe to hold the application attempts", serviceDecl.Name))
			continue
		}
		startupPeriod := probeDuration(testContext, serviceDecl.Startup.Interval, defaultProbeInterval)
		window := startupPeriod * time.Duration(serviceDecl.Startup.FailureThreshold)
		twoAttempts := applicationStartAttempts*(rule.preStartAllowance+applicationTimeout) + firstCrashLoopBackoff
		if twoAttempts > window {
			violations = append(violations, fmt.Sprintf(
				"service %s: two attempts of %s need %s (2 x (%s pre-start + %s) + %s back-off), above its startup window %s",
				serviceDecl.Name, rule.timeoutSetting, twoAttempts, rule.preStartAllowance, applicationTimeout,
				firstCrashLoopBackoff, window))
		}
	}
	return violations
}

// airflowWebserverService declares a service like the Airflow webserver: command
// "airflow webserver", startup probe 60 s + failureThreshold x 10 s, readiness
// delay 30 s. masterTimeoutSeconds "" leaves the timeout setting out.
func airflowWebserverService(masterTimeoutSeconds string, failureThreshold int) lang.ServiceDecl {
	serviceDecl := webserverLikeService("30s")
	serviceDecl.Name = "webserver"
	serviceDecl.Command = "airflow webserver"
	serviceDecl.Startup.FailureThreshold = failureThreshold
	serviceDecl.Config = &lang.ConfigDecl{}
	if masterTimeoutSeconds != "" {
		serviceDecl.Config.EnvVars = append(serviceDecl.Config.EnvVars,
			lang.EnvVarDecl{Name: airflowWebserverStartupRule.timeoutSetting, Value: masterTimeoutSeconds})
	}
	return serviceDecl
}

// TestStartupWindowViolationsFlagOversizedApplicationTimeout checks the guard's
// cases: a missing timeout, 120 s (430 s fits 600 s), 240 s (670 s does not fit),
// the 215 s / 216 s boundary of M335's 720 s deadline, and a larger timeout
// whose grown window breaks that deadline.
func TestStartupWindowViolationsFlagOversizedApplicationTimeout(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name             string
		serviceDecl      lang.ServiceDecl
		wantWindowTexts  []string // text every window violation must contain; nil for none
		wantDeadlineOver bool     // whether M335's deadline test must also flag the service
	}{
		{"timeout not declared", airflowWebserverService("", 60), []string{"webserver", airflowWebserverStartupRule.timeoutSetting}, false},
		// 120 s: 2 x (90 + 120) + 10 = 430 s, within 600 s.
		{"120 s fits 430 s in 600 s", airflowWebserverService("120", 60), nil, false},
		// 205 s: 2 x 295 + 10 = 600 s, the largest timeout for today's threshold of 60.
		{"205 s fits 600 s in 600 s (largest for threshold 60)", airflowWebserverService("205", 60), nil, false},
		// 240 s: 2 x 330 + 10 = 670 s, above 600 s.
		{"240 s needs 670 s in 600 s", airflowWebserverService("240", 60), []string{"11m10s", "10m0s"}, false},
		// 215 s (spec "Application timeouts up to 215 s fit the deadline"): 2 x 305 + 10 = 620 s, threshold 62,
		// and M335's budget is then exactly 720 s.
		{"215 s with threshold 62 fits both (boundary)", airflowWebserverService("215", 62), nil, false},
		// 216 s needs 622 s: threshold 62 (620 s) is too small, threshold 63 (630 s) fits the window but the
		// probe budget becomes 730 s, above 720 s. Either way 216 s is rejected.
		{"216 s with threshold 62 needs 622 s in 620 s", airflowWebserverService("216", 62), []string{"10m22s", "10m20s"}, false},
		{"216 s with threshold 63 breaks the deadline (730 s)", airflowWebserverService("216", 63), nil, true},
		// 300 s needs 2 x 390 + 10 = 790 s, so threshold 79; the probe budget is then 890 s, above 720 s.
		{"300 s with threshold 79 fits the window, breaks the deadline", airflowWebserverService("300", 79), nil, true},
	}
	for _, testCase := range testCases {
		windowViolations := startupWindowViolations(testContext, []lang.ServiceDecl{testCase.serviceDecl}, airflowWebserverStartupRule)
		if len(testCase.wantWindowTexts) == 0 && len(windowViolations) != 0 {
			testContext.Errorf("%s: want no window violation, got %v", testCase.name, windowViolations)
		}
		if len(testCase.wantWindowTexts) != 0 {
			if len(windowViolations) != 1 {
				testContext.Errorf("%s: want one window violation, got %v", testCase.name, windowViolations)
				continue
			}
			for _, wantText := range testCase.wantWindowTexts {
				if !strings.Contains(windowViolations[0], wantText) {
					testContext.Errorf("%s: violation %q does not name %q", testCase.name, windowViolations[0], wantText)
				}
			}
		}
		deadlineOver := len(deadlineViolations(testContext, []lang.ServiceDecl{testCase.serviceDecl}, productionReadinessDeadline)) != 0
		if deadlineOver != testCase.wantDeadlineOver {
			testContext.Errorf("%s: M335 deadline flagged = %v, want %v", testCase.name, deadlineOver, testCase.wantDeadlineOver)
		}
	}
}

// TestE2EWorkloadStartupWindowHoldsApplicationAttempts fails when a test
// workload's Airflow webserver lacks an explicit master timeout, or its
// startup-probe window cannot hold two application start attempts (M336).
func TestE2EWorkloadStartupWindowHoldsApplicationAttempts(testContext *testing.T) {
	testContext.Parallel()
	matchedServices := 0
	for _, workloadFile := range globTestWorkloadFiles(testContext) {
		serviceDecls := parseTestWorkloadFile(testContext, workloadFile)
		for _, serviceDecl := range serviceDecls {
			if serviceDecl.Command == airflowWebserverStartupRule.commandText {
				matchedServices++
			}
		}
		for _, violation := range startupWindowViolations(testContext, serviceDecls, airflowWebserverStartupRule) {
			testContext.Errorf("%s: %s", filepath.Base(workloadFile), violation)
		}
	}
	if matchedServices == 0 {
		testContext.Fatalf("no workload service runs %q: the rule matches nothing", airflowWebserverStartupRule.commandText)
	}
}
