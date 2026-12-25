// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import "encoding/json"

// ForeignContainerPrefix marks a container that is no instance's own in a list of volume users; an instance ID
// has no slash, so the two cannot be mistaken (M358).
const ForeignContainerPrefix = "container/"

// VolumeConflict is the value of observed/node/{node}/volume_conflict/{volume} (M358 D7). While it exists no
// further container gets the volume and nobody is its exclusive owner.
type VolumeConflict struct {
	HostPath     string   `json:"host_path"`               // HostPath is the volume's directory on the node, "" when never attached there.
	Instances    []string `json:"instances"`               // Instances names the containers that use it, or that want it without an owner; sorted.
	UnknownOwner bool     `json:"unknown_owner,omitempty"` // UnknownOwner means the record names no owner and several instances want the volume.
}

// Encode returns the stored form.
func (conflict VolumeConflict) Encode() []byte {
	encoded, encodeError := json.Marshal(conflict)
	if encodeError != nil {
		return nil // strings and a bool only: cannot fail
	}
	return encoded
}

// DecodeVolumeConflict reads a stored conflict. A value that cannot be read is still a conflict, without names.
func DecodeVolumeConflict(value []byte) VolumeConflict {
	var conflict VolumeConflict
	if decodeError := json.Unmarshal(value, &conflict); decodeError != nil {
		return VolumeConflict{}
	}
	return conflict
}
