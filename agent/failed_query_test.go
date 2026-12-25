// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// failingStatus is the nerdctl runtime whose Status fails a number of times while List works.
type failingStatus struct {
	*runtime.ContainerRuntime
	failures int // failures is how many of the next calls fail.
}

// Status fails while failures remain.
func (failing *failingStatus) Status(ctx context.Context, instanceID string) (runtime.Status, error) {
	if failing.failures > 0 {
		failing.failures--
		return runtime.Status{}, errors.New("nerdctl inspect: timed out")
	}
	return failing.ContainerRuntime.Status(ctx, instanceID)
}

// TestFailedStatusStopsNothing: a running container whose instance reclaims its volume record is not stopped
// because a status query failed, and the record is reclaimed once the query answers (M358).
func TestFailedStatusStopsNothing(t *testing.T) {
	for _, failures := range []int{1, 3, 1000} {
		node, containerID := restartedOverContainer(t, exclusiveService, "db-aaaa")
		node.cluster.put(t, types.KeyObservedVolumeState(attachRepairVolumeName), string(types.VolumeDetaching))
		failing := &failingStatus{ContainerRuntime: node.runtime, failures: failures}
		node.agent.runtime = failing
		node.cycles(t)
		node.assertUntouched(t, []string{containerID}, exclusiveService+"-db-aaaa")
		if state := node.state("db-aaaa"); state != types.InstanceRunning {
			t.Errorf("failures=%d: the serving instance is %q, want running", failures, state)
		}
		failing.failures = 0
		node.cycles(t)
		if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeAttached) {
			t.Errorf("failures=%d: the volume is %q once the status answers, want attached", failures, state)
		}
	}
}

// exitedInBackOff returns a node whose plain instance's container has exited and waits out its back-off, with
// the reason shown for it.
func exitedInBackOff(t *testing.T) (*nerdctlNode, string, string) {
	t.Helper()
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	node.agent.crashLoopBaseDelay, node.agent.crashLoopMaxDelay = time.Hour, time.Hour
	containerID := node.fake.idOf("web-web-aaaa")
	node.fake.exit(t, containerID)
	node.cycles(t)
	return node, containerID, node.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
}

// readable makes a broken container readable again.
func (node *nerdctlNode) readable(t *testing.T, containerID string) {
	t.Helper()
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "c", containerID, "broken")))
}

// TestExitReasonReturnsAfterUnreadable: an exited container that could not be read for a while shows its exit
// reason again, counts no further exit and keeps its back-off (M358).
func TestExitReasonReturnsAfterUnreadable(t *testing.T) {
	node, containerID, before := exitedInBackOff(t)
	restarts := node.cluster.value(types.KeyObservedInstanceRestarts("web-aaaa"))
	node.fake.breakContainer(t, containerID)
	node.cycles(t)
	node.readable(t, containerID)
	node.cycles(t)
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if reason != before {
		t.Errorf("reason %q, want the one of the exit: %q", reason, before)
	}
	if node.runs("web-web-aaaa") != 1 || node.state("web-aaaa") != types.InstanceCrashLoopBackoff ||
		node.cluster.value(types.KeyObservedInstanceRestarts("web-aaaa")) != restarts {
		t.Errorf("the back-off did not go on: state %q, log %v", node.state("web-aaaa"), node.fake.log())
	}
}

// TestUnreadableReasonLeftAfterAgentRestart: without a back-off entry the normal path decides, and no
// "cannot be read" reason stays, whether the container then runs, has exited or is gone (M358).
func TestUnreadableReasonLeftAfterAgentRestart(t *testing.T) {
	for name, change := range map[string]func(node *nerdctlNode, containerID string){
		"runs":   func(*nerdctlNode, string) {},
		"exited": func(node *nerdctlNode, containerID string) { node.fake.exit(t, containerID) },
		"gone":   func(node *nerdctlNode, containerID string) { node.fake.remove(t, containerID) },
	} {
		t.Run(name, func(t *testing.T) {
			node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
			node.fake.breakContainer(t, containerID)
			node.cycles(t)
			node.readable(t, containerID)
			change(node, containerID)
			node.cycles(t)
			reason := node.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
			if reason != "running" || node.state("web-aaaa") != types.InstanceRunning {
				t.Errorf("state %q, reason %q; want running", node.state("web-aaaa"), reason)
			}
		})
	}
}

// TestForeignUnreadableContainerKeepsGracePeriods: an unreadable container of another namespace cannot be the
// instance's own, so it does not make a volume-less stop one with an exclusive volume; an own one may be (M358).
func TestForeignUnreadableContainerKeepsGracePeriods(t *testing.T) {
	node, _ := restartedOverContainer(t, plainService, "web-aaaa")
	node.cluster.put(t, types.KeyObservedVolumeMountPath(attachRepairVolumeName), "/volumes/data")
	for _, otherNamespace := range []bool{true, false} {
		readings := node.agent.currentReadings()
		readings.mounts = func(context.Context) ([]runtime.ContainerMounts, error) {
			return []runtime.ContainerMounts{{Unreadable: true, OtherNamespace: otherNamespace}}, nil
		}
		if used := node.agent.usesExclusiveVolume(context.Background(), "web-aaaa", plainService, readings); used == otherNamespace {
			t.Errorf("other namespace %t: uses an exclusive volume = %t", otherNamespace, used)
		}
	}
}

// unanswered makes the fake answer as nerdctl 2.4.0 does when containerd 2.3 or newer does not answer for the
// task: not running, exit code 0 and an empty status, no error; `ps` shows "Unknown".
func (node *nerdctlNode) unanswered(t *testing.T, containerID string) {
	t.Helper()
	directory := filepath.Join(node.fake.state, "c", containerID)
	node.fake.must(t, os.WriteFile(filepath.Join(directory, "running"), []byte("false\n"), 0o600))
	node.fake.must(t, os.Remove(filepath.Join(directory, "status")))
}

// answers makes the container of unanswered answer again.
func (node *nerdctlNode) answers(t *testing.T, containerID string) {
	t.Helper()
	directory := filepath.Join(node.fake.state, "c", containerID)
	node.fake.must(t, os.WriteFile(filepath.Join(directory, "running"), []byte("true\n"), 0o600))
	node.fake.must(t, os.WriteFile(filepath.Join(directory, "status"), []byte("running\n"), 0o600))
}

// TestEmptyStatusIsNotAnExit: a task that does not answer is no exit: the instance keeps its state and
// endpoint, nothing is counted, backed off or removed, also after an agent restart (M358).
func TestEmptyStatusIsNotAnExit(t *testing.T) {
	for service, instanceID := range map[string]string{plainService: "web-aaaa", exclusiveService: "db-aaaa"} {
		for _, restarted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s restarted=%t", service, restarted), func(t *testing.T) {
				node := newNerdctlNode(t)
				node.place(t, instanceID, service)
				node.cycles(t)
				containerID := node.fake.idOf(service + "-" + instanceID)
				if restarted {
					node.newProcess(t)
				}
				before := node.instanceFacts(t, instanceID)
				node.unanswered(t, containerID)
				node.cycles(t)
				after := node.instanceFacts(t, instanceID)
				delete(before, types.KeyObservedInstanceStatusReason(instanceID))
				delete(after, types.KeyObservedInstanceStatusReason(instanceID))
				if !maps.Equal(before, after) || node.state(instanceID) != types.InstanceRunning {
					t.Errorf("facts changed: %v -> %v", before, after)
				}
				node.assertUntouched(t, []string{containerID}, service+"-"+instanceID)
				node.answers(t, containerID)
				node.cycles(t)
				node.assertUntouched(t, []string{containerID}, service+"-"+instanceID)
				reason := node.cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
				if node.state(instanceID) != types.InstanceRunning || reason != "running" {
					t.Errorf("answered again: state %q, reason %q", node.state(instanceID), reason)
				}
			})
		}
	}
}

// TestOwnContainerWithoutTaskMakesProgress: a container that has no task (created only, or lost at a reboot)
// has an empty status too; `ps` shows "Created", so it is replaced (M358).
func TestOwnContainerWithoutTaskMakesProgress(t *testing.T) {
	for service, instanceID := range map[string]string{plainService: "web-aaaa", exclusiveService: "db-aaaa"} {
		node, containerID := restartedOverContainer(t, service, instanceID)
		node.agent.crashLoopBaseDelay, node.agent.crashLoopMaxDelay = time.Nanosecond, time.Nanosecond
		node.unanswered(t, containerID)
		node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "c", containerID, "no_task"), nil, 0o600))
		node.cycles(t)
		if node.fake.exists(containerID) || node.runs(service+"-"+instanceID) != 2 || node.state(instanceID) != types.InstanceRunning {
			t.Errorf("%s: no progress: state %q, log %v", service, node.state(instanceID), node.fake.log())
		}
	}
}

// unknownStatus is the nerdctl runtime whose Status answers that the state is unknown while List works.
type unknownStatus struct {
	*runtime.ContainerRuntime
	unknown bool // unknown makes Status answer so.
}

// Status reports the state as unknown while asked to.
func (answering *unknownStatus) Status(ctx context.Context, instanceID string) (runtime.Status, error) {
	status, statusError := answering.ContainerRuntime.Status(ctx, instanceID)
	if answering.unknown {
		status.Running, status.StateUnknown, status.Error = false, true, "the process status is unknown"
	}
	return status, statusError
}

// TestUnknownObservationKeepsTheServingState: an unknown answer between List and Status changes neither state
// nor endpoint; an instance never published is "starting" until the first known answer (M358).
func TestUnknownObservationKeepsTheServingState(t *testing.T) {
	node := newNerdctlNode(t)
	answering := &unknownStatus{ContainerRuntime: node.runtime, unknown: true}
	node.agent.runtime = answering
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	if node.state("web-aaaa") != types.InstanceStarting {
		t.Fatalf("after the start: %q, want starting", node.state("web-aaaa"))
	}
	answering.unknown = false
	node.cycles(t)
	before := node.instanceFacts(t, "web-aaaa")
	if node.state("web-aaaa") != types.InstanceRunning {
		t.Fatalf("once known: %q", node.state("web-aaaa"))
	}
	answering.unknown = true
	node.cycles(t)
	if after := node.instanceFacts(t, "web-aaaa"); !maps.Equal(before, after) {
		t.Errorf("an unknown answer changed the facts: %v -> %v", before, after)
	}
}

// firstStopFails is the nerdctl runtime whose lists fail during some stops: switchFiles are set while the stop
// numbered by the key runs.
type firstStopFails struct {
	*runtime.ContainerRuntime
	switchFiles map[int][]string // switchFiles are the fake's failure switches by stop number.
	stops       int              // stops counts the graceful stops.
}

// StopWithGracePeriod stops with the call's failure switches set.
func (failing *firstStopFails) StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error {
	failing.stops++
	for _, switchFile := range failing.switchFiles[failing.stops] {
		if writeError := os.WriteFile(switchFile, nil, 0o600); writeError != nil {
			return writeError
		}
		defer func() { _ = os.Remove(switchFile) }()
	}
	return failing.ContainerRuntime.StopWithGracePeriod(ctx, instanceID, gracePeriod)
}

// TestGracePeriodAfterFailedLookup: look-ups that fail before `nerdctl stop`, once or twice, are no attempt:
// the database still gets its whole grace period (M358).
func TestGracePeriodAfterFailedLookup(t *testing.T) {
	for _, failures := range []int{1, 2} {
		node := newNerdctlNode(t)
		node.place(t, "db-aaaa", exclusiveService)
		node.cycles(t)
		failing := &firstStopFails{ContainerRuntime: node.runtime, switchFiles: map[int][]string{}}
		for stop := range failures {
			failing.switchFiles[stop+1] = []string{filepath.Join(node.fake.state, "fail_ps_default")}
		}
		node.agent.runtime = failing
		node.unplace(t, "db-aaaa")
		node.cycles(t)
		if periods := node.fake.gracePeriods(); len(periods) == 0 || periods[0] != "30" {
			t.Errorf("%d failed look-ups: the container got grace %v, want 30", failures, periods)
		}
	}
}

// TestInterruptedStopKeepsItsDeadline: a `nerdctl stop` that fails early, followed by a failed list, was an
// attempt: the retry gets the rest of the period, neither nothing nor the whole one (M358).
func TestInterruptedStopKeepsItsDeadline(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	failing := &firstStopFails{ContainerRuntime: node.runtime, switchFiles: map[int][]string{
		1: {filepath.Join(node.fake.state, "stop_interrupted")}}}
	node.agent.runtime = failing
	node.unplace(t, "db-aaaa")
	node.cycles(t)
	periods := node.fake.gracePeriods()
	if len(periods) < 2 || periods[0] != "30" {
		t.Fatalf("grace periods %v, want 30 and then the rest", periods)
	}
	if rest, parseError := strconv.Atoi(periods[1]); parseError != nil || rest < 1 || rest > 30 {
		t.Errorf("the retry got %q, want the rest of the period", periods[1])
	}
	failed := node.agent.failedStops["db-aaaa"]
	if failed != nil {
		t.Errorf("the removal was not confirmed: %v", failed.failure)
	}
}
