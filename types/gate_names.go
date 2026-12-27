// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"fmt"
	"strings"
)

// maxGateNameBytes is the longest gate name a configuration may declare: the longest sticky gate name
// nftables accepted before M372 (a chain name of "rt_" and the name), so no working one has to be renamed.
const maxGateNameBytes = 252

// gateNameShownBytes is how much of a refused gate name its error shows.
const gateNameShownBytes = 40

// ValidateGateName refuses a gate name over maxGateNameBytes. Stored gates with longer names keep running;
// only applying them is refused.
func ValidateGateName(gateName string) error {
	if len(gateName) <= maxGateNameBytes {
		return nil
	}
	return fmt.Errorf("gate name %q is too long: %d bytes, the limit is %d; rename the gate before applying it again",
		strings.ToValidUTF8(gateName[:gateNameShownBytes], "")+"...", len(gateName), maxGateNameBytes)
}
