// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"testing"
)

// TestContainerdMarksAStartBlockedByThePreviousContainer: a start that cannot look up or remove the instance's
// previous container says so, so that the instance waits for it (M358).
func TestContainerdMarksAStartBlockedByThePreviousContainer(t *testing.T) {
	for step, want := range map[string]PreviousContainerProblem{
		failList: PreviousContainerNotLookedUp, failContainerDelete: PreviousContainerNotRemoved} {
		t.Run(step, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance, contractHostPath)
			container.task.status = "stopped"
			subject.trackedContainers[stopTestInstance] = container.name
			fake.fail(step, true)
			startError := subject.Start(context.Background(), testSpec(stopTestInstance))
			var marked *StartError
			if !errors.As(startError, &marked) || marked.PreviousContainer != want {
				t.Errorf("start error %v, want the previous container %s", startError, want)
			}
		})
	}
}

// TestContainerdStopLeavesACopiedLabelAlone: only the container Start would have made for the instance is its
// own; one that copies the instance label is neither stopped nor listed (M358).
func TestContainerdStopLeavesACopiedLabelAlone(t *testing.T) {
	fake, subject := newFakeContainerd()
	fake.add(stopTestInstance, contractHostPath)
	fake.Put("debug", map[string]string{containerLabelInstanceID: stopTestInstance}, contractHostPath)
	if stopError := subject.Stop(context.Background(), stopTestInstance); stopError != nil {
		t.Fatal(stopError)
	}
	statuses, listError := subject.List(context.Background())
	if listError != nil || len(statuses) != 0 || len(fake.containers) != 1 || fake.containers["debug"] == nil {
		t.Errorf("statuses %v (%v), containers %d; want only the foreign one left and unlisted", statuses, listError, len(fake.containers))
	}
}
