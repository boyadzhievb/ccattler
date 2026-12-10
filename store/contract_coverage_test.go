// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build etcd_integration

package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The coverage check is tagged: only with the tag are both harnesses compiled.

// checkContractHarnessCoverage returns one error per backend the daemons
// accept without a contract harness, and per harness for a name they do not accept.
func checkContractHarnessCoverage(backendNames []string, harnessNames []string) []error {
	var coverageErrors []error
	for _, backendName := range backendNames {
		if !slices.Contains(harnessNames, backendName) {
			coverageErrors = append(coverageErrors, fmt.Errorf("store backend %q has no contract harness", backendName))
		}
	}
	for _, harnessName := range harnessNames {
		if !slices.Contains(backendNames, harnessName) {
			coverageErrors = append(coverageErrors, fmt.Errorf("contract harness %q is for a backend the daemons do not accept", harnessName))
		}
	}
	return coverageErrors
}

// TestStoreContractCoversEveryBackend: every backend in store.Backends() has a
// contract harness, and every harness names such a backend (spec
// fact-store-contract, "Every selectable store backend runs the contract suite").
func TestStoreContractCoversEveryBackend(t *testing.T) {
	var productionBackendNames []string
	for _, backend := range Backends() {
		productionBackendNames = append(productionBackendNames, string(backend))
	}
	for _, coverageError := range checkContractHarnessCoverage(productionBackendNames, sortedContractHarnessNames()) {
		t.Error(coverageError)
	}
	t.Run("backend without harness", func(t *testing.T) {
		coverageErrors := checkContractHarnessCoverage([]string{"memory", "etcd", "sqlite"}, []string{"etcd", "memory"})
		if len(coverageErrors) != 1 || !strings.Contains(coverageErrors[0].Error(), `"sqlite"`) {
			t.Errorf("backend without harness: %v, want one error naming sqlite", coverageErrors)
		}
	})
	t.Run("harness without backend", func(t *testing.T) {
		coverageErrors := checkContractHarnessCoverage([]string{"memory"}, []string{"etcd", "memory"})
		if len(coverageErrors) != 1 || !strings.Contains(coverageErrors[0].Error(), `"etcd"`) {
			t.Errorf("harness without backend: %v, want one error naming etcd", coverageErrors)
		}
	})
}
