// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_stop_test.go: a stop never meets a start under way, a created task is ended only on its mark's proof,
// and every call of a start's cleanup is limited (M374).
package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// shortStopWait is the wait for a start in the tests that expect it to run out.
const shortStopWait = 200 * time.Millisecond

// startHeld is a start that stays at a step until it is released.
type startHeld struct {
	release chan struct{} // release lets the start go on.
	ended   chan error    // ended receives the start's result.
}

// holdAt starts the instance on the runtime and returns once it is at the step.
func holdAt(t *testing.T, machine *fakeMachine, containerdRuntime *ContainerdRuntime, ctx context.Context,
	instanceID string, step string) startHeld {
	t.Helper()
	held := startHeld{release: make(chan struct{}), ended: make(chan error, 1)}
	reached := make(chan struct{})
	waiting := true
	machine.onStep = func(current string) {
		if current == step && waiting {
			waiting = false
			close(reached)
			<-held.release
		}
	}
	go func() { held.ended <- containerdRuntime.Start(ctx, networkTestSpec(instanceID)) }()
	<-reached
	return held
}

// finish releases the start and returns its result.
func (held startHeld) finish() error {
	close(held.release)
	return <-held.ended
}

// taskOf returns the task of the instance's container and the signals it got, nil without one.
func (machine *fakeMachine) taskOf(instanceID string) (*fakeTask, int) {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	container := machine.store.containers[webName(instanceID)]
	if container == nil || container.task == nil {
		return nil, 0
	}
	return container.task, len(container.task.signals)
}

// hasContainer reports whether containerd has the instance's container.
func (machine *fakeMachine) hasContainer(instanceID string) bool {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	return machine.store.containers[webName(instanceID)] != nil
}

// TestStopDoesNotRemoveAStartUnderWay: at every step a stop of the instance, of this process or another one,
// removes nothing and does not report success; after the start it stops the instance.
func TestStopDoesNotRemoveAStartUnderWay(t *testing.T) {
	for _, step := range []string{"setup", "task", "task-created", "task-start-asked", "task-start"} {
		for _, process := range []string{"same process", "another process"} {
			t.Run(step+"/"+process, func(t *testing.T) {
				machine := newFakeMachine(t)
				starter := machine.newRuntime()
				stopper := starter
				if process == "another process" {
					stopper = machine.newRuntime()
				}
				stopper.stopStartWait = shortStopWait
				held := holdAt(t, machine, starter, context.Background(), "web-a", step)
				task, signals := machine.taskOf("web-a")
				stopError := stopper.StopWithGracePeriod(context.Background(), "web-a", time.Second)
				if stopError == nil || !StopNotAttempted(stopError) {
					t.Errorf("stop: %v; want one that was not attempted", stopError)
				}
				if after, sent := machine.taskOf("web-a"); !machine.hasContainer("web-a") || after != task || sent != signals {
					t.Errorf("the stop reached the start under way")
				}
				if startError := held.finish(); startError != nil {
					t.Fatalf("start: %v", startError)
				}
				if stopError := stopper.Stop(context.Background(), "web-a"); stopError != nil || machine.hasContainer("web-a") {
					t.Errorf("stop after the start: %v", stopError)
				}
			})
		}
	}
}

// TestFinalStopStopsALateSettledStart: the agent is stopped while the workload is being started; the final stop
// waits for the start and then stops the instance.
func TestFinalStopStopsALateSettledStart(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.stopStartWait = 5 * time.Second
	ctx, stopAgent := context.WithCancel(context.Background())
	defer stopAgent()
	held := holdAt(t, machine, containerdRuntime, ctx, "web-a", "task-start-asked")
	stopAgent()
	stopped := make(chan error, 1)
	go func() { stopped <- containerdRuntime.Stop(context.Background(), "web-a") }()
	select {
	case stopError := <-stopped:
		t.Fatalf("the stop did not wait for the start: %v", stopError)
	case <-time.After(shortStopWait):
	}
	if startError := held.finish(); startError != nil {
		t.Fatalf("start: %v", startError)
	}
	if stopError := <-stopped; stopError != nil || machine.hasContainer("web-a") {
		t.Errorf("stop: %v, container left %v", stopError, machine.hasContainer("web-a"))
	}
}

// TestStopDoesNotWaitForOtherStarts: a running instance is stopped while another one's start is under way.
func TestStopDoesNotWaitForOtherStarts(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	held := holdAt(t, machine, containerdRuntime, context.Background(), "web-b", "task")
	began := time.Now()
	if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError != nil || time.Since(began) > time.Second {
		t.Errorf("stop: %v after %s", stopError, time.Since(began))
	}
	if startError := held.finish(); startError != nil {
		t.Fatal(startError)
	}
}

// createdTask is a machine on which the start of web-a was killed with a task that containerd knows, at the
// step: before the mark's withdrawal at "task-created", after it at "task-start-asked".
func createdTask(t *testing.T, step string) *fakeMachine {
	t.Helper()
	machine := newFakeMachine(t)
	machine.dies = step
	killedStart(t, machine, "web-a")
	machine.dies = ""
	machine.advance(settled)
	if task, _ := machine.taskOf("web-a"); task == nil || task.currentStatus() != containerd.Created {
		t.Fatal("no created task is left")
	}
	return machine
}

// assertTaskKept fails unless a start of the next agent waits and leaves the task as it is.
func assertTaskKept(t *testing.T, machine *fakeMachine, containerdRuntime *ContainerdRuntime, reason string) {
	t.Helper()
	task, signals := machine.taskOf("web-a")
	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" || !strings.Contains(waiting.Reason, reason) {
		t.Errorf("start: %v; want one that waits with %q", startError, reason)
	}
	if after, sent := machine.taskOf("web-a"); after != task || sent != signals {
		t.Error("the task was ended")
	}
}

// TestCreatedTaskWithoutProofIsKept: a start ends no task that has not ended without the mark of its own start.
func TestCreatedTaskWithoutProofIsKept(t *testing.T) {
	cases := map[string]func(t *testing.T, machine *fakeMachine){
		"created without a mark": func(*testing.T, *fakeMachine) {},
		"paused without a mark": func(_ *testing.T, machine *fakeMachine) {
			task, _ := machine.taskOf("web-a")
			machine.store.mutex.Lock()
			task.status = containerd.Paused
			machine.store.mutex.Unlock()
		},
	}
	for name, arrange := range cases {
		for _, listed := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "/listed", false: "/not listed"}[listed], func(t *testing.T) {
				machine := createdTask(t, "task-start-asked")
				arrange(t, machine)
				next := machine.newRuntime()
				if _, listError := next.List(context.Background()); listed && listError != nil {
					t.Fatal(listError)
				}
				if !listed {
					next = machine.newRuntime()
				}
				assertTaskKept(t, machine, next, "no mark")
			})
		}
	}
	t.Run("mark of another attempt", func(t *testing.T) {
		machine := createdTask(t, "task-created")
		mark, _, _ := machine.newRuntime().readStartMark("web-a")
		mark.Attempt = strings.Repeat("0", 32)
		if writeError := machine.newRuntime().writeStartMark(mark); writeError != nil {
			t.Fatal(writeError)
		}
		next := machine.newRuntime()
		_, _ = next.List(context.Background())
		assertTaskKept(t, machine, next, "another start")
	})
}

// TestCreatedTaskWithItsMarkHeals: with the mark of its own start the created task is removed, under the start
// lock: not while another start holds it.
func TestCreatedTaskWithItsMarkHeals(t *testing.T) {
	machine := createdTask(t, "task-created")
	next := machine.newRuntime()
	_, _ = next.List(context.Background())
	old, _ := machine.taskOf("web-a")
	held := holdAt(t, machine, machine.newRuntime(), context.Background(), "web-b", "task")
	assertTaskKept(t, machine, next, "under way")
	if stopError := next.Stop(context.Background(), "web-a"); stopError == nil {
		t.Error("a marked task was stopped without the start lock")
	}
	if after, sent := machine.taskOf("web-a"); after != old || sent != 0 {
		t.Error("the task was ended")
	}
	if startError := held.finish(); startError != nil {
		t.Fatal(startError)
	}
	mustStart(t, next, "web-a")
	if task, _ := machine.taskOf("web-a"); task == old || task == nil || task.currentStatus() != containerd.Running {
		t.Error("the instance does not run in a new container")
	}
	if machine.marked("web-a") {
		t.Error("the mark is left")
	}
}

// TestRequestedStopEndsACreatedTask: a stop that is asked for works on such a container as on a running one, and
// a task that has exited is removed by the next start as ever.
func TestRequestedStopEndsACreatedTask(t *testing.T) {
	for _, step := range []string{"task-created", "task-start-asked"} {
		t.Run(step, func(t *testing.T) {
			machine := createdTask(t, step)
			if stopError := machine.newRuntime().Stop(context.Background(), "web-a"); stopError != nil {
				t.Fatal(stopError)
			}
			if machine.hasContainer("web-a") || machine.marked("web-a") {
				t.Error("something is left")
			}
		})
	}
	t.Run("exited", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustStart(t, machine.newRuntime(), "web-a")
		machine.exit("web-a")
		next := machine.newRuntime()
		_, _ = next.List(context.Background())
		mustStart(t, next, "web-a")
	})
}

// TestDeleteAfterAFailedStartIsLimited: a task that containerd does not delete holds a failed start no longer
// than a call may take.
func TestDeleteAfterAFailedStartIsLimited(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.callTimeout = shortStopWait
	machine.refuses["task-start"], machine.stuck = true, "task-delete"
	began := time.Now()
	if startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a")); startError == nil {
		t.Fatal("the start did not fail")
	}
	if waited := time.Since(began); waited > 3*time.Second {
		t.Errorf("the start waited %s", waited)
	}
}
