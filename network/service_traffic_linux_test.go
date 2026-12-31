// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Spec service-traffic (M373): new connections are spread over all instances of a service.

package network

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// TestConnectionsSpreadWhilePassesRun: with little traffic, a pass before every connection, each of three
// instances gets its share (spec "Little traffic"; the bounds are 5.5 standard deviations from 100).
func TestConnectionsSpreadWhilePassesRun(t *testing.T) {
	const connectionCount, lowestShare, highestShare = 300, 55, 145
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		answers := node.askAfterPasses(t, connectionCount)
		t.Logf("answers: %v", answers)
		for _, name := range []string{"a", "b", "c"} {
			if answers[name] < lowestShare || answers[name] > highestShare {
				t.Errorf("instance %s got %d of %d connections, want %d to %d: %v",
					name, answers[name], connectionCount, lowestShare, highestShare, answers)
			}
		}
	})
}

// TestRemoteInstanceAnswersAfterRestart: one request after each pass of a newly started network setup reaches
// the instance behind another node, as the failed E2E check asked (spec "One request per pass").
func TestRemoteInstanceAnswersAfterRestart(t *testing.T) {
	const passLimit = 15
	onEveryFirewall(t, []bool{false, true}, func(t *testing.T, node *trafficNode) {
		node.writeRules(t) // the rules the agent left behind
		node.provider = node.newProvider()
		var answers []string
		for range passLimit {
			node.writeRules(t)
			instance, askError := askService()
			if askError != nil {
				t.Fatalf("after %v: %v", answers, askError)
			}
			answers = append(answers, instance)
			if instance == "b" {
				t.Logf("answers: %v", answers)
				return
			}
		}
		t.Errorf("the instance behind the other node never answered in %d passes: %v", passLimit, answers)
	})
}

// TestOpenConnectionSurvivesPasses: writing the rules again moves no open connection (spec "Open connection").
func TestOpenConnectionSurvivesPasses(t *testing.T) {
	const connectionCount, passCount = 20, 10
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		node.writeRules(t)
		connections := openConnections(t, connectionCount)
		for range passCount {
			node.writeRules(t)
			assertStillCarryData(t, connections)
		}
	})
}

// addForeignRules writes a table and a chain of another owner and returns how to read them.
func addForeignRules(t *testing.T) func() string {
	t.Helper()
	egresstest.RunArguments(t, "nft", "add", "table", "ip", "foreign")
	egresstest.RunArguments(t, "nft", "add", "chain", "ip", "foreign", "keep", "{ type filter hook input priority 10; }")
	egresstest.RunArguments(t, "nft", "add", "rule", "ip", "foreign", "keep", "tcp", "dport", "9999", "drop")
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-N", "FOREIGN")
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-A", "FOREIGN", "-p", "tcp", "--dport", "9998", "-j", "RETURN")
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-A", "OUTPUT", "-p", "tcp", "--dport", "9998", "-j", "FOREIGN")
	return func() string {
		return egresstest.RunArguments(t, "nft", "list", "table", "ip", "foreign") + egresstest.RunArguments(t, "iptables", "-t", "nat", "-S", "FOREIGN")
	}
}

// removeServiceRules removes the service's rules from the node by hand, as something outside CCattler would.
func removeServiceRules(t *testing.T, node *trafficNode) {
	t.Helper()
	if _, usesNftables := node.provider.(*NftablesDataPlane); usesNftables {
		egresstest.RunArguments(t, "nft", "delete", "table", "ip", nftablesTableName)
		return
	}
	chainName := hashedFirewallName(iptablesServiceChainPrefix, node.services[0].ServiceName)
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-D", iptablesMainChain, "-d", trafficServiceAddress+"/32",
		"-p", "tcp", "--dport", fmt.Sprint(trafficPort), "-j", chainName)
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-F", chainName)
	egresstest.RunArguments(t, "iptables", "-t", "nat", "-X", chainName)
}

// TestRemovedServiceRulesComeBack: the next pass restores removed rules, spreading and without harm to open
// connections or to firewall rules of others (spec "Rules removed by hand").
func TestRemovedServiceRulesComeBack(t *testing.T) {
	const openCount, connectionCount = 10, 60
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		node.writeRules(t)
		readForeign := addForeignRules(t)
		before := readForeign()
		connections := openConnections(t, openCount)
		removeServiceRules(t, node)
		if instance, askError := askService(); askError == nil {
			t.Fatalf("instance %s still answers: the rules were not removed", instance)
		}

		answers := node.askAfterPasses(t, connectionCount)

		if len(answers) != len(node.services[0].Backends) {
			t.Errorf("not all instances answer after the rules came back: %v", answers)
		}
		assertStillCarryData(t, connections)
		if after := readForeign(); after != before {
			t.Errorf("foreign rules changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}

// openDatagramSockets opens count UDP sockets to the service address.
func openDatagramSockets(t *testing.T, count int) []net.Conn {
	t.Helper()
	sockets := make([]net.Conn, count)
	for index := range sockets {
		socket, dialError := net.Dial("udp4", net.JoinHostPort(trafficServiceAddress, strconv.Itoa(trafficPort)))
		if dialError != nil {
			t.Fatal(dialError)
		}
		t.Cleanup(func() { _ = socket.Close() })
		sockets[index] = socket
	}
	return sockets
}

// askDatagram sends one datagram over the socket and returns the instance that answered it.
func askDatagram(socket net.Conn) (string, error) {
	if deadlineError := socket.SetDeadline(time.Now().Add(connectionTimeout)); deadlineError != nil {
		return "", deadlineError
	}
	if _, writeError := socket.Write([]byte("who")); writeError != nil {
		return "", writeError
	}
	received := make([]byte, datagramLimit)
	length, readError := socket.Read(received)
	return string(received[:length]), readError
}

// TestUDPSocketsSpreadAndStay: the datagrams of a socket stay with one instance while the rules are
// rewritten, and the sockets are spread over all instances (spec "UDP").
func TestUDPSocketsSpreadAndStay(t *testing.T) {
	const socketCount, datagramsPerSocket, lowestShare, highestShare, minimumPasses = 300, 5, 55, 145, 10
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		node.services[0].Protocol = "udp"
		node.writeRules(t)
		sockets := openDatagramSockets(t, socketCount)
		passes, stop := node.rewriteContinuously(t)
		instances := make([]string, socketCount)
		answers := make(map[string]int)
		for datagram := 0; datagram < datagramsPerSocket || passes.Load() < minimumPasses; datagram++ {
			for index, socket := range sockets {
				instance, askError := askDatagram(socket)
				if askError != nil {
					t.Fatalf("datagram %d of socket %d: %v", datagram, index, askError)
				}
				if datagram == 0 {
					instances[index] = instance
					answers[instance]++
				} else if instance != instances[index] {
					t.Fatalf("datagram %d of socket %d went to %s, the first to %s", datagram, index, instance, instances[index])
				}
			}
		}
		stop()
		t.Logf("sockets per instance: %v, %d passes", answers, passes.Load())
		for _, name := range []string{"a", "b", "c"} {
			if answers[name] < lowestShare || answers[name] > highestShare {
				t.Errorf("instance %s has %d of %d sockets, want %d to %d", name, answers[name], socketCount,
					lowestShare, highestShare)
			}
		}
	})
}

// TestNoConnectionFailsDuringRewrites: no new connection meets a missing or half written rule (spec
// "Connections during rewrites").
func TestNoConnectionFailsDuringRewrites(t *testing.T) {
	const connectionCount, minimumPasses = 5000, 25
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		node.writeRules(t)
		passes, stop := node.rewriteContinuously(t)
		made, failed := 0, 0
		var firstFailure error
		limit := time.Now().Add(rewriteTestLimit)
		for ; made < connectionCount || passes.Load() < minimumPasses; made++ {
			if time.Now().After(limit) || t.Failed() {
				t.Fatalf("%d passes after %d connections", passes.Load(), made)
			}
			if _, askError := askService(); askError != nil {
				failed++
				firstFailure = cmp.Or(firstFailure, askError)
			}
		}
		stop()
		t.Logf("%d connections, %d passes, %d failed", made, passes.Load(), failed)
		if failed != 0 {
			t.Errorf("%d of %d connections failed, the first: %v", failed, made, firstFailure)
		}
	})
}

const (
	rewriteTestLimit  = 40 * time.Second // rewriteTestLimit bounds the connections made during rewrites.
	stickyClientCount = 20               // stickyClientCount is how many clients the sticky tests use.
	otherGatePort     = 8080             // otherGatePort is a gate's port that the service's jump does not cover.
)

// addStickyClients gives the node an address per client and returns them.
func addStickyClients(t *testing.T) []string {
	t.Helper()
	clients := make([]string, stickyClientCount)
	for index := range clients {
		clients[index] = fmt.Sprintf("10.201.0.%d", index+1)
		egresstest.RunArguments(t, "ip", "addr", "add", clients[index]+"/32", "dev", "lo")
	}
	return clients
}

// putStickyGate puts a source-ip sticky gate with the backends in front of the service.
func (node *trafficNode) putStickyGate(port int, backends []DataPlaneBackend) {
	node.routes = []RouteDataPlaneConfig{{RouteName: "public", ServiceName: node.services[0].ServiceName,
		VirtualIP: trafficServiceAddress, Port: port, StickyMethod: "source-ip", Backends: backends}}
}

// askAsClient makes one new connection from the client's address to the gate and returns the instance.
func askAsClient(t *testing.T, client string, port int) string {
	t.Helper()
	open, connectError := connectFrom(client, port)
	if connectError != nil {
		t.Fatalf("client %s: %v", client, connectError)
	}
	if closeError := open.connection.Close(); closeError != nil {
		t.Fatal(closeError)
	}
	return open.instance
}

// placeClients returns the instance each client reaches now.
func placeClients(t *testing.T, clients []string, port int) map[string]string {
	t.Helper()
	places := make(map[string]string, len(clients))
	for _, client := range clients {
		places[client] = askAsClient(t, client, port)
	}
	return places
}

// TestStickyClientsStayThroughPasses: a client a sticky gate has placed stays with its instance however often
// the rules are written (spec "Rewrites between connections"). nftables reaches a gate only on the
// service's port; iptables is tried on another, where the gate's own chain decides.
func TestStickyClientsStayThroughPasses(t *testing.T) {
	const roundCount = 10
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		port := trafficPort
		if _, usesIptables := node.provider.(*IptablesDataPlane); usesIptables {
			port = otherGatePort
		}
		node.putStickyGate(port, node.services[0].Backends)
		clients := addStickyClients(t)
		node.writeRules(t)
		places := placeClients(t, clients, port)
		for round := 1; round < roundCount; round++ {
			node.writeRules(t)
			// Another client begins each round, and every second round runs backwards.
			order := slices.Concat(clients[round:], clients[:round])
			if round%2 == 1 {
				slices.Reverse(order)
			}
			for _, client := range order {
				if instance := askAsClient(t, client, port); instance != places[client] {
					t.Fatalf("round %d: client %s moved from %s to %s", round, client, places[client], instance)
				}
			}
		}
		if used := slices.Compact(slices.Sorted(maps.Values(places))); len(used) < 2 {
			t.Errorf("all clients are on one instance: %v", places)
		}
	})
}

// TestStickyClientsStayWhenInstancesChange: adding or removing an instance of a gate moves no client whose
// own instance remains (spec "Another instance is removed or added").
func TestStickyClientsStayWhenInstancesChange(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
		return
	}
	node := newTrafficNode(t, []bool{false, false, true}, func() DataPlaneProvider { return NewIptablesDataPlane() })
	backends := node.services[0].Backends
	clients := addStickyClients(t)
	node.putStickyGate(otherGatePort, backends[:2])
	node.writeRules(t)
	places := placeClients(t, clients, otherGatePort)

	// The new instance comes first, so every other one changes its position in the list.
	node.putStickyGate(otherGatePort, []DataPlaneBackend{backends[2], backends[0], backends[1]})
	node.writeRules(t)
	for client, instance := range placeClients(t, clients, otherGatePort) {
		if instance != places[client] {
			t.Errorf("an instance was added: client %s moved from %s to %s", client, places[client], instance)
		}
	}

	node.putStickyGate(otherGatePort, []DataPlaneBackend{backends[1], backends[2]})
	node.writeRules(t)
	after := placeClients(t, clients, otherGatePort)
	removed := 0
	for client, instance := range after {
		switch {
		case places[client] == "a":
			removed++
			if instance == "a" {
				t.Errorf("client %s still reaches the removed instance", client)
			}
		case instance != places[client]:
			t.Errorf("another instance was removed: client %s moved from %s to %s", client, places[client], instance)
		}
	}
	if removed == 0 {
		t.Fatalf("no client was on the removed instance: %v", places)
	}
	node.writeRules(t)
	for client, instance := range placeClients(t, clients, otherGatePort) {
		if instance != after[client] {
			t.Errorf("client %s did not stay with its new instance %s, got %s", client, after[client], instance)
		}
	}
}

// refusingTool stands for iptables and iptables-restore and makes the real one refuse whatever names the
// marked address: the command gets an unknown match, the input a rule with one.
const refusingTool = `#!/bin/sh
name=${0##*/}
if [ "$name" = iptables-restore ]; then
	while IFS= read -r line; do
		case "$line" in *MARKED*) echo "$line -m nosuchmatch" ;; *) echo "$line" ;; esac
	done | REAL "$@"
	exit $?
fi
case "$*" in *MARKED*) exec REAL "$@" -m nosuchmatch ;; esac
exec REAL "$@"
`

// refuseRulesNaming puts stand-ins before the real tools that refuse the rules naming the address.
func refuseRulesNaming(t *testing.T, address string) {
	t.Helper()
	directory := t.TempDir()
	for _, name := range []string{"iptables", "iptables-restore"} {
		real, lookupError := exec.LookPath(name)
		if lookupError != nil {
			t.Fatal(lookupError)
		}
		script := strings.ReplaceAll(strings.ReplaceAll(refusingTool, "MARKED", address), "REAL", real)
		if writeError := os.WriteFile(filepath.Join(directory, name), []byte(script), 0o700); writeError != nil { //nolint:gosec // an executable stand-in
			t.Fatal(writeError)
		}
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// refusedServices returns two services with one instance each in the numbered subnet.
func refusedServices(subnet int) []ServiceVIPConfig {
	services := []ServiceVIPConfig{namedService("api", 1), namedService("web", 2)}
	for index := range services {
		services[index].Backends = []DataPlaneBackend{{Address: fmt.Sprintf("10.100.%d.%d", subnet, index+1), Port: 80}}
	}
	return services
}

// assertRefusedKeepsItsRules runs a pass whose new rules for "api" are refused and reads the chains.
func assertRefusedKeepsItsRules(t *testing.T, provider *IptablesDataPlane, refuse func(), rulesOf func(string) string) {
	t.Helper()
	apiChain := hashedFirewallName(iptablesServiceChainPrefix, "api")
	webChain := hashedFirewallName(iptablesServiceChainPrefix, "web")
	if passError := provider.ReconcileVIPDataPlane(context.Background(), refusedServices(1)); passError != nil {
		t.Fatal(passError)
	}
	before := rulesOf(apiChain)
	refuse()
	passError := provider.ReconcileVIPDataPlane(context.Background(), refusedServices(2))
	if passError == nil || !strings.Contains(passError.Error(), apiChain) {
		t.Errorf("error %v, want one that names the chain %s", passError, apiChain)
	}
	if after := rulesOf(apiChain); after != before || !strings.Contains(after, "10.100.1.1:80") {
		t.Errorf("the refused chain changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if rules := rulesOf(webChain); !strings.Contains(rules, "10.100.2.2:80") || strings.Contains(rules, "10.100.1.2:80") {
		t.Errorf("the other service's chain is not the new one:\n%s", rules)
	}
}

// TestRefusedChainKeepsItsRules: new rules that are refused leave the chain as it was (spec "A rewrite
// fails"), with a stand-in everywhere and with the real tools where a private network is allowed.
func TestRefusedChainKeepsItsRules(t *testing.T) {
	t.Run("stand-in", func(t *testing.T) {
		fake := newNatTable(t)
		assertRefusedKeepsItsRules(t, NewIptablesDataPlane(),
			func() { fake.set(t, "fail", "-A .*10.100.2.1:") },
			func(chain string) string { return strings.Join(fake.natRules(chain), "\n") })
	})
	t.Run("real", func(t *testing.T) {
		if !egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
			return
		}
		egresstest.RunArguments(t, "ip", "link", "set", "lo", "up")
		assertRefusedKeepsItsRules(t, NewIptablesDataPlane(),
			func() { refuseRulesNaming(t, "10.100.2.1:80") },
			func(chain string) string { return egresstest.RunArguments(t, "iptables", "-t", "nat", "-S", chain) })
	})
}

// ruleBackends returns count backends with distinct addresses.
func ruleBackends(count int) []DataPlaneBackend {
	backends := make([]DataPlaneBackend, count)
	for index := range backends {
		backends[index] = DataPlaneBackend{Address: fmt.Sprintf("10.100.%d.2", index+1), Port: trafficPort}
	}
	return backends
}

// randomMatches are the iptables matches that give each of count instances the same share: the i-th rule
// takes one of the instances still left, the last rule takes the rest.
var randomMatches = map[int][]string{
	1: {""},
	2: {"0.5000000000", ""},
	3: {"0.3333333333", "0.5000000000", ""},
	7: {"0.1428571429", "0.1666666667", "0.2000000000", "0.2500000000", "0.3333333333", "0.5000000000", ""},
}

// expectedRule is the iptables rule of a chain for the backend with the probability, "" for none.
func expectedRule(chainName, probability, extraMatch string, backend DataPlaneBackend) string {
	rule := "-A " + chainName + " -p tcp "
	if probability != "" {
		rule += "-m statistic --mode random --probability " + probability + " "
	}
	return rule + extraMatch + fmt.Sprintf("-j DNAT --to-destination %s:%d", backend.Address, backend.Port)
}

// chainRules returns the rules of one chain of the fake nat table.
func chainRules(fake *fakeFirewall, chainName string) []string {
	var rules []string
	for _, rule := range fake.lines("nat") {
		if strings.HasPrefix(rule, "-A "+chainName+" ") {
			rules = append(rules, rule)
		}
	}
	return rules
}

// TestServiceRulesChooseAtRandom: the written rules hold no counter and give equal shares (spec "Rules hold
// no counter"). It needs no namespace.
func TestServiceRulesChooseAtRandom(t *testing.T) {
	for _, count := range []int{1, 2, 3, 7} {
		services := []ServiceVIPConfig{{ServiceName: "web", VirtualIP: trafficServiceAddress, Port: trafficPort,
			Backends: ruleBackends(count)}}
		t.Run(fmt.Sprintf("nftables-%d", count), func(t *testing.T) {
			ruleset := NewNftablesDataPlane().buildVIPRuleset(services, map[string]bool{}, map[string]bool{}, nftablesRouteChains{})
			var wanted strings.Builder
			fmt.Fprintf(&wanted, "chain %s {\n", hashedFirewallName(nftablesServiceChainPrefix, "web"))
			for index, backend := range services[0].Backends {
				matched := ""
				if index < count-1 {
					matched = fmt.Sprintf("numgen random mod %d 0 ", count-index)
				}
				fmt.Fprintf(&wanted, "        meta l4proto tcp %sdnat to %s:%d\n", matched, backend.Address, backend.Port)
			}
			wanted.WriteString("    }")
			if !strings.Contains(ruleset, wanted.String()) || strings.Contains(ruleset, "numgen inc") {
				t.Errorf("want %q and no counter:\n%s", wanted.String(), ruleset)
			}
		})
		t.Run(fmt.Sprintf("iptables-%d", count), func(t *testing.T) {
			fake := newNatTable(t)
			if passError := NewIptablesDataPlane().ReconcileVIPDataPlane(context.Background(), services); passError != nil {
				t.Fatal(passError)
			}
			chainName := hashedFirewallName(iptablesServiceChainPrefix, "web")
			var wanted []string
			for index, probability := range randomMatches[count] {
				wanted = append(wanted, expectedRule(chainName, probability, "", services[0].Backends[index]))
			}
			if rules := chainRules(fake, chainName); !slices.Equal(rules, wanted) {
				t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(wanted, "\n"))
			}
		})
	}
}

// TestStickyFirstChoiceIsRandom: a source-ip sticky gate on iptables keeps a remembered client first, and
// gives a new one an instance at random with equal shares (spec "First choice of a sticky gate").
func TestStickyFirstChoiceIsRandom(t *testing.T) {
	fake := newNatTable(t)
	backends := ruleBackends(3)
	route := RouteDataPlaneConfig{RouteName: "public", ServiceName: "web", VirtualIP: trafficServiceAddress,
		Port: trafficPort, StickyMethod: "source-ip", Backends: backends}
	if passError := NewIptablesDataPlane().ReconcileRouteDataPlane(context.Background(), []RouteDataPlaneConfig{route}); passError != nil {
		t.Fatal(passError)
	}
	chainName := hashedFirewallName(iptablesRouteChainPrefix, "public")
	// A client list is named after the gate and the instance's address and port (D6), so that it means the
	// same instance in every pass; until then it was named after the instance's position.
	listOf := func(backend DataPlaneBackend) string {
		return hashedFirewallName(recentListPrefix, fmt.Sprintf("public\x00%s:%d", backend.Address, backend.Port))
	}
	var wanted []string
	for _, backend := range backends {
		remembered := fmt.Sprintf("-m recent --name %s --rcheck --seconds 1800 ", listOf(backend))
		wanted = append(wanted, expectedRule(chainName, "", remembered, backend))
	}
	for index, backend := range backends {
		remember := fmt.Sprintf("-m recent --name %s --set ", listOf(backend))
		wanted = append(wanted, expectedRule(chainName, randomMatches[len(backends)][index], remember, backend))
	}
	if rules := chainRules(fake, chainName); !slices.Equal(rules, wanted) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(wanted, "\n"))
	}
}
