// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// unended_volume_test.go: before setup steps and a claim, the instance's own container that waits or is paused is
// removed only by a runtime that can prove it never ran; else the volume wait names it (M374 R1).
package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
)

// unendedRuntime reports waitOldID's container as waiting or paused.
type unendedRuntime struct{ *intervalRuntime }

// Status marks the container as not ended.
func (unended unendedRuntime) Status(ctx context.Context, instanceID string) (runtime.Status, error) {
	status, statusError := unended.intervalRuntime.Status(ctx, instanceID)
	status.Running, status.Unended = false, instanceID == waitOldID
	return status, statusError
}

// provingRuntime is an unendedRuntime that can judge the container.
type provingRuntime struct {
	unendedRuntime
	answer error // answer is what the judgement says.
}

// RemoveUnstarted answers as told.
func (proving provingRuntime) RemoveUnstarted(context.Context, string, string) error {
	return proving.answer
}

// TestVolumeWaitForAContainerThatDidNotEnd: the volume check never stops it.
func TestVolumeWaitForAContainerThatDidNotEnd(t *testing.T) {
	cases := map[string]struct {
		wrap func(*intervalRuntime) runtime.Runtime // wrap is the runtime the agent sees.
		want string                                 // want is in the reason, "" for no wait.
	}{
		"the runtime cannot tell": {func(recording *intervalRuntime) runtime.Runtime { return unendedRuntime{recording} }, "kept"},
		"no proof": {func(recording *intervalRuntime) runtime.Runtime {
			return provingRuntime{unendedRuntime{recording}, errors.New("no mark shows that it never started")}
		}, "no mark shows"},
		"proven and removed": {func(recording *intervalRuntime) runtime.Runtime {
			return provingRuntime{unendedRuntime: unendedRuntime{recording}}
		}, ""},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			cluster, node := runningOldInstance(t)
			node.runtime.pause(waitOldID)
			node.nodeAgent.runtime = testCase.wrap(node.runtime)
			node.nodeAgent.invalidateContainerMounts()
			node.nodeAgent.mountPace.allowNow()
			instance := placedInstanceInfo{id: waitOldID, service: exclusiveService}
			reason := node.nodeAgent.volumeHolderReason(context.Background(), instance, attachRepairVolumeName,
				cluster.hostPath())
			if (testCase.want == "") != (reason == "") || !strings.Contains(reason, testCase.want) {
				t.Errorf("reason %q, want %q", reason, testCase.want)
			}
			if !node.runtime.isRunning(waitOldID) {
				t.Error("the container was stopped")
			}
		})
	}
}
