// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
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

// TestContainerdUnknownTaskStatusIsNotAnExit: a task whose status containerd cannot tell is listed as unknown,
// and a start over it neither stops nor removes it (M358).
func TestContainerdUnknownTaskStatusIsNotAnExit(t *testing.T) {
	fake, subject := newFakeContainerd()
	container := fake.add(stopTestInstance, contractHostPath)
	container.task.status = containerd.Unknown
	subject.trackedContainers[stopTestInstance] = container.name
	status, statusError := subject.Status(context.Background(), stopTestInstance)
	if statusError != nil || !status.StateUnknown {
		t.Errorf("status %+v, error %v; want state unknown", status, statusError)
	}
	startError := subject.Start(context.Background(), testSpec(stopTestInstance))
	var marked *StartError
	if !errors.As(startError, &marked) || marked.PreviousContainer != PreviousContainerNotLookedUp {
		t.Errorf("start error %v, want the previous container not looked up", startError)
	}
	if len(fake.containers) != 1 || container.task.status != containerd.Unknown {
		t.Errorf("the container was acted on: %d containers, status %q", len(fake.containers), container.task.status)
	}
}

// TestContainerdUnansweredTaskIsNotAnExit: a task or task status that containerd 2.3 or newer answers with
// DeadlineExceeded is unknown, never exited (M358).
func TestContainerdUnansweredTaskIsNotAnExit(t *testing.T) {
	for _, step := range []string{failTaskLookup, failStatus} {
		fake, subject := newFakeContainerd()
		container := fake.add(stopTestInstance, contractHostPath)
		subject.trackedContainers[stopTestInstance] = container.name
		subject.callTimeout = 50 * time.Millisecond
		if step == failStatus {
			fake.hang(failStatus, true)
		} else {
			fake.fail(step, true)
		}
		status, statusError := subject.Status(context.Background(), stopTestInstance)
		listed, listError := subject.List(context.Background())
		if statusError == nil || listError != nil || len(listed) != 1 || !listed[0].StateUnknown {
			t.Errorf("%s: status %+v (%v), list %+v (%v)", step, status, statusError, listed, listError)
		}
		mounts, mountError := subject.ContainerMounts(context.Background())
		if mountError != nil || len(mounts) != 1 || mounts[0].ProcessGone {
			t.Errorf("%s: mounts %+v (%v)", step, mounts, mountError)
		}
	}
}
