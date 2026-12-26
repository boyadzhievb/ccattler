// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_address_test.go checks that an instance keeps its address on its node, both firewall tools, whose
// container a name is, what the report says and a namespace creation that hangs (M360 D10, D12 to D15).
package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// addressOf is the one address reserved for the instance.
func (machine *fakeMachine) addressOf(t *testing.T, instanceID string) string {
	t.Helper()
	reserved := machine.reservations(instanceID)
	if len(reserved) != 1 {
		t.Fatalf("%s has the addresses %v, want one", instanceID, reserved)
	}
	return reserved[0]
}

// reservationFile is the allocator's file of an address.
func (machine *fakeMachine) reservationFile(address string) string {
	return machine.newRuntime().reservationPath(address)
}

// startsNext makes the allocator try the address first, as host-local does once it has forgotten its last one.
func (machine *fakeMachine) startsNext(address string) {
	lastOctet, _ := strconv.Atoi(address[strings.LastIndex(address, ".")+1:])
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.next = lastOctet - 2 // reserve gives next+1 after counting it up
}

// TestInstanceKeepsAddress: after every way an instance's container ends, it has its address again, also when
// other instances started in between.
func TestInstanceKeepsAddress(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	address := machine.addressOf(t, "web-a")
	ends := []struct {
		name string
		end  func()
	}{
		{"process exit", func() { machine.exit("web-a") }},
		{"removed container", func() { machine.removeContainerOf("web-a") }},
		{"killed agent", func() { machine.removeContainerOf("web-a"); containerdRuntime = machine.newRuntime() }},
		{"planned agent stop", func() { containerdRuntime.StopAll(context.Background()); containerdRuntime = machine.newRuntime() }},
		{"power loss", func() { machine.powerOff(); containerdRuntime = machine.newRuntime() }},
	}
	for index, subject := range ends {
		subject.end()
		machine.startsNext(address)
		other := "web-other" + string(rune('a'+index))
		mustStart(t, containerdRuntime, other)
		if machine.addressOf(t, other) == address {
			t.Fatalf("%s: %s got web-a's address", subject.name, other)
		}
		if _, listError := containerdRuntime.List(context.Background()); listError != nil {
			t.Fatal(listError)
		}
		mustStart(t, containerdRuntime, "web-a")
		if again := machine.addressOf(t, "web-a"); again != address {
			t.Fatalf("%s: web-a has %s, had %s", subject.name, again, address)
		}
		assertHolds(t, machine, "web-a", runningHoldings...)
	}
	for name, damage := range map[string]func(*testing.T, *fakeMachine, string){
		"reservation_missing": func(t *testing.T, machine *fakeMachine, address string) {
			mustSucceed(t, os.Remove(machine.reservationFile(address)))
		},
		"reservation_destroyed": func(t *testing.T, machine *fakeMachine, address string) {
			mustWrite(t, machine.reservationFile(address), "")
		},
		"earlier_version": func(t *testing.T, machine *fakeMachine, _ string) {
			mustSucceed(t, machine.newRuntime().writeNetworkRecord("web-a", recordedAddress{}))
			mustSucceed(t, os.Remove(machine.newRuntime().recordPath("web-a")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			mustStart(t, machine.newRuntime(), "web-a")
			address := machine.addressOf(t, "web-a")
			machine.removeContainerOf("web-a")
			damage(t, machine, address)
			machine.startsNext(address)
			if name != "earlier_version" { // an earlier version's address is known from its reservation only
				mustStart(t, machine.newRuntime(), "web-b")
				if machine.addressOf(t, "web-b") == address {
					t.Fatal("web-b got web-a's address")
				}
			}
			mustStart(t, machine.newRuntime(), "web-a")
			if again := machine.addressOf(t, "web-a"); again != address {
				t.Errorf("web-a has %s, had %s", again, address)
			}
		})
	}
}

// TestAddressIsReleasedWithTheInstance: an instance no longer placed here loses its address, a placed one that
// waits keeps it, and without a complete reading of the placements none is released.
func TestAddressIsReleasedWithTheInstance(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	for _, instanceID := range []string{"web-gone", "web-waits"} {
		mustStart(t, containerdRuntime, instanceID)
		if stopError := containerdRuntime.Stop(context.Background(), instanceID); stopError != nil {
			t.Fatal(stopError)
		}
	}
	for range 4 {
		machine.advance(networkSweepReadingGap + time.Second)
		containerdRuntime.SweepNetworkLeftovers(context.Background(), nil)
	}
	assertHolds(t, machine, "web-gone", keptAddress...)
	address := machine.addressOf(t, "web-waits")
	machine.sweep(containerdRuntime, "web-waits")
	assertHolds(t, machine, "web-gone")
	assertHolds(t, machine, "web-waits", keptAddress...)
	if again := machine.addressOf(t, "web-waits"); again != address {
		t.Errorf("web-waits has %s, had %s", again, address)
	}
}

// TestStartWaitsForItsAddress: an address that another ID holds is waited for, never replaced.
func TestStartWaitsForItsAddress(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	address := machine.addressOf(t, "web-a")
	if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError != nil {
		t.Fatal(stopError)
	}
	mustWrite(t, machine.reservationFile(address), "web-x\r\neth0")
	for range 2 {
		var startError *StartError
		if !errors.As(containerdRuntime.Start(context.Background(), networkTestSpec("web-a")), &startError) ||
			startError.PreviousContainer != PreviousNetworkNotReleased ||
			!strings.Contains(startError.Reason, address) || !strings.Contains(startError.Reason, "web-x") {
			t.Fatalf("start error %+v, want waiting with address and holder", startError)
		}
		if held := machine.reservations("web-a"); len(held) != 0 {
			t.Fatalf("web-a got %v", held)
		}
	}
	mustSucceed(t, os.Remove(machine.reservationFile(address)))
	machine.advance(networkRetryMaxDelay)
	mustStart(t, containerdRuntime, "web-a")
	if again := machine.addressOf(t, "web-a"); again != address {
		t.Errorf("web-a has %s, had %s", again, address)
	}
}

// firewallNode is a machine with the tools, web-a's leftover whose rules the plugin's delete leaves, web-b
// running and foreign rules in each tool.
func firewallNode(t *testing.T, tools ...firewallTool) (*fakeMachine, func(t *testing.T)) {
	t.Helper()
	machine := newFakeMachine(t)
	machine.installed = map[firewallTool]bool{}
	for _, tool := range tools {
		machine.installed[tool] = true
	}
	machine.orphan(t, "web-a")
	mustStart(t, machine.newRuntime(), "web-b")
	mustSucceed(t, machine.removeNamespace(machine.namespace("web-a")))
	assertTables := func(t *testing.T) {}
	if machine.installed[iptablesTool] {
		assertTables = foreignRules(machine)
	}
	foreign := []string{fakeNftComment("other", "web-a"), fakeNftComment(fakeNetworkName, "web-a") + " extra"}
	if machine.installed[nftablesTool] {
		if machine.installed[iptablesTool] { // the same instance's rule in nftables too
			machine.addNftRule(fakeNftComment(fakeNetworkName, "web-a"))
		}
		for _, comment := range foreign {
			machine.addNftRule(comment)
		}
	}
	return machine, func(t *testing.T) {
		t.Helper()
		assertTables(t)
		kept := make(map[string]bool)
		for _, comment := range machine.nftRules {
			kept[comment] = true
		}
		for _, comment := range foreign {
			if machine.installed[nftablesTool] && !kept[comment] {
				t.Errorf("foreign nftables rule %q is gone", comment)
			}
		}
	}
}

// TestReleaseWithEitherFirewallTool: with nftables, iptables or both, exactly the instance's rules go; with a
// tool that cannot be read, or none, nothing counts as released.
func TestReleaseWithEitherFirewallTool(t *testing.T) {
	for name, tools := range map[string][]firewallTool{
		"only nftables": {nftablesTool}, "only iptables": {iptablesTool}, "both": {iptablesTool, nftablesTool},
	} {
		t.Run(name, func(t *testing.T) {
			machine, assertForeign := firewallNode(t, tools...)
			if leftovers := machine.sweep(machine.newRuntime(), "web-b"); !leftovers.Empty() {
				t.Errorf("leftovers %+v", leftovers)
			}
			assertHolds(t, machine, "web-a")
			assertHolds(t, machine, "web-b", runningHoldings...)
			assertForeign(t)
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		for name, damage := range map[string]func(*fakeMachine){
			"nft fails":       func(machine *fakeMachine) { machine.broken[nftablesTool] = "fails" },
			"nft garbage":     func(machine *fakeMachine) { machine.broken[nftablesTool] = "garbage" },
			"iptables fails":  func(machine *fakeMachine) { machine.broken[iptablesTool] = "fails" },
			"iptables answer": func(machine *fakeMachine) { machine.broken[iptablesTool] = "garbage" },
			"no tool":         func(machine *fakeMachine) { machine.installed = map[firewallTool]bool{} },
		} {
			t.Run(name, func(t *testing.T) {
				machine, assertForeign := firewallNode(t, iptablesTool, nftablesTool)
				damage(machine)
				containerdRuntime := machine.newRuntime()
				leftovers := machine.sweep(containerdRuntime, "web-b")
				if leftovers.Failed != 1 || !slices.Contains(machine.holds("web-a"), "record") {
					t.Errorf("leftovers %+v, holds %v: counted as released", leftovers, machine.holds("web-a"))
				}
				assertForeign(t)
				machine.installed = map[firewallTool]bool{iptablesTool: true, nftablesTool: true}
				machine.broken = map[firewallTool]string{}
				if leftovers = machine.sweep(containerdRuntime, "web-b"); !leftovers.Empty() {
					t.Errorf("leftovers %+v after the tool works", leftovers)
				}
				assertHolds(t, machine, "web-a")
				assertForeign(t)
			})
		}
	})
}

// TestNFTCommentIsThePlugins: the comment is the one plugins v1.9.1 writes (pkg/ip/ipmasq_nftables_linux.go);
// the hashes were computed with sha512sum.
func TestNFTCommentIsThePlugins(t *testing.T) {
	want := "2e1cd95ebc98a3cd-8c275f058cb37716, net: cca-net, if: eth0, id: 34358a9fd5"
	if comment := nftComment("cca-net", "34358a9fd5"); comment != want {
		t.Errorf("comment %q, want %q", comment, want)
	}
}

// TestSimilarContainerNameClaimsNothing: a container whose instance is established is not another instance's,
// whatever its name.
func TestSimilarContainerNameClaimsNothing(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-0") // its container is web-web-0
	held := machine.addressOf(t, "web-0")
	similar := networkTestSpec("web-web-0")
	similar.ServiceName = "web-web"
	mustSucceed(t, containerdRuntime.Start(context.Background(), similar))
	machine.exit("web-web-0")
	mustSucceed(t, containerdRuntime.Start(context.Background(), similar))
	assertHolds(t, machine, "web-web-0", runningHoldings...)
	assertHolds(t, machine, "web-0", runningHoldings...)
	if again := machine.addressOf(t, "web-0"); again != held {
		t.Errorf("web-0 has %s, had %s", again, held)
	}
}

// TestReportFollowsTheMachine: what was reported without proof leaves the report when it is gone, and no
// resource of a running container is ever in it.
func TestReportFollowsTheMachine(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-running")
	mustSucceed(t, os.Remove(containerdRuntime.recordPath("web-running")))
	mustSucceed(t, os.Remove(machine.attachment(fakeNetworkName, "web-running")))
	stranger := machine.namespace("web-a")
	mustWrite(t, stranger, "")
	machine.addRule("10.100.1.200", "web-b")
	leftovers := machine.sweep(containerdRuntime)
	if leftovers.Preserved != 2 {
		t.Fatalf("leftovers %+v, want the namespace and the rules", leftovers)
	}
	mustSucceed(t, os.Remove(stranger))
	machine.removeRules("10.100.1.200", "web-b", "")
	mustStart(t, containerdRuntime, "web-a")
	mustStart(t, containerdRuntime, "web-b")
	machine.advance(networkSweepReadingGap + time.Second)
	if leftovers, _ = containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly()); !leftovers.Empty() {
		t.Errorf("leftovers %+v, want none", leftovers)
	}
}

// TestHangingNamespaceHoldsOnlyItsInstance: a creation that hangs holds up no other instance, a second start of
// its ID waits for it, and what it makes late is not used.
func TestHangingNamespaceHoldsOnlyItsInstance(t *testing.T) {
	machine := newFakeMachine(t)
	release := make(chan struct{})
	var first sync.Once
	machine.onStep = func(step string) {
		if step != "namespace" {
			return
		}
		hangs := false
		first.Do(func() { hangs = true })
		if hangs {
			<-release
		}
	}
	containerdRuntime := machine.newRuntime()
	waits := func() {
		t.Helper()
		var startError *StartError
		if !errors.As(containerdRuntime.Start(context.Background(), networkTestSpec("web-a")), &startError) ||
			startError.PreviousContainer != PreviousNetworkNotReleased {
			t.Fatalf("start error %+v, want waiting", startError)
		}
	}
	waits()
	mustStart(t, containerdRuntime, "web-b")
	waits()
	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for containerdRuntime.creationPending("web-a") {
		if time.Now().After(deadline) {
			t.Fatal("the creation did not end")
		}
		<-time.After(10 * time.Millisecond)
	}
	if _, statError := os.Stat(machine.namespace("web-a")); statError == nil {
		t.Error("the late namespace is left")
	}
	machine.advance(networkRetryMaxDelay)
	mustStart(t, containerdRuntime, "web-a")
	assertHolds(t, machine, "web-a", runningHoldings...)
}

// changeRange gives the machine's node another subnet, for the runtime and the fake allocator.
func (machine *fakeMachine) changeRange(prefix string) *ContainerdRuntime {
	machine.mutex.Lock()
	machine.prefix = prefix
	machine.mutex.Unlock()
	containerdRuntime := machine.newRuntime()
	containerdRuntime.networkCIDR = prefix + "0/24"
	containerdRuntime.SetNodeName("node-a")
	return containerdRuntime
}

// TestChangedRangeReaddresses: after the node's range changed, each instance gets an address of the new one,
// the record and the warning say what and why, and later restarts keep it.
func TestChangedRangeReaddresses(t *testing.T) {
	machine := newFakeMachine(t)
	mustStart(t, machine.newRuntime(), "web-a")
	previous := machine.addressOf(t, "web-a")
	machine.powerOff()
	var warnings bytes.Buffer
	earlierLogger := logging.Default()
	logging.SetDefault(logging.New(&warnings, logging.LevelWarn, logging.FormatJSON))
	defer logging.SetDefault(earlierLogger)
	containerdRuntime := machine.changeRange("10.100.2.")
	if _, listError := containerdRuntime.List(context.Background()); listError != nil {
		t.Fatal(listError)
	}
	mustStart(t, containerdRuntime, "web-a")
	assigned := machine.addressOf(t, "web-a")
	record, valid, _ := containerdRuntime.readRecord("web-a")
	if !strings.HasPrefix(assigned, "10.100.2.") || !valid || record.Address != assigned ||
		record.PreviousAddress != previous || record.AddressRange != "10.100.2.0/24" || record.ReaddressReason == "" {
		t.Fatalf("address %s, record %+v", assigned, record.recordedAddress)
	}
	for _, fact := range []string{"web-a", "node-a", previous, assigned, fakeSubnet, "10.100.2.0/24"} {
		if !strings.Contains(warnings.String(), fact) {
			t.Errorf("the warning does not name %s: %s", fact, warnings.String())
		}
	}
	machine.exit("web-a")
	mustStart(t, containerdRuntime, "web-a")
	if again := machine.addressOf(t, "web-a"); again != assigned {
		t.Errorf("web-a has %s, had %s", again, assigned)
	}
	t.Run("allocation_fails", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustStart(t, machine.newRuntime(), "web-a")
		previous := machine.addressOf(t, "web-a")
		machine.removeContainerOf("web-a")
		containerdRuntime := machine.changeRange("10.100.2.")
		machine.refuses["setup"] = true
		var startError *StartError
		if !errors.As(containerdRuntime.Start(context.Background(), networkTestSpec("web-a")), &startError) ||
			startError.PreviousContainer != PreviousNetworkNotReleased || !strings.Contains(startError.Reason, previous) {
			t.Fatalf("start error %+v, want waiting with the reason", startError)
		}
		assertHolds(t, machine, "web-a", "record")
		machine.refuses["setup"] = false
		machine.advance(networkRetryMaxDelay)
		mustStart(t, containerdRuntime, "web-a")
		if assigned := machine.addressOf(t, "web-a"); !strings.HasPrefix(assigned, "10.100.2.") {
			t.Errorf("web-a has %s", assigned)
		}
	})
	t.Run("unreadable_range", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustStart(t, machine.newRuntime(), "web-a")
		previous := machine.addressOf(t, "web-a")
		machine.removeContainerOf("web-a")
		containerdRuntime := machine.newRuntime()
		containerdRuntime.networkCIDR = "10.100"
		if containerdRuntime.Start(context.Background(), networkTestSpec("web-a")) == nil {
			t.Fatal("started without a known range")
		}
		if record, _, _ := containerdRuntime.readRecord("web-a"); record.Address != previous {
			t.Errorf("record %+v, want %s kept", record.recordedAddress, previous)
		}
	})
}
