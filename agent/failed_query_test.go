// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
