// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Two nodes in network namespaces with the real tools (M375): the node under test is the test's own private
// network and runs the VXLAN reconciler; the other node and both containers are namespaces around it.

package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// Roles of a run of the test binary that is not a test run.
const (
	overlayServeVariable = "CCA_TEST_OVERLAY_SERVE" // serve: tell each connection its client address
	overlayDialVariable  = "CCA_TEST_OVERLAY_DIAL"  // dial the address and print the answer
)

// The two nodes, their containers and the service.
const (
	overlayNodeAddress     = "192.168.50.1"    // overlayNodeAddress is the tested node's advertise address.
	overlayPeerAddress     = "192.168.50.2"    // overlayPeerAddress is the other node's.
	overlayTunnelAddress   = "10.100.1.0"      // overlayTunnelAddress is what the tested node's traffic comes from.
	overlayContainer       = "10.100.1.5:8080" // overlayContainer is the container on the tested node.
	overlayPeerContainer   = "10.100.2.5:8080" // overlayPeerContainer is the container on the other node.
	overlayServiceAddress  = "10.200.0.1:80"   // overlayServiceAddress leads to overlayPeerContainer.
	overlayAnswerTimeout   = 2 * time.Second   // overlayAnswerTimeout bounds one connection.
	overlayNoAnswer        = "no answer"       // overlayNoAnswer is what a connection without an answer gives.
	overlayPeerID          = "node-2"          // overlayPeerID is the other node.
	overlayNodeID          = "node-1"          // overlayNodeID is the tested node.
	overlayPassesPerSetUp  = 2                 // overlayPassesPerSetUp lets the first pass create and the second check.
	overlayClusterCIDR     = "10.100.0.0/16"   // overlayClusterCIDR holds both subnets.
	overlayNodeSubnet      = "10.100.1.0/24"   // overlayNodeSubnet is the tested node's.
	overlayPeerSubnet      = "10.100.2.0/24"   // overlayPeerSubnet is the other node's.
	overlayExtraLoopback   = "10.9.9.1/32"     // overlayExtraLoopback is the extra address on lo.
	overlayEarlierCardCIDR = "172.31.9.9/24"   // overlayEarlierCardCIDR is on a card that exists first.
)

// TestMain serves or dials when the harness started this binary for that, and runs the tests otherwise.
func TestMain(m *testing.M) {
	switch {
	case os.Getenv(overlayServeVariable) != "":
		serveClientAddress()
	case os.Getenv(overlayDialVariable) != "":
		fmt.Print(dialOverlay(os.Getenv(overlayDialVariable)))
	default:
		os.Exit(m.Run())
	}
}

// serveClientAddress answers each connection on port 8080 with the address it came from, until its input closes.
func serveClientAddress() {
	listener, listenError := net.Listen("tcp", ":8080") //nolint:gosec // the test's own private network
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	fmt.Println("listening")
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	for {
		connection, acceptError := listener.Accept()
		if acceptError != nil {
			os.Exit(1)
		}
		client, _, _ := net.SplitHostPort(connection.RemoteAddr().String())
		_, _ = io.WriteString(connection, client)
		_ = connection.Close()
	}
}

// dialOverlay connects to the address and returns the client address the server saw, or overlayNoAnswer.
func dialOverlay(address string) string {
	connection, dialError := net.DialTimeout("tcp", address, overlayAnswerTimeout) //nolint:gosec // the test's own address
	if dialError != nil {
		return overlayNoAnswer
	}
	defer func() { _ = connection.Close() }()
	_ = connection.SetDeadline(time.Now().Add(overlayAnswerTimeout))
	answer, readError := io.ReadAll(connection)
	if readError != nil || len(answer) == 0 {
		return overlayNoAnswer
	}
	return string(answer)
}

// requireOverlayTools skips where no private network with everything the two nodes need can be had. It asks
// before the test runs itself again, so that the skip is seen.
func requireOverlayTools(t *testing.T) {
	t.Helper()
	if os.Getenv(privateNetworkVariable) != "" {
		return
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/sbin:/sbin")
	t.Setenv("XTABLES_LOCKFILE", filepath.Join(t.TempDir(), "xtables.lock"))
	probe := exec.Command("unshare", "-rn", "sh", "-c",
		"ip link add probe0 type veth peer name probe1 && ip link add probe2 type bridge && "+
			"ip link add probe3 type dummy && ip link add probe4 type vxlan id 1 dstport 4789 && "+
			"nft add table ip probe && iptables -t nat -N CCA_PROBE && bridge -V && nsenter --version")
	if output, probeError := probe.CombinedOutput(); probeError != nil {
		t.Skipf("no unprivileged network namespace with ip, bridge, nft and iptables: %v: %s", probeError, output)
	}
}

// overlayTool runs one command of the setup; a failure ends the test.
func overlayTool(t *testing.T, commandLine string) string {
	t.Helper()
	arguments := strings.Fields(commandLine)
	output, runError := exec.Command(arguments[0], arguments[1:]...).CombinedOutput() //nolint:gosec // test setup
	if runError != nil {
		t.Fatalf("%s: %v: %s", commandLine, runError, output)
	}
	return string(output)
}

// overlayIn runs commands in the network namespace of the process.
func overlayIn(t *testing.T, processID int, commandLines ...string) {
	t.Helper()
	for _, commandLine := range commandLines {
		overlayTool(t, fmt.Sprintf("nsenter -t %d -n %s", processID, commandLine))
	}
}

// startOverlayNamespace starts a server in a new network namespace and returns its process ID.
func startOverlayNamespace(t *testing.T) int {
	t.Helper()
	server := exec.Command(os.Args[0]) //nolint:gosec // this test binary
	server.Env = append(os.Environ(), overlayServeVariable+"=1")
	server.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	input, inputError := server.StdinPipe()
	output, outputError := server.StdoutPipe()
	if inputError != nil || outputError != nil {
		t.Fatal(inputError, outputError)
	}
	if startError := server.Start(); startError != nil {
		t.Fatal(startError)
	}
	t.Cleanup(func() {
		_ = input.Close()
		_ = server.Wait()
	})
	if line, readError := bufio.NewReader(output).ReadString('\n'); readError != nil || line != "listening\n" {
		t.Fatalf("the server does not listen: %q %v", line, readError)
	}
	return server.Process.Pid
}

// overlayDialFrom connects from the namespace of the process.
func overlayDialFrom(t *testing.T, processID int, address string) string {
	t.Helper()
	client := exec.Command("nsenter", "-t", strconv.Itoa(processID), "-n", os.Args[0]) //nolint:gosec // this binary
	client.Env = append(os.Environ(), overlayDialVariable+"="+address)
	output, runError := client.Output()
	if runError != nil {
		t.Fatalf("connecting from the namespace: %v", runError)
	}
	return string(output)
}

// overlayNodes is the running pair of nodes.
type overlayNodes struct {
	reconciler    *VXLANReconciler // reconciler is the tested node's tunnel setup.
	container     int              // container is the process of the container on the tested node.
	peer          int              // peer is the process that holds the other node's namespace.
	peerContainer int              // peerContainer is the process of the container on the other node.
}

// addContainer puts a container behind the bridge of a node; in runs a command in the node's namespace.
func addContainer(t *testing.T, in func(string), subnetOctet int) int {
	t.Helper()
	container := startOverlayNamespace(t)
	in("ip link add cca0 type bridge")
	in(fmt.Sprintf("ip addr add 10.100.%d.1/24 dev cca0", subnetOctet))
	in("ip link set cca0 up")
	in(fmt.Sprintf("ip link add veth0 type veth peer name eth0 netns %d", container))
	in("ip link set veth0 master cca0 up")
	overlayIn(t, container, "ip link set lo up", fmt.Sprintf("ip addr add 10.100.%d.5/24 dev eth0", subnetOctet),
		"ip link set eth0 up", fmt.Sprintf("ip route add default via 10.100.%d.1", subnetOctet))
	return container
}

// buildOtherNode sets up the second node as the version before M375 does: its tunnel has no address.
func buildOtherNode(t *testing.T) (int, int) {
	t.Helper()
	peer := startOverlayNamespace(t)
	overlayTool(t, fmt.Sprintf("ip link add e1 type veth peer name e2 netns %d", peer))
	overlayTool(t, "ip addr add "+overlayNodeAddress+"/24 dev e1")
	overlayTool(t, "ip link set e1 up")
	inPeer := func(commandLine string) { overlayIn(t, peer, commandLine) }
	for _, commandLine := range []string{
		"ip link set lo up", "ip addr add " + overlayPeerAddress + "/24 dev e2", "ip link set e2 up",
		"ip link add cca-vxlan0 type vxlan id 42 dstport 4789 dev e2 local " + overlayPeerAddress,
		"ip link set cca-vxlan0 address " + deriveVXLANMACAddress(overlayPeerID),
		"ip link set cca-vxlan0 up mtu 1450",
		"sysctl -qw net.ipv4.ip_forward=1 net.ipv4.conf.all.rp_filter=0 net.ipv4.conf.cca-vxlan0.rp_filter=0",
		"ip neigh replace " + overlayTunnelAddress + " dev cca-vxlan0 lladdr " +
			deriveVXLANMACAddress(overlayNodeID) + " nud permanent",
		"ip route replace " + overlayNodeSubnet + " via " + overlayTunnelAddress + " dev cca-vxlan0 onlink",
		"bridge fdb append 00:00:00:00:00:00 dev cca-vxlan0 dst " + overlayNodeAddress,
	} {
		inPeer(commandLine)
	}
	return peer, addContainer(t, inPeer, 2)
}

// masqueradeContainer adds the rule the bridge plugin writes for the container of the tested node.
func masqueradeContainer(t *testing.T, iptables bool) {
	t.Helper()
	if iptables {
		overlayTool(t, "iptables -t nat -A POSTROUTING -s 10.100.1.5 ! -d "+overlayNodeSubnet+" -j MASQUERADE")
		return
	}
	overlayTool(t, "nft add table ip plugin")
	overlayTool(t, "nft add chain ip plugin post { type nat hook postrouting priority 100 ; }")
	overlayTool(t, "nft add rule ip plugin post ip saddr 10.100.1.5 ip daddr != "+overlayNodeSubnet+" masquerade")
}

// startOverlayNodes builds both nodes in the test's private network and runs the tested node's tunnel setup.
// extraAddress is "loopback", "earlier_card" or "none"; iptables chooses the firewall of the tested node.
func startOverlayNodes(t *testing.T, extraAddress string, iptables bool) *overlayNodes {
	t.Helper()
	overlayTool(t, "ip link set lo up")
	switch extraAddress {
	case "loopback":
		overlayTool(t, "ip addr add "+overlayExtraLoopback+" dev lo")
	case "earlier_card": // before the card of the node's address exists, so the kernel lists it first
		overlayTool(t, "ip link add early0 type dummy")
		overlayTool(t, "ip addr add "+overlayEarlierCardCIDR+" dev early0")
		overlayTool(t, "ip link set early0 up")
	}
	nodes := &overlayNodes{}
	nodes.peer, nodes.peerContainer = buildOtherNode(t)
	nodes.container = addContainer(t, func(commandLine string) { overlayTool(t, commandLine) }, 1)
	overlayTool(t, "sysctl -qw net.ipv4.ip_forward=1")

	facts := store.NewMemoryStore()
	t.Cleanup(func() { _ = facts.Close() })
	for key, value := range map[string]string{
		types.KeyObservedNodeAddress(overlayPeerID): overlayPeerAddress,
		types.KeyNetworkNodeSubnet(overlayNodeID):   overlayNodeSubnet,
		types.KeyNetworkNodeSubnet(overlayPeerID):   overlayPeerSubnet,
	} {
		if _, putError := facts.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	nodes.reconciler = NewVXLANReconciler(overlayNodeID, facts, overlayNodeAddress, overlayClusterCIDR)
	runOverlayPasses(t, nodes.reconciler)

	var provider network.DataPlaneProvider = network.NewNftablesDataPlane()
	if iptables {
		provider = network.NewIptablesDataPlane()
	}
	services := []network.ServiceVIPConfig{{ServiceName: "whoami", VirtualIP: "10.200.0.1", Port: 80,
		Backends: []network.DataPlaneBackend{{Address: "10.100.2.5", Port: 8080}}}}
	if ruleError := provider.ReconcileVIPDataPlane(context.Background(), services); ruleError != nil {
		t.Fatal(ruleError)
	}
	masqueradeContainer(t, iptables)
	return nodes
}

// runOverlayPasses learns the subnet as the agent's start does and runs the passes of the network setup.
func runOverlayPasses(t *testing.T, reconciler *VXLANReconciler) {
	t.Helper()
	if _, subnetError := reconciler.AwaitSubnet(context.Background(), time.Millisecond); subnetError != nil {
		t.Fatal(subnetError)
	}
	for range overlayPassesPerSetUp {
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatalf("pass: %v", passError)
		}
	}
}

// fourAnswers connects from the node and from its container to the container on the other node, directly and
// through the service address.
func (nodes *overlayNodes) fourAnswers(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"node, direct":               dialOverlay(overlayPeerContainer),
		"node, service address":      dialOverlay(overlayServiceAddress),
		"container, direct":          overlayDialFrom(t, nodes.container, overlayPeerContainer),
		"container, service address": overlayDialFrom(t, nodes.container, overlayServiceAddress),
	}
}

// onOverlayNodes runs the body as a subtest per firewall, each with its own two nodes.
func onOverlayNodes(t *testing.T, extraAddress string, body func(t *testing.T, nodes *overlayNodes)) {
	t.Helper()
	for name, iptables := range map[string]bool{"nftables": false, "iptables": true} {
		t.Run(name, func(t *testing.T) {
			requireOverlayTools(t)
			if runInPrivateNetwork(t) {
				body(t, startOverlayNodes(t, extraAddress, iptables))
			}
		})
	}
}

// TestOverlayAnswersWithExtraAddress: spec node-network, "Extra address on the loopback interface",
// "Another network card comes first" and "A node with the version before".
func TestOverlayAnswersWithExtraAddress(t *testing.T) {
	for _, extraAddress := range []string{"none", "loopback", "earlier_card"} {
		t.Run(extraAddress, func(t *testing.T) {
			onOverlayNodes(t, extraAddress, func(t *testing.T, nodes *overlayNodes) {
				for name, answer := range nodes.fourAnswers(t) {
					if answer == overlayNoAnswer {
						t.Errorf("%s: %s", name, answer)
					}
				}
			})
		})
	}
	// Only the tested node has the change; the other one's tunnel has no address.
	t.Run("peer_without_address", func(t *testing.T) {
		onOverlayNodes(t, "loopback", func(t *testing.T, nodes *overlayNodes) {
			if answer := dialOverlay(overlayPeerContainer); answer == overlayNoAnswer {
				t.Errorf("to the node with the version before: %s", answer)
			}
			if answer := overlayDialFrom(t, nodes.peer, overlayContainer); answer == overlayNoAnswer {
				t.Errorf("from the node with the version before: %s", answer)
			}
		})
	})
}

// TestOverlaySourceIsTunnelAddress: spec node-network, "What the container sees".
func TestOverlaySourceIsTunnelAddress(t *testing.T) {
	onOverlayNodes(t, "none", func(t *testing.T, nodes *overlayNodes) {
		for name, answer := range nodes.fourAnswers(t) {
			if answer != overlayTunnelAddress {
				t.Errorf("%s: the container saw %q, want %s", name, answer, overlayTunnelAddress)
			}
		}
	})
}
