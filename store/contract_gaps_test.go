// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Known gaps of the store contract suite (M304 D6): a case a backend does not
// meet yet still runs, must fail, and fails the suite once it passes.

// storeContractKnownGap is one case a backend does not meet yet.
type storeContractKnownGap struct {
	backendName string // the backend (the --store value) that does not meet the case
	caseName    string // the contract case
	milestone   string // the milestone that closes the gap
	reason      string // what the backend does instead
}

// describe names the entry as backend/case.
func (knownGap storeContractKnownGap) describe() string {
	return knownGap.backendName + "/" + knownGap.caseName
}

// contractGapKey finds the gap entry for one backend and case.
type contractGapKey struct {
	backendName string // the backend name
	caseName    string // the case name
}

// idleOverflowGapReason is what both backends do instead of the idle-store marker.
const idleOverflowGapReason = "the owed EventOverflow is sent only with a later change, so an idle store never delivers it"

// storeContractKnownGaps lists the open gaps; each case still runs and must fail.
var storeContractKnownGaps = []storeContractKnownGap{
	{backendName: string(BackendMemory), caseName: "OverflowMarkerReachesIdleWatcher", milestone: "M305", reason: idleOverflowGapReason},
	{backendName: string(BackendEtcd), caseName: "OverflowMarkerReachesIdleWatcher", milestone: "M305", reason: idleOverflowGapReason},
}

// productionBackendNames returns the names of store.Backends(), against which
// gap entries are checked (the etcd harness exists only with the tag).
func productionBackendNames() []string {
	backendNames := make([]string, 0, len(Backends()))
	for _, backend := range Backends() {
		backendNames = append(backendNames, string(backend))
	}
	return backendNames
}

// knownGapsByKey indexes the gap entries by backend and case.
func knownGapsByKey(knownGaps []storeContractKnownGap) map[contractGapKey]storeContractKnownGap {
	gapsByKey := make(map[contractGapKey]storeContractKnownGap, len(knownGaps))
	for _, knownGap := range knownGaps {
		gapsByKey[contractGapKey{backendName: knownGap.backendName, caseName: knownGap.caseName}] = knownGap
	}
	return gapsByKey
}

// validateKnownGaps returns one error per entry without a milestone, or naming
// a case or backend that does not exist.
func validateKnownGaps(knownGaps []storeContractKnownGap, contractCases []storeContractCase, backendNames []string) []error {
	var validationErrors []error
	for _, knownGap := range knownGaps {
		caseExists := slices.ContainsFunc(contractCases, func(contractCase storeContractCase) bool {
			return contractCase.name == knownGap.caseName
		})
		switch {
		case knownGap.milestone == "":
			validationErrors = append(validationErrors, fmt.Errorf("known gap %s names no milestone", knownGap.describe()))
		case !caseExists:
			validationErrors = append(validationErrors, fmt.Errorf("known gap %s names an unknown case", knownGap.describe()))
		case !slices.Contains(backendNames, knownGap.backendName):
			validationErrors = append(validationErrors, fmt.Errorf("known gap %s names an unknown backend", knownGap.describe()))
		}
	}
	return validationErrors
}

// knownGapRecorder is a contractT that records failures instead of failing
// the test. Fatalf ends the case's goroutine through runtime.Goexit, as
// testing does; the rest goes to the real test.
type knownGapRecorder struct {
	realTest        *testing.T // the sub-test the case runs in
	mutex           sync.Mutex // guards failureMessages; cases report from several goroutines
	failureMessages []string   // every Errorf and Fatalf message
}

// Helper is a no-op: the recorder reports no file and line.
func (recorder *knownGapRecorder) Helper() {}

// Errorf records a failure.
func (recorder *knownGapRecorder) Errorf(format string, arguments ...any) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.failureMessages = append(recorder.failureMessages, fmt.Sprintf(format, arguments...))
}

// Fatalf records a failure and ends the calling goroutine.
func (recorder *knownGapRecorder) Fatalf(format string, arguments ...any) {
	recorder.Errorf(format, arguments...)
	runtime.Goexit()
}

// Logf logs to the real test.
func (recorder *knownGapRecorder) Logf(format string, arguments ...any) {
	recorder.realTest.Logf(format, arguments...)
}

// Cleanup registers on the real test.
func (recorder *knownGapRecorder) Cleanup(cleanupFunction func()) {
	recorder.realTest.Cleanup(cleanupFunction)
}

// Context returns the real test's context.
func (recorder *knownGapRecorder) Context() context.Context {
	return recorder.realTest.Context()
}

// recordedFailures returns a copy of the failures recorded so far.
func (recorder *knownGapRecorder) recordedFailures() []string {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	return slices.Clone(recorder.failureMessages)
}

// checkKnownGapStillOpen runs the case against a recorder in its own
// goroutine. A recorded failure keeps the gap open and is logged; a pass
// returns an error saying to remove the entry.
func checkKnownGapStillOpen(t *testing.T, contractCase storeContractCase, fixture storeContractFixture, knownGap storeContractKnownGap) error {
	recorder := &knownGapRecorder{realTest: t}
	caseDone := make(chan struct{})
	go func() {
		defer close(caseDone)
		contractCase.run(recorder, fixture)
	}()
	<-caseDone
	if failureMessages := recorder.recordedFailures(); len(failureMessages) > 0 {
		t.Logf("known gap (%s): %s; observed: %s", knownGap.milestone, knownGap.reason, strings.Join(failureMessages, "; "))
		return nil
	}
	return fmt.Errorf("known gap %s (%s) now passes on %s: remove the entry", knownGap.describe(), knownGap.milestone, knownGap.backendName)
}
