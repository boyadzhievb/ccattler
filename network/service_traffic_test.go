// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Spec service-traffic (M373): new connections are spread over all instances of a service.

package network

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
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
	runTool(t, "nft", "add", "table", "ip", "foreign")
	runTool(t, "nft", "add", "chain", "ip", "foreign", "keep", "{ type filter hook input priority 10; }")
	runTool(t, "nft", "add", "rule", "ip", "foreign", "keep", "tcp", "dport", "9999", "drop")
	runTool(t, "iptables", "-t", "nat", "-N", "FOREIGN")
	runTool(t, "iptables", "-t", "nat", "-A", "FOREIGN", "-p", "tcp", "--dport", "9998", "-j", "RETURN")
	runTool(t, "iptables", "-t", "nat", "-A", "OUTPUT", "-p", "tcp", "--dport", "9998", "-j", "FOREIGN")
	return func() string {
		return runTool(t, "nft", "list", "table", "ip", "foreign") + runTool(t, "iptables", "-t", "nat", "-S", "FOREIGN")
	}
}

// removeServiceRules removes the service's rules from the node by hand, as something outside CCattler would.
func removeServiceRules(t *testing.T, node *trafficNode) {
	t.Helper()
	if _, usesNftables := node.provider.(*NftablesDataPlane); usesNftables {
		runTool(t, "nft", "delete", "table", "ip", nftablesTableName)
		return
	}
	chainName := hashedFirewallName(iptablesServiceChainPrefix, node.services[0].ServiceName)
	runTool(t, "iptables", "-t", "nat", "-D", iptablesMainChain, "-d", trafficServiceAddress+"/32",
		"-p", "tcp", "--dport", fmt.Sprint(trafficPort), "-j", chainName)
	runTool(t, "iptables", "-t", "nat", "-F", chainName)
	runTool(t, "iptables", "-t", "nat", "-X", chainName)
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
			wanted := fmt.Sprintf("meta l4proto tcp dnat to numgen random mod %d map {", count)
			if count == 1 {
				wanted = "meta l4proto tcp dnat to 10.100.1.2:80"
			}
			if !strings.Contains(ruleset, wanted) || strings.Contains(ruleset, "numgen inc") {
				t.Errorf("want %q and no counter:\n%s", wanted, ruleset)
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
	listName := hashedFirewallName(recentListPrefix, "public")
	var wanted []string
	for index, backend := range backends {
		remembered := fmt.Sprintf("-m recent --name %s_%d --rcheck --seconds 1800 ", listName, index)
		wanted = append(wanted, expectedRule(chainName, "", remembered, backend))
	}
	for index, backend := range backends {
		remember := fmt.Sprintf("-m recent --name %s_%d --set ", listName, index)
		wanted = append(wanted, expectedRule(chainName, randomMatches[len(backends)][index], remember, backend))
	}
	if rules := chainRules(fake, chainName); !slices.Equal(rules, wanted) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(wanted, "\n"))
	}
}
