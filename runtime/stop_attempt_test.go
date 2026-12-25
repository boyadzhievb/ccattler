// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"syscall"
	"testing"
	"time"
)

// TestContainerdMarksAStopThatNeverReachedTheContainer: a failed container or task lookup is marked as no
// attempt; a failure of a signal, or after it, is not.
func TestContainerdMarksAStopThatNeverReachedTheContainer(t *testing.T) {
	tests := []struct {
		name         string // name of the case.
		step         string // step fails.
		hangs        bool   // hangs makes the step never return instead.
		notAttempted bool   // notAttempted is whether the failure carries the mark.
	}{
		{name: "the container lookup is refused", step: failList, notAttempted: true},
		{name: "the container lookup never returns", step: failList, hangs: true, notAttempted: true},
		{name: "the task lookup is refused", step: failTaskLookup, notAttempted: true},
		{name: "the task lookup never returns", step: failTaskLookup, hangs: true, notAttempted: true},
		{name: "the kill is refused", step: failKill},
		{name: "the kill never returns", step: failKill, hangs: true},
		{name: "the deletion fails", step: failTaskDelete},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			fake.add("aaa").task.ignores = map[syscall.Signal]bool{syscall.SIGTERM: true}
			if test.hangs {
				fake.hang(test.step, true)
			} else {
				fake.fail(test.step, true)
			}
			stopError := subject.StopWithGracePeriod(patientContext(t), "aaa", 20*time.Millisecond)
			if stopError == nil || StopNotAttempted(stopError) != test.notAttempted {
				t.Fatalf("stop: %v, not attempted %v, want %v", stopError, StopNotAttempted(stopError), test.notAttempted)
			}
		})
	}
}

// TestNerdctlMarksOnlyAStopItCouldNotRun: nerdctl's errors do not say whether a signal was sent, so only
// commands that never ran count as no attempt.
func TestNerdctlMarksOnlyAStopItCouldNotRun(t *testing.T) {
	for command, notAttempted := range map[string]bool{"/nonexistent/nerdctl": true, "false": false} {
		t.Run(command, func(t *testing.T) {
			containerRuntime := &ContainerRuntime{containerCommand: command, containerNames: map[string]string{},
				trackedContainers: map[string]bool{"aaa": true}}
			stopError := containerRuntime.StopWithGracePeriod(patientContext(t), "aaa", time.Second)
			if stopError == nil || StopNotAttempted(stopError) != notAttempted {
				t.Fatalf("stop: %v, not attempted %v, want %v", stopError, StopNotAttempted(stopError), notAttempted)
			}
		})
	}
}
