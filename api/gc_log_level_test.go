// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// gcLogOversizedFieldCount gives an instance more keys than one fenced
// transaction may compare and delete.
const gcLogOversizedFieldCount = 70

// scanGCLogInstance stores instance instanceID (with extraDerivedFields more
// derived fields) and returns its keys as /api/gc selects them from a scan.
func scanGCLogInstance(t *testing.T, factStore store.StateStore, instanceID string, extraDerivedFields int) types.InstanceKeys {
	t.Helper()
	instanceFacts := map[string]string{
		types.KeyObservedInstance(instanceID):        "",
		types.KeyObservedInstanceService(instanceID): "checkout",
		types.KeyObservedInstanceState(instanceID):   string(types.InstanceStopped),
	}
	for fieldIndex := range extraDerivedFields {
		instanceFacts[fmt.Sprintf("%s%s/field-%03d", types.ScanDerivedInstances, instanceID, fieldIndex)] = "x"
	}
	putFacts(t, factStore, instanceFacts)
	observedFacts, _ := factStore.Scan(context.Background(), types.ScanObservedInstances)
	derivedFacts, _ := factStore.Scan(context.Background(), types.ScanDerivedInstances)
	return types.SelectInstanceKeys(instanceID, slices.Concat(observedFacts, derivedFacts))
}

// loggedLevelOfInstance returns the level of the first JSON log line about
// instanceID, or "" when none was logged.
func loggedLevelOfInstance(logText string, instanceID string) string {
	for _, logLine := range strings.Split(strings.TrimSpace(logText), "\n") {
		var logEntry struct {
			Level  string            `json:"level"`
			Fields map[string]string `json:"fields"`
		}
		if json.Unmarshal([]byte(logLine), &logEntry) == nil && logEntry.Fields["instance"] == instanceID {
			return logEntry.Level
		}
	}
	return ""
}

// TestManualGCLogsEachFailureKindAtItsLevel: /api/gc leaves a failed
// instance whole and logs an instance changed since the scan at Info and any
// other failure (here an oversized instance) at Warn, as before M296 (D15).
func TestManualGCLogsEachFailureKindAtItsLevel(t *testing.T) {
	testCases := []struct {
		caseName           string // caseName names the failure kind
		extraDerivedFields int    // extraDerivedFields makes the instance oversized
		changeAfterScan    bool   // changeAfterScan rewrites a scanned key before the deletion
		wantLevel          string // wantLevel is the expected log level
	}{
		{caseName: "changed since the scan", changeAfterScan: true, wantLevel: "INFO"},
		{caseName: "oversized", extraDerivedFields: gcLogOversizedFieldCount, wantLevel: "WARN"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.caseName, func(t *testing.T) {
			logBuffer := &lockedLogBuffer{}
			previousLogger := logging.Default()
			logging.SetDefault(logging.New(logBuffer, logging.LevelDebug, logging.FormatJSON))
			t.Cleanup(func() { logging.SetDefault(previousLogger) })
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			instanceKeys := scanGCLogInstance(t, factStore, "gc-log-1", testCase.extraDerivedFields)
			if testCase.changeAfterScan {
				putFacts(t, factStore, map[string]string{types.KeyObservedInstanceState("gc-log-1"): string(types.InstanceRunning)})
			}
			if NewServer(factStore).deleteGCInstanceFenced(context.Background(), "gc-log-1", instanceKeys) {
				t.Fatalf("the instance was deleted; want it left whole")
			}
			if gotLevel := loggedLevelOfInstance(logBuffer.String(), "gc-log-1"); gotLevel != testCase.wantLevel {
				t.Errorf("logged at %q, want %q: %s", gotLevel, testCase.wantLevel, logBuffer.String())
			}
		})
	}
}
