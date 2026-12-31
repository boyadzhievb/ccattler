// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Services, instances and addresses that change while connections are made, and nftables rules that are
// removed by hand or left by an earlier agent (M373, design D8), all with the real tools.

package network

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

const (
	churnCycles         = 60           // churnCycles is how often a churn test changes the services, at least.
	churnConnections    = 2000         // churnConnections is how many connections a churn test makes, at least.
	churnOpenCount      = 20           // churnOpenCount is how many connections a churn test holds open.
	churnOpenAttempts   = 200          // churnOpenAttempts bounds the opening until every instance holds one.
	askedPerPass        = 6            // askedPerPass is how many connections are checked after each change.
	secondVIPAddress    = "10.200.0.2" // secondVIPAddress is the address of a second service.
	udpServiceName      = "datagrams"  // udpServiceName shares its address and port with a TCP service.
	olderVersionChain   = "svc_OLDER"  // olderVersionChain is a chain of a service that no longer exists.
	olderVersionAddress = "10.200.0.9" // olderVersionAddress is the address of that service.
)

// keepConnecting makes new connections to each address without pause until stop, which reports failures.
func keepConnecting(t *testing.T, addresses ...string) (made *atomic.Int64, stop func()) {
	t.Helper()
	made = &atomic.Int64{}
	var failed atomic.Int64
	var firstFailure atomic.Pointer[string]
	var running sync.WaitGroup
	ending := make(chan struct{})
	for _, address := range addresses {
		running.Go(func() {
			for {
				select {
				case <-ending:
					return
				default:
				}
				open, connectError := connectTo("", address, trafficPort)
				made.Add(1)
				if connectError != nil {
					message := connectError.Error()
					failed.Add(1)
					firstFailure.CompareAndSwap(nil, &message)
					continue
				}
				_ = open.connection.Close()
			}
		})
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			close(ending)
			running.Wait()
			if failed.Load() != 0 {
				t.Errorf("%d of %d new connections failed, the first: %s", failed.Load(), made.Load(), *firstFailure.Load())
			}
		})
	}
	t.Cleanup(stop)
	return made, stop
}

// churn runs the change again and again until it ran often enough with enough connections made beside it.
func churn(t *testing.T, made *atomic.Int64, change func(cycle int)) (cycles int) {
	t.Helper()
	limit := time.Now().Add(rewriteTestLimit)
	for ; cycles < churnCycles || made.Load() < churnConnections; cycles++ {
		if time.Now().After(limit) || t.Failed() {
			t.Fatalf("%d changes and %d connections", cycles, made.Load())
		}
		change(cycles)
	}
	return cycles
}

// assertAnswersFrom makes count connections to the address and wants every answer from one of the backends.
func (node *trafficNode) assertAnswersFrom(t *testing.T, address string, count int, backends ...DataPlaneBackend) {
	t.Helper()
	for range count {
		open, connectError := connectTo("", address, trafficPort)
		if connectError != nil {
			t.Fatalf("%s: %v", address, connectError)
		}
		_ = open.connection.Close()
		// The instances are named in the order the node's first service lists them.
		index := int(open.instance[0] - 'a')
		if !slices.ContainsFunc(backends, func(backend DataPlaneBackend) bool { return backend == node.instances[index] }) {
			t.Fatalf("%s answered from instance %s, want one of %v", address, open.instance, backends)
		}
	}
}

// listTable returns the CCattler table as nft lists it.
func listTable(t *testing.T) string {
	t.Helper()
	return egresstest.RunArguments(t, "nft", "list", "table", "ip", nftablesTableName)
}

// sortedTable is the listing with its blocks and map entries in a fixed order: nft lists chains in the
// order they were created.
func sortedTable(t *testing.T) string {
	t.Helper()
	listing := strings.TrimSuffix(strings.TrimPrefix(listTable(t), "table ip cca {\n"), "\n}\n")
	blocks := strings.Split(listing, "\n\n")
	for index, block := range blocks {
		before, elements, holdsElements := strings.Cut(block, "elements = {")
		if !holdsElements {
			continue
		}
		entries, after, _ := strings.Cut(elements, "}")
		sorted := strings.Split(entries, ",")
		for position := range sorted {
			sorted[position] = strings.TrimSpace(sorted[position])
		}
		slices.Sort(sorted)
		blocks[index] = before + "elements = {" + strings.Join(sorted, ", ") + "}" + after
	}
	slices.Sort(blocks)
	return strings.Join(blocks, "\n\n")
}

// wantedTable is what a new data plane writes for the node's services and gates into an empty table. It
// replaces the table the node has.
func (node *trafficNode) wantedTable(t *testing.T) string {
	t.Helper()
	if passError := runFirewallPass(NewNftablesDataPlane(), node.services, node.routes); passError != nil {
		t.Fatal(passError)
	}
	return sortedTable(t)
}

// assertNothingLeft wants neither the service's chain nor its address in the table.
func assertNothingLeft(t *testing.T, service ServiceVIPConfig) {
	t.Helper()
	listing := listTable(t)
	for _, left := range []string{hashedFirewallName(nftablesServiceChainPrefix, service.ServiceName), service.VirtualIP + " "} {
		if strings.Contains(listing, left) {
			t.Fatalf("service %s left %q:\n%s", service.ServiceName, left, listing)
		}
	}
}

// onNftables runs the body as the subtest "nftables" with a node of three instances, one behind another node.
func onNftables(t *testing.T, body func(t *testing.T, node *trafficNode)) {
	t.Helper()
	t.Run("nftables", func(t *testing.T) {
		if egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
			body(t, newTrafficNode(t, []bool{false, false, true}, func() DataPlaneProvider { return NewNftablesDataPlane() }))
		}
	})
}

// extraService returns the number-th further service, at an address of its own.
func (node *trafficNode) extraService(number int, backends []DataPlaneBackend) ServiceVIPConfig {
	return ServiceVIPConfig{ServiceName: fmt.Sprintf("other-%d", number), VirtualIP: fmt.Sprintf("10.200.0.%d", number+2),
		Port: trafficPort, Backends: backends}
}

// TestServiceChangesUnderTraffic: other services come and go and one service never notices (spec "Services
// come and go under traffic").
func TestServiceChangesUnderTraffic(t *testing.T) {
	onNftables(t, func(t *testing.T, node *trafficNode) {
		kept := node.services[0]
		node.writeRules(t)
		connections := openConnections(t, churnOpenCount)
		made, stop := keepConnecting(t, kept.VirtualIP, kept.VirtualIP)
		cycles := churn(t, made, func(cycle int) {
			// Every fourth added service is scaled to zero before it goes.
			first := node.extraService(cycle%3, node.instances[cycle%3:cycle%3+1])
			second := node.extraService(3+cycle%2, node.instances)
			node.services = []ServiceVIPConfig{kept, first, second}
			node.writeRules(t)
			node.assertAnswersFrom(t, first.VirtualIP, askedPerPass, first.Backends...)
			node.assertAnswersFrom(t, second.VirtualIP, askedPerPass, second.Backends...)
			if cycle%4 == 0 {
				first.Backends = nil
				node.services = []ServiceVIPConfig{kept, first, second}
				node.writeRules(t)
				if listing := listTable(t); strings.Contains(listing, first.VirtualIP+" ") {
					t.Fatalf("a service without instances keeps its entry:\n%s", listing)
				}
			}
			node.services = []ServiceVIPConfig{kept}
			node.writeRules(t)
			assertNothingLeft(t, first)
			assertNothingLeft(t, second)
			assertStillCarryData(t, connections)
		})
		stop()
		t.Logf("%d changes, %d connections beside them", cycles, made.Load())
	})
}

// openOnEveryInstance holds connections open until each instance of the node has one.
func (node *trafficNode) openOnEveryInstance(t *testing.T) []*openConnection {
	t.Helper()
	connections := openConnections(t, churnOpenCount)
	holding := make(map[string]bool)
	for _, open := range connections {
		holding[open.instance] = true
	}
	for attempt := 0; len(holding) < len(node.instances); attempt++ {
		if attempt == churnOpenAttempts {
			t.Fatalf("only %v hold connections", holding)
		}
		open := openConnections(t, 1)[0]
		connections, holding[open.instance] = append(connections, open), true
	}
	return connections
}

// TestInstanceChangesUnderTraffic: instances leave a service and join it again while connections are made
// and held (spec "Instances come and go under traffic").
func TestInstanceChangesUnderTraffic(t *testing.T) {
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		changing := node.services[0]
		steady := ServiceVIPConfig{ServiceName: "steady", VirtualIP: secondVIPAddress, Port: trafficPort, Backends: node.instances}
		node.services = []ServiceVIPConfig{changing, steady}
		node.writeRules(t)
		connections := node.openOnEveryInstance(t)
		made, stop := keepConnecting(t, changing.VirtualIP, steady.VirtualIP)
		cycles := churn(t, made, func(cycle int) {
			// Without one instance, then with all, and every fifth time with one alone.
			backends := slices.Delete(slices.Clone(node.instances), cycle%3, cycle%3+1)
			if cycle%5 == 0 {
				backends = node.instances[cycle%3 : cycle%3+1]
			}
			for _, wanted := range [][]DataPlaneBackend{backends, node.instances} {
				changing.Backends = wanted
				node.services = []ServiceVIPConfig{changing, steady}
				node.writeRules(t)
				node.assertAnswersFrom(t, changing.VirtualIP, askedPerPass, wanted...)
				assertStillCarryData(t, connections)
			}
		})
		stop()
		t.Logf("%d changes, %d connections beside them", cycles, made.Load())
	})
}

// TestAddressMovesToAnotherTarget: an address goes to another service or gate and only that address changes
// (spec "An address goes to another service or gate").
func TestAddressMovesToAnotherTarget(t *testing.T) {
	onNftables(t, func(t *testing.T, node *trafficNode) {
		first, second, third := node.instances[:1], node.instances[1:2], node.instances[2:]
		web := ServiceVIPConfig{ServiceName: "web", VirtualIP: trafficServiceAddress, Port: trafficPort, Backends: first}
		api := ServiceVIPConfig{ServiceName: "api", VirtualIP: secondVIPAddress, Port: trafficPort, Backends: second}
		node.services = []ServiceVIPConfig{web, api}
		node.writeRules(t)

		web.VirtualIP, api.VirtualIP = secondVIPAddress, trafficServiceAddress
		node.services = []ServiceVIPConfig{web, api}
		node.writeRules(t)
		node.assertAnswersFrom(t, trafficServiceAddress, askedPerPass, second...)
		node.assertAnswersFrom(t, secondVIPAddress, askedPerPass, first...)

		shop := ServiceVIPConfig{ServiceName: "shop", VirtualIP: trafficServiceAddress, Port: trafficPort, Backends: third}
		node.services = []ServiceVIPConfig{web, shop}
		node.writeRules(t)
		node.assertAnswersFrom(t, trafficServiceAddress, askedPerPass, third...)
		node.assertAnswersFrom(t, secondVIPAddress, askedPerPass, first...)
		if listing := listTable(t); strings.Contains(listing, hashedFirewallName(nftablesServiceChainPrefix, "api")) {
			t.Fatalf("the old chain is left:\n%s", listing)
		}

		gate := RouteDataPlaneConfig{RouteName: "public", ServiceName: "shop", VirtualIP: trafficServiceAddress,
			Port: trafficPort, StickyMethod: "source-ip", Backends: second}
		node.routes = []RouteDataPlaneConfig{gate}
		node.writeRules(t)
		node.assertAnswersFrom(t, trafficServiceAddress, askedPerPass, second...)
		node.assertAnswersFrom(t, secondVIPAddress, askedPerPass, first...)
		node.routes = nil
		node.writeRules(t)
		node.assertAnswersFrom(t, trafficServiceAddress, askedPerPass, third...)
		if listing := listTable(t); strings.Contains(listing, hashedFirewallName(nftablesRouteChainPrefix, "public")) {
			t.Fatalf("the gate's chain is left:\n%s", listing)
		}
		node.assertProtocolsApart(t, web, second)
	})
}

// assertProtocolsApart puts a UDP service on the TCP service's address and port and takes it away again.
func (node *trafficNode) assertProtocolsApart(t *testing.T, stream ServiceVIPConfig, datagramBackends []DataPlaneBackend) {
	t.Helper()
	datagrams := ServiceVIPConfig{ServiceName: udpServiceName, VirtualIP: stream.VirtualIP, Port: stream.Port,
		Protocol: "udp", Backends: datagramBackends}
	node.services = []ServiceVIPConfig{stream, datagrams}
	node.writeRules(t)
	node.assertAnswersFrom(t, stream.VirtualIP, askedPerPass, stream.Backends...)
	socket, dialError := net.Dial("udp4", net.JoinHostPort(stream.VirtualIP, fmt.Sprint(stream.Port)))
	if dialError != nil {
		t.Fatal(dialError)
	}
	defer func() { _ = socket.Close() }()
	if instance, askError := askDatagram(socket); askError != nil || instance != "b" {
		t.Fatalf("the datagram was answered by %q, %v; want b", instance, askError)
	}
	node.services = []ServiceVIPConfig{stream}
	node.writeRules(t)
	node.assertAnswersFrom(t, stream.VirtualIP, askedPerPass, stream.Backends...)
	if listing := listTable(t); strings.Contains(listing, ". udp .") {
		t.Fatalf("the datagram entry is left:\n%s", listing)
	}
}

// handDeletions remove or change a part of the service's rules, as something outside CCattler would.
var handDeletions = map[string]func(t *testing.T, service ServiceVIPConfig){
	"table": func(t *testing.T, _ ServiceVIPConfig) {
		egresstest.RunArguments(t, "nft", "delete", "table", "ip", nftablesTableName)
	},
	"rules": func(t *testing.T, service ServiceVIPConfig) {
		egresstest.RunArguments(t, "nft", "flush", "chain", "ip", nftablesTableName,
			hashedFirewallName(nftablesServiceChainPrefix, service.ServiceName))
	},
	"map entry": func(t *testing.T, service ServiceVIPConfig) {
		egresstest.RunArguments(t, "nft", "delete", "element", "ip", nftablesTableName, nftablesVIPDispatchMap,
			"{ "+service.VirtualIP+" . tcp . 80 }")
	},
	"changed map entry": func(t *testing.T, service ServiceVIPConfig) {
		egresstest.RunArguments(t, "nft", "delete", "element", "ip", nftablesTableName, nftablesVIPDispatchMap,
			"{ "+service.VirtualIP+" . tcp . 80 }")
		egresstest.RunArguments(t, "nft", "add", "element", "ip", nftablesTableName, nftablesVIPDispatchMap,
			"{ "+service.VirtualIP+" . tcp . 80 : drop }")
	},
}

// TestDeletedPartsComeBack: the next pass gives exactly the wanted rules, also when the service whose parts
// were deleted is gone by then (spec "Table, chain, rule or map entry deleted by hand").
func TestDeletedPartsComeBack(t *testing.T) {
	for part, remove := range handDeletions {
		for _, serviceRemoved := range []bool{false, true} {
			name := part
			if serviceRemoved {
				name += " of a removed service"
			}
			t.Run(name, func(t *testing.T) {
				if egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
					assertHealed(t, remove, serviceRemoved)
				}
			})
		}
	}
}

// assertHealed writes two services, damages the first one's rules, and compares what the next pass leaves.
func assertHealed(t *testing.T, remove func(*testing.T, ServiceVIPConfig), serviceRemoved bool) {
	t.Helper()
	node := newTrafficNode(t, []bool{false, false, true}, func() DataPlaneProvider { return NewNftablesDataPlane() })
	damaged := node.services[0]
	kept := node.extraService(0, node.instances[1:])
	node.services = []ServiceVIPConfig{damaged, kept}
	node.writeRules(t)
	node.writeRules(t)
	readForeign := addForeignRules(t)
	before := readForeign()
	remove(t, damaged)
	if serviceRemoved {
		node.services = []ServiceVIPConfig{kept}
	}

	node.writeRules(t)

	healed := sortedTable(t)
	for _, service := range node.services {
		node.assertAnswersFrom(t, service.VirtualIP, askedPerPass, service.Backends...)
	}
	if after := readForeign(); after != before {
		t.Errorf("foreign rules changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if wanted := node.wantedTable(t); healed != wanted {
		t.Errorf("the pass left:\n%s\nwanted:\n%s", healed, wanted)
	}
}

// olderVersionTable is a table as an agent before M373 wrote it, with a service that no longer exists.
const olderVersionTable = `table ip cca {
    map vip_dispatch {
        type ipv4_addr . inet_proto . inet_service : verdict
    }
    chain prerouting {
        type nat hook prerouting priority -100; policy accept;
        ip daddr . ip protocol . th dport vmap @vip_dispatch
    }
    chain container_isolation {
        type filter hook input priority 0; policy accept;
        iifname "cca0" tcp dport { 2379, 2380 } counter drop
    }
    chain ` + olderVersionChain + ` {
        meta l4proto tcp dnat to numgen inc mod 2 map { 0 : 10.100.8.2 . 80, 1 : 10.100.8.3 . 80 }
    }
}
add element ip cca vip_dispatch { ` + olderVersionAddress + ` . tcp . 80 : goto ` + olderVersionChain + ` }
`

// TestFirstPassReplacesAnOlderTable: a new agent leaves exactly its own rules (spec "Agent restart").
func TestFirstPassReplacesAnOlderTable(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
		return
	}
	node := newTrafficNode(t, []bool{false, false, true}, func() DataPlaneProvider { return NewNftablesDataPlane() })
	if applyError := applyNftablesRuleset(olderVersionTable); applyError != nil {
		t.Fatal(applyError)
	}

	node.writeRules(t)

	written := sortedTable(t)
	for _, left := range []string{olderVersionChain, olderVersionAddress, "numgen inc"} {
		if strings.Contains(written, left) {
			t.Errorf("the older table left %q:\n%s", left, written)
		}
	}
	node.assertAnswersFrom(t, trafficServiceAddress, askedPerPass, node.instances...)
	if wanted := node.wantedTable(t); written != wanted {
		t.Errorf("the first pass left:\n%s\nwanted:\n%s", written, wanted)
	}
}
