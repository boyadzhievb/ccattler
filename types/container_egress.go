// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"encoding/json"
	"time"
)

// ContainerEgressProblem is the value of observed/node/{node}/container_egress (M376 D6): why the node's egress
// rule is not known to be right. There is none while it is right.
type ContainerEgressProblem struct {
	Reason string    `json:"reason"` // Reason says what failed.
	Since  time.Time `json:"since"`  // Since is when this reason was first seen.
}

// Encode returns the stored form.
func (problem ContainerEgressProblem) Encode() []byte {
	encoded, _ := json.Marshal(problem) // a string and a current time always marshal
	return encoded
}

// DecodeContainerEgressProblem reads a stored value; false for one that cannot be read.
func DecodeContainerEgressProblem(value []byte) (ContainerEgressProblem, bool) {
	var problem ContainerEgressProblem
	decodeError := json.Unmarshal(value, &problem)
	return problem, decodeError == nil
}
