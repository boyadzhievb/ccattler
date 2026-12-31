// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The release of a network after a switch of the iptables variant, with the real tools in private namespaces
// (M376, design decision 10); containerd and the plugins are the fake machine's.

package runtime

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// variantSwitches are the two directions of a switch: what was in use before, and what is now.
var variantSwitches = map[egresstest.Variant]egresstest.Variant{
	egresstest.IptablesLegacy: egresstest.IptablesNft, egresstest.IptablesNft: egresstest.IptablesLegacy}

// namedListers are the programs that list one variant by name.
var namedListers = map[egresstest.Variant]string{
	egresstest.IptablesLegacy: "iptables-legacy", egresstest.IptablesNft: "iptables-nft"}

// onSwitches runs the body in a private network for each direction. The node still has the variant used before
// when the body begins; switchNow changes it and returns the node's tools.
func onSwitches(t *testing.T, body func(t *testing.T, before *egresstest.Tools, switchNow func() *egresstest.Tools)) {
	t.Helper()
	for before, now := range variantSwitches {
		t.Run("from_"+string(before), func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
				return
			}
			egresstest.UseFirewall(t, egresstest.IptablesLegacy) // skips where there is none
			body(t, egresstest.UseFirewall(t, before), func() *egresstest.Tools {
				tools := egresstest.UseFirewall(t, now)
				tools.SetLegacyTables(t, "nat")
				return tools
			})
		})
	}
}

// realFirewallRuntime returns a runtime of the fake machine that runs the real firewall tools of the node.
func realFirewallRuntime(machine *fakeMachine, tools *egresstest.Tools) *ContainerdRuntime {
	containerdRuntime := machine.newRuntime()
	containerdRuntime.SetNetwork(fakeNetworkName, fakeSubnet)
	containerdRuntime.host.runFirewall = runFirewallTool
	containerdRuntime.host.legacyTablesFile = tools.LegacyTables
	containerdRuntime.ContainerEgress().legacyTablesFile = tools.LegacyTables
	return containerdRuntime
}

// listedRules returns the lines of the variant's nat table.
func listedRules(t *testing.T, variant egresstest.Variant) []string {
	t.Helper()
	return strings.Split(strings.TrimSpace(egresstest.Run(t, namedListers[variant]+" -t nat -S")), "\n")
}

// ofInstance reports whether the line belongs to the rules of the network's instance.
func ofInstance(line string, network string, instanceID string) bool {
	return strings.Contains(line, natChainName(network, instanceID))
}

// TestReleaseClearsOtherIptablesVariant: spec "The variant was switched while containers ran": the old rules are
// gone since the stop, and the node's own rule comes back after a flush of the variant in use.
func TestReleaseClearsOtherIptablesVariant(t *testing.T) {
	onSwitches(t, func(t *testing.T, before *egresstest.Tools, switchNow func() *egresstest.Tools) {
		machine := newFakeMachine(t)
		mustStart(t, realFirewallRuntime(machine, before), "web-a")
		writePluginRules(t, before, "web-a", "10.100.1.2")
		tools := switchNow()
		containerdRuntime := realFirewallRuntime(machine, tools)
		if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError != nil {
			t.Fatal(stopError)
		}
		left := slices.DeleteFunc(listedRules(t, before.Variant), func(line string) bool {
			return !ofInstance(line, fakeNetworkName, "web-a")
		})
		if len(left) > 0 {
			t.Errorf("after the stop, %s still has %q", before.Variant, left)
		}
		mustStart(t, containerdRuntime, "web-a")
		writePluginRules(t, tools, "web-a", "10.100.1.3")
		egresstest.Run(t, "nft flush ruleset")
		if tools.Variant == egresstest.IptablesLegacy {
			tools.Flush(t)
		}
		if !ensureRule(t, containerdRuntime.ContainerEgress()) {
			t.Fatal("no rule was written after the flush")
		}
		assertRuleThere(t, tools)
	})
}

// TestOtherVariantCleanupTouchesOnlyTheInstance: spec "Rules of others": an instance whose ID begins with the
// released one, another network and another program keep every rule, in order.
func TestOtherVariantCleanupTouchesOnlyTheInstance(t *testing.T) {
	onSwitches(t, func(t *testing.T, before *egresstest.Tools, switchNow func() *egresstest.Tools) {
		otherNetwork := "name: \"other-net\" id: \"web-a\""
		egresstest.Run(t, "iptables -t nat -N "+natChainName("other-net", "web-a"))
		egresstest.Run(t, "iptables -t nat -N FOREIGN")
		writePluginRules(t, before, "web-a2", "10.100.1.4")
		writePluginRules(t, before, "web-a", "10.100.1.2")
		egresstest.Run(t, "iptables -t nat -A FOREIGN -s 10.9.9.9 -j MASQUERADE")
		egresstest.Run(t, "iptables -t nat -A POSTROUTING -j FOREIGN")
		addCommented := []string{"-t", "nat", "-A", "POSTROUTING", "-s", "10.100.1.2/32", "-j",
			natChainName("other-net", "web-a"), "-m", "comment", "--comment", otherNetwork}
		if _, runError := runFirewallProgram(context.Background(), "", iptablesTool, addCommented...); runError != nil {
			t.Fatal(runError)
		}
		writePluginRules(t, before, "web-b", "10.100.1.5")
		others := slices.DeleteFunc(listedRules(t, before.Variant), func(line string) bool {
			return ofInstance(line, fakeNetworkName, "web-a")
		})
		machine := newFakeMachine(t)
		releaseOnce(t, machine, "web-a")
		tools := switchNow()
		if releaseError := realFirewallRuntime(machine, tools).releaseNetwork(context.Background(),
			"web-a"); releaseError != nil {
			t.Fatal(releaseError)
		}
		if after := listedRules(t, before.Variant); !slices.Equal(after, others) {
			t.Errorf("the rules of others changed:\n%s\nwant:\n%s", strings.Join(after, "\n"), strings.Join(others, "\n"))
		}
	})
}

// TestOtherVariantListingCreatesNoTable: spec "The other variant is not there": asking iptables-nft on a node
// without its nat table leaves the node without one.
func TestOtherVariantListingCreatesNoTable(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
		return
	}
	egresstest.UseFirewall(t, egresstest.IptablesLegacy) // skips where there is none
	tools := egresstest.UseFirewall(t, egresstest.IptablesLegacy)
	machine := newFakeMachine(t)
	releaseOnce(t, machine, "web-a")
	before := egresstest.Run(t, "nft list tables")
	tools.Commands(t)
	if releaseError := realFirewallRuntime(machine, tools).releaseNetwork(context.Background(),
		"web-a"); releaseError != nil {
		t.Fatal(releaseError)
	}
	if !slices.ContainsFunc(tools.Commands(t), func(command string) bool {
		return strings.HasPrefix(command, "iptables-nft ") && strings.HasSuffix(command, " -S")
	}) {
		t.Error("iptables-nft was not asked")
	}
	if after := egresstest.Run(t, "nft list tables"); after != before {
		t.Errorf("tables before %q, after %q", before, after)
	}
}
