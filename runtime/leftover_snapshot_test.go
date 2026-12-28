// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_snapshot_test.go: a snapshot that an interrupted or failed creation left is removed with the mark of
// its container, and never without it (M374 D4).
package runtime

import (
	"context"
	"errors"
	"testing"
)

// snapshotKeyOfWebA is the snapshot of web-a's container.
const snapshotKeyOfWebA = "web-web-a-snap"

// killedBeforeContainer is a machine on which the start of web-a was killed between snapshot and container.
func killedBeforeContainer(t *testing.T) *fakeMachine {
	t.Helper()
	machine := newFakeMachine(t)
	machine.InterruptBeforeContainer(networkTestSpec("web-a"))
	if !machine.Snapshot(snapshotKeyOfWebA) || !machine.marked("web-a") || machine.hasContainer("web-a") {
		t.Fatal("not the state of a kill between snapshot and container")
	}
	return machine
}

// nextAgent returns the runtime of the agent after, which has listed what it found.
func nextAgent(t *testing.T, machine *fakeMachine) *ContainerdRuntime {
	t.Helper()
	containerdRuntime := machine.newRuntime()
	if _, listError := containerdRuntime.List(context.Background()); listError != nil {
		t.Fatal(listError)
	}
	return containerdRuntime
}

// assertStartWaits fails unless the start waits and the snapshot and the mark are as said.
func assertStartWaits(t *testing.T, machine *fakeMachine, containerdRuntime *ContainerdRuntime) {
	t.Helper()
	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" || waiting.ProcessFailed {
		t.Fatalf("start: %v; want one that waits", startError)
	}
	if !machine.Snapshot(snapshotKeyOfWebA) || !machine.marked("web-a") {
		t.Fatalf("snapshot %v, mark %v", machine.Snapshot(snapshotKeyOfWebA), machine.marked("web-a"))
	}
}

// TestStartAfterAKillBeforeTheContainer: the snapshot goes before the new container is made.
func TestStartAfterAKillBeforeTheContainer(t *testing.T) {
	machine := killedBeforeContainer(t)
	containerdRuntime := nextAgent(t, machine)
	mustStart(t, containerdRuntime, "web-a")
	assertHolds(t, machine, "web-a", runningHoldings...)
	if !machine.Snapshot(snapshotKeyOfWebA) || machine.marked("web-a") {
		t.Error("the new container has no snapshot, or the mark is left")
	}
}

// TestStopRemovesTheMarkedSnapshot: a stop removes the snapshot alone, and with a container it was made for.
func TestStopRemovesTheMarkedSnapshot(t *testing.T) {
	for name, step := range map[string]string{"snapshot alone": "snapshot", "container and snapshot": "setup"} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.dies = step
			killedStart(t, machine, "web-a")
			if stopError := machine.newRuntime().Stop(context.Background(), "web-a"); stopError != nil {
				t.Fatal(stopError)
			}
			if machine.Snapshot(snapshotKeyOfWebA) || machine.marked("web-a") || machine.hasContainer("web-a") {
				t.Errorf("snapshot %v, mark %v, container %v", machine.Snapshot(snapshotKeyOfWebA), machine.marked("web-a"),
					machine.hasContainer("web-a"))
			}
		})
	}
}

// TestSnapshotWithoutProofIsKept: without a valid mark, while a container uses it, or when the mark names an
// init container, the snapshot stays.
func TestSnapshotWithoutProofIsKept(t *testing.T) {
	cases := map[string]func(t *testing.T, machine *fakeMachine){
		"no mark":      func(_ *testing.T, machine *fakeMachine) { _ = machine.ForgetMark("web-a") },
		"damaged mark": func(t *testing.T, machine *fakeMachine) { mustWrite(t, machine.markPath("web-a"), "{") },
		"another container uses it": func(_ *testing.T, machine *fakeMachine) {
			machine.store.add("other").snapshotKey = snapshotKeyOfWebA
		},
		"the containers cannot be listed": func(_ *testing.T, machine *fakeMachine) { machine.store.fail(failList, true) },
		"a container's record cannot be read": func(_ *testing.T, machine *fakeMachine) {
			machine.store.add("other").noInfo = true
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			machine := killedBeforeContainer(t)
			arrange(t, machine)
			containerdRuntime := machine.newRuntime()
			for range 2 {
				_ = containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
				_ = containerdRuntime.Stop(context.Background(), "web-a")
			}
			if !machine.Snapshot(snapshotKeyOfWebA) || machine.snapshotCalls != 0 {
				t.Errorf("the snapshot was removed or asked to be: %d", machine.snapshotCalls)
			}
		})
	}
	t.Run("an init container's", func(t *testing.T) {
		machine := killedBeforeContainer(t)
		if prepareError := machine.prepareSnapshot("cca-init-123-snap"); prepareError != nil {
			t.Fatal(prepareError)
		}
		mustStart(t, nextAgent(t, machine), "web-a")
		if !machine.Snapshot("cca-init-123-snap") {
			t.Error("an init container's snapshot was removed")
		}
	})
}

// TestFailedSnapshotRemovalWaits: a removal that fails, or leaves the snapshot, keeps the mark, and is tried
// again after the usual pause.
func TestFailedSnapshotRemovalWaits(t *testing.T) {
	for name, knob := range map[string]func(machine *fakeMachine, failing bool){
		"fails": func(machine *fakeMachine, failing bool) { machine.snapshotFails = failing },
		"stays": func(machine *fakeMachine, failing bool) { machine.snapshotStays = failing },
	} {
		t.Run(name, func(t *testing.T) {
			machine := killedBeforeContainer(t)
			machine.change(func() { knob(machine, true) })
			containerdRuntime := nextAgent(t, machine)
			assertStartWaits(t, machine, containerdRuntime)
			calls := machine.snapshotCalls
			assertStartWaits(t, machine, containerdRuntime)
			if machine.snapshotCalls != calls {
				t.Errorf("asked %d times within one pause", machine.snapshotCalls)
			}
			machine.change(func() { knob(machine, false) })
			machine.advance(networkRetryMaxDelay)
			mustStart(t, containerdRuntime, "web-a")
		})
	}
	t.Run("does not answer", func(t *testing.T) {
		machine := killedBeforeContainer(t)
		containerdRuntime := nextAgent(t, machine)
		containerdRuntime.callTimeout = shortStopWait
		machine.stuck = "snapshot-remove"
		assertStartWaits(t, machine, containerdRuntime)
	})
}

// TestFailedCreationLeavesNoSnapshot: a creation that fails after its snapshot leaves none; one that found the
// snapshot there did not make it and leaves it.
func TestFailedCreationLeavesNoSnapshot(t *testing.T) {
	machine := newFakeMachine(t)
	machine.refuses["record"] = true
	containerdRuntime := machine.newRuntime()
	if startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a")); startError == nil {
		t.Fatal("the creation did not fail")
	}
	if machine.Snapshot(snapshotKeyOfWebA) || machine.marked("web-a") {
		t.Errorf("snapshot %v, mark %v", machine.Snapshot(snapshotKeyOfWebA), machine.marked("web-a"))
	}
	machine.refuses["record"] = false
	if prepareError := machine.prepareSnapshot(snapshotKeyOfWebA); prepareError != nil {
		t.Fatal(prepareError)
	}
	calls := machine.snapshotCalls
	_ = containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	if !machine.Snapshot(snapshotKeyOfWebA) || machine.snapshotCalls != calls {
		t.Errorf("a snapshot of no mark was removed: %d removals", machine.snapshotCalls-calls)
	}
}
