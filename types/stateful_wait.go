// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// IsStatefulInstance reports whether an instance is stateful: of a declared stateful service, or with an
// ordinal (M356).
func IsStatefulInstance(serviceStateful bool, ordinal string) bool {
	return serviceStateful || ordinal != ""
}

// StatefulInstanceAwaitsNode reports whether a stateful instance's node cannot say what it runs: such an
// instance is neither replaced, moved nor garbage-collected, however long it lasts (M356). Fields are its
// observed and derived fields.
func StatefulInstanceAwaitsNode(serviceStateful bool, fields map[string]string, nodeState NodeState) bool {
	if !IsStatefulInstance(serviceStateful, fields["ordinal"]) {
		return false
	}
	return fields["node_failure"] == "true" || nodeState == NodeUnreachable
}
