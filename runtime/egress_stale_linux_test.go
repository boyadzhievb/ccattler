// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Rules of the plugin that stay in the other variant of iptables after a switch (M376 review F2): they stand
// against the node's rule only while their container exists, with both runtimes that keep one.

package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// Holders of the plugin's rules, as each runtime's container ID for the plugin names them.
const (
	staleContainerdHolder = "web-old"        // staleContainerdHolder is the instance ID.
	staleNerdctlID        = "0123456789abcd" // staleNerdctlID is nerdctl's container ID.
)

// fakeListingNerdctl answers the two listings of containers from files beside it, and fails while "broken" is there.
const fakeListingNerdctl = `#!/bin/sh
here=${0%/*}
[ -f "$here/broken" ] && exit 1
case "$*" in
*"namespace ls"*) echo default ;;
*"ps -a"*) [ -f "$here/containers" ] && /bin/cat "$here/containers" ;;
esac
exit 0
`

// staleNode is a runtime whose containers a test can set.
type staleNode struct {
	keeper    *EgressKeeper // keeper is the runtime's own, wired as in production.
	holder    string        // holder is the ID the plugin's rules of the container carry.
	create    func()        // create makes the container exist.
	breakList func()        // breakList makes the containers unreadable.
}

// staleRuntimes are the runtimes that keep an egress rule, each without a container.
var staleRuntimes = map[string]func(t *testing.T, legacyTables string) staleNode{
	"containerd": func(t *testing.T, legacyTables string) staleNode {
		fake, containerdRuntime := newFakeContainerd()
		containerdRuntime.SetNetwork(egressNetwork, egresstest.Subnet)
		containerdRuntime.ContainerEgress().legacyTablesFile = legacyTables
		return staleNode{keeper: containerdRuntime.ContainerEgress(), holder: staleContainerdHolder,
			create:    func() { fake.add(staleContainerdHolder) },
			breakList: func() { fake.fail(failList, true) }}
	},
	"nerdctl": func(t *testing.T, legacyTables string) staleNode {
		directory := t.TempDir()
		write := func(name string, content string, mode os.FileMode) {
			if writeError := os.WriteFile(filepath.Join(directory, name), []byte(content), mode); writeError != nil {
				t.Fatal(writeError)
			}
		}
		write("nerdctl", fakeListingNerdctl, 0o700)
		containerRuntime := &ContainerRuntime{containerCommand: filepath.Join(directory, "nerdctl")}
		containerRuntime.SetNetwork(egressNetwork, egresstest.Subnet)
		containerRuntime.ContainerEgress().legacyTablesFile = legacyTables
		return staleNode{keeper: containerRuntime.ContainerEgress(), holder: "default-" + staleNerdctlID,
			create:    func() { write("containers", staleNerdctlID+"\t\"web\"\t\"web-new\"\n", 0o600) },
			breakList: func() { write("broken", "", 0o600) }}
	},
}

// afterSwitch runs the body in each direction of a switch of the iptables variant, for each runtime, with the
// plugin's rules of one holder left in the variant used before.
func afterSwitch(t *testing.T, body func(t *testing.T, tools *egresstest.Tools, node staleNode)) {
	t.Helper()
	for before, now := range map[egresstest.Variant]egresstest.Variant{
		egresstest.IptablesLegacy: egresstest.IptablesNft, egresstest.IptablesNft: egresstest.IptablesLegacy} {
		for runtimeName, newNode := range staleRuntimes {
			t.Run("from_"+string(before)+"/"+runtimeName, func(t *testing.T) {
				if !egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
					return
				}
				egresstest.UseFirewall(t, egresstest.IptablesLegacy) // skips where there is none
				earlier := egresstest.UseFirewall(t, before)
				node := newNode(t, earlier.LegacyTables)
				writePluginRules(t, earlier, node.holder, egresstest.Container)
				tools := egresstest.UseFirewall(t, now)
				tools.SetLegacyTables(t, "nat")
				node.keeper.legacyTablesFile = tools.LegacyTables
				body(t, tools, node)
			})
		}
	}
}

// TestEgressIgnoresRulesOfRemovedContainers: rules whose container is gone do not stand against the node's
// rule, neither at the start nor after a flush of nftables, which leaves iptables-legacy as it is.
func TestEgressIgnoresRulesOfRemovedContainers(t *testing.T) {
	afterSwitch(t, func(t *testing.T, tools *egresstest.Tools, node staleNode) {
		if !ensureRule(t, node.keeper) {
			t.Fatal("no rule was written")
		}
		egresstest.Run(t, "nft flush ruleset")
		if tools.Variant == egresstest.IptablesLegacy {
			tools.Flush(t)
		}
		if !ensureRule(t, node.keeper) {
			t.Fatal("no rule was written after the flush")
		}
		assertRuleThere(t, tools)
	})
}

// TestEgressKeepsRefusingForExistingContainers: a container that exists, and a list of containers that cannot
// be read, both leave the firewall as it is and are reported (spec "The containers' rules are elsewhere").
func TestEgressKeepsRefusingForExistingContainers(t *testing.T) {
	cases := map[string]struct {
		prepare func(node staleNode) // prepare sets up the containers.
		reason  string               // reason is what the report must also name.
	}{
		"container_exists": {func(node staleNode) { node.create() }, "no rule is written"},
		"list_unreadable":  {func(node staleNode) { node.breakList() }, "whether they still exist is unknown"},
	}
	for name, expected := range cases {
		t.Run(name, func(t *testing.T) {
			afterSwitch(t, func(t *testing.T, tools *egresstest.Tools, node staleNode) {
				expected.prepare(node)
				tools.Commands(t)
				restored, ensureError := node.keeper.Ensure(t.Context())
				if restored || ensureError == nil || !strings.Contains(ensureError.Error(), node.holder) ||
					!strings.Contains(ensureError.Error(), expected.reason) {
					t.Errorf("the pass gave %v, %v; want %s and %q", restored, ensureError, node.holder, expected.reason)
				}
				if writes := egresstest.Writes(tools.Commands(t)); len(writes) > 0 {
					t.Errorf("the pass wrote: %q", writes)
				}
			})
		})
	}
}
