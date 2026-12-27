// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// ruleWithLookup matches a rule that holds a map or a set of its own; a rewrite would replace it (M373, D8).
var ruleWithLookup = regexp.MustCompile(`(mod \d+[^\n]*map \{)|(dport \{)`)

// rulesetsSince returns what the stand-in for nft was given since the last call.
func (fake *fakeFirewall) rulesetsSince(t *testing.T) string {
	t.Helper()
	path := filepath.Join(fake.directory, "rulesets")
	content, readError := os.ReadFile(path) //nolint:gosec // the test's own file
	if readError != nil && !os.IsNotExist(readError) {
		t.Fatal(readError)
	}
	fake.set(t, "rulesets")
	return string(content)
}

// TestRepeatedPassKeepsTableAndMap: only the first pass, and the first after a cleanup, replaces the table
// (spec "Rewrites replace no map"). It needs no namespace.
func TestRepeatedPassKeepsTableAndMap(t *testing.T) {
	fake := newFakeFirewall(t, "nft", "ip")
	provider := NewNftablesDataPlane()
	backends := []DataPlaneBackend{{Address: "10.100.1.2", Port: 80}, {Address: "10.100.2.2", Port: 80},
		{Address: "10.100.3.2", Port: 80}}
	services := []ServiceVIPConfig{
		{ServiceName: "api", VirtualIP: "10.200.0.1", Port: 80, Backends: backends},
		{ServiceName: "web", VirtualIP: "10.200.0.2", Port: 80, Backends: backends[:2]},
	}
	routes := firewallRoute("source-ip")
	routes[0].Backends = backends
	pass := func() string {
		if passError := runFirewallPass(provider, services, routes); passError != nil {
			t.Fatal(passError)
		}
		return fake.rulesetsSince(t)
	}
	if first := pass(); !strings.Contains(first, "delete table ip cca") {
		t.Errorf("the first pass does not replace the table:\n%s", first)
	}
	later := pass()
	for _, destructive := range []string{"delete table", "flush table", "delete map", "flush map", "delete element", "delete chain"} {
		if strings.Contains(later, destructive) {
			t.Errorf("a pass with nothing changed holds %q:\n%s", destructive, later)
		}
	}
	if lookup := ruleWithLookup.FindString(later); lookup != "" {
		t.Errorf("a rule holds a lookup of its own, %q:\n%s", lookup, later)
	}
	if !strings.Contains(later, "add element ip cca vip_dispatch") {
		t.Errorf("a later pass does not restore the map's entries:\n%s", later)
	}
	if cleanupError := provider.Cleanup(context.Background()); cleanupError != nil {
		t.Fatal(cleanupError)
	}
	if again := pass(); !strings.Contains(again, "delete table ip cca") {
		t.Errorf("the first pass after a cleanup does not replace the table:\n%s", again)
	}
}

// TestDuplicateAddressFailsThePass: two services with instances on one address, protocol and port fail both
// passes and nft is given nothing, so the rules in force stay; no service wins. It needs no namespace.
func TestDuplicateAddressFailsThePass(t *testing.T) {
	backends := []DataPlaneBackend{{Address: "10.100.1.2", Port: 80}}
	service := func(name, protocol string, instances []DataPlaneBackend) ServiceVIPConfig {
		return ServiceVIPConfig{ServiceName: name, VirtualIP: "10.200.0.1", Port: 80, Protocol: protocol, Backends: instances}
	}
	allowed := []ServiceVIPConfig{service("web", "", backends), service("dns", "udp", backends), service("idle", "tcp", nil)}
	duplicated := append(slices.Clone(allowed), service("api", "tcp", backends))
	for name, earlierPass := range map[string]bool{"first pass": false, "later pass": true} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeFirewall(t, "nft", "ip")
			provider := NewNftablesDataPlane()
			if earlierPass {
				if passError := runFirewallPass(provider, allowed, nil); passError != nil {
					t.Fatal(passError)
				}
				fake.rulesetsSince(t)
			}
			vipError := provider.ReconcileVIPDataPlane(context.Background(), duplicated)
			routeError := provider.ReconcileRouteDataPlane(context.Background(), firewallRoute("source-ip"))
			for pass, passError := range map[string]error{"VIP": vipError, "route": routeError} {
				for _, named := range []string{"api", "web", "10.200.0.1 . tcp . 80"} {
					if passError == nil || !strings.Contains(passError.Error(), named) {
						t.Errorf("the %s pass returned %v, want an error that names %q", pass, passError, named)
					}
				}
			}
			if given := fake.rulesetsSince(t); given != "" {
				t.Errorf("nft was given rules:\n%s", given)
			}
			if fake.commands("addr add 10.200.0.1/32") != 1 {
				t.Error("the service address was not set up as usual")
			}
			if passError := runFirewallPass(provider, allowed, nil); passError != nil {
				t.Errorf("after the duplicate is gone: %v", passError)
			}
			if fake.rulesetsSince(t) == "" {
				t.Error("after the duplicate is gone nothing was written")
			}
		})
	}
}
