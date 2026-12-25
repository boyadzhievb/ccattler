// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// stopTestInstance is the instance of the containerd stop tests.
const stopTestInstance = "db-0"

// TestContainerdStopConfirmsRemoval: spec instance-stop, "The container ends", "The runtime refuses or does
// not answer" and "The process survives the kill".
func TestContainerdStopConfirmsRemoval(t *testing.T) {
	for _, testCase := range []struct {
		name      string                                               // name of the case
		arrange   func(fake *fakeContainerd, container *fakeContainer) // arrange breaks something
		wantError string                                               // wantError is the step the error names, "" for success
	}{
		{name: "ends"},
		{name: "already_gone", arrange: func(fake *fakeContainerd, container *fakeContainer) { delete(fake.containers, container.name) }},
		{name: "lookup_error", wantError: "lookup containers",
			arrange: func(fake *fakeContainerd, _ *fakeContainer) { fake.fail(failList, true) }},
		{name: "task_lookup_error", wantError: "lookup task",
			arrange: func(fake *fakeContainerd, _ *fakeContainer) { fake.fail(failTaskLookup, true) }},
		{name: "kill_error", wantError: "kill task",
			arrange: func(fake *fakeContainerd, _ *fakeContainer) { fake.fail(failKill, true) }},
		{name: "task_delete_error", wantError: "delete task",
			arrange: func(fake *fakeContainerd, _ *fakeContainer) { fake.fail(failTaskDelete, true) }},
		{name: "container_delete_error", wantError: "delete container",
			arrange: func(fake *fakeContainerd, _ *fakeContainer) { fake.fail(failContainerDelete, true) }},
		{name: "container_still_listed", wantError: "still exists",
			arrange: func(_ *fakeContainerd, container *fakeContainer) { container.lingers = true }},
		{name: "process_survives", wantError: "did not end",
			arrange: func(_ *fakeContainerd, container *fakeContainer) {
				container.task.ignores = map[syscall.Signal]bool{syscall.SIGKILL: true}
			}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance, "/volumes/data")
			subject.trackedContainers[stopTestInstance] = container.name
			if testCase.arrange != nil {
				testCase.arrange(fake, container)
			}

			stopError := subject.Stop(context.Background(), stopTestInstance)
			if testCase.wantError != "" {
				if stopError == nil || !strings.Contains(stopError.Error(), testCase.wantError) {
					t.Fatalf("stop error %v, want one naming %q", stopError, testCase.wantError)
				}
				if subject.trackedContainers[stopTestInstance] == "" || fake.containers[container.name] == nil {
					t.Error("a failed stop must keep the container and its tracking")
				}
				return
			}
			if stopError != nil {
				t.Fatalf("stop: %v", stopError)
			}
			if secondError := subject.Stop(context.Background(), stopTestInstance); secondError != nil {
				t.Errorf("second stop: %v", secondError)
			}
			if _, statusError := subject.Status(context.Background(), stopTestInstance); !errors.Is(statusError, ErrNotFound) {
				t.Errorf("status after the stop: %v, want ErrNotFound", statusError)
			}
			if subject.trackedContainers[stopTestInstance] != "" {
				t.Error("the removed container is still tracked")
			}
		})
	}
}

// TestContainerdGracefulStopUsesImageSignal: spec instance-stop, the runtime's part: the image's signal,
// SIGTERM without one, SIGKILL after the grace period, and an immediate kill for a plain stop.
func TestContainerdGracefulStopUsesImageSignal(t *testing.T) {
	for _, testCase := range []struct {
		name        string           // name of the case
		imageSignal string           // imageSignal is the image's stop signal
		ignored     syscall.Signal   // ignored is a signal the process ignores
		gracePeriod time.Duration    // gracePeriod is given to the stop; zero means a plain Stop
		want        []syscall.Signal // want are the signals sent
	}{
		{name: "image_signal", imageSignal: "SIGINT", gracePeriod: time.Second, want: []syscall.Signal{syscall.SIGINT}},
		{name: "none_named", gracePeriod: time.Second, want: []syscall.Signal{syscall.SIGTERM}},
		{name: "invalid_name", imageSignal: "SIGNOPE", gracePeriod: time.Second, want: []syscall.Signal{syscall.SIGTERM}},
		{name: "ignored", imageSignal: "SIGINT", ignored: syscall.SIGINT, gracePeriod: 20 * time.Millisecond,
			want: []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}},
		{name: "plain_stop", imageSignal: "SIGINT", want: []syscall.Signal{syscall.SIGKILL}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance)
			container.stopSignal = testCase.imageSignal
			task := container.task
			task.ignores = map[syscall.Signal]bool{testCase.ignored: true}

			var stopError error
			if testCase.gracePeriod == 0 {
				stopError = subject.Stop(context.Background(), stopTestInstance)
			} else {
				stopError = subject.StopWithGracePeriod(context.Background(), stopTestInstance, testCase.gracePeriod)
			}
			if stopError != nil {
				t.Fatalf("stop: %v", stopError)
			}
			if !slices.Equal(task.signals, testCase.want) {
				t.Errorf("signals %v, want %v", task.signals, testCase.want)
			}
		})
	}
}

// TestContainerdStartNeverAddsAContainerBeforeRemovalIsConfirmed: an exited container that cannot be
// removed, or looked up, makes Start fail.
func TestContainerdStartNeverAddsAContainerBeforeRemovalIsConfirmed(t *testing.T) {
	for _, step := range []string{failList, failContainerDelete} {
		t.Run(step, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance)
			container.task.status = containerd.Stopped
			subject.trackedContainers[stopTestInstance] = container.name
			fake.fail(step, true)

			var startError *StartError
			if !errors.As(subject.Start(context.Background(), Spec{ID: stopTestInstance, Image: "img"}), &startError) {
				t.Fatal("start must fail while the previous container is not confirmed gone")
			}
		})
	}
}

// TestContainerdListKeepsContainerItCannotQuery: an unanswered task query never removes a container from
// the list, so it does not count as gone.
func TestContainerdListKeepsContainerItCannotQuery(t *testing.T) {
	fake, subject := newFakeContainerd()
	fake.add(stopTestInstance)
	fake.fail(failTaskLookup, true)

	statuses, listError := subject.List(context.Background())
	if listError != nil || len(statuses) != 1 || statuses[0].Error == "" {
		t.Fatalf("list %v, %v: want the container with its error", statuses, listError)
	}
	if _, statusError := subject.Status(context.Background(), stopTestInstance); statusError == nil || errors.Is(statusError, ErrNotFound) {
		t.Errorf("status error %v, want an error that is not ErrNotFound", statusError)
	}
}

// TestContainerdMountsCountsEveryLiveState: an ended process and a confirmed missing task use nothing; every
// other state does (M358 D1; a taskless container: coordinator decision, 2026-12-25).
func TestContainerdMountsCountsEveryLiveState(t *testing.T) {
	for _, testCase := range []struct {
		state    containerd.ProcessStatus // state of the task, "" for no task
		wantGone bool                     // wantGone is the report
	}{
		{state: containerd.Running}, {state: containerd.Paused}, {state: containerd.Pausing},
		{state: containerd.Created}, {state: containerd.Unknown}, {state: "", wantGone: true},
		{state: containerd.Stopped, wantGone: true},
	} {
		t.Run("state_"+string(testCase.state), func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance, "/volumes/data")
			if testCase.state == "" {
				container.task = nil
			} else {
				container.task.status = testCase.state
			}
			reports, reportError := subject.ContainerMounts(context.Background())
			if reportError != nil || len(reports) != 1 || reports[0].ProcessGone != testCase.wantGone ||
				!slices.Equal(reports[0].HostPaths, []string{"/volumes/data"}) {
				t.Errorf("reports %+v, %v: want one with process gone=%v", reports, reportError, testCase.wantGone)
			}
		})
	}
}

// TestContainerdStopLeavesOtherInstances: the label filter selects only the stopped instance's container.
func TestContainerdStopLeavesOtherInstances(t *testing.T) {
	fake, subject := newFakeContainerd()
	fake.add(stopTestInstance)
	other := fake.add("db-1")

	if stopError := subject.Stop(context.Background(), stopTestInstance); stopError != nil {
		t.Fatalf("stop: %v", stopError)
	}
	if len(fake.containers) != 1 || fake.containers[other.name] == nil || other.task == nil {
		t.Errorf("containers left %v, want only the other instance's, untouched", fake.containers)
	}
	if status, statusError := subject.Status(context.Background(), "db-1"); statusError != nil || !status.Running {
		t.Errorf("status of the other instance %+v, %v", status, statusError)
	}
}
