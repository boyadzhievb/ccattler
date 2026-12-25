// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_readability.go explains an instance whose container the runtime cannot read or establish (M358).
package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// unreadableContainerReason starts the reason of an instance whose container is in an unknown state.
const unreadableContainerReason = "its container cannot be read: "

// reportUnreadableContainer says why the instance's state is unknown. The recorded state and endpoint stay, the
// container may be serving; only a missing state becomes pending. A reason already given is not rewritten.
func (nodeAgent *Agent) reportUnreadableContainer(ctx context.Context, instanceInfo placedInstanceInfo, cause string) {
	if nodeAgent.hasUnreadableContainerReason(ctx, instanceInfo.id) {
		return
	}
	reason := unreadableContainerReason + cause
	if _, readError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceInfo.id)); errors.Is(readError, store.ErrKeyNotFound) {
		nodeAgent.publishInstanceStateToStore(ctx, instanceInfo, types.InstancePending, "", nil, statusReasonChange(instanceInfo.id, reason))
		return
	}
	nodeAgent.publishStatusReason(ctx, instanceInfo, reason)
}

// clearUnreadableContainerReason sets the reason of an instance whose container is read and runs back to running.
func (nodeAgent *Agent) clearUnreadableContainerReason(ctx context.Context, instanceInfo placedInstanceInfo) {
	if nodeAgent.hasUnreadableContainerReason(ctx, instanceInfo.id) {
		nodeAgent.publishStatusReason(ctx, instanceInfo, "running")
	}
}

// hasUnreadableContainerReason reports whether the recorded reason says that the container cannot be read.
func (nodeAgent *Agent) hasUnreadableContainerReason(ctx context.Context, instanceID string) bool {
	reasonFact, readError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceStatusReason(instanceID))
	return readError == nil && strings.HasPrefix(string(reasonFact.Value), unreadableContainerReason)
}
