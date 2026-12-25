// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

// hangTestPatience is how long a test waits for a call that must give up by itself.
const hangTestPatience = 3 * time.Second

// patientContext is a context that ends only when the code under test failed to give up.
func patientContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hangTestPatience)
	t.Cleanup(cancel)
	return ctx
}

// assertGaveUp fails when the call ended only because the test's patience did.
func assertGaveUp(t *testing.T, ctx context.Context, started time.Time, within time.Duration) {
	t.Helper()
	if ctx.Err() != nil || time.Since(started) > within {
		t.Fatalf("the call took %s, want at most %s", time.Since(started), within)
	}
}

// TestContainerdHangingCallsEndAStop: whichever call never returns, a stop gives up, reports a failure that is
// not "not found", and keeps the instance.
func TestContainerdHangingCallsEndAStop(t *testing.T) {
	for _, step := range []string{failList, failTaskLookup, failStatus, failWait, failKill, failTaskDelete, failContainerDelete} {
		t.Run(step, func(t *testing.T) {
			fake, containerdRuntime := newFakeContainerd()
			fake.add("aaa")
			containerdRuntime.trackedContainers["aaa"] = "cca-aaa"
			fake.hang(step, true)
			if step == failStatus {
				ctx := patientContext(t)
				started := time.Now()
				_, statusError := containerdRuntime.Status(ctx, "aaa")
				assertGaveUp(t, ctx, started, time.Second)
				if statusError == nil || errors.Is(statusError, ErrNotFound) {
					t.Fatalf("status: %v, want an unanswered question", statusError)
				}
				return
			}
			ctx := patientContext(t)
			started := time.Now()
			stopError := containerdRuntime.StopWithGracePeriod(ctx, "aaa", 50*time.Millisecond)
			assertGaveUp(t, ctx, started, time.Second)
			if stopError == nil || errors.Is(stopError, ErrNotFound) {
				t.Fatalf("stop: %v, want a failure", stopError)
			}
			if containerdRuntime.trackedContainers["aaa"] == "" {
				t.Fatal("the instance is no longer tracked")
			}
		})
	}
}

// TestContainerdListIsNotHeldUpByStuckContainers: stuck containers cost one limit together and are listed as
// unknown; the others are reported as they are.
func TestContainerdListIsNotHeldUpByStuckContainers(t *testing.T) {
	fake, containerdRuntime := newFakeContainerd()
	for index := range 8 {
		fake.add(fmt.Sprintf("stuck%d", index)).frozen = true
	}
	fake.add("works")
	ctx := patientContext(t)
	started := time.Now()
	statuses, listError := containerdRuntime.List(ctx)
	assertGaveUp(t, ctx, started, 3*containerdRuntime.callTimeout)
	if listError != nil || len(statuses) != 9 {
		t.Fatalf("list: %d containers, %v", len(statuses), listError)
	}
	for _, status := range statuses {
		if stuck := status.ID != "works"; status.StateUnknown != stuck || status.Running == stuck {
			t.Fatalf("status of %s: %+v", status.ID, status)
		}
	}
}

// TestContainerdMountReportWithStuckContainers: a container whose task cannot be read is reported with its
// paths as live; only an unreadable list fails the report.
func TestContainerdMountReportWithStuckContainers(t *testing.T) {
	fake, containerdRuntime := newFakeContainerd()
	for index := range 8 {
		fake.add(fmt.Sprintf("stuck%d", index), "/volumes/stuck").frozen = true
	}
	fake.add("works", "/volumes/works")
	ctx := patientContext(t)
	started := time.Now()
	reports, readError := containerdRuntime.ContainerMounts(ctx)
	assertGaveUp(t, ctx, started, 3*containerdRuntime.callTimeout)
	if readError != nil || len(reports) != 9 {
		t.Fatalf("report: %d containers, %v", len(reports), readError)
	}
	for _, report := range reports {
		if report.ProcessGone || len(report.HostPaths) != 1 {
			t.Fatalf("report of %s: %+v", report.ContainerName, report)
		}
	}
	fake.hang(failList, true)
	ctx = patientContext(t)
	started = time.Now()
	if _, listError := containerdRuntime.ContainerMounts(ctx); listError == nil {
		t.Fatal("a list that never returns gave a report")
	}
	assertGaveUp(t, ctx, started, time.Second)
}

// TestContainerdMarksASpentGracePeriod: only a failure after the whole grace period is marked, so that only
// then a retry kills at once.
func TestContainerdMarksASpentGracePeriod(t *testing.T) {
	tests := []struct {
		name  string // name is the case.
		step  string // step hangs.
		spent bool   // spent is whether the grace period counts as given.
	}{
		{name: "the task lookup never returns", step: failTaskLookup},
		{name: "the stop signal is not delivered", step: failKill},
		{name: "the deletion fails after the grace period", step: failTaskDelete, spent: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake, containerdRuntime := newFakeContainerd()
			container := fake.add("aaa")
			container.task.ignores = map[syscall.Signal]bool{syscall.SIGTERM: true}
			fake.hang(test.step, true)
			stopError := containerdRuntime.StopWithGracePeriod(patientContext(t), "aaa", 20*time.Millisecond)
			if stopError == nil || GracePeriodSpent(stopError) != test.spent {
				t.Fatalf("stop: %v, spent %v, want %v", stopError, GracePeriodSpent(stopError), test.spent)
			}
		})
	}
}
