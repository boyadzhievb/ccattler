// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"crypto/sha256"
	"encoding/base32"
)

// firewallNameHashCharacters is how much of the base32 text of the name's SHA-256 a firewall name keeps:
// 22 characters are 110 bits, the most that fits iptables' 28 with a chain prefix of 6 (M372, decision 6).
const firewallNameHashCharacters = 22

// hashedFirewallName names a chain or client list of a service or gate: the prefix and a hash of the full
// name, so it fits the tools' limits, is the same after a restart and differs for names that only look alike.
func hashedFirewallName(prefix, fullName string) string {
	digest := sha256.Sum256([]byte(fullName))
	return prefix + base32.StdEncoding.EncodeToString(digest[:])[:firewallNameHashCharacters]
}
