// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"strings"
	"testing"
)

// strictTestCaseName and strictTestBackendName name the synthetic case and
// backend the strictness sub-tests use.
const (
	strictTestCaseName    = "SyntheticCase"
	strictTestBackendName = "memory"
)

// alwaysFailingContractCase stands in for a case a backend does not meet yet.
func alwaysFailingContractCase(t contractT, _ storeContractFixture) {
	t.Fatalf("the synthetic gap is still open")
}

// alwaysPassingContractCase stands in for a case a backend now meets.
func alwaysPassingContractCase(contractT, storeContractFixture) {}

// strictTestFixture returns a memory fixture for the synthetic cases.
func strictTestFixture(t *testing.T) storeContractFixture {
	return storeContractFixture{stateStore: openMemoryContractStore(t), harness: storeContractHarnesses[strictTestBackendName]}
}

// TestStoreContractKnownGapsAreStrict: a gap entry passes only while its case
// fails, fails once the case passes, and a malformed entry fails (spec
// fact-store-contract, "A known gap is explicit and strict").
func TestStoreContractKnownGapsAreStrict(t *testing.T) {
	syntheticGap := storeContractKnownGap{backendName: strictTestBackendName, caseName: strictTestCaseName,
		milestone: "M999", reason: "synthetic"}
	t.Run("open gap passes", func(t *testing.T) {
		failingCase := storeContractCase{name: strictTestCaseName, run: alwaysFailingContractCase}
		if gapError := checkKnownGapStillOpen(t, failingCase, strictTestFixture(t), syntheticGap); gapError != nil {
			t.Errorf("open gap: %v, want it accepted", gapError)
		}
	})
	t.Run("closed gap fails", func(t *testing.T) {
		passingCase := storeContractCase{name: strictTestCaseName, run: alwaysPassingContractCase}
		gapError := checkKnownGapStillOpen(t, passingCase, strictTestFixture(t), syntheticGap)
		if gapError == nil || !strings.Contains(gapError.Error(), "now passes on "+strictTestBackendName) ||
			!strings.Contains(gapError.Error(), "remove the entry") {
			t.Errorf("closed gap: %v, want it refused, naming the backend and saying to remove the entry", gapError)
		}
	})
	t.Run("malformed entry fails", func(t *testing.T) {
		knownCases := []storeContractCase{{name: strictTestCaseName, run: alwaysFailingContractCase}}
		knownBackends := []string{strictTestBackendName}
		malformedEntries := map[string]storeContractKnownGap{
			"no milestone":    {backendName: strictTestBackendName, caseName: strictTestCaseName, reason: "x"},
			"unknown case":    {backendName: strictTestBackendName, caseName: "NoSuchCase", milestone: "M999", reason: "x"},
			"unknown backend": {backendName: "sqlite", caseName: strictTestCaseName, milestone: "M999", reason: "x"},
		}
		for entryDescription, malformedEntry := range malformedEntries {
			validationErrors := validateKnownGaps([]storeContractKnownGap{malformedEntry}, knownCases, knownBackends)
			if len(validationErrors) != 1 || !strings.Contains(validationErrors[0].Error(), malformedEntry.describe()) {
				t.Errorf("%s: %v, want one error naming %s", entryDescription, validationErrors, malformedEntry.describe())
			}
		}
		if validationErrors := validateKnownGaps([]storeContractKnownGap{syntheticGap}, knownCases, knownBackends); len(validationErrors) != 0 {
			t.Errorf("a well-formed entry: %v, want no error", validationErrors)
		}
	})
}
