// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"testing"
	"time"
)

// TestIsPendingReason checks which status reasons count as an agent's pending reasons, the constructed one of a
// restart in place included (M379, M381).
func TestIsPendingReason(t *testing.T) {
	deadline := time.Date(2026, 12, 31, 7, 4, 5, 0, time.UTC)
	cases := []struct {
		name   string // name describes the reason.
		reason string // reason is the status reason.
		want   bool   // want is whether it is a pending reason.
	}{
		{"agent stopping", string(PendingReasonAgentStopping), true},
		{"no container", string(PendingReasonNoContainer), true},
		{"constructed being stopped", BeingStoppedReason(deadline), true},
		{"bare being stopped prefix", string(PendingReasonBeingStopped), false},
		{"unrelated text", "waiting for volumes", false},
		{"empty", "", false},
	}
	for _, testCase := range cases {
		if got := IsPendingReason(testCase.reason); got != testCase.want {
			t.Errorf("%s: IsPendingReason(%q) = %v, want %v", testCase.name, testCase.reason, got, testCase.want)
		}
	}
}
