// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// unsettled_wait_test.go: a stop that waits for a start ends the wait when the start is given up (M374 R4).
package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestStopEndsItsWaitWhenTheStartIsGivenUp: the stop that was asked during the start returns as soon as the
// start does not settle, and removes nothing.
func TestStopEndsItsWaitWhenTheStartIsGivenUp(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.startSettleLimit = 500 * time.Millisecond
	containerdRuntime.stopStartWait = stopStartWaitTimeout
	containerdRuntime.callTimeout = time.Minute
	ctx, stopAgent := context.WithCancel(context.Background())
	defer stopAgent()
	asked := make(chan struct{})
	machine.onStep = func(step string) {
		if step == "task-start-asked" {
			machine.change(func() { machine.stuck = "task-start" })
			close(asked)
		}
	}
	ended := make(chan error, 1)
	go func() { ended <- containerdRuntime.Start(ctx, networkTestSpec("web-a")) }()
	<-asked
	stopAgent()
	began := time.Now()
	stopError := containerdRuntime.Stop(context.Background(), "web-a")
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the stop took %s", took)
	}
	if !errors.Is(stopError, ErrStartNotSettled) || !StopNotAttempted(stopError) || !machine.hasContainer("web-a") {
		t.Errorf("stop: %v, container %v", stopError, machine.hasContainer("web-a"))
	}
	<-ended
}
