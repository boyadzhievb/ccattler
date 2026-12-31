// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// stop_start_lock_test.go records when a stop waits for its stop period while it holds the machine's start
// lock: only for a marked container that may have run (M374, M381 D8).
package runtime

import (
	"context"
	"errors"
	"slices"
	"syscall"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// lockProbeGracePeriod is the stop period of the stops whose lock is probed; it is longer than the 500 ms a
// start of the fake machine waits for the lock.
const lockProbeGracePeriod = 3 * time.Second

// TestStartMarkIsGoneBeforeTheWorkloadRuns: at no step of a start does a task run while the mark is there, so a
// marked container with a running task is not made by a start.
func TestStartMarkIsGoneBeforeTheWorkloadRuns(t *testing.T) {
	machine := newFakeMachine(t)
	markedAt := map[string]bool{}
	machine.onStep = func(step string) {
		markedAt[step] = machine.marked("web-a")
		if task, _ := machine.taskOf("web-a"); task != nil && task.currentStatus() == containerd.Running && markedAt[step] {
			t.Errorf("at %s the workload runs and the mark is there", step)
		}
	}
	mustStart(t, machine.newRuntime(), "web-a")
	for step, marked := range map[string]bool{"task-created": true, "task-start-asked": false, "task-start": false} {
		if got, seen := markedAt[step]; !seen || got != marked {
			t.Errorf("at %s: marked %v (step seen %v), want %v", step, got, seen, marked)
		}
	}
}

// TestStopOfAMarkedContainerHoldsTheStartLock: a marked container that may have run keeps its stop period under
// the start lock, so that no other instance starts meanwhile; no start makes a running task with a mark, so it
// is arranged by hand. A created task, what a killed start leaves, is killed at once (M381 D8).
func TestStopOfAMarkedContainerHoldsTheStartLock(t *testing.T) {
	t.Run("created task left by a killed start", func(t *testing.T) {
		assertStopHoldsUpNoStart(t, createdTask(t, "task-created"))
	})
	t.Run("running task with a mark, arranged", func(t *testing.T) {
		assertStopHoldsStartLock(t, markedRunningContainer(t))
	})
}

// assertStopHoldsUpNoStart stops web-a, whose process ignores SIGTERM, and fails unless it is killed without that
// signal and web-b starts right after.
func assertStopHoldsUpNoStart(t *testing.T, machine *fakeMachine) {
	t.Helper()
	task, _ := machine.taskOf("web-a")
	machine.store.mutex.Lock()
	task.ignores = map[syscall.Signal]bool{syscall.SIGTERM: true}
	machine.store.mutex.Unlock()
	began := time.Now()
	if stopError := machine.newRuntime().StopWithGracePeriod(context.Background(), "web-a", lockProbeGracePeriod); stopError != nil {
		t.Errorf("stop: %v", stopError)
	}
	if signals := machine.sentTo(task); !slices.Equal(signals, []syscall.Signal{syscall.SIGKILL}) {
		t.Errorf("signals %v, want only SIGKILL", signals)
	}
	if waited := time.Since(began); waited >= lockProbeGracePeriod {
		t.Errorf("the stop took %s, the whole stop period", waited)
	}
	mustStart(t, machine.newRuntime(), "web-b")
}

// markedRunningContainer is a running web-a to which a mark is written after its start.
func markedRunningContainer(t *testing.T) *fakeMachine {
	t.Helper()
	machine := newFakeMachine(t)
	mustStart(t, machine.newRuntime(), "web-a")
	mark, markError := newStartMark(networkTestSpec("web-a"))
	if markError != nil {
		t.Fatal(markError)
	}
	if writeError := machine.newRuntime().writeStartMark(mark); writeError != nil {
		t.Fatal(writeError)
	}
	return machine
}

// assertStopHoldsStartLock stops web-a, whose process ignores the stop signal, and fails unless web-b cannot
// start meanwhile and the stop took its whole stop period.
func assertStopHoldsStartLock(t *testing.T, machine *fakeMachine) {
	t.Helper()
	task, _ := machine.taskOf("web-a")
	machine.store.mutex.Lock()
	task.ignores = map[syscall.Signal]bool{syscall.SIGTERM: true}
	machine.store.mutex.Unlock()
	stopper := machine.newRuntime()
	began, ended := time.Now(), make(chan error, 1)
	go func() { ended <- stopper.StopWithGracePeriod(context.Background(), "web-a", lockProbeGracePeriod) }()
	for _, sent := machine.taskOf("web-a"); sent == 0; _, sent = machine.taskOf("web-a") {
		select {
		case stopError := <-ended:
			t.Fatalf("the stop ended without a signal: %v", stopError)
		case <-time.After(10 * time.Millisecond):
		}
	}
	startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-b"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" {
		t.Errorf("start of web-b during the stop: %v; want one that waits for the start lock", startError)
	}
	if stopError := <-ended; stopError != nil {
		t.Errorf("stop: %v", stopError)
	}
	if waited := time.Since(began); waited < lockProbeGracePeriod {
		t.Errorf("the stop took %s, want the stop period %s", waited, lockProbeGracePeriod)
	}
	mustStart(t, machine.newRuntime(), "web-b")
}
