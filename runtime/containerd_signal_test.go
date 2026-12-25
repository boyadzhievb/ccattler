// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestContainerdInvalidStopSignalBecomesSIGTERM: a signal outside 1 to 64 is replaced by SIGTERM with the
// whole grace period; a realtime signal is used.
func TestContainerdInvalidStopSignalBecomesSIGTERM(t *testing.T) {
	for imageSignal, want := range map[string]syscall.Signal{"0": syscall.SIGTERM, "999": syscall.SIGTERM,
		"-1": syscall.SIGTERM, "65": syscall.SIGTERM, "64": 64, "37": 37} {
		t.Run(imageSignal, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add("aaa")
			container.stopSignal = imageSignal
			task := container.task
			task.ignores = map[syscall.Signal]bool{want: true}
			started := time.Now()
			if stopError := subject.StopWithGracePeriod(patientContext(t), "aaa", 50*time.Millisecond); stopError != nil {
				t.Fatalf("stop: %v", stopError)
			}
			if !slices.Equal(task.signals, []syscall.Signal{want, syscall.SIGKILL}) || time.Since(started) < 50*time.Millisecond {
				t.Errorf("signals %v after %s, want %d, the grace period, then SIGKILL", task.signals, time.Since(started), want)
			}
		})
	}
}

// TestContainerdFailedGracefulStopIsFollowedByTheKill: whatever makes the graceful attempt fail, SIGKILL
// follows in the same attempt and its outcome decides; when it fails too, both causes are named.
func TestContainerdFailedGracefulStopIsFollowedByTheKill(t *testing.T) {
	tests := []struct {
		name    string                           // name of the case.
		arrange func(*fakeContainerd, *fakeTask) // arrange breaks the graceful attempt.
		errors  []string                         // errors are the causes named when the stop fails.
	}{
		{name: "the signal is refused", arrange: func(_ *fakeContainerd, task *fakeTask) {
			task.refuses = map[syscall.Signal]bool{syscall.SIGTERM: true}
		}},
		{name: "the signal is never delivered", arrange: func(_ *fakeContainerd, task *fakeTask) {
			task.hangsOn = map[syscall.Signal]bool{syscall.SIGTERM: true}
		}},
		{name: "the first wait is refused", arrange: func(_ *fakeContainerd, task *fakeTask) { task.failingWaits = 1 }},
		{name: "the kill fails too", errors: []string{"signal 15", "signal 9"}, arrange: func(_ *fakeContainerd, task *fakeTask) {
			task.refuses = map[syscall.Signal]bool{syscall.SIGTERM: true, syscall.SIGKILL: true}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			task := fake.add("aaa").task
			test.arrange(fake, task)
			ctx := patientContext(t)
			started := time.Now()
			stopError := subject.StopWithGracePeriod(ctx, "aaa", 10*time.Second)
			assertGaveUp(t, ctx, started, time.Second)
			if test.errors == nil {
				if stopError != nil || len(fake.containers) != 0 || !slices.Contains(task.signals, syscall.SIGKILL) {
					t.Fatalf("stop: %v, signals %v", stopError, task.signals)
				}
				return
			}
			for _, cause := range test.errors {
				if stopError == nil || !strings.Contains(stopError.Error(), cause) {
					t.Errorf("stop error %v, want one naming %q", stopError, cause)
				}
			}
		})
	}
}
