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

// ExecCleanupState is how the cleanup of a debug exec stopped at its output
// limit ended (M311 D6). It is reported only together with a truncated answer.
type ExecCleanupState string

const (
	// ExecCleanupComplete means the exec's associated processes are gone and both output streams reached EOF.
	ExecCleanupComplete ExecCleanupState = "complete"
	// ExecCleanupIncomplete means the cleanup deadline passed first, /proc could not be read, or the container's init holds the pipe.
	ExecCleanupIncomplete ExecCleanupState = "incomplete"
	// ExecCleanupUnsupported means the runtime host cannot inspect the container's processes (Lima on macOS).
	ExecCleanupUnsupported ExecCleanupState = "unsupported"
)

// DebugExecResponse is the JSON envelope the agent answers an exec request
// with; the API proxy relays it unchanged and the CLI prints it.
type DebugExecResponse struct {
	NodeID     string           `json:"node_id"`             // node that ran the command
	InstanceID string           `json:"instance_id"`         // instance the command ran in
	ExitCode   int              `json:"exit_code"`           // 0 on success, 1 on failure or truncation
	Output     string           `json:"output"`              // combined stdout and stderr, at most the capture limit
	Truncated  bool             `json:"truncated,omitempty"` // Truncated is true when the output passed the limit and the command was stopped
	Cleanup    ExecCleanupState `json:"cleanup,omitempty"`   // Cleanup is how the stop ended; set only with Truncated
	Error      string           `json:"error,omitempty"`     // failure text; empty on success
}
