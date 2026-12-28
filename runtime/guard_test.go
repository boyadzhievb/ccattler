// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// guard_test.go: the protections of a start and of a leftover's removal, each with what a user or the machine
// would see without it (M374 R5).
package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// interruptedWithoutContainer is a machine on which web-a's start left only its process, old enough to judge.
func interruptedWithoutContainer(t *testing.T) *fakeMachine {
	t.Helper()
	machine := newFakeMachine(t)
	machine.Interrupt(networkTestSpec("web-a"))
	machine.advance(settled)
	return machine
}

// assertStartWaitsAndRemovesNothing fails unless a start waits and nothing was removed.
func assertStartWaitsAndRemovesNothing(t *testing.T, machine *fakeMachine, containerdRuntime *ContainerdRuntime) {
	t.Helper()
	var waiting *StartError
	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" {
		t.Errorf("start: %v; want one that waits", startError)
	}
	if machine.removalCount() != 0 {
		t.Error("something was removed")
	}
}

// TestStopHoldsOffStartsUntilItHasReleased: while a stop releases the network, no start of the instance begins.
func TestStopHoldsOffStartsUntilItHasReleased(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	released := false
	machine.onStep = func(step string) {
		if step != "delete" || released {
			return
		}
		released = true
		other := machine.newRuntime()
		other.releaseTimeout = shortStopWait
		if unlock, lockError := other.lockForStart(context.Background(), "web-a"); lockError == nil {
			unlock()
			t.Error("a start could begin in the middle of the stop")
		}
	}
	if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError != nil || !released {
		t.Fatalf("stop: %v, released %v", stopError, released)
	}
}

// TestUnsettledStartKeepsItsLocks: another process cannot stop, and so not delete, what a start that did not
// settle still works on.
func TestUnsettledStartKeepsItsLocks(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.startSettleLimit = 100 * time.Millisecond
	containerdRuntime.callTimeout = time.Minute
	ctx, stopAgent := context.WithCancel(context.Background())
	defer stopAgent()
	machine.onStep = func(step string) {
		if step == "task-start-asked" {
			machine.change(func() { machine.stuck = "task-start" })
			stopAgent()
		}
	}
	_ = containerdRuntime.Start(ctx, networkTestSpec("web-a"))
	if !containerdRuntime.isUnsettled("web-a") {
		t.Fatal("the start settled")
	}
	other := machine.newRuntime()
	other.stopStartWait = shortStopWait
	stopError := other.Stop(context.Background(), "web-a")
	if stopError == nil || !StopNotAttempted(stopError) || !machine.hasContainer("web-a") {
		t.Errorf("stop: %v, container %v", stopError, machine.hasContainer("web-a"))
	}
}

// TestMarkReachesTheDiskBeforeTheWorkload: the mark is written durably, and its removal synced, before the
// workload's start is asked for.
func TestMarkReachesTheDiskBeforeTheWorkload(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	var order []string
	containerdRuntime.host.writeMark = func(path string, content []byte) error {
		order = append(order, "written durably "+filepath.Base(path))
		return writeFileDurably(path, content)
	}
	containerdRuntime.host.syncDirectory = func(path string) error {
		if path == machine.startDirectory() && !machine.marked("web-a") {
			order = append(order, "removal synced")
		}
		return syncPath(path)
	}
	machine.onStep = func(step string) {
		if step == "task-start-asked" {
			order = append(order, "workload start")
		}
	}
	mustStart(t, containerdRuntime, "web-a")
	want := []string{"written durably web-a.json", "removal synced", "workload start"}
	if !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

// TestUnreadableForeignContainerKeepsTheLeftover: a container that cannot be read may use the namespace.
func TestUnreadableForeignContainerKeepsTheLeftover(t *testing.T) {
	machine := interruptedWithoutContainer(t)
	foreign := machine.store.add("foreign")
	foreign.namespace, foreign.noSpec = "other", true
	assertStartWaitsAndRemovesNothing(t, machine, machine.newRuntime())
}

// TestForgottenContainerWithUnreadableStateIsReported: what cannot be read is not gone.
func TestForgottenContainerWithUnreadableStateIsReported(t *testing.T) {
	machine := interruptedWithoutContainer(t)
	machine.Unreadable(unreadableRecord, true)
	reports, reportError := machine.newRuntime().ContainerMounts(context.Background())
	if reportError != nil {
		t.Fatal(reportError)
	}
	if !slices.ContainsFunc(reports, func(report ContainerMounts) bool {
		return report.ContainerName == webName("web-a") && report.Unreadable
	}) {
		t.Errorf("not reported as unreadable: %+v", reports)
	}
}

// TestUnreadableMarkedStateKeepsTheNetwork: a release does not go on while the marked state is unknown.
func TestUnreadableMarkedStateKeepsTheNetwork(t *testing.T) {
	machine := newFakeMachine(t)
	machine.dies = beforeContainer
	killedStart(t, machine, "web-a")
	machine.dies = ""
	held := machine.holds("web-a")
	machine.Unreadable(unreadableCgroup, true)
	if releaseError := machine.newRuntime().releaseNetwork(context.Background(), "web-a"); releaseError == nil {
		t.Error("released")
	}
	if after := machine.holds("web-a"); !slices.Equal(after, held) {
		t.Errorf("holds %v, held %v", after, held)
	}
}

// TestMountedVolumeKeepsTheContainerRecord: the record goes only after the mounts were verified.
func TestMountedVolumeKeepsTheContainerRecord(t *testing.T) {
	machine := newFakeMachine(t)
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/data": "/data"}
	machine.KeepContainer(true)
	machine.Interrupt(spec)
	machine.advance(settled)
	machine.Mount("/volumes/data", true)
	if stopError := machine.newRuntime().Stop(context.Background(), "web-a"); stopError == nil {
		t.Error("the stop reports success")
	}
	if !machine.hasContainer("web-a") {
		t.Error("the record is gone while the volume is mounted")
	}
}

// TestLeftoverIsRemovedUnderTheNetworkLock: while a start creates its namespace and container, nothing is judged.
func TestLeftoverIsRemovedUnderTheNetworkLock(t *testing.T) {
	machine := interruptedWithoutContainer(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.releaseTimeout = shortStopWait
	unlock, lockError := lockNetwork(context.Background(), containerdRuntime.host.lockDirectory, false)
	if lockError != nil {
		t.Fatal(lockError)
	}
	defer unlock()
	if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError == nil {
		t.Error("the stop reports success")
	}
	if machine.removalCount() != 0 {
		t.Error("removed without the network lock")
	}
}

// TestLeftCgroupKeepsTheMark: a removal that leaves the cgroup is not complete.
func TestLeftCgroupKeepsTheMark(t *testing.T) {
	machine := interruptedWithoutContainer(t)
	machine.change(func() { machine.cgroupStays = true })
	containerdRuntime := machine.newRuntime()
	var waiting *StartError
	if startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a")); !errors.As(startError, &waiting) {
		t.Errorf("start: %v; want one that waits", startError)
	}
	if !machine.marked("web-a") {
		t.Error("the mark is gone")
	}
}

// TestMarkedExitedContainerIsStillLooked: with a mark, an exited task alone does not say that nothing is left.
func TestMarkedExitedContainerIsStillLooked(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	machine.exit("web-a")
	mark, markError := newStartMark(networkTestSpec("web-a"))
	if markError == nil {
		markError = containerdRuntime.writeStartMark(mark)
	}
	if markError != nil {
		t.Fatal(markError)
	}
	reports, reportError := containerdRuntime.ContainerMounts(context.Background())
	if reportError != nil || len(reports) != 1 || reports[0].ProcessGone {
		t.Errorf("reports %+v, error %v; want the process not gone while runc has its state", reports, reportError)
	}
}

// TestDamagedMarkWithALivingProcessIsListed: the instance is not absent while something lives in its namespace.
func TestDamagedMarkWithALivingProcessIsListed(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustWrite(t, machine.markPath("web-a"), "{")
	machine.change(func() { machine.processes[containerdRuntime.namespacePath("web-a")] = true })
	statuses, listError := containerdRuntime.List(context.Background())
	if listError != nil || !slices.ContainsFunc(statuses, func(status Status) bool { return status.ID == "web-a" }) {
		t.Errorf("listed %+v, error %v", statuses, listError)
	}
}

// TestRemoveUnstartedReportsAKeptContainer: the answer the agent's volume check relies on: an error while the
// container is kept, and success only when it is gone.
func TestRemoveUnstartedReportsAKeptContainer(t *testing.T) {
	cases := map[string]struct {
		machine func(t *testing.T) *fakeMachine // machine has web-a's container in the state of the case.
		removed bool                            // removed says that the mark proves that it never started.
	}{
		"created without a mark": {machine: func(t *testing.T) *fakeMachine { return createdTask(t, "task-start-asked") }},
		"created with a mark": {removed: true,
			machine: func(t *testing.T) *fakeMachine { return createdTask(t, "task-created") }},
		"paused": {machine: func(t *testing.T) *fakeMachine {
			machine := newFakeMachine(t)
			mustStart(t, machine.newRuntime(), "web-a")
			task, _ := machine.taskOf("web-a")
			machine.change(func() { task.status = containerd.Paused })
			return machine
		}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			machine := testCase.machine(t)
			task, signals := machine.taskOf("web-a")
			removeError := machine.newRuntime().RemoveUnstarted(context.Background(), "web-a", "web")
			if (removeError == nil) != testCase.removed || machine.hasContainer("web-a") == testCase.removed {
				t.Errorf("answer %v, container still there %v", removeError, machine.hasContainer("web-a"))
			}
			if after, sent := machine.taskOf("web-a"); !testCase.removed && (after != task || sent != signals) {
				t.Error("the kept container was touched")
			}
		})
	}
}
