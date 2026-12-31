// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The node's egress rule with the real tools in private network namespaces (M376).

package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// egressNetwork is the container network of these tests.
const egressNetwork = "cca-net"

// onVariants runs the body as a subtest per firewall variant, each in a network of its own.
func onVariants(t *testing.T, variants []egresstest.Variant, body func(t *testing.T, tools *egresstest.Tools)) {
	t.Helper()
	for _, variant := range variants {
		t.Run(string(variant), func(t *testing.T) {
			if egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
				body(t, egresstest.UseFirewall(t, variant))
			}
		})
	}
}

// newTestKeeper returns the keeper for the subnets, the node's by default.
func newTestKeeper(tools *egresstest.Tools, subnets ...string) *EgressKeeper {
	if len(subnets) == 0 {
		subnets = []string{egresstest.Subnet}
	}
	return NewEgressKeeper(egressNetwork, tools.LegacyTables, subnets...)
}

// ensureRule runs one pass, which must succeed, and reports whether it wrote.
func ensureRule(t *testing.T, keeper *EgressKeeper) bool {
	t.Helper()
	restored, ensureError := keeper.Ensure(context.Background())
	if ensureError != nil {
		t.Fatalf("pass: %v", ensureError)
	}
	return restored
}

// natListing is the nat table of "iptables", or all of nftables on a node without it.
func natListing(t *testing.T, tools *egresstest.Tools) string {
	t.Helper()
	if tools.Variant == egresstest.Nftables {
		return egresstest.Run(t, "nft list ruleset")
	}
	return egresstest.Run(t, "iptables -t nat -S")
}

// assertRuleThere checks that the node's own rule is in the firewall.
func assertRuleThere(t *testing.T, tools *egresstest.Tools) {
	t.Helper()
	listing := natListing(t, tools)
	if !strings.Contains(listing, "cca_egress") && !strings.Contains(listing, "-A CCA_EGRESS") {
		t.Fatalf("the node's rule is not there:\n%s", listing)
	}
}

// writePluginRules writes the rules the bridge plugin writes for a container, as the node's variant does.
func writePluginRules(t *testing.T, tools *egresstest.Tools, instanceID string, address string) {
	t.Helper()
	if tools.Variant == egresstest.Nftables {
		egresstest.Run(t, "nft add table inet "+nftTable)
		egresstest.Run(t, "nft add chain inet "+nftTable+" "+nftChain)
		egresstest.Run(t, "nft add chain inet "+nftTable+" postrouting { type nat hook postrouting priority 100 ; }")
		egresstest.Run(t, "nft flush chain inet "+nftTable+" postrouting")
		egresstest.Run(t, "nft add rule inet "+nftTable+" postrouting goto "+nftChain)
		//nolint:gosec // G204: fixed test arguments
		command := exec.Command("nft", "add", "rule", "inet", nftTable, nftChain, "ip", "saddr", address,
			"ip", "daddr", "!=", egresstest.Subnet, "masquerade", "comment", `"`+nftComment(egressNetwork, instanceID)+`"`)
		if output, runError := command.CombinedOutput(); runError != nil {
			t.Fatalf("%v: %s", runError, output)
		}
		return
	}
	chain, comment := natChainName(egressNetwork, instanceID), natComment(egressNetwork, instanceID)
	for _, rule := range [][]string{
		{"-N", chain},
		{"-A", chain, "-d", egresstest.Subnet, "-j", "ACCEPT"},
		{"-A", chain, "!", "-d", "224.0.0.0/4", "-j", "MASQUERADE"},
		{"-A", "POSTROUTING", "-s", address + "/32", "-j", chain},
	} {
		if rule[0] != "-N" {
			rule = append(rule, "-m", "comment", "--comment", comment)
		}
		command := exec.Command("iptables", append([]string{"-t", "nat"}, rule...)...) //nolint:gosec // test setup
		if output, runError := command.CombinedOutput(); runError != nil {
			t.Fatalf("%v: %s", runError, output)
		}
	}
}

// assertSources checks what each side sees of the container.
func assertSources(t *testing.T, node *egresstest.Node) {
	t.Helper()
	for target, want := range map[string]string{egresstest.Outside: egresstest.NodeAddress,
		egresstest.OtherNode: egresstest.TunnelAddress, egresstest.Neighbour: egresstest.Container} {
		if seen := node.Seen(t, egresstest.Container, target); seen != want {
			t.Errorf("%s sees %q, want %q", target, seen, want)
		}
	}
}

// TestEgressSourceAddresses: spec "What each side sees" and "Together with the plugin's rules".
func TestEgressSourceAddresses(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
			node := egresstest.StartNode(t)
			ensureRule(t, newTestKeeper(tools))
			assertSources(t, node)
		})
	})
	t.Run("with_plugin_rules", func(t *testing.T) {
		onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
			node := egresstest.StartNode(t)
			writePluginRules(t, tools, "web-a", egresstest.Container)
			assertSources(t, node) // the plugin's rules alone give the same
			ensureRule(t, newTestKeeper(tools))
			assertRuleThere(t, tools)
			assertSources(t, node)
		})
	})
}

// TestEgressLeavesMulticastAlone: spec "Multicast".
func TestEgressLeavesMulticastAlone(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		node := egresstest.StartNode(t)
		ensureRule(t, newTestKeeper(tools))
		if seen := node.Seen(t, egresstest.Container, egresstest.Outside); seen != egresstest.NodeAddress {
			t.Fatalf("the rule is not in effect: the outside machine sees %q", seen)
		}
		if seen := node.MulticastSource(t); seen != egresstest.Container {
			t.Errorf("the receiver of the group sees %q, want %q", seen, egresstest.Container)
		}
	})
}

// TestEgressWithSeveralSubnets: spec "Several container subnets".
func TestEgressWithSeveralSubnets(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		node := egresstest.StartNode(t)
		node.AddSecondSubnet(t)
		keeper := newTestKeeper(tools, egresstest.SecondSubnet, egresstest.Subnet, egresstest.Subnet)
		ensureRule(t, keeper)
		if ensureRule(t, keeper) {
			t.Error("a second pass wrote again")
		}
		for _, pair := range []struct{ from, to, want string }{
			{egresstest.Container, egresstest.SecondBridged, egresstest.Container},
			{egresstest.SecondBridged, egresstest.Container, egresstest.SecondBridged},
			{egresstest.Container, egresstest.Outside, egresstest.NodeAddress},
			{egresstest.SecondBridged, egresstest.Outside, egresstest.NodeAddress},
		} {
			if seen := node.Seen(t, pair.from, pair.to); seen != pair.want {
				t.Errorf("from %s, %s sees %q, want %q", pair.from, pair.to, seen, pair.want)
			}
		}
	})
}

// iptablesDamages damage the rule by hand, in iptables.
var iptablesDamages = map[string][]string{
	"there twice":           {"-A POSTROUTING -j CCA_EGRESS"},
	"without the jump":      {"-D POSTROUTING -j CCA_EGRESS"},
	"jump from elsewhere":   {"-N OTHER", "-A OTHER -j CCA_EGRESS"},
	"without an exclusion":  {"-D CCA_EGRESS -d 224.0.0.0/4 -j RETURN"},
	"without the rule":      {"-D CCA_EGRESS -s 10.100.1.0/24 -j MASQUERADE"},
	"rule first":            {"-I CCA_EGRESS 1 -s 10.100.1.0/24 -j MASQUERADE"},
	"without the whole":     {"-D POSTROUTING -j CCA_EGRESS", "-F CCA_EGRESS", "-X CCA_EGRESS"},
	"with an extra exclude": {"-I CCA_EGRESS 1 -d 192.0.2.0/24 -j RETURN"},
}

// nftDamages damage the rule by hand, in nftables.
var nftDamages = map[string][]string{
	"there twice": {"add rule ip cca_egress postrouting ip saddr 10.100.1.0/24 ip daddr != " +
		"{ 10.100.1.0/24, 224.0.0.0/4 } masquerade"},
	"without the rule":     {"flush chain ip cca_egress postrouting"},
	"switched off":         {"add table ip cca_egress { flags dormant ; }"},
	"with a counter":       {"flush chain ip cca_egress postrouting", "add rule ip cca_egress postrouting counter masquerade"},
	"without an exclusion": {"flush chain ip cca_egress postrouting", "add rule ip cca_egress postrouting ip saddr 10.100.1.0/24 ip daddr != 10.100.1.0/24 masquerade"},
	"another priority": {"delete table ip cca_egress", "add table ip cca_egress",
		"add chain ip cca_egress postrouting { type nat hook postrouting priority 50 ; }",
		"add rule ip cca_egress postrouting ip saddr 10.100.1.0/24 ip daddr != { 10.100.1.0/24, 224.0.0.0/4 } masquerade"},
	"another chain": {"add chain ip cca_egress other"},
}

// TestEgressRuleIsRepaired: spec "Damaged rules".
func TestEgressRuleIsRepaired(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		keeper := newTestKeeper(tools)
		damages, program := iptablesDamages, "iptables -t nat "
		if tools.Variant == egresstest.Nftables {
			damages, program = nftDamages, "nft "
		}
		ensureRule(t, keeper)
		assertRuleThere(t, tools)
		written := natListing(t, tools)
		for name, commands := range damages {
			for _, command := range commands {
				egresstest.Run(t, program+command)
			}
			if natListing(t, tools) == written {
				t.Fatalf("%s: nothing was damaged", name)
			}
			if !ensureRule(t, keeper) {
				t.Errorf("%s: the pass did not write", name)
			}
			repaired := natListing(t, tools)
			if name == "jump from elsewhere" {
				egresstest.Run(t, program+"-X OTHER")
				repaired = natListing(t, tools)
			}
			if repaired != written {
				t.Errorf("%s: the pass left\n%s\nwanted\n%s", name, repaired, written)
			}
		}
	})
}

// TestEgressRuleFollowsSubnet: spec "The node has another container subnet".
func TestEgressRuleFollowsSubnet(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		ensureRule(t, newTestKeeper(tools, "10.100.9.0/24"))
		if !strings.Contains(natListing(t, tools), "10.100.9.0/24") {
			t.Fatal("there is no rule for the earlier subnet")
		}
		ensureRule(t, newTestKeeper(tools))
		listing := natListing(t, tools)
		if strings.Contains(listing, "10.100.9.0/24") || !strings.Contains(listing, egresstest.Subnet) {
			t.Errorf("want a rule for %s only:\n%s", egresstest.Subnet, listing)
		}
	})
}

// How long the replacement under traffic goes on.
const (
	wantedConnections  = 100  // wantedConnections is the least number of connections made.
	wantedReplacements = 30   // wantedReplacements is the least number of replacements they cross.
	connectionLimit    = 1000 // connectionLimit ends a test whose replacements do not happen.
)

// TestEgressReplacementLosesNoConnection: spec "Replaced under traffic". The rule is damaged by an extra one
// that changes nothing and replaced again and again while the container connects.
func TestEgressReplacementLosesNoConnection(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		node := egresstest.StartNode(t)
		keeper := newTestKeeper(tools)
		ensureRule(t, keeper)
		if seen := node.Seen(t, egresstest.Container, egresstest.Outside); seen != egresstest.NodeAddress {
			t.Fatalf("the rule is not in effect: the outside machine sees %q", seen)
		}
		damage := "iptables -t nat -A POSTROUTING -j CCA_EGRESS"
		if tools.Variant == egresstest.Nftables {
			damage = "nft " + nftDamages["there twice"][0]
		}
		var ending atomic.Bool
		var replacements atomic.Int64
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			for !ending.Load() {
				egresstest.Run(t, damage)
				if ensureRule(t, keeper) {
					replacements.Add(1)
				}
			}
		}()
		failed, connections := 0, 0
		for ; failed == 0 && (connections < wantedConnections ||
			(replacements.Load() < wantedReplacements && connections < connectionLimit)); connections++ {
			if node.Seen(t, egresstest.Container, egresstest.Outside) != egresstest.NodeAddress {
				failed++
			}
		}
		ending.Store(true)
		<-ended
		t.Logf("%d connections, %d replacements", connections, replacements.Load())
		if failed > 0 || replacements.Load() < wantedReplacements {
			t.Errorf("%d of %d connections failed over %d replacements", failed, connections, replacements.Load())
		}
	})
}

// TestEgressRuleIsLeftAlone: spec "Nothing to do".
func TestEgressRuleIsLeftAlone(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		keeper := newTestKeeper(tools)
		ensureRule(t, keeper)
		tools.Commands(t)
		if ensureRule(t, keeper) {
			t.Error("a pass over a right rule wrote")
		}
		commands := tools.Commands(t)
		want := 1
		if tools.Variant == egresstest.Nftables {
			want = 2
		}
		if writes := egresstest.Writes(commands); len(writes) > 0 || len(commands) != want {
			t.Errorf("the pass ran %q, want %d commands that only read", commands, want)
		}
	})
}

// egressForeignRules are rules of others, some for the node's subnet and one that jumps to our chain.
var egressForeignRules = []string{
	"nft add table ip other",
	"nft add chain ip other post { type nat hook postrouting priority 100 ; }",
	"nft add rule ip other post ip saddr 10.100.1.0/24 counter packets 5 bytes 100 accept",
}

// egressForeignIptablesRules are those in iptables.
var egressForeignIptablesRules = []string{
	"iptables -t nat -N OTHER",
	"iptables -t nat -A OTHER -s 10.100.1.0/24 -j MASQUERADE",
	"iptables -t nat -A POSTROUTING -s 10.100.1.0/24 -j OTHER",
	"iptables -t nat -A POSTROUTING -d 10.100.1.0/24 -j ACCEPT",
}

// otherRules lists everything but our parts.
func otherRules(t *testing.T, tools *egresstest.Tools) string {
	t.Helper()
	listing := egresstest.Run(t, "nft list table ip other")
	if tools.Variant == egresstest.Nftables {
		return listing
	}
	var kept []string
	for _, line := range strings.Split(egresstest.Run(t, "iptables -t nat -S"), "\n") {
		if !strings.Contains(line, "CCA_EGRESS") {
			kept = append(kept, line)
		}
	}
	return listing + strings.Join(kept, "\n")
}

// TestEgressLeavesOtherRulesAlone: spec "Rules of others".
func TestEgressLeavesOtherRulesAlone(t *testing.T) {
	onVariants(t, egresstest.Variants, func(t *testing.T, tools *egresstest.Tools) {
		rules := egressForeignRules
		if tools.Variant != egresstest.Nftables {
			rules = append(slices.Clone(egressForeignRules), egressForeignIptablesRules...)
		}
		for _, rule := range rules {
			egresstest.Run(t, rule)
		}
		keeper := newTestKeeper(tools)
		before := otherRules(t, tools)
		ensureRule(t, keeper)
		assertRuleThere(t, tools)
		egresstest.Run(t, "nft add table ip cca_egress { flags dormant ; }")
		if tools.Variant != egresstest.Nftables {
			egresstest.Run(t, "iptables -t nat -A POSTROUTING -j CCA_EGRESS")
		}
		ensureRule(t, keeper)
		if after := otherRules(t, tools); after != before {
			t.Errorf("after adding and replacing:\n%s\nwas\n%s", after, before)
		}
		if removeError := keeper.Remove(context.Background()); removeError != nil {
			t.Fatal(removeError)
		}
		if after := otherRules(t, tools); after != before || strings.Contains(natListing(t, tools), "CCA_EGRESS") {
			t.Errorf("after removing:\n%s\nwas\n%s", natListing(t, tools), before)
		}
	})
}

// TestEgressForeignJumpIsKeptAndReported: a jump to our chain with a condition is another program's (D2).
func TestEgressForeignJumpIsKeptAndReported(t *testing.T) {
	onVariants(t, []egresstest.Variant{egresstest.IptablesNft, egresstest.IptablesLegacy},
		func(t *testing.T, tools *egresstest.Tools) {
			keeper := newTestKeeper(tools)
			ensureRule(t, keeper)
			egresstest.Run(t, "iptables -t nat -A POSTROUTING -s 10.9.9.9/32 -j CCA_EGRESS")
			_, reported := keeper.Ensure(context.Background())
			if reported == nil || !strings.Contains(reported.Error(), "10.9.9.9") {
				t.Errorf("reported %v, want the foreign jump", reported)
			}
			if removeError := keeper.Remove(context.Background()); removeError != nil {
				t.Fatal(removeError)
			}
			listing := natListing(t, tools)
			if !strings.Contains(listing, "10.9.9.9") || strings.Contains(listing, "-A POSTROUTING -j CCA_EGRESS") {
				t.Errorf("want only the foreign jump left:\n%s", listing)
			}
		})
}

// TestEgressRemovesItsOtherPlace: a change of the interface leaves no rule of ours behind in the old one (D5).
func TestEgressRemovesItsOtherPlace(t *testing.T) {
	onVariants(t, []egresstest.Variant{egresstest.IptablesNft}, func(t *testing.T, tools *egresstest.Tools) {
		keeper := newTestKeeper(tools)
		egresstest.Run(t, "nft add table ip cca_egress")
		ensureRule(t, keeper)
		if listing := egresstest.Run(t, "nft list tables"); strings.Contains(listing, "cca_egress") {
			t.Errorf("our table is still there:\n%s", listing)
		}
	})
}

// TestReleaseIgnoresEgressRule: spec "A container's address is released". It holds without the change too.
func TestReleaseIgnoresEgressRule(t *testing.T) {
	onVariants(t, []egresstest.Variant{egresstest.IptablesNft, egresstest.Nftables},
		func(t *testing.T, tools *egresstest.Tools) {
			writePluginRules(t, tools, "web-a", egresstest.Container)
			ensureRule(t, newTestKeeper(tools))
			before := natListing(t, tools)
			containerdRuntime := &ContainerdRuntime{networkName: egressNetwork}
			containerdRuntime.host.runFirewall = runFirewallTool
			if removeError := containerdRuntime.removeSurvivingNATRules(context.Background(), "web-a"); removeError != nil {
				t.Fatal(removeError)
			}
			own, readError := containerdRuntime.readOwnNATEntries(context.Background(), "web-a")
			holders, holderError := containerdRuntime.natRuleHolders(context.Background())
			if readError != nil || holderError != nil || own.count() != 0 || own.chain != "" || len(holders) != 0 {
				t.Errorf("after the release: %d rules, chain %q, holders %q, %v, %v", own.count(), own.chain, holders,
					readError, holderError)
			}
			after := natListing(t, tools)
			if after == before {
				t.Error("the release removed nothing")
			}
			if ensureRule(t, newTestKeeper(tools)) {
				t.Errorf("the release damaged the node's rule:\n%s", after)
			}
		})
}

// pluginDirectory returns where the real bridge plugin is, "" where it is not installed.
func pluginDirectory() string {
	for _, directory := range []string{os.Getenv("CNI_PATH"), "/opt/cni/bin"} {
		if _, statError := os.Stat(filepath.Join(directory, "bridge")); directory != "" && statError == nil { //nolint:gosec // G703: the plugin directory of the test run
			return directory
		}
	}
	return ""
}

// startPluginContainer lets the real bridge plugin, with ipMasq, set up a container.
func startPluginContainer(t *testing.T, plugins string) {
	t.Helper()
	processID := egresstest.Namespace(t)
	configuration := `{"cniVersion":"1.0.0","name":"` + egressNetwork + `","type":"bridge","bridge":"cni9","isGateway":true,` +
		`"ipMasq":true,"ipam":{"type":"host-local","dataDir":"` + t.TempDir() + `","ranges":[[{"subnet":"10.100.3.0/24"}]]}}`
	command := exec.Command(filepath.Join(plugins, "bridge")) //nolint:gosec // G204: the plugin of the test run
	command.Env = append(os.Environ(), "CNI_COMMAND=ADD", "CNI_CONTAINERID=plugin-1", "CNI_IFNAME=eth0",
		"CNI_NETNS=/proc/"+strconv.Itoa(processID)+"/ns/net", "CNI_PATH="+plugins)
	command.Stdin = strings.NewReader(configuration)
	if output, runError := command.CombinedOutput(); runError != nil {
		t.Fatalf("bridge plugin: %v: %s", runError, output)
	}
}

// pluginPlace returns where the plugin wrote its rules.
func pluginPlace(t *testing.T, tools *egresstest.Tools) egressPlace {
	t.Helper()
	if strings.Contains(egresstest.Run(t, "nft list tables"), nftTable) {
		return placeNftables
	}
	if !strings.Contains(natListing(t, tools), "CNI-") {
		t.Fatal("the plugin wrote no rule that can be found")
	}
	if tools.Variant == egresstest.IptablesLegacy {
		return placeIptablesLegacy
	}
	return placeIptablesNft
}

// TestEgressUsesThePluginsFirewall: spec "Both programs are installed" and "No iptables"; also right after a
// full flush. The real plugin's choice is compared where it is installed.
func TestEgressUsesThePluginsFirewall(t *testing.T) {
	cases := map[string]struct {
		variant egresstest.Variant
		place   egressPlace
	}{
		"both_installed":  {egresstest.IptablesNft, placeIptablesNft},
		"nftables_only":   {egresstest.Nftables, placeNftables},
		"iptables_legacy": {egresstest.IptablesLegacy, placeIptablesLegacy},
	}
	for name, expected := range cases {
		t.Run(name, func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
				return
			}
			plugins := pluginDirectory()
			tools := egresstest.UseFirewall(t, expected.variant)
			if plugins != "" {
				egresstest.Run(t, "ip link set lo up")
				startPluginContainer(t, plugins)
				if place := pluginPlace(t, tools); place != expected.place {
					t.Errorf("the plugin wrote to %s, this test expects %s", place, expected.place)
				}
			} else {
				t.Log("SKIPPED comparison: the bridge plugin is not installed (set CNI_PATH)")
			}
			tools.Flush(t)
			keeper := NewEgressKeeper(egressNetwork, tools.LegacyTables, "10.100.3.0/24")
			ensureRule(t, keeper)
			if keeper.clearedFor != expected.place {
				t.Errorf("the rule went to %s, want %s", keeper.clearedFor, expected.place)
			}
			if expected.place == placeNftables != strings.Contains(egresstest.Run(t, "nft list tables"), "ip cca_egress") {
				t.Errorf("our nftables table is not as expected for %s", expected.place)
			}
			if expected.place != placeNftables && !strings.Contains(natListing(t, tools), "-A CCA_EGRESS") {
				t.Error("the rule is not in iptables")
			}
		})
	}
}

// TestUnknownFirewallIsReported: spec "It cannot be told".
func TestUnknownFirewallIsReported(t *testing.T) {
	t.Run("iptables_cannot_read", func(t *testing.T) {
		onVariants(t, []egresstest.Variant{egresstest.IptablesNft}, func(t *testing.T, tools *egresstest.Tools) {
			tools.Fail(t, "iptables", "table is incompatible")
			assertNothingWritten(t, tools, "table is incompatible")
		})
	})
	t.Run("neither", func(t *testing.T) {
		onVariants(t, []egresstest.Variant{egresstest.Nftables}, func(t *testing.T, tools *egresstest.Tools) {
			tools.Remove(t, "nft")
			assertNothingWritten(t, tools, "neither iptables nor nft")
		})
	})
	t.Run("nft_cannot_read", func(t *testing.T) {
		onVariants(t, []egresstest.Variant{egresstest.Nftables}, func(t *testing.T, tools *egresstest.Tools) {
			tools.Fail(t, "nft", "Operation not permitted")
			assertNothingWritten(t, tools, "Operation not permitted")
		})
	})
}

// assertNothingWritten runs a pass that must report the reason and write with no program.
func assertNothingWritten(t *testing.T, tools *egresstest.Tools, reason string) {
	t.Helper()
	tools.Commands(t)
	restored, ensureError := newTestKeeper(tools).Ensure(context.Background())
	if restored || ensureError == nil || !strings.Contains(ensureError.Error(), reason) {
		t.Errorf("the pass gave %v, %v; want the reason %q", restored, ensureError, reason)
	}
	if writes := egresstest.Writes(tools.Commands(t)); len(writes) > 0 {
		t.Errorf("the pass wrote: %q", writes)
	}
}

// TestContradictingFirewallIsReported: spec "The containers' rules are elsewhere".
func TestContradictingFirewallIsReported(t *testing.T) {
	t.Run("legacy_rules_nft_variant", func(t *testing.T) {
		onVariants(t, []egresstest.Variant{egresstest.IptablesLegacy}, func(t *testing.T, tools *egresstest.Tools) {
			writePluginRules(t, tools, "web-a", egresstest.Container)
			// The alternatives are switched: "iptables" now writes to nf_tables.
			switched := egresstest.UseFirewall(t, egresstest.IptablesNft)
			switched.SetLegacyTables(t, "nat")
			assertNothingWritten(t, switched, "rules of containers web-a are in iptables-legacy")
			assertNothingWritten(t, switched, "(nf_tables)")
		})
	})
	t.Run("nft_table_rules_iptables", func(t *testing.T) {
		onVariants(t, []egresstest.Variant{egresstest.IptablesNft}, func(t *testing.T, tools *egresstest.Tools) {
			asNft := *tools
			asNft.Variant = egresstest.Nftables
			writePluginRules(t, &asNft, "web-b", egresstest.Container)
			assertNothingWritten(t, tools, "rules of containers web-b are in the nftables table inet "+nftTable)
		})
	})
}

// TestEgressReadingCreatesNoLegacyTable: iptables-legacy is asked only when its nat table is there (D3).
func TestEgressReadingCreatesNoLegacyTable(t *testing.T) {
	onVariants(t, []egresstest.Variant{egresstest.IptablesNft}, func(t *testing.T, tools *egresstest.Tools) {
		tools.Commands(t)
		keeper := newTestKeeper(tools)
		if !ensureRule(t, keeper) {
			t.Fatal("the first pass wrote no rule")
		}
		ensureRule(t, keeper)
		if removeError := keeper.Remove(context.Background()); removeError != nil {
			t.Fatal(removeError)
		}
		for _, command := range tools.Commands(t) {
			if strings.HasPrefix(command, "iptables-legacy") {
				t.Errorf("without a legacy nat table, %q was run", command)
			}
		}
	})
}

// TestEgressSubnetMustBeIPv4: a subnet that cannot be written is an error, never skipped (D1).
func TestEgressSubnetMustBeIPv4(t *testing.T) {
	for _, subnet := range []string{"", "fd00::/64", "10.100.1.0"} {
		if _, ensureError := NewEgressKeeper(egressNetwork, LegacyTablesFile, egresstest.Subnet, subnet).Ensure(context.Background()); ensureError == nil {
			t.Errorf("the subnet %q was accepted", subnet)
		}
	}
}
