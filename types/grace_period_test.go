// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"testing"
	"time"
)

// TestGracePeriodBounds: a termination_grace_period is between 0 and 24 h (M358).
func TestGracePeriodBounds(t *testing.T) {
	for value, accepted := range map[string]bool{
		"0s": true, "1ns": true, "500ms": true, "24h": true, "24h0m0.000000001s": false,
		"9223372036854775807ns": false, "-1ns": false, "99999999h": false,
	} {
		gracePeriod, parseError := ParseTerminationGracePeriod(value)
		if (parseError == nil) != accepted {
			t.Errorf("%s: period %v, error %v, want accepted=%v", value, gracePeriod, parseError, accepted)
		}
		if accepted && gracePeriod > 24*time.Hour {
			t.Errorf("%s: period %v exceeds 24h", value, gracePeriod)
		}
	}
}
