// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
)

const (
	// deadlineTestResyncInterval keeps the periodic resync out of the way: only
	// watch events and reported deadlines may start a cycle in these tests.
	deadlineTestResyncInterval = time.Hour

	// deadlineTestDebounce is the runner's debounce in these tests.
	deadlineTestDebounce = 10 * time.Millisecond

	// deadlineTestTolerance is the slack for a wake that must come "at" a
	// deadline, wide enough for -race on CI (design.md D4).
	deadlineTestTolerance = 200 * time.Millisecond

	// deadlineTestWaitTimeout bounds every wait for a cycle count.
	deadlineTestWaitTimeout = 5 * time.Second

	// deadlineTestQuietWindow is how long a count that must stay put is watched.
	deadlineTestQuietWindow = 2 * time.Second

	// deadlineTestMinimumDelay is the least time between two deadline wakes of
	// one controller (the runner's minimum wake delay, M330 D2).
	deadlineTestMinimumDelay = 50 * time.Millisecond
)

// deadlineTestCycle is one recorded reconcile cycle of a test controller.
type deadlineTestCycle struct {
	// startedAt is the time the cycle began.
	startedAt time.Time
	// endedAt is the time the cycle finished its simulated work.
	endedAt time.Time
}

// deadlineTestController is a fake controller that records its cycles and
// reports the deadline its decide function returns for each cycle.
type deadlineTestController struct {
	// controllerName is the name the runner logs and registers.
	controllerName string
	// watchPrefix is the one prefix the controller watches.
	watchPrefix string
	// decide returns the deadline to report after the cycle that started at
	// cycleStart; cycleIndex counts from zero.
	decide func(cycleIndex int, cycleStart time.Time) time.Time
	// cycleWork is how long each cycle takes.
	cycleWork time.Duration
	// mutex guards cycles and reportedDeadline.
	mutex sync.Mutex
	// cycles are the cycles run so far, in order.
	cycles []deadlineTestCycle
	// reportedDeadline is the deadline of the last cycle.
	reportedDeadline time.Time
}

// Name returns the controller name.
func (testController *deadlineTestController) Name() string { return testController.controllerName }

// Watch returns the controller's single watched prefix.
func (testController *deadlineTestController) Watch() []string {
	return []string{testController.watchPrefix}
}

// Reconcile records the cycle, works for cycleWork, and stores the deadline
// decide returns. It proposes no change.
func (testController *deadlineTestController) Reconcile(_ context.Context, _ []store.Fact) ([]Change, error) {
	startedAt := time.Now()
	testController.mutex.Lock()
	cycleIndex := len(testController.cycles)
	testController.cycles = append(testController.cycles, deadlineTestCycle{startedAt: startedAt})
	testController.mutex.Unlock()

	var deadline time.Time
	if testController.decide != nil {
		deadline = testController.decide(cycleIndex, startedAt)
	}
	if testController.cycleWork > 0 {
		workTimer := time.NewTimer(testController.cycleWork)
		<-workTimer.C
	}

	testController.mutex.Lock()
	testController.cycles[cycleIndex].endedAt = time.Now()
	testController.reportedDeadline = deadline
	testController.mutex.Unlock()
	return nil, nil
}

// NextReconcileDeadline returns the deadline of the last finished cycle.
func (testController *deadlineTestController) NextReconcileDeadline() time.Time {
	testController.mutex.Lock()
	defer testController.mutex.Unlock()
	return testController.reportedDeadline
}

// cycleSnapshot returns a copy of the recorded cycles.
func (testController *deadlineTestController) cycleSnapshot() []deadlineTestCycle {
	testController.mutex.Lock()
	defer testController.mutex.Unlock()
	return append([]deadlineTestCycle(nil), testController.cycles...)
}

// plainTestController is a controller without deadline reporting.
type plainTestController struct {
	// watchPrefix is the one prefix the controller watches.
	watchPrefix string
	// mutex guards cycleCount.
	mutex sync.Mutex
	// cycleCount is the number of cycles run.
	cycleCount int
}

// Name returns the controller name.
func (testController *plainTestController) Name() string { return "plain-deadline-test" }

// Watch returns the controller's single watched prefix.
func (testController *plainTestController) Watch() []string {
	return []string{testController.watchPrefix}
}

// Reconcile counts the cycle and proposes nothing.
func (testController *plainTestController) Reconcile(_ context.Context, _ []store.Fact) ([]Change, error) {
	testController.mutex.Lock()
	defer testController.mutex.Unlock()
	testController.cycleCount++
	return nil, nil
}

// cycleTotal returns the number of cycles run.
func (testController *plainTestController) cycleTotal() int {
	testController.mutex.Lock()
	defer testController.mutex.Unlock()
	return testController.cycleCount
}

// startDeadlineTestRunner runs the controllers on a fresh memory store with
// the resync off the table. The returned stop function cancels the runner and
// waits for Run to return; runDone is closed when Run has returned.
func startDeadlineTestRunner(t *testing.T, testControllers ...Controller) (
	factStore *store.MemoryStore, cancel context.CancelFunc, runDone <-chan struct{},
) {
	t.Helper()
	factStore = store.NewMemoryStore()
	t.Cleanup(func() { _ = factStore.Close() })
	controllerRunner := NewRunner(factStore, testControllers...)
	controllerRunner.SetDebounce(deadlineTestDebounce)
	controllerRunner.SetResyncInterval(deadlineTestResyncInterval)

	ctx, cancelRunner := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = controllerRunner.Run(ctx)
	}()
	t.Cleanup(func() {
		cancelRunner()
		<-finished
	})
	return factStore, cancelRunner, finished
}

// waitForCondition polls condition until it holds or the timeout passes, and
// fails the test with description then.
func waitForCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	timeout := time.NewTimer(deadlineTestWaitTimeout)
	defer timeout.Stop()
	pollTicker := time.NewTicker(5 * time.Millisecond)
	defer pollTicker.Stop()
	for !condition() {
		select {
		case <-timeout.C:
			t.Fatalf("timed out waiting for: %s", description)
		case <-pollTicker.C:
		}
	}
}

// waitForCycles waits until the controller has run at least count cycles.
func waitForCycles(t *testing.T, testController *deadlineTestController, count int) {
	t.Helper()
	waitForCondition(t, fmt.Sprintf("%s runs %d cycles", testController.controllerName, count), func() bool {
		return len(testController.cycleSnapshot()) >= count
	})
}

// pauseFor waits for the duration without time.Sleep.
func pauseFor(duration time.Duration) {
	pauseTimer := time.NewTimer(duration)
	<-pauseTimer.C
}

// touchWatchedPrefix writes one fact under the prefix, which starts a cycle.
func touchWatchedPrefix(t *testing.T, factStore *store.MemoryStore, prefix string, value string) {
	t.Helper()
	if _, putError := factStore.Put(context.Background(), prefix+"touch", []byte(value)); putError != nil {
		t.Fatalf("put under %s: %v", prefix, putError)
	}
}

// assertGapWithin fails the test unless the gap lies in [lowest, highest].
func assertGapWithin(t *testing.T, description string, gap time.Duration, lowest time.Duration, highest time.Duration) {
	t.Helper()
	if gap < lowest || gap > highest {
		t.Errorf("%s: gap = %v, want within [%v, %v]", description, gap, lowest, highest)
	}
}

// TestRunnerReconcilesControllerAtReportedDeadline: spec controller-runner,
// "Unchanged store reaches the deadline".
func TestRunnerReconcilesControllerAtReportedDeadline(t *testing.T) {
	testController := &deadlineTestController{
		controllerName: "deadline-basic", watchPrefix: "test/deadline/basic/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			if cycleIndex == 0 {
				return cycleStart.Add(300 * time.Millisecond)
			}
			return time.Time{}
		},
	}
	startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 2)
	cycles := testController.cycleSnapshot()
	assertGapWithin(t, "second cycle after the first", cycles[1].startedAt.Sub(cycles[0].startedAt),
		290*time.Millisecond, 300*time.Millisecond+deadlineTestTolerance)

	pauseFor(deadlineTestQuietWindow)
	if cycleTotal := len(testController.cycleSnapshot()); cycleTotal != 2 {
		t.Errorf("cycles after the quiet window = %d, want 2", cycleTotal)
	}
}

// TestRunnerWatchedChangeBeforeDeadlineRunsAtOnceAndKeepsReportedDeadline:
// spec controller-runner, "A watched change before the deadline".
func TestRunnerWatchedChangeBeforeDeadlineRunsAtOnceAndKeepsReportedDeadline(t *testing.T) {
	var fixedDeadline time.Time
	var deadlineMutex sync.Mutex
	testController := &deadlineTestController{
		controllerName: "deadline-watch", watchPrefix: "test/deadline/watch/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			deadlineMutex.Lock()
			defer deadlineMutex.Unlock()
			if cycleIndex == 0 {
				fixedDeadline = cycleStart.Add(time.Second)
			}
			if cycleStart.Before(fixedDeadline) {
				return fixedDeadline
			}
			return time.Time{}
		},
	}
	factStore, _, _ := startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	pauseFor(200 * time.Millisecond)
	touchedAt := time.Now()
	touchWatchedPrefix(t, factStore, testController.watchPrefix, "1")

	waitForCycles(t, testController, 2)
	cycles := testController.cycleSnapshot()
	assertGapWithin(t, "watch-started cycle after the change", cycles[1].startedAt.Sub(touchedAt),
		0, deadlineTestTolerance)

	waitForCycles(t, testController, 3)
	cycles = testController.cycleSnapshot()
	assertGapWithin(t, "deadline cycle after the first", cycles[2].startedAt.Sub(cycles[0].startedAt),
		990*time.Millisecond, time.Second+deadlineTestTolerance)

	pauseFor(deadlineTestQuietWindow)
	if cycleTotal := len(testController.cycleSnapshot()); cycleTotal != 3 {
		t.Errorf("cycles after the quiet window = %d, want 3", cycleTotal)
	}
}

// TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync: spec
// controller-runner, "A controller without deadlines is unchanged".
func TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync(t *testing.T) {
	plainController := &plainTestController{watchPrefix: "test/deadline/plain/"}
	startDeadlineTestRunner(t, plainController)

	waitForCondition(t, "the plain controller runs its first cycle", func() bool {
		return plainController.cycleTotal() >= 1
	})
	pauseFor(deadlineTestQuietWindow)
	if cycleTotal := plainController.cycleTotal(); cycleTotal != 1 {
		t.Errorf("cycles after the quiet window = %d, want 1", cycleTotal)
	}
}

// TestRunnerKeepsEachControllerDeadlineSeparately: spec controller-runner,
// "Two controllers keep separate deadlines".
func TestRunnerKeepsEachControllerDeadlineSeparately(t *testing.T) {
	var firstStartOfA time.Time // set in A's first cycle, read in its second: cycles run in sequence.
	controllerA := &deadlineTestController{
		controllerName: "deadline-a", watchPrefix: "test/deadline/a/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			switch cycleIndex {
			case 0:
				firstStartOfA = cycleStart
				return cycleStart.Add(600 * time.Millisecond)
			case 1:
				return firstStartOfA.Add(900 * time.Millisecond)
			}
			return time.Time{}
		},
	}
	controllerB := &deadlineTestController{
		controllerName: "deadline-b", watchPrefix: "test/deadline/b/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			if cycleIndex == 0 {
				return cycleStart.Add(300 * time.Millisecond)
			}
			return time.Time{}
		},
	}
	factStore, _, _ := startDeadlineTestRunner(t, controllerA, controllerB)

	waitForCycles(t, controllerA, 1)
	pauseFor(100 * time.Millisecond)
	touchWatchedPrefix(t, factStore, controllerA.watchPrefix, "1")

	waitForCycles(t, controllerA, 3)
	waitForCycles(t, controllerB, 2)
	pauseFor(deadlineTestQuietWindow)

	cyclesA := controllerA.cycleSnapshot()
	cyclesB := controllerB.cycleSnapshot()
	if len(cyclesA) != 3 || len(cyclesB) != 2 {
		t.Fatalf("cycles: A = %d (want 3), B = %d (want 2)", len(cyclesA), len(cyclesB))
	}
	assertGapWithin(t, "B deadline cycle after its first", cyclesB[1].startedAt.Sub(cyclesB[0].startedAt),
		290*time.Millisecond, 300*time.Millisecond+deadlineTestTolerance)
	assertGapWithin(t, "A deadline cycle after its first", cyclesA[2].startedAt.Sub(cyclesA[0].startedAt),
		890*time.Millisecond, 900*time.Millisecond+deadlineTestTolerance)
}

// TestRunnerReplacesDeadlineWithNewestReport: spec controller-runner, "A newer
// report replaces or cancels the deadline".
func TestRunnerReplacesDeadlineWithNewestReport(t *testing.T) {
	testCases := []struct {
		name            string        // name describes the second report.
		secondDeadline  time.Duration // secondDeadline is the second report's distance, zero for none.
		wantCycleTotal  int           // wantCycleTotal is the cycle count after the 2 s mark.
		wantThirdCycleG time.Duration // wantThirdCycleG is the gap from cycle two to cycle three, zero for none.
	}{
		{name: "replaced by a nearer deadline", secondDeadline: 300 * time.Millisecond, wantCycleTotal: 3, wantThirdCycleG: 300 * time.Millisecond},
		{name: "cancelled by no deadline", secondDeadline: 0, wantCycleTotal: 2},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			testController := &deadlineTestController{
				controllerName: "deadline-replace", watchPrefix: "test/deadline/replace/",
				decide: func(cycleIndex int, cycleStart time.Time) time.Time {
					switch cycleIndex {
					case 0:
						return cycleStart.Add(2 * time.Second)
					case 1:
						if testCase.secondDeadline > 0 {
							return cycleStart.Add(testCase.secondDeadline)
						}
					}
					return time.Time{}
				},
			}
			factStore, _, _ := startDeadlineTestRunner(t, testController)

			waitForCycles(t, testController, 1)
			firstStart := testController.cycleSnapshot()[0].startedAt
			pauseFor(100 * time.Millisecond)
			touchWatchedPrefix(t, factStore, testController.watchPrefix, "1")
			waitForCycles(t, testController, 2)
			if testCase.wantThirdCycleG > 0 {
				waitForCycles(t, testController, 3)
				cycles := testController.cycleSnapshot()
				assertGapWithin(t, "third cycle after the second", cycles[2].startedAt.Sub(cycles[1].startedAt),
					testCase.wantThirdCycleG-10*time.Millisecond, testCase.wantThirdCycleG+deadlineTestTolerance)
			}
			pauseFor(time.Until(firstStart.Add(2*time.Second + 500*time.Millisecond)))
			if cycleTotal := len(testController.cycleSnapshot()); cycleTotal != testCase.wantCycleTotal {
				t.Errorf("cycles after the 2 s mark = %d, want %d", cycleTotal, testCase.wantCycleTotal)
			}
		})
	}
}

// TestRunnerPassedDeadlineIsRateLimited: spec controller-runner, "A controller
// keeps reporting a passed deadline".
func TestRunnerPassedDeadlineIsRateLimited(t *testing.T) {
	testController := &deadlineTestController{
		controllerName: "deadline-passed", watchPrefix: "test/deadline/passed/",
		decide: func(_ int, cycleStart time.Time) time.Time { return cycleStart.Add(-time.Second) },
	}
	startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	pauseFor(time.Second)
	cycles := testController.cycleSnapshot()
	maximumCycles := int(time.Second/deadlineTestMinimumDelay) + 1
	if len(cycles) < 5 || len(cycles) > maximumCycles {
		t.Errorf("cycles in 1 s = %d, want between 5 and %d", len(cycles), maximumCycles)
	}
	for cycleIndex := 1; cycleIndex < len(cycles); cycleIndex++ {
		gap := cycles[cycleIndex].startedAt.Sub(cycles[cycleIndex-1].startedAt)
		if gap < deadlineTestMinimumDelay {
			t.Errorf("cycles %d and %d start %v apart, want at least %v",
				cycleIndex-1, cycleIndex, gap, deadlineTestMinimumDelay)
		}
	}
}

// TestRunnerDeadlinePassedDuringRunningCycleIsNotLost: spec controller-runner,
// "A deadline that passes during a running cycle is not lost" (the user's
// acceptance condition, 2026-12-19).
func TestRunnerDeadlinePassedDuringRunningCycleIsNotLost(t *testing.T) {
	var fixedDeadline time.Time
	var passedInCycle []bool
	var stateMutex sync.Mutex
	testController := &deadlineTestController{
		controllerName: "deadline-in-cycle", watchPrefix: "test/deadline/incycle/",
		cycleWork: 200 * time.Millisecond,
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			stateMutex.Lock()
			defer stateMutex.Unlock()
			if cycleIndex == 0 {
				fixedDeadline = cycleStart.Add(300 * time.Millisecond)
			}
			passed := !cycleStart.Before(fixedDeadline)
			passedInCycle = append(passedInCycle, passed)
			if passed {
				return time.Time{}
			}
			return fixedDeadline
		},
	}
	factStore, _, _ := startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	firstStart := testController.cycleSnapshot()[0].startedAt
	pauseFor(time.Until(firstStart.Add(200 * time.Millisecond)))
	touchWatchedPrefix(t, factStore, testController.watchPrefix, "1")

	waitForCycles(t, testController, 3)
	cycles := testController.cycleSnapshot()
	assertGapWithin(t, "cycle after the one that ran across the deadline",
		cycles[2].startedAt.Sub(cycles[1].endedAt), 0, deadlineTestMinimumDelay+deadlineTestTolerance)
	stateMutex.Lock()
	defer stateMutex.Unlock()
	if len(passedInCycle) < 3 || passedInCycle[1] || !passedInCycle[2] {
		t.Errorf("deadline evaluated as passed per cycle = %v, want cycle 1 not passed and cycle 2 passed", passedInCycle)
	}
}

// TestRunnerSameDeadlineReportedRepeatedlyWakesOnce: spec controller-runner,
// "The same deadline reported after several cycles wakes once".
func TestRunnerSameDeadlineReportedRepeatedlyWakesOnce(t *testing.T) {
	var fixedDeadline time.Time
	var deadlineMutex sync.Mutex
	testController := &deadlineTestController{
		controllerName: "deadline-once", watchPrefix: "test/deadline/once/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			deadlineMutex.Lock()
			defer deadlineMutex.Unlock()
			if cycleIndex == 0 {
				fixedDeadline = cycleStart.Add(500 * time.Millisecond)
			}
			if cycleStart.Before(fixedDeadline) {
				return fixedDeadline
			}
			return time.Time{}
		},
	}
	factStore, _, _ := startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	firstStart := testController.cycleSnapshot()[0].startedAt
	for changeIndex, changeValue := range []string{"1", "2", "3"} {
		pauseFor(time.Until(firstStart.Add(time.Duration(changeIndex+1) * 100 * time.Millisecond)))
		touchWatchedPrefix(t, factStore, testController.watchPrefix, changeValue)
		waitForCycles(t, testController, changeIndex+2)
	}

	waitForCycles(t, testController, 5)
	cycles := testController.cycleSnapshot()
	assertGapWithin(t, "deadline cycle after the first", cycles[4].startedAt.Sub(cycles[0].startedAt),
		490*time.Millisecond, 500*time.Millisecond+deadlineTestTolerance)
	pauseFor(time.Second)
	if cycleTotal := len(testController.cycleSnapshot()); cycleTotal != 5 {
		t.Errorf("cycles after the deadline and a quiet second = %d, want 5 (first, three watched, one deadline)", cycleTotal)
	}
}

// TestRunnerDeadlineCycleWithoutChangesCommitsNothing: spec controller-runner,
// "A deadline cycle with nothing to do".
func TestRunnerDeadlineCycleWithoutChangesCommitsNothing(t *testing.T) {
	testController := &deadlineTestController{
		controllerName: "deadline-quiet", watchPrefix: "test/deadline/quiet/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			if cycleIndex == 0 {
				return cycleStart.Add(300 * time.Millisecond)
			}
			return time.Time{}
		},
	}
	factStore, _, _ := startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	revisionBefore, revisionError := factStore.Revision(context.Background())
	if revisionError != nil {
		t.Fatal(revisionError)
	}
	waitForCycles(t, testController, 2)
	revisionAfter, revisionError := factStore.Revision(context.Background())
	if revisionError != nil {
		t.Fatal(revisionError)
	}
	if revisionAfter != revisionBefore {
		t.Errorf("store revision changed from %d to %d across a deadline cycle that proposed nothing",
			revisionBefore, revisionAfter)
	}
}

// TestRunnerShutdownStopsPendingDeadline: spec controller-runner, "Cancel
// before the deadline".
func TestRunnerShutdownStopsPendingDeadline(t *testing.T) {
	testController := &deadlineTestController{
		controllerName: "deadline-shutdown", watchPrefix: "test/deadline/shutdown/",
		decide: func(cycleIndex int, cycleStart time.Time) time.Time {
			if cycleIndex == 0 {
				return cycleStart.Add(500 * time.Millisecond)
			}
			return time.Time{}
		},
	}
	_, cancelRunner, runDone := startDeadlineTestRunner(t, testController)

	waitForCycles(t, testController, 1)
	firstStart := testController.cycleSnapshot()[0].startedAt
	pauseFor(100 * time.Millisecond)
	cancelledAt := time.Now()
	cancelRunner()

	returnTimeout := time.NewTimer(deadlineTestTolerance)
	defer returnTimeout.Stop()
	select {
	case <-runDone:
	case <-returnTimeout.C:
		t.Fatalf("Run did not return within %v of the cancel", deadlineTestTolerance)
	}
	if returnedAfter := time.Since(cancelledAt); returnedAfter > deadlineTestTolerance {
		t.Errorf("Run returned %v after the cancel, want within %v", returnedAfter, deadlineTestTolerance)
	}
	pauseFor(time.Until(firstStart.Add(700 * time.Millisecond)))
	if cycleTotal := len(testController.cycleSnapshot()); cycleTotal != 1 {
		t.Errorf("cycles after the cancel = %d, want 1", cycleTotal)
	}
}
