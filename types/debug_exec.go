// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// DebugExecRequest is the JSON body of an exec request on the agent debug
// API (Flow 24). The CLI sends it, the API server's debug proxy decodes,
// checks and re-encodes it (M311 D2), and the agent runs it.
type DebugExecRequest struct {
	InstanceID string   `json:"instance_id"` // instance to run the command in
	Args       []string `json:"args"`        // argv executed as given, without a shell (Flow 24)
}
