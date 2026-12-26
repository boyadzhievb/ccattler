// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// StatefulInstanceAwaitsNode reports whether a stateful instance's node cannot say what it runs: such an
// instance is neither replaced, moved nor garbage-collected, however long it lasts (M356). Stateful is a
// declared stateful service or an instance with an ordinal; fields are its observed and derived fields.
func StatefulInstanceAwaitsNode(serviceStateful bool, fields map[string]string, nodeState NodeState) bool {
	if !serviceStateful && fields["ordinal"] == "" {
		return false
	}
	return fields["node_failure"] == "true" || nodeState == NodeUnreachable
}
