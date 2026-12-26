// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import "encoding/json"

// NetworkLeftoverEntryLimit is how many leftovers the fact names.
const NetworkLeftoverEntryLimit = 10

// NetworkLeftover is one network resource a node's agent could not release or keeps without proof.
type NetworkLeftover struct {
	Name   string `json:"name"`           // Name is the instance ID, or what stands for one.
	Path   string `json:"path,omitempty"` // Path is where the resource is on the node.
	Reason string `json:"reason"`         // Reason says why it is still there.
}

// NetworkLeftovers is the value of observed/node/{node}/network_leftovers (M360 D11).
type NetworkLeftovers struct {
	Failed    int               `json:"failed"`            // Failed counts releases that failed and are retried.
	Preserved int               `json:"preserved"`         // Preserved counts what is kept without proof of ownership.
	Waiting   int               `json:"waiting,omitempty"` // Waiting counts releases that wait for their turn.
	Entries   []NetworkLeftover `json:"entries,omitempty"` // Entries names up to NetworkLeftoverEntryLimit of them.
}

// Empty reports whether nothing is left.
func (leftovers NetworkLeftovers) Empty() bool {
	return leftovers.Failed == 0 && leftovers.Preserved == 0 && leftovers.Waiting == 0
}

// Encode returns the stored form.
func (leftovers NetworkLeftovers) Encode() []byte {
	encoded, _ := json.Marshal(leftovers) // strings and integers always marshal
	return encoded
}

// DecodeNetworkLeftovers reads a stored value; false for one that cannot be read.
func DecodeNetworkLeftovers(value []byte) (NetworkLeftovers, bool) {
	var leftovers NetworkLeftovers
	decodeError := json.Unmarshal(value, &leftovers)
	return leftovers, decodeError == nil
}
