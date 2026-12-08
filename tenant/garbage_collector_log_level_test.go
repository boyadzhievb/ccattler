// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// tenantGCLogInstanceID is the instance the log level test fails to delete.
const tenantGCLogInstanceID = "checkout-log1"

// firstLoggedLevelOfInstance returns the level of the first JSON log line
// about instanceID, or "" when none was logged.
func firstLoggedLevelOfInstance(logText string, instanceID string) string {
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

// TestTenantGCLogsEachFailureKindAtItsLevel: the tenant collector leaves a
// failed instance whole and logs an instance changed since the scan at Info
// and any other failure (here a store error) at Error, its level for a failed
// deletion before M296 (D15).
func TestTenantGCLogsEachFailureKindAtItsLevel(t *testing.T) {
	testCases := []struct {
		caseName        string // caseName names the failure kind
		failTransaction bool   // failTransaction makes the store fail the instance's transaction
		changeAfterScan bool   // changeAfterScan rewrites a scanned key before the deletion
		wantLevel       string // wantLevel is the expected log level
	}{
		{caseName: "changed since the scan", changeAfterScan: true, wantLevel: "INFO"},
		{caseName: "store error", failTransaction: true, wantLevel: "ERROR"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.caseName, func(t *testing.T) {
			var logBuffer bytes.Buffer
			previousLogger := logging.Default()
			logging.SetDefault(logging.New(&logBuffer, logging.LevelDebug, logging.FormatJSON))
			t.Cleanup(func() { logging.SetDefault(previousLogger) })
			ctx := context.Background()
			memoryStore := store.NewMemoryStore()
			defer memoryStore.Close()
			stateKey := types.KeyObservedInstanceState(tenantGCLogInstanceID)
			for factKey, factValue := range map[string]string{types.KeyObservedInstanceService(tenantGCLogInstanceID): "checkout", stateKey: "stopped"} {
				if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
					t.Fatal(putError)
				}
			}
			scannedFacts, _ := memoryStore.Scan(ctx, types.ScanObservedInstances)
			if testCase.changeAfterScan {
				if _, putError := memoryStore.Put(ctx, stateKey, []byte("running")); putError != nil {
					t.Fatal(putError)
				}
			}
			faultStore := &tenantGCFaultStore{StateStore: memoryStore}
			if testCase.failTransaction {
				faultStore.failingInstanceID = tenantGCLogInstanceID
			}
			garbageCollector := &GarbageCollector{factStore: faultStore}
			instance := resourceNode{resourceType: resourceTypeInstance, resourceName: tenantGCLogInstanceID, scannedFacts: scannedFacts}
			if deletedCount := garbageCollector.deleteInstanceAtomically(ctx, instance, nil); deletedCount != 0 {
				t.Fatalf("deleted %d keys; want the instance left whole", deletedCount)
			}
			if gotLevel := firstLoggedLevelOfInstance(logBuffer.String(), tenantGCLogInstanceID); gotLevel != testCase.wantLevel {
				t.Errorf("logged at %q, want %q: %s", gotLevel, testCase.wantLevel, logBuffer.String())
			}
		})
	}
}
