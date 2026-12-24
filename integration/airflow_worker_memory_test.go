// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/types"
)

// airflowWorkloadPath is the Airflow test workload, relative to the project root.
const airflowWorkloadPath = "test/e2e/workloads/airflow.cca"

// airflowWorkerServiceName is the Celery worker service in the Airflow test workload.
const airflowWorkerServiceName = "worker"

// airflowWorkerConcurrencySetting is the environment variable that sets the worker's Celery concurrency.
const airflowWorkerConcurrencySetting = "AIRFLOW__CELERY__WORKER_CONCURRENCY"

// airflowWorkerBaselineMiB is the working set of an idle worker (M341 sizing runs: cca-iso,
// 2026-12-23, Airflow 2.10.5, the nine stock example DAGs, one worker at 2560Mi, concurrency
// 2, 3 and 4). A testbed budgeting assumption, not a guarantee about Airflow.
const airflowWorkerBaselineMiB = 478

// airflowWorkerPerTaskMiB is the memory one concurrent task holds: the largest
// (peak working set - baseline) / concurrency measured, (1250 - 478) / 2 in the 45-minute load
// (cca-iso, 2026-12-23, Airflow 2.10.5, nine stock example DAGs). A testbed budgeting assumption.
const airflowWorkerPerTaskMiB = 386

// airflowWorkerHeadroomNumerator and airflowWorkerHeadroomDenominator express the 1.07 headroom factor.
const (
	airflowWorkerHeadroomNumerator   = 107
	airflowWorkerHeadroomDenominator = 100
)

// airflowWorkerMemoryRoundingMiB is the step the required memory is rounded up to.
const airflowWorkerMemoryRoundingMiB = 64

// requiredAirflowWorkerMemoryMiB returns m(c): 1.07 x (baseline + concurrency x per-task),
// rounded up to the next 64 MiB.
func requiredAirflowWorkerMemoryMiB(concurrency int) int64 {
	workingSetMiB := int64(airflowWorkerBaselineMiB + concurrency*airflowWorkerPerTaskMiB)
	withHeadroomMiB := (workingSetMiB*airflowWorkerHeadroomNumerator + airflowWorkerHeadroomDenominator - 1) / airflowWorkerHeadroomDenominator
	return (withHeadroomMiB + airflowWorkerMemoryRoundingMiB - 1) / airflowWorkerMemoryRoundingMiB * airflowWorkerMemoryRoundingMiB
}

// airflowWorkerMemoryShortfall returns a message when the memory limit is below
// m(concurrency), naming service, concurrency, limit and required memory; else "".
func airflowWorkerMemoryShortfall(serviceName string, concurrency int, limitMiB int64) string {
	requiredMiB := requiredAirflowWorkerMemoryMiB(concurrency)
	if limitMiB >= requiredMiB {
		return ""
	}
	return fmt.Sprintf("service %s: memory limit %d MiB is below the %d MiB required for %s %d (1.07 x (%d + %d x %d) MiB, rounded up to %d MiB)",
		serviceName, limitMiB, requiredMiB, airflowWorkerConcurrencySetting, concurrency,
		airflowWorkerBaselineMiB, concurrency, airflowWorkerPerTaskMiB, airflowWorkerMemoryRoundingMiB)
}

// workerMemoryProblem reads the worker service of a parsed Airflow workload and
// returns what is wrong with its memory against its declared concurrency, or "".
func workerMemoryProblem(parsedFile *lang.File) string {
	for serviceIndex := range parsedFile.Services {
		serviceDecl := &parsedFile.Services[serviceIndex]
		if serviceDecl.Name != airflowWorkerServiceName {
			continue
		}
		concurrencyText := ""
		if serviceDecl.Config != nil {
			for _, envVar := range serviceDecl.Config.EnvVars {
				if envVar.Name == airflowWorkerConcurrencySetting {
					concurrencyText = strings.Trim(envVar.Value, `"`)
				}
			}
		}
		if concurrencyText == "" {
			return fmt.Sprintf("service %s does not declare %s", serviceDecl.Name, airflowWorkerConcurrencySetting)
		}
		var concurrency int
		if _, scanError := fmt.Sscanf(concurrencyText, "%d", &concurrency); scanError != nil || concurrency <= 0 {
			return fmt.Sprintf("service %s: %s %q is not a positive number", serviceDecl.Name, airflowWorkerConcurrencySetting, concurrencyText)
		}
		memoryText := ""
		if serviceDecl.Resources != nil {
			memoryText = serviceDecl.Resources.Memory
			if serviceDecl.Resources.MemoryLimit != "" {
				memoryText = serviceDecl.Resources.MemoryLimit
			}
		}
		memoryBytes, parseError := types.ParseMemoryBytes(memoryText)
		if parseError != nil {
			return fmt.Sprintf("service %s: memory %q: %v", serviceDecl.Name, memoryText, parseError)
		}
		return airflowWorkerMemoryShortfall(serviceDecl.Name, concurrency, types.MemoryBytesToMiBRoundedDown(memoryBytes))
	}
	return fmt.Sprintf("service %s is not declared", airflowWorkerServiceName)
}

// TestAirflowWorkerMemoryShortfallReportsRequiredMemory checks the arithmetic at
// its boundary: the exact m(c) passes, one MiB less fails and the message names
// the service, concurrency, limit and required memory.
func TestAirflowWorkerMemoryShortfallReportsRequiredMemory(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name        string
		concurrency int
		wantMiB     int64
	}{
		{"concurrency 1", 1, 960},
		{"concurrency 2", 2, 1344},
		{"concurrency 4", 4, 2176},
		{"concurrency 8", 8, 3840},
	}
	for _, testCase := range testCases {
		if gotMiB := requiredAirflowWorkerMemoryMiB(testCase.concurrency); gotMiB != testCase.wantMiB {
			testContext.Errorf("%s: required memory %d MiB, want %d MiB", testCase.name, gotMiB, testCase.wantMiB)
		}
		if message := airflowWorkerMemoryShortfall("worker", testCase.concurrency, testCase.wantMiB); message != "" {
			testContext.Errorf("%s: the exact required memory must pass, got %q", testCase.name, message)
		}
		message := airflowWorkerMemoryShortfall("worker", testCase.concurrency, testCase.wantMiB-1)
		for _, wantText := range []string{"service worker", fmt.Sprintf("memory limit %d MiB", testCase.wantMiB-1),
			fmt.Sprintf("%d MiB required", testCase.wantMiB), fmt.Sprintf("%s %d", airflowWorkerConcurrencySetting, testCase.concurrency)} {
			if !strings.Contains(message, wantText) {
				testContext.Errorf("%s: one MiB short: message %q does not contain %q", testCase.name, message, wantText)
			}
		}
	}
}

// TestAirflowWorkerMemoryMissingConcurrencyNamesSetting removes the concurrency
// line from a temporary copy of the workload and expects the problem to name the setting.
func TestAirflowWorkerMemoryMissingConcurrencyNamesSetting(testContext *testing.T) {
	testContext.Parallel()
	workloadContent, readError := os.ReadFile(filepath.Join(projectRoot, airflowWorkloadPath)) //nolint:gosec // fixed project workload path
	if readError != nil {
		testContext.Fatalf("read %s: %v", airflowWorkloadPath, readError)
	}
	var keptLines []string
	for _, workloadLine := range strings.Split(string(workloadContent), "\n") {
		if !strings.Contains(workloadLine, airflowWorkerConcurrencySetting) {
			keptLines = append(keptLines, workloadLine)
		}
	}
	temporaryCopy := filepath.Join(testContext.TempDir(), "airflow.cca")
	if writeError := os.WriteFile(temporaryCopy, []byte(strings.Join(keptLines, "\n")), 0o600); writeError != nil { //nolint:gosec // path is inside the test's own temp dir
		testContext.Fatalf("write temporary copy: %v", writeError)
	}
	problem := workerMemoryProblem(parseTestWorkloadFileAST(testContext, temporaryCopy))
	if !strings.Contains(problem, airflowWorkerConcurrencySetting) || !strings.Contains(problem, "does not declare") {
		testContext.Errorf("problem %q does not name the missing %s", problem, airflowWorkerConcurrencySetting)
	}
}

// TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency requires the worker of the
// Airflow test workload to declare its Celery concurrency and a memory limit of
// at least m(concurrency), read through the real parser as the capacity guard does.
func TestE2EAirflowWorkerMemoryCoversDeclaredConcurrency(testContext *testing.T) {
	testContext.Parallel()
	parsedFile := parseTestWorkloadFileAST(testContext, filepath.Join(projectRoot, airflowWorkloadPath))
	if problem := workerMemoryProblem(parsedFile); problem != "" {
		testContext.Error(problem)
	}
}
