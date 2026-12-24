// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

// Backend names a runtime an agent can be started with (cca agent --runtime).
type Backend string

// The backends an agent accepts.
const (
	// BackendProcess runs workloads as OS processes.
	BackendProcess Backend = "process"

	// BackendContainer runs containers through the nerdctl CLI.
	BackendContainer Backend = "container"

	// BackendContainerd runs containers through the containerd API.
	BackendContainerd Backend = "containerd"
)

// Backends returns every backend the agent accepts, in a fixed order. The runtime contract test runs
// against each of them and the simulator.
func Backends() []Backend {
	return []Backend{BackendProcess, BackendContainer, BackendContainerd}
}
