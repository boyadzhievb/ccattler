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
	for _, step := range []string{failList, failContainerDelete} {
		t.Run(step, func(t *testing.T) {
			fake, subject := newFakeContainerd()
			container := fake.add(stopTestInstance, contractHostPath)
			container.task.status = "stopped"
			subject.trackedContainers[stopTestInstance] = container.name
			fake.fail(step, true)
			startError := subject.Start(context.Background(), testSpec(stopTestInstance))
			var marked *StartError
			if !errors.As(startError, &marked) || !marked.PreviousContainerRemains {
				t.Errorf("start error %v, want one that names the previous container", startError)
			}
		})
	}
}
