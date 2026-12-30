// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// PendingReason is the status reason of an instance its node agent records as pending without replacing it:
// the agent stops, or found no container (M379). The events name these reasons and no other status reason.
type PendingReason string

const (
	// PendingReasonAgentStopping is given at the agent's stop; it cannot know whether it will be started again.
	PendingReasonAgentStopping PendingReason = "node agent stopping or restarting"
	// PendingReasonNoContainerAfterStart is given by an agent's first cycle.
	PendingReasonNoContainerAfterStart PendingReason = "no container found after agent start"
	// PendingReasonNoContainer is given by a later cycle.
	PendingReasonNoContainer PendingReason = "no container found"
)

// IsPendingReason reports whether the status reason is one of the PendingReason values.
func IsPendingReason(statusReason string) bool {
	switch PendingReason(statusReason) {
	case PendingReasonAgentStopping, PendingReasonNoContainerAfterStart, PendingReasonNoContainer:
		return true
	}
	return false
}
