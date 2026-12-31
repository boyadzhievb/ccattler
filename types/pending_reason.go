// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"strings"
	"time"
)

const (
	// killTimeFormat is how the latest time of a stop's end is shown.
	killTimeFormat = "15:04:05 UTC"
	// pendingReasonDetailSeparator stands between a PendingReason and what follows it in a status reason.
	pendingReasonDetailSeparator = ", "
)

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
	// PendingReasonBeingStopped begins the reason of an instance restarted in place whose old container is
	// still there; the latest time of its end follows (M381).
	PendingReasonBeingStopped PendingReason = "being stopped before its restart"
)

// KillDeadlinePhrase says when a container that is being stopped is killed at the latest.
func KillDeadlinePhrase(deadline time.Time) string {
	return "killed at the latest at " + deadline.UTC().Format(killTimeFormat)
}

// BeingStoppedReason is the status reason that PendingReasonBeingStopped begins; IsPendingReason knows it.
func BeingStoppedReason(deadline time.Time) string {
	return string(PendingReasonBeingStopped) + pendingReasonDetailSeparator + KillDeadlinePhrase(deadline)
}

// IsPendingReason reports whether the status reason is one of the PendingReason values.
func IsPendingReason(statusReason string) bool {
	switch PendingReason(statusReason) {
	case PendingReasonAgentStopping, PendingReasonNoContainerAfterStart, PendingReasonNoContainer:
		return true
	}
	return strings.HasPrefix(statusReason, string(PendingReasonBeingStopped)+pendingReasonDetailSeparator)
}
