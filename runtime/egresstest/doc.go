// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package egresstest is the test support of the node's egress rule (M376): a node with containers, an outside
// machine and another node in network namespaces, and the real firewall tools behind recording wrappers. The
// private network of a test and the start of a process in a namespace serve the agent and network tests too,
// as do the server that tells a client its address, the client and the command runners.
package egresstest
