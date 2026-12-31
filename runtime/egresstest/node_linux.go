// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package egresstest

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

// The addresses of the test's network.
const (
	Subnet        = "10.100.1.0/24" // Subnet is the node's container subnet.
	SecondSubnet  = "10.100.7.0/24" // SecondSubnet is a further one of the node.
	Gateway       = "10.100.1.1"    // Gateway is the node's address on the container bridge.
	TunnelAddress = "10.100.1.0"    // TunnelAddress is what other nodes see of the node.
	Container     = "10.100.1.5"    // Container is the connecting container.
	Neighbour     = "10.100.1.6"    // Neighbour is a second container on the node.
	SecondBridged = "10.100.7.5"    // SecondBridged is a container in the second subnet.
	OtherNode     = "10.100.2.5"    // OtherNode is a container on another node.
	NodeAddress   = "192.0.2.1"     // NodeAddress is what a machine outside sees of the node.
	Outside       = "192.0.2.2"     // Outside is a machine outside the cluster.
)

// Node is a node in the test's private network with what is around it.
type Node struct {
	Containers map[string]int // Containers holds the process of each container by its address.
	OutsidePID int            // OutsidePID is the process of the outside machine.
}

// StartNode builds, in the test's private network, the node with two containers, a machine outside that has no
// route to them and a container on another node.
func StartNode(t *testing.T) *Node {
	t.Helper()
	Run(t, "ip link set lo up")
	Run(t, "sysctl -qw net.ipv4.ip_forward=1")
	node := &Node{Containers: make(map[string]int)}
	node.addBridge(t, "cca0", Gateway)
	node.addContainer(t, "cca0", "veth5", Container, Gateway)
	node.addContainer(t, "cca0", "veth6", Neighbour, Gateway)
	if _, statError := os.Stat("/proc/sys/net/bridge/bridge-nf-call-iptables"); statError == nil {
		Run(t, "sysctl -qw net.bridge.bridge-nf-call-iptables=1") // same-node traffic passes the NAT hook
	}
	node.OutsidePID = StartServer(t, servePort)
	link(t, "out0", node.OutsidePID)
	Run(t, "ip addr add "+NodeAddress+"/24 dev out0")
	Run(t, "ip link set out0 up")
	RunIn(t, node.OutsidePID, "ip link set lo up", "ip addr add "+Outside+"/24 dev eth0", "ip link set eth0 up")
	other := StartServer(t, servePort)
	node.Containers[OtherNode] = other
	link(t, "tun0", other)
	Run(t, "ip addr add "+TunnelAddress+"/32 dev tun0")
	Run(t, "ip link set tun0 up")
	Run(t, "ip route add 10.100.2.0/24 dev tun0 src "+TunnelAddress)
	RunIn(t, other, "ip link set lo up", "ip addr add "+OtherNode+"/32 dev eth0", "ip link set eth0 up",
		"ip route add "+TunnelAddress+"/32 dev eth0", "ip route add "+Subnet+" via "+TunnelAddress+" dev eth0")
	return node
}

// AddSecondSubnet adds a second bridge with a container.
func (node *Node) AddSecondSubnet(t *testing.T) {
	t.Helper()
	node.addBridge(t, "cca1", "10.100.7.1")
	node.addContainer(t, "cca1", "veth7", SecondBridged, "10.100.7.1")
}

// addBridge creates a bridge with the gateway address.
func (node *Node) addBridge(t *testing.T, bridge string, gateway string) {
	t.Helper()
	Run(t, "ip link add "+bridge+" type bridge")
	Run(t, "ip addr add "+gateway+"/24 dev "+bridge)
	Run(t, "ip link set "+bridge+" up")
}

// link joins the node to the namespace of the process with a veth pair whose far end is eth0.
func link(t *testing.T, nodeEnd string, processID int) {
	t.Helper()
	Run(t, "ip link add "+nodeEnd+" type veth peer name eth0 netns "+strconv.Itoa(processID))
}

// addContainer puts a container behind the bridge.
func (node *Node) addContainer(t *testing.T, bridge string, veth string, address string, gateway string) {
	t.Helper()
	container := StartServer(t, servePort)
	link(t, veth, container)
	Run(t, "ip link set "+veth+" master "+bridge+" up")
	RunIn(t, container, "ip link set lo up", "ip addr add "+address+"/24 dev eth0", "ip link set eth0 up",
		"ip route add default via "+gateway)
	node.Containers[address] = container
}

// Seen connects from the container at source to the server at target and returns the address the target saw.
func (node *Node) Seen(t *testing.T, source string, target string) string {
	t.Helper()
	return DialFrom(t, node.Containers[source], net.JoinHostPort(target, servePort), answerTimeout)
}

// ContainerProcess returns a client command of the container, for a test that connects all the time.
func (node *Node) ContainerProcess(source string, variable string, value string) *exec.Cmd {
	client := exec.Command("nsenter", "-t", strconv.Itoa(node.Containers[source]), "-n", os.Args[0]) //nolint:gosec // this binary
	client.Env = helperEnvironment(variable + "=" + value)
	return client
}
