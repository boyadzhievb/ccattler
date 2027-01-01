//go:build linux

// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// An instance that calls its own service (M384, spec service-traffic, "One instance" and "UDP"): a node with
// the instance behind a bridge port as the agent's configuration asks for it, and the real data planes.

package runtime

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// selfDatagramVariable makes a run of the test binary send datagrams to this address and count those that
// come back to it, on the port of the address.
const selfDatagramVariable = "CCATTLER_TEST_DATAGRAMS_TO_ITSELF"

const (
	selfServiceAddress = "10.200.0.1" // selfServiceAddress is the address of the test service.
	selfServicePort    = 80           // selfServicePort is the port of the service and of its instance.
	selfCallCount      = 10           // selfCallCount is how often the instance calls its service.
	selfDatagramWait   = time.Second  // selfDatagramWait bounds the wait for one datagram.
	selfDatagram       = "itself"     // selfDatagram is what the instance sends.
	// bridgeFilterSetting makes a packet inside a bridge pass the NAT rules, which rewrite the service address.
	bridgeFilterSetting = "/proc/sys/net/bridge/bridge-nf-call-iptables"
)

// sendDatagramsToItself sends datagrams to the service address from the instance that is the service, and
// prints how many of them the instance received, up to the first that is missing.
func sendDatagramsToItself(serviceAddress string) {
	listener, listenError := net.ListenPacket("udp4", ":"+strconv.Itoa(selfServicePort))
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	received := 0
	buffer := make([]byte, len(selfDatagram))
	for received < selfCallCount {
		sender, dialError := net.Dial("udp4", serviceAddress) //nolint:gosec // the test's own address
		if dialError != nil {
			break
		}
		_, writeError := sender.Write([]byte(selfDatagram))
		deadlineError := listener.SetReadDeadline(time.Now().Add(selfDatagramWait))
		if writeError != nil || deadlineError != nil {
			break
		}
		if _, _, readError := listener.ReadFrom(buffer); readError != nil {
			break
		}
		received++
		_ = sender.Close()
	}
	fmt.Print(received)
}

// configuredHairpinMode is what the agent's configuration asks of a container's bridge port.
func configuredHairpinMode(t *testing.T) string {
	t.Helper()
	if hairpin, _ := productionBridgePlugin(t, fakeNetworkName, egresstest.Subnet)["hairpinMode"].(bool); hairpin {
		return "on"
	}
	return "off"
}

// startSelfServingNode builds the node, gives the instance's bridge port the configured hairpin mode and
// writes the rules of its one-instance service. It skips where packets in a bridge pass no NAT rules.
func startSelfServingNode(t *testing.T, provider network.DataPlaneProvider, protocol string) *egresstest.Node {
	t.Helper()
	node := egresstest.StartNode(t)
	if setting, readError := os.ReadFile(bridgeFilterSetting); readError != nil || strings.TrimSpace(string(setting)) != "1" {
		t.Skipf("proves nothing without %s = 1 (module br_netfilter): %q %v", bridgeFilterSetting, setting, readError)
	}
	egresstest.Run(t, "ip link set dev veth5 type bridge_slave hairpin "+configuredHairpinMode(t))
	services := []network.ServiceVIPConfig{{ServiceName: "self", VirtualIP: selfServiceAddress, Port: selfServicePort,
		Protocol: protocol, Backends: []network.DataPlaneBackend{{Address: egresstest.Container, Port: selfServicePort}}}}
	mustSucceed(t, provider.ReconcileVIPDataPlane(context.Background(), services))
	return node
}

// TestInstanceReachesItselfThroughItsService: spec service-traffic, "One instance" and "UDP". A service with
// one instance answers that instance every time.
func TestInstanceReachesItselfThroughItsService(t *testing.T) {
	providers := []struct {
		name        string                           // name is the data plane.
		newProvider func() network.DataPlaneProvider // newProvider builds it.
	}{
		{"nftables", func() network.DataPlaneProvider { return network.NewNftablesDataPlane() }},
		{"iptables", func() network.DataPlaneProvider { return network.NewIptablesDataPlane() }},
	}
	probe := egresstest.EgressProbe + " && ip link add probe3 type dummy"
	serviceAddress := net.JoinHostPort(selfServiceAddress, strconv.Itoa(selfServicePort))
	for _, dataPlane := range providers {
		t.Run(dataPlane.name, func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, probe) {
				return
			}
			node := startSelfServingNode(t, dataPlane.newProvider(), "tcp")
			for call := range selfCallCount {
				if seen := node.Seen(t, egresstest.Container, selfServiceAddress); seen == egresstest.NoAnswer {
					t.Fatalf("call %d of the instance to its own service: %s", call+1, seen)
				}
			}
		})
		t.Run(dataPlane.name+"_udp", func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, probe) {
				return
			}
			node := startSelfServingNode(t, dataPlane.newProvider(), "udp")
			output, runError := node.ContainerProcess(egresstest.Container, selfDatagramVariable, serviceAddress).Output()
			mustSucceed(t, runError)
			if string(output) != strconv.Itoa(selfCallCount) {
				t.Errorf("the instance received %s of the datagrams it sent to its service, want %d", output, selfCallCount)
			}
		})
	}
}
