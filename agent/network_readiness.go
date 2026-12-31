// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_readiness.go records whether the node's network was set up once since the agent started (M372).
package agent

import (
	"context"
	"strings"
	"sync"
	"time"
)

// firstNetworkWaitTimeout bounds how long the first cycle waits for the node's network. Its end permits no
// init step (M372).
const firstNetworkWaitTimeout = 10 * time.Second

// networkWaitReason starts the status reason of an instance whose init step waits for the network.
const networkWaitReason = "waiting for the node's network: "

// maxNetworkReasonLength bounds the failure an instance's status reason carries; a host that refuses every
// command fails once per address and rule.
const maxNetworkReasonLength = 1000

// networkReadiness is latched by the first successful network pass. The network loop writes it, the cycle
// reads it. A nil one means that there is nothing to set up, or that no loop runs: nothing waits.
type networkReadiness struct {
	succeeded chan struct{} // succeeded is closed after the first successful pass.
	mutex     sync.Mutex    // mutex guards lastError.
	lastError string        // lastError is the last failed pass's error, on one line.
}

// newNetworkReadiness returns a readiness that no pass has satisfied yet.
func newNetworkReadiness() *networkReadiness {
	return &networkReadiness{succeeded: make(chan struct{}), lastError: "the first setup has not finished"}
}

// record takes a finished pass's result; after the first success nothing changes. Only the loop calls it.
func (readiness *networkReadiness) record(passError error) {
	if readiness == nil || readiness.isReady() {
		return
	}
	if passError == nil {
		close(readiness.succeeded)
		return
	}
	readiness.mutex.Lock()
	defer readiness.mutex.Unlock()
	readiness.lastError = networkFailureReason(passError)
}

// networkFailureReason is a network failure on one line, cut to what a status reason carries.
func networkFailureReason(failure error) string {
	reason := strings.ReplaceAll(failure.Error(), "\n", "; ")
	if len(reason) > maxNetworkReasonLength {
		reason = reason[:maxNetworkReasonLength] + "..."
	}
	return reason
}

// isReady reports whether a pass has succeeded.
func (readiness *networkReadiness) isReady() bool {
	select {
	case <-readiness.succeeded:
		return true
	default:
		return false
	}
}

// waitingReason returns why an init step may not run yet, "" when it may.
func (readiness *networkReadiness) waitingReason() string {
	if readiness == nil || readiness.isReady() {
		return ""
	}
	readiness.mutex.Lock()
	defer readiness.mutex.Unlock()
	return networkWaitReason + readiness.lastError
}

// awaitFirstSuccess returns after the first successful pass, after limit or when ctx ends.
func (readiness *networkReadiness) awaitFirstSuccess(ctx context.Context, limit time.Duration) {
	if readiness == nil {
		return
	}
	select {
	case <-readiness.succeeded:
	case <-time.After(limit):
	case <-ctx.Done():
	}
}
