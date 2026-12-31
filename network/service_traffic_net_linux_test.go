// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The conditions of real containers for the service traffic tests (M373, design D5): every instance is a
// process in a network namespace of its own, joined to the node by veth pairs; one is behind a namespace
// that stands for another node.

package network

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// instanceProcessVariable makes a run of the test binary an instance of the given name, not a test run.
const instanceProcessVariable = "CCA_TEST_INSTANCE"

// trafficNetworkProbe needs the links and rule kinds the data planes use.
const trafficNetworkProbe = "ip link add probe0 type veth peer name probe1 && ip link add probe2 type dummy && " +
	"nft add table ip probe && nft add chain ip probe out '{ type nat hook output priority -100; }' && " +
	"iptables -t nat -N CCA_PROBE && iptables -t nat -A CCA_PROBE -p tcp -m statistic --mode random " +
	"--probability 0.5 -m recent --name probe --set -j DNAT --to-destination 192.0.2.1:80"

const (
	trafficServiceAddress = "10.200.0.1"    // trafficServiceAddress is the VIP of the test service.
	trafficPort           = 80              // trafficPort is the port of the service and of every instance.
	connectionTimeout     = 2 * time.Second // connectionTimeout bounds one dial or read.
	datagramLimit         = 64              // datagramLimit is more than any datagram of these tests.
)

// TestMain serves as an instance when the harness started this binary for that, and runs the tests otherwise.
func TestMain(m *testing.M) {
	if name := os.Getenv(instanceProcessVariable); name != "" {
		serveInstance(name)
		return
	}
	os.Exit(m.Run())
}

// serveDatagrams answers every datagram with the instance's name.
func serveDatagrams(name string) {
	socket, listenError := net.ListenPacket("udp4", ":"+strconv.Itoa(trafficPort))
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	go func() {
		received := make([]byte, datagramLimit)
		for {
			_, sender, readError := socket.ReadFrom(received)
			if readError != nil {
				os.Exit(1)
			}
			_, _ = socket.WriteTo([]byte(name), sender)
		}
	}()
}

// serveInstance tells each connection its name and echoes every line after it, and answers datagrams with
// its name, until its input closes.
func serveInstance(name string) {
	serveDatagrams(name)
	listener, listenError := net.Listen("tcp", ":"+strconv.Itoa(trafficPort))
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
		go func() {
			defer func() { _ = connection.Close() }()
			if _, writeError := io.WriteString(connection, name+"\n"); writeError != nil {
				return
			}
			_, _ = io.Copy(connection, connection)
		}()
	}
}

// linkNamespace joins the node to the namespace of the process with a veth pair whose far end is eth0.
func linkNamespace(t *testing.T, nodeEnd, nodeAddress string, processID int, farAddress string) {
	t.Helper()
	egresstest.RunArguments(t, "ip", "link", "add", nodeEnd, "type", "veth", "peer", "name", "eth0", "netns", strconv.Itoa(processID))
	egresstest.RunArguments(t, "ip", "addr", "add", nodeAddress+"/24", "dev", nodeEnd)
	egresstest.RunArguments(t, "ip", "link", "set", nodeEnd, "up")
	egresstest.RunIn(t, processID, "ip link set lo up", "ip addr add "+farAddress+"/24 dev eth0", "ip link set eth0 up")
}

// startLocalInstance starts an instance on the node in subnet 10.100.<subnet>.0/24 and returns its backend.
func startLocalInstance(t *testing.T, name string, subnet int) DataPlaneBackend {
	t.Helper()
	processID := egresstest.StartListening(t, instanceProcessVariable, name)
	gateway := fmt.Sprintf("10.100.%d.1", subnet)
	address := fmt.Sprintf("10.100.%d.2", subnet)
	linkNamespace(t, "veth"+name, gateway, processID, address)
	egresstest.RunIn(t, processID, "ip route add default via "+gateway)
	return DataPlaneBackend{Address: address, Port: trafficPort}
}

// startRemoteInstance starts an instance behind a namespace that stands for another node, which forwards.
func startRemoteInstance(t *testing.T, name string) DataPlaneBackend {
	t.Helper()
	otherNode := egresstest.StartListening(t, instanceProcessVariable, "other-node")
	processID := egresstest.StartListening(t, instanceProcessVariable, name)
	linkNamespace(t, "uplink", "192.0.2.1", otherNode, "192.0.2.2")
	egresstest.RunArguments(t, "ip", "route", "add", "10.100.9.0/24", "via", "192.0.2.2")
	egresstest.RunIn(t, otherNode,
		"ip link add down0 type veth peer name eth0 netns "+strconv.Itoa(processID),
		"ip addr add 10.100.9.1/24 dev down0", "ip link set down0 up",
		"sh -c echo${IFS}1>/proc/sys/net/ipv4/ip_forward")
	egresstest.RunIn(t, processID, "ip link set lo up", "ip addr add 10.100.9.2/24 dev eth0", "ip link set eth0 up",
		"ip route add default via 10.100.9.1")
	return DataPlaneBackend{Address: "10.100.9.2", Port: trafficPort}
}

// openConnection is a connection to the service address and the instance that answered it.
type openConnection struct {
	connection net.Conn      // connection is the client side.
	reader     *bufio.Reader // reader holds what the instance sent.
	instance   string        // instance is the name it answered with.
}

// connectService opens a connection to the service address and reads which instance answers.
func connectService() (*openConnection, error) {
	return connectFrom("", trafficPort)
}

// connectFrom is connectService from the node's address source, "" for any, to the port of the address.
func connectFrom(source string, port int) (*openConnection, error) {
	return connectTo(source, trafficServiceAddress, port)
}

// connectTo is connectFrom to any service address.
func connectTo(source, address string, port int) (*openConnection, error) {
	dialer := net.Dialer{Timeout: connectionTimeout}
	if source != "" {
		dialer.LocalAddr = &net.TCPAddr{IP: net.ParseIP(source)}
	}
	connection, dialError := dialer.Dial("tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	if dialError != nil {
		return nil, dialError
	}
	open := &openConnection{connection: connection, reader: bufio.NewReader(connection)}
	line, readError := open.readLine()
	if readError != nil {
		_ = connection.Close()
		return nil, readError
	}
	open.instance = line
	return open, nil
}

// readLine reads the next line of the instance within the connection timeout.
func (open *openConnection) readLine() (string, error) {
	if deadlineError := open.connection.SetDeadline(time.Now().Add(connectionTimeout)); deadlineError != nil {
		return "", deadlineError
	}
	line, readError := open.reader.ReadString('\n')
	return strings.TrimSuffix(line, "\n"), readError
}

// askService makes one new connection to the service address and returns the instance that answered it.
func askService() (string, error) {
	open, connectError := connectService()
	if connectError != nil {
		return "", connectError
	}
	return open.instance, open.connection.Close()
}

// trafficNode is a node with a running data plane and a service whose instances answer.
type trafficNode struct {
	newProvider func() DataPlaneProvider // newProvider builds the data plane under test.
	provider    DataPlaneProvider        // provider is the data plane that writes the rules.
	services    []ServiceVIPConfig       // services is the test service.
	routes      []RouteDataPlaneConfig   // routes are the gates in front of it.
	instances   []DataPlaneBackend       // instances are the running ones; the one named "a" comes first.
}

// writeRules is one agent pass.
func (node *trafficNode) writeRules(t *testing.T) {
	t.Helper()
	if passError := runFirewallPass(node.provider, node.services, node.routes); passError != nil {
		t.Fatalf("pass: %v", passError)
	}
}

// askAfterPasses makes count connections with a pass before each and counts the answers of each instance.
func (node *trafficNode) askAfterPasses(t *testing.T, count int) map[string]int {
	t.Helper()
	answers := make(map[string]int)
	for connectionNumber := range count {
		node.writeRules(t)
		instance, askError := askService()
		if askError != nil {
			t.Fatalf("connection %d failed: %v", connectionNumber, askError)
		}
		answers[instance]++
	}
	return answers
}

// rewriteContinuously writes the rules again and again, without pause, until the returned function is
// called, which says how many passes ran.
func (node *trafficNode) rewriteContinuously(t *testing.T) (passes *atomic.Int64, stop func()) {
	t.Helper()
	passes = &atomic.Int64{}
	ending, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-ending:
				return
			default:
			}
			if passError := runFirewallPass(node.provider, node.services, node.routes); passError != nil {
				t.Errorf("pass: %v", passError)
				return
			}
			passes.Add(1)
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() { close(ending) })
		<-ended
	}
	t.Cleanup(stop)
	return passes, stop
}

// openConnections opens count connections to the service address; they close with the test.
func openConnections(t *testing.T, count int) []*openConnection {
	t.Helper()
	connections := make([]*openConnection, 0, count)
	for connectionNumber := range count {
		open, connectError := connectService()
		if connectError != nil {
			t.Fatalf("connection %d: %v", connectionNumber, connectError)
		}
		t.Cleanup(func() { _ = open.connection.Close() })
		connections = append(connections, open)
	}
	return connections
}

// assertStillCarryData sends a line over each connection and wants it back from the same instance.
func assertStillCarryData(t *testing.T, connections []*openConnection) {
	t.Helper()
	for connectionNumber, open := range connections {
		sent := fmt.Sprintf("%s-%d", open.instance, connectionNumber)
		// The deadline is a point in time: the one set for the last read is over by now.
		if deadlineError := open.connection.SetDeadline(time.Now().Add(connectionTimeout)); deadlineError != nil {
			t.Fatal(deadlineError)
		}
		if _, writeError := io.WriteString(open.connection, sent+"\n"); writeError != nil {
			t.Fatalf("connection %d to %s: %v", connectionNumber, open.instance, writeError)
		}
		if received, readError := open.readLine(); readError != nil || received != sent {
			t.Fatalf("connection %d to %s: got %q, %v; want %q", connectionNumber, open.instance, received, readError, sent)
		}
	}
}

// newTrafficNode starts the instances of a service in this network and returns the node with its data plane.
// behindOtherNode says for each instance whether it is behind another node.
func newTrafficNode(t *testing.T, behindOtherNode []bool, newProvider func() DataPlaneProvider) *trafficNode {
	t.Helper()
	egresstest.RunArguments(t, "ip", "link", "set", "lo", "up")
	backends := make([]DataPlaneBackend, len(behindOtherNode))
	for index, remote := range behindOtherNode {
		name := string(rune('a' + index))
		if remote {
			backends[index] = startRemoteInstance(t, name)
		} else {
			backends[index] = startLocalInstance(t, name, index+1)
		}
	}
	return &trafficNode{newProvider: newProvider, provider: newProvider(), instances: backends,
		services: []ServiceVIPConfig{{ServiceName: "whoami", VirtualIP: trafficServiceAddress,
			Port: trafficPort, Backends: backends}}}
}

// onEveryFirewall runs the body as a subtest per data plane, each with a node in a network of its own.
func onEveryFirewall(t *testing.T, behindOtherNode []bool, body func(t *testing.T, node *trafficNode)) {
	t.Helper()
	providers := []struct {
		name        string
		newProvider func() DataPlaneProvider
	}{
		{"nftables", func() DataPlaneProvider { return NewNftablesDataPlane() }},
		{"iptables", func() DataPlaneProvider { return NewIptablesDataPlane() }},
	}
	for _, backend := range providers {
		t.Run(backend.name, func(t *testing.T) {
			if egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
				body(t, newTrafficNode(t, behindOtherNode, backend.newProvider))
			}
		})
	}
}
