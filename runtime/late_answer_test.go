// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// late_answer_test.go: a task look-up that is not answered says nothing: not that the process ended, and not that
// there is a task (M374 R2).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"testing"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"
)

// lateStore is containerd that does not answer one of the task look-ups.
type lateStore struct {
	containerdContainerStore
	late    int // late is the number of the look-up that is not answered, 0 for none.
	lookups int // lookups counts them.
}

// Containers lists the containers with their task look-ups counted.
func (store *lateStore) Containers(ctx context.Context, filters ...string) ([]containerd.Container, error) {
	found, listError := store.containerdContainerStore.Containers(ctx, filters...)
	for index := range found {
		found[index] = lateContainer{Container: found[index], store: store}
	}
	return found, listError
}

// lateContainer is a container of a lateStore.
type lateContainer struct {
	containerd.Container
	store *lateStore
}

// Task answers, except for the one look-up that is late.
func (container lateContainer) Task(ctx context.Context, attach cio.Attach) (containerd.Task, error) {
	container.store.lookups++
	if container.store.lookups == container.store.late {
		return nil, context.DeadlineExceeded
	}
	return container.Container.Task(ctx, attach)
}

// makeLate has the runtime's look-up with that number go unanswered.
func makeLate(containerdRuntime *ContainerdRuntime, late int) *lateStore {
	store := &lateStore{containerdContainerStore: containerdRuntime.containerStore, late: late}
	containerdRuntime.containerStore = store
	return store
}

// lateStart starts web-a next to the created, unmarked task with one look-up late, and returns how many there were.
func lateStart(t *testing.T, listed bool, late int) int {
	t.Helper()
	machine := createdTask(t, "task-start-asked")
	containerdRuntime := machine.newRuntime()
	if listed {
		if _, listError := containerdRuntime.List(context.Background()); listError != nil {
			t.Fatal(listError)
		}
	}
	store := makeLate(containerdRuntime, late)
	task, signals := machine.taskOf("web-a")
	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" {
		t.Errorf("start: %v; want one that waits", startError)
	}
	if after, sent := machine.taskOf("web-a"); after != task || sent != signals {
		t.Error("the task was ended")
	}
	return store.lookups
}

// TestLateTaskAnswerKeepsAStartWaiting: every look-up of a start unanswered once, one case for each.
func TestLateTaskAnswerKeepsAStartWaiting(t *testing.T) {
	for _, listed := range []bool{true, false} {
		lookups := lateStart(t, listed, 0)
		if lookups == 0 {
			t.Fatal("a start looks up no task")
		}
		for late := 1; late <= lookups; late++ {
			t.Run(fmt.Sprintf("listed=%v/look-up %d", listed, late), func(t *testing.T) { lateStart(t, listed, late) })
		}
	}
}

// TestLateTaskAnswerKeepsAStopFromDeleting: a container without a task whose leftover has no proof is not
// removed, whichever look-up of the stop is unanswered.
func TestLateTaskAnswerKeepsAStopFromDeleting(t *testing.T) {
	for late := 1; late <= 6; late++ {
		t.Run(fmt.Sprintf("look-up %d", late), func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.KeepContainer(true)
			machine.Interrupt(networkTestSpec("web-a"))
			if !machine.hasContainer("web-a") {
				t.Fatal("no container without a task is left")
			}
			if forgetError := machine.ForgetMark("web-a"); forgetError != nil {
				t.Fatal(forgetError)
			}
			machine.advance(settled)
			containerdRuntime := machine.newRuntime()
			makeLate(containerdRuntime, late)
			if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError == nil {
				t.Error("the stop reports success")
			}
			if !machine.hasContainer("web-a") {
				t.Error("the container was removed")
			}
		})
	}
}

// TestLateTaskAnswerDoesNotGoAroundContainerd: with a mark, a created task that containerd has is removed
// through containerd or not at all, whichever look-up is unanswered.
func TestLateTaskAnswerDoesNotGoAroundContainerd(t *testing.T) {
	for late := 1; late <= 6; late++ {
		t.Run(fmt.Sprintf("look-up %d", late), func(t *testing.T) {
			machine := createdTask(t, "task-created")
			containerdRuntime := machine.newRuntime()
			makeLate(containerdRuntime, late)
			task, signals := machine.taskOf("web-a")
			startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
			if machine.removalCount() != 0 {
				t.Error("runc was asked to delete what containerd has")
			}
			if after, sent := machine.taskOf("web-a"); startError != nil && (after != task || sent != signals) {
				t.Errorf("the start failed and the task was ended: %v", startError)
			}
		})
	}
}
