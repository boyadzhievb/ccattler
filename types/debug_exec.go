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

// DebugExecResponse is the JSON envelope the agent answers an exec request
// with; the API proxy relays it unchanged and the CLI prints it.
type DebugExecResponse struct {
	NodeID     string `json:"node_id"`             // node that ran the command
	InstanceID string `json:"instance_id"`         // instance the command ran in
	ExitCode   int    `json:"exit_code"`           // 0 on success, 1 on failure or truncation
	Output     string `json:"output"`              // combined stdout and stderr, at most the capture limit
	Truncated  bool   `json:"truncated,omitempty"` // Truncated is true when the output passed the limit and the command was stopped
	Error      string `json:"error,omitempty"`     // failure text; empty on success
}
