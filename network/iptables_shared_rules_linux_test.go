// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Flushed and removed rules that every node has (M373, design D10), with the real tools.

package network

import (
	"context"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

const (
	containerGateway = "10.100.50.1" // containerGateway is the node's address on the container interface.
	containerAddress = "10.100.50.2" // containerAddress is the address of the stand-in container.
)

// startContainerSide joins a namespace to the node through the container interface, makes the node listen on
// etcd's ports and returns whether the container reaches each of them.
func startContainerSide(t *testing.T) (reaches func() (client, peer bool)) {
	t.Helper()
	processID := egresstest.StartListening(t, instanceProcessVariable, "container")
	linkNamespace(t, ContainerBridgeInterface, containerGateway, processID, containerAddress)
	for _, port := range []int{etcdClientPort, etcdPeerPort} {
		listener, listenError := net.Listen("tcp", ":"+strconv.Itoa(port))
		if listenError != nil {
			t.Fatal(listenError)
		}
		t.Cleanup(func() { _ = listener.Close() })
	}
	connects := func(port int) bool {
		dial := exec.Command("nsenter", "-t", strconv.Itoa(processID), "-n", "timeout", "1", "bash", "-c", //nolint:gosec // test setup
			"exec 3<>/dev/tcp/"+containerGateway+"/"+strconv.Itoa(port))
		return dial.Run() == nil
	}
	return func() (bool, bool) { return connects(etcdClientPort), connects(etcdPeerPort) }
}

// sharedRuleTexts are what each shared rule reads like in the listing of its firewall.
var sharedRuleTexts = map[string][]string{
	"iptables": {"-N CCA_SERVICES\n", "-A PREROUTING -j CCA_SERVICES\n", "-A OUTPUT -j CCA_SERVICES\n",
		"-j MASQUERADE\n", "-j LOG --log-prefix \"cca:etcd-blocked: \"\n", "--dports 2379,2380 -j DROP\n"},
	"nftables": {"chain prerouting {", "chain output {", "ct status dnat masquerade", "log prefix \"cca:etcd-blocked: \"",
		"counter packets"},
}

// listIptables returns the rules of the two iptables tables.
func listIptables(t *testing.T) string {
	t.Helper()
	return egresstest.RunArguments(t, "iptables", "-t", "nat", "-S") + egresstest.RunArguments(t, "iptables", "-S")
}

// TestFlushedFirewallComesBack: after all rules are flushed, one pass of the same agent brings back the
// service address, the masquerade and the isolation of etcd, each once (spec "Everything flushed").
func TestFlushedFirewallComesBack(t *testing.T) {
	flushes := map[string][][]string{
		"nftables": {{"nft", "flush", "ruleset"}},
		"iptables": {{"iptables", "-t", "nat", "-F"}, {"iptables", "-F"}},
	}
	onEveryFirewall(t, []bool{false, false, true}, func(t *testing.T, node *trafficNode) {
		backend, list := "iptables", listIptables
		if _, usesNftables := node.provider.(*NftablesDataPlane); usesNftables {
			backend, list = "nftables", func(t *testing.T) string { return egresstest.RunArguments(t, "nft", "list", "ruleset") }
		}
		reaches := startContainerSide(t)
		node.writeRules(t)
		if client, peer := reaches(); client || peer {
			t.Fatalf("a container reaches etcd before the flush: client %v, peer %v", client, peer)
		}
		for _, flush := range flushes[backend] {
			egresstest.RunArguments(t, flush...)
		}
		if client, peer := reaches(); !client || !peer {
			t.Fatalf("a container does not reach etcd with the rules flushed: client %v, peer %v", client, peer)
		}

		node.writeRules(t)

		if _, askError := askService(); askError != nil {
			t.Errorf("the service address does not answer: %v", askError)
		}
		if client, peer := reaches(); client || peer {
			t.Errorf("a container reaches etcd: client %v, peer %v", client, peer)
		}
		listing := list(t)
		for _, rule := range sharedRuleTexts[backend] {
			if count := strings.Count(listing, rule); count != 1 {
				t.Errorf("%q is there %d times:\n%s", rule, count, listing)
			}
		}
	})
}

// sharedRuleRemovals remove one shared rule, or the main chain with its jumps, by hand.
var sharedRuleRemovals = map[string][]string{
	"main chain": {"-t nat -D PREROUTING -j CCA_SERVICES", "-t nat -D OUTPUT -j CCA_SERVICES",
		"-t nat -F CCA_SERVICES", "-t nat -X CCA_SERVICES"},
	"prerouting jump": {"-t nat -D PREROUTING -j CCA_SERVICES"},
	"output jump":     {"-t nat -D OUTPUT -j CCA_SERVICES"},
	"masquerade":      {"-t nat -D POSTROUTING ! -o lo -m conntrack --ctstate DNAT -j MASQUERADE"},
	"etcd log rule":   {"-D INPUT 1"},
	"etcd drop rule":  {"-D INPUT 2"},
}

// TestMissingSharedRuleIsRestored: the next pass puts a removed shared rule back where it was and touches no
// other, and a pass with nothing missing adds nothing (spec "One shared rule missing").
func TestMissingSharedRuleIsRestored(t *testing.T) {
	for name, removals := range sharedRuleRemovals {
		t.Run(name, func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
				return
			}
			provider := NewIptablesDataPlane()
			pass := func() string {
				if passError := provider.ReconcileVIPDataPlane(context.Background(), firewallServices); passError != nil {
					t.Fatal(passError)
				}
				return listIptables(t)
			}
			written := pass()
			if again := pass(); again != written {
				t.Errorf("a pass with nothing missing changed the rules:\n%s\nbefore:\n%s", again, written)
			}
			for _, removal := range removals {
				egresstest.RunArguments(t, append([]string{"iptables"}, strings.Fields(removal)...)...)
			}
			if listIptables(t) == written {
				t.Fatal("nothing was removed")
			}
			if restored := pass(); restored != written {
				t.Errorf("the pass left:\n%s\nwanted:\n%s", restored, written)
			}
		})
	}
}
