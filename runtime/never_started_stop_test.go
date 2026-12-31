// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// never_started_stop_test.go: a stop kills a container that provably never started at once, and no other one
// (M381 D8).
package runtime

import (
	"context"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// neverStartedStopPeriod is the long stop period of the proven case; no test waits for its end.
	neverStartedStopPeriod = 600 * time.Second

	// neverStartedKillLimit is how long the kill of a proven container may take.
	neverStartedKillLimit = 5 * time.Second

	// unprovenStopPeriod is the stop period of the unproven cases, which is waited out.
	unprovenStopPeriod = 1500 * time.Millisecond
)

// ignoreWindowChange gives the container's image the stop signal SIGWINCH and has its process ignore it, as
// runc's waiting process does.
func (machine *fakeMachine) ignoreWindowChange(containerName string) *fakeTask {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	container := machine.store.containers[containerName]
	container.stopSignal = "SIGWINCH"
	container.task.ignores = map[syscall.Signal]bool{syscall.SIGWINCH: true}
	return container.task
}

// sentTo returns the signals the task got.
func (machine *fakeMachine) sentTo(task *fakeTask) []syscall.Signal {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	return slices.Clone(task.signals)
}

// TestNeverStartedContainerIsKilledAtOnce: spec instance-stop, "Proven".
func TestNeverStartedContainerIsKilledAtOnce(t *testing.T) {
	machine := createdTask(t, "task-created")
	task := machine.ignoreWindowChange(webName("web-a"))
	stopContext, cancelStop := context.WithTimeout(context.Background(), neverStartedKillLimit)
	defer cancelStop()
	if stopError := machine.newRuntime().StopWithGracePeriod(stopContext, "web-a", neverStartedStopPeriod); stopError != nil {
		t.Errorf("stop: %v", stopError)
	}
	if signals := machine.sentTo(task); !slices.Equal(signals, []syscall.Signal{syscall.SIGKILL}) {
		t.Errorf("signals %v, want only SIGKILL", signals)
	}
	if machine.hasContainer("web-a") || machine.marked("web-a") {
		t.Error("something is left")
	}
	mustStart(t, machine.newRuntime(), "web-b")
}

// TestUnprovenContainerKeepsItsStopPeriod: spec instance-stop, "Not proven": each gets its stop signal and its
// whole period, as before.
func TestUnprovenContainerKeepsItsStopPeriod(t *testing.T) {
	created := func(change unproven) func(t *testing.T) *fakeMachine {
		return func(t *testing.T) *fakeMachine {
			machine := createdTask(t, "task-created")
			change.arrange(t, machine)
			return machine
		}
	}
	cases := map[string]func(t *testing.T) *fakeMachine{
		"no mark":               func(t *testing.T) *fakeMachine { return createdTask(t, "task-start-asked") },
		"damaged mark":          created(unprovenCases()["damaged mark"]),
		"mark of another start": created(markContent(func(mark *startMark) { mark.Attempt = strings.Repeat("0", 32) })),
		"mark for another container": created(markContent(func(mark *startMark) {
			mark.ContainerName = "web-web-web-a"
		})),
		"a program that runs": markedRunningContainer,
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			machine := arrange(t)
			task := machine.ignoreWindowChange(webName("web-a"))
			began := time.Now()
			stopError := machine.newRuntime().StopWithGracePeriod(context.Background(), "web-a", unprovenStopPeriod)
			waited := time.Since(began)
			signals := machine.sentTo(task)
			if !slices.Equal(signals, []syscall.Signal{syscall.SIGWINCH, syscall.SIGKILL}) || waited < unprovenStopPeriod {
				t.Errorf("signals %v after %s (%v), want SIGWINCH, then SIGKILL after %s", signals, waited, stopError,
					unprovenStopPeriod)
			}
		})
	}
}

// InterruptWithCreatedTask starts the spec in an agent process that is killed once containerd has the task and
// before it is asked to start it.
func (machine *fakeMachine) InterruptWithCreatedTask(spec Spec) {
	machine.change(func() { machine.dies = "task-created" })
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer func() {
			if recovered := recover(); recovered != agentKilled {
				machine.t.Errorf("the start did not reach the step: %v", recovered)
			}
		}()
		_ = machine.newRuntime().Start(context.Background(), spec)
	}()
	<-ended
}

// IgnoreWindowChange has the container ignore its stop signal, SIGWINCH.
func (machine *fakeMachine) IgnoreWindowChange(containerName string) {
	machine.ignoreWindowChange(containerName)
}

// FailKill makes every signal to a task fail, or work again.
func (machine *fakeMachine) FailKill(failing bool) { machine.store.fail(failKill, failing) }
