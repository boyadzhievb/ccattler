// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The limits of the tools: a chain name of nftables, one of iptables, and the name of an xt_recent list.
const (
	nftablesChainNameLimit = 255
	iptablesChainNameLimit = 28
	recentListNameLimit    = 199
)

var (
	chainPattern       = regexp.MustCompile(`^    chain (\S+) \{$`)
	dispatchPattern    = regexp.MustCompile(`^\s+(\S+) \. (?:tcp|udp) \. (\d+) : goto (\S+?),?$`)
	destinationPattern = regexp.MustCompile(`(\d+\.\d+\.\d+\.\d+)(?::| \. )(\d+)`)
	redirectPattern    = regexp.MustCompile(`redirect to :(\d+)`)
)

// parsedRuleset is what a generated nftables ruleset defines and where it sends each address.
type parsedRuleset struct {
	chains   map[string]string // chains maps a chain name to its rules.
	dispatch map[string]string // dispatch maps "address:port" to the chain it goes to.
}

// parseRuleset reads a generated ruleset. A chain defined twice and a dispatch to a chain that is not defined
// fail the test: nft merges the first and refuses the whole ruleset for the second.
func parseRuleset(t *testing.T, ruleset string) parsedRuleset {
	t.Helper()
	parsed := parsedRuleset{chains: map[string]string{}, dispatch: map[string]string{}}
	current := ""
	for _, line := range strings.Split(ruleset, "\n") {
		if match := chainPattern.FindStringSubmatch(line); match != nil {
			current = match[1]
			if _, twice := parsed.chains[current]; twice {
				t.Errorf("the chain %s is defined twice", current)
			}
			parsed.chains[current] = ""
		} else if line == "    }" {
			current = ""
		} else if current != "" {
			parsed.chains[current] += line + "\n"
		}
		if match := dispatchPattern.FindStringSubmatch(line); match != nil {
			parsed.dispatch[match[1]+":"+match[2]] = match[3]
		}
	}
	for address, chain := range parsed.dispatch {
		if _, defined := parsed.chains[chain]; !defined {
			t.Errorf("%s goes to the chain %.60s, which the ruleset does not define", address, chain)
		}
	}
	return parsed
}

// destinations returns the sorted backends a text of rules names.
func destinations(rules string) []string {
	var found []string
	for _, match := range destinationPattern.FindAllStringSubmatch(rules, -1) {
		if !strings.HasPrefix(match[1], "127.") {
			found = append(found, match[1]+":"+match[2])
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(found)))
}

// gatedServices returns one service and one sticky gate in front of it per gate name, each with own backends.
func gatedServices(sticky string, gateNames, serviceNames []string) ([]ServiceVIPConfig, []RouteDataPlaneConfig) {
	var services []ServiceVIPConfig
	var routes []RouteDataPlaneConfig
	for index, gateName := range gateNames {
		backends := []DataPlaneBackend{
			{Address: fmt.Sprintf("10.100.%d.1", index+1), Port: 80},
			{Address: fmt.Sprintf("10.100.%d.2", index+1), Port: 80},
		}
		service := ServiceVIPConfig{ServiceName: serviceNames[index], Port: 80, Backends: backends,
			VirtualIP: fmt.Sprintf("10.200.0.%d", index+1)}
		route := RouteDataPlaneConfig{RouteName: gateName, ServiceName: service.ServiceName,
			VirtualIP: service.VirtualIP, Port: 80, StickyMethod: sticky, Backends: backends}
		if sticky == "cookie" {
			route.CookieConfig = &RouteCookieConfig{Name: "sticky"}
		}
		services, routes = append(services, service), append(routes, route)
	}
	return services, routes
}

// natRules returns the rules of the fake's chain.
func (fake *fakeFirewall) natRules(chain string) []string {
	return slices.DeleteFunc(fake.lines("nat"), func(rule string) bool { return !strings.HasPrefix(rule, "-A "+chain+" ") })
}

// recentLists returns the xt_recent list names a chain's rules use.
func recentLists(rules []string) []string {
	var names []string
	for _, rule := range rules {
		fields := strings.Fields(rule)
		if index := slices.Index(fields, "--name"); index >= 0 {
			names = append(names, fields[index+1])
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

// assertOwnBackendsNftables: the address goes to the gate's own sticky chain, which leads only to its backends.
func assertOwnBackendsNftables(t *testing.T, provider *NftablesDataPlane, route RouteDataPlaneConfig) {
	t.Helper()
	parsed := parseRuleset(t, provider.appliedRuleset)
	chain := parsed.dispatch[fmt.Sprintf("%s:%d", route.VirtualIP, route.Port)]
	if !strings.HasPrefix(chain, "rt_") || len(chain) > nftablesChainNameLimit {
		t.Errorf("gate %.40s: its address goes to %.60s (%d characters), want its sticky chain", route.RouteName, chain, len(chain))
		return
	}
	want := destinations(fmt.Sprintf("%s:80 %s:80", route.Backends[0].Address, route.Backends[1].Address))
	if route.StickyMethod == "source-ip" {
		if got := destinations(parsed.chains[chain]); !slices.Equal(got, want) {
			t.Errorf("gate %.40s leads to %v, want %v", route.RouteName, got, want)
		}
		return
	}
	match := redirectPattern.FindStringSubmatch(parsed.chains[chain])
	ownPort := provider.cookieProxy.ListenPort(route.RouteName)
	if match == nil || match[1] != fmt.Sprint(ownPort) {
		t.Errorf("gate %.40s redirects with %v, want its own proxy port %d", route.RouteName, match, ownPort)
	}
	if proxy := provider.cookieProxy.activeRoutes[route.RouteName]; proxy == nil || !slices.Equal(proxy.backends, route.Backends) {
		t.Errorf("gate %.40s: its proxy does not have its own backends", route.RouteName)
	}
}

// assertOwnBackendsIptables: every chain the address jumps to leads only to the gate's own backends.
func assertOwnBackendsIptables(t *testing.T, fake *fakeFirewall, provider *IptablesDataPlane, route RouteDataPlaneConfig) {
	t.Helper()
	chains := fake.jumpTargets(route.VirtualIP)
	if len(chains) != 2 || chains[0] == chains[1] {
		t.Errorf("gate %.40s: %s jumps to %v, want its service chain and its gate chain", route.RouteName, route.VirtualIP, chains)
	}
	want := destinations(fmt.Sprintf("%s:80 %s:80", route.Backends[0].Address, route.Backends[1].Address))
	for _, chain := range chains {
		rules := strings.Join(fake.natRules(chain), "\n")
		if len(chain) > iptablesChainNameLimit {
			t.Errorf("the chain %s is over the limit", chain)
		}
		proxyDestination := fmt.Sprintf("127.0.0.1:%d", provider.cookieProxy.ListenPort(route.RouteName))
		if strings.Contains(rules, "127.0.0.1:") {
			if !strings.Contains(rules, "--to-destination "+proxyDestination) {
				t.Errorf("gate %.40s: chain %s goes to another gate's proxy: %s", route.RouteName, chain, rules)
			}
		} else if got := destinations(rules); !slices.Equal(got, want) {
			t.Errorf("gate %.40s: chain %s leads to %v, want %v", route.RouteName, chain, got, want)
		}
		for _, list := range recentLists(fake.natRules(chain)) {
			if len(list) > recentListNameLimit {
				t.Errorf("gate %.40s: the client list name has %d characters", route.RouteName, len(list))
			}
		}
	}
}

// assertNoSharedRecentList: no client list is used by two chains.
func assertNoSharedRecentList(t *testing.T, fake *fakeFirewall) {
	t.Helper()
	owner := map[string]string{}
	for _, chain := range fake.lines("chains") {
		for _, list := range recentLists(fake.natRules(chain)) {
			if other, used := owner[list]; used {
				t.Errorf("the chains %s and %s share the client list %s", other, chain, list)
			}
			owner[list] = chain
		}
	}
}

// assertGatedServices runs two passes with the backend and checks each gate's address and rules.
func assertGatedServices(t *testing.T, backend string, services []ServiceVIPConfig, routes []RouteDataPlaneConfig) {
	t.Helper()
	var fake *fakeFirewall
	var provider DataPlaneProvider
	if backend == "nftables" {
		fake, provider = newFakeFirewall(t, "nft", "ip"), NewNftablesDataPlane()
	} else {
		fake, provider = newNatTable(t), NewIptablesDataPlane()
	}
	t.Cleanup(func() { _ = provider.Cleanup(context.Background()) })
	for pass := range 2 {
		if passError := runFirewallPass(provider, services, routes); passError != nil {
			t.Fatalf("pass %d: %v", pass, passError)
		}
	}
	for _, route := range routes {
		switch typed := provider.(type) {
		case *NftablesDataPlane:
			assertOwnBackendsNftables(t, typed, route)
		case *IptablesDataPlane:
			assertOwnBackendsIptables(t, fake, typed, route)
		}
	}
	if backend == "iptables" {
		assertNoSharedRecentList(t, fake)
	}
}

// TestLongGateNamesOnEveryBackend: spec node-network, "Long gate names". Stored gates over the limit that
// apply enforces keep working (F5).
func TestLongGateNamesOnEveryBackend(t *testing.T) {
	var gateNames, serviceNames []string
	for index, length := range []int{193, 252, 253} {
		gateNames = append(gateNames, strings.Repeat("g", length))
		serviceNames = append(serviceNames, fmt.Sprintf("web-%d", index))
	}
	for _, backend := range []string{"nftables", "iptables"} {
		for _, sticky := range []string{"source-ip", "cookie"} {
			t.Run(backend+"/"+sticky, func(t *testing.T) {
				services, routes := gatedServices(sticky, gateNames, serviceNames)
				assertGatedServices(t, backend, services, routes)
			})
		}
	}
}

// TestLookAlikeGatesStayApart: spec node-network, "Names that look alike, two tenants" (F6).
func TestLookAlikeGatesStayApart(t *testing.T) {
	gateNames := []string{"shop-pub", "shop_pub", "shop.pub", "shop:pub"}
	serviceNames := []string{"payments/shop", "payments_shop", "payments-shop", "payments.shop"}
	for _, backend := range []string{"nftables", "iptables"} {
		for _, sticky := range []string{"source-ip", "cookie"} {
			t.Run(backend+"/"+sticky, func(t *testing.T) {
				services, routes := gatedServices(sticky, gateNames, serviceNames)
				assertGatedServices(t, backend, services, routes)
			})
		}
	}
}

// failingListen is a listen that always fails, for a cookie proxy that cannot start.
func failingListen(string, string) (net.Listener, error) {
	return nil, errors.New("no port for the proxy")
}

// TestGateWithoutProxyStopsNoOtherRules: spec node-network, "One gate that cannot be programmed" (F5).
func TestGateWithoutProxyStopsNoOtherRules(t *testing.T) {
	services, routes := gatedServices("source-ip", []string{"broken-gate", "other-gate"}, []string{"api", "web"})
	routes[0].StickyMethod, routes[0].CookieConfig = "cookie", &RouteCookieConfig{Name: "sticky"}
	t.Run("nftables", func(t *testing.T) {
		newFakeFirewall(t, "nft", "ip")
		provider := NewNftablesDataPlane()
		t.Cleanup(func() { _ = provider.Cleanup(context.Background()) })
		provider.cookieProxy.listen = failingListen
		if passError := provider.ReconcileVIPDataPlane(context.Background(), services); passError != nil {
			t.Fatalf("the pass before the first gate pass: %v", passError)
		}
		assertBrokenGateOnly(t, provider, services, routes)
		parsed := parseRuleset(t, provider.appliedRuleset)
		if chain := parsed.dispatch["10.200.0.1:80"]; !strings.HasPrefix(chain, "svc_") {
			t.Errorf("the service of the broken gate goes to %q, want its own chain", chain)
		} else if got := destinations(parsed.chains[chain]); !slices.Equal(got, []string{"10.100.1.1:80", "10.100.1.2:80"}) {
			t.Errorf("the service of the broken gate leads to %v", got)
		}
		if chain := parsed.dispatch["10.200.0.2:80"]; !strings.HasPrefix(chain, "rt_") {
			t.Errorf("the other gate is not programmed: %q", chain)
		}
		provider.cookieProxy.listen = net.Listen
		if passError := runFirewallPass(provider, services, routes); passError != nil {
			t.Fatalf("after the repair: %v", passError)
		}
		assertOwnBackendsNftables(t, provider, routes[0])
	})
	t.Run("iptables", func(t *testing.T) {
		fake := newNatTable(t)
		provider := NewIptablesDataPlane()
		t.Cleanup(func() { _ = provider.Cleanup(context.Background()) })
		provider.cookieProxy.listen = failingListen
		assertBrokenGateOnly(t, provider, services, routes)
		if chains := fake.jumpTargets("10.200.0.1"); len(chains) != 1 || !strings.HasPrefix(chains[0], "CCA-S-") {
			t.Errorf("the service of the broken gate jumps to %v, want its own chain only", chains)
		}
		assertOwnBackendsIptables(t, fake, provider, routes[1])
	})
}

// assertBrokenGateOnly: while the proxy cannot listen, every pass fails alike and names the gate, also when
// nothing changed, and a change of another service is still applied.
func assertBrokenGateOnly(t *testing.T, provider DataPlaneProvider, services []ServiceVIPConfig, routes []RouteDataPlaneConfig) {
	t.Helper()
	var reasons []string
	for range 3 {
		passError := runFirewallPass(provider, services, routes)
		if passError == nil || !strings.Contains(passError.Error(), "broken-gate") {
			t.Fatalf("pass error %v, want one that names the gate", passError)
		}
		reasons = append(reasons, passError.Error())
	}
	if reasons[1] != reasons[2] {
		t.Errorf("the reason changes: %q, then %q", reasons[1], reasons[2])
	}
	added := append(slices.Clone(services), namedService("added-meanwhile", 9))
	if passError := runFirewallPass(provider, added, routes); passError == nil {
		t.Error("the pass with a change succeeded without the proxy")
	}
	if nftablesProvider, isNftables := provider.(*NftablesDataPlane); isNftables {
		if _, programmed := parseRuleset(t, nftablesProvider.appliedRuleset).dispatch["10.200.0.9:80"]; !programmed {
			t.Error("a service added meanwhile is not programmed")
		}
	}
}

// randomGates returns gates with random names, sticky methods and some without backends, one service each.
func randomGates(random *rand.Rand) ([]ServiceVIPConfig, []RouteDataPlaneConfig) {
	const alphabet = "ab-_.:"
	names := map[string]bool{}
	for range 1 + random.IntN(8) {
		var name strings.Builder
		length := 1 + random.IntN(8)
		if random.IntN(4) == 0 {
			length = 180 + random.IntN(120)
		}
		for range length {
			name.WriteByte(alphabet[random.IntN(len(alphabet))])
		}
		names[name.String()] = true
	}
	gateNames := slices.Sorted(maps.Keys(names))
	services, routes := gatedServices("source-ip", gateNames, gateNames)
	for index := range routes {
		routes[index].StickyMethod = []string{"source-ip", "cookie", "", "unknown"}[random.IntN(4)]
		if routes[index].StickyMethod == "cookie" {
			routes[index].CookieConfig = &RouteCookieConfig{Name: "sticky"}
		}
		if random.IntN(5) == 0 {
			routes[index].Backends = nil
		}
		if random.IntN(5) == 0 {
			services[index].Backends = nil
		}
	}
	return services, routes
}

// TestEveryFirewallNameIsDefinedUniqueAndWithinLimit: for many random gates, every dispatch target is a
// defined chain, and every chain name fits its tool and belongs to one name only.
func TestEveryFirewallNameIsDefinedUniqueAndWithinLimit(t *testing.T) {
	validName := regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	nftablesFake := newFakeFirewall(t, "nft", "ip")
	natFake := newNatTable(t)
	random := rand.New(rand.NewPCG(372, 1)) //nolint:gosec // a repeatable test input
	for round := range 12 {
		services, routes := randomGates(random)
		proxiesFail := random.IntN(3) == 0

		t.Setenv("PATH", nftablesFake.directory)
		nftablesProvider := NewNftablesDataPlane()
		if proxiesFail {
			nftablesProvider.cookieProxy.listen = failingListen
		}
		_ = runFirewallPass(nftablesProvider, services, routes)
		parsed := parseRuleset(t, nftablesProvider.appliedRuleset)
		for chain := range parsed.chains {
			if len(chain) > nftablesChainNameLimit || !validName.MatchString(chain) {
				t.Errorf("round %d: nftables chain name %q", round, chain)
			}
		}
		_ = nftablesProvider.Cleanup(context.Background())

		t.Setenv("PATH", natFake.directory)
		natFake.set(t, "nat")
		natFake.set(t, "chains")
		iptablesProvider := NewIptablesDataPlane()
		if proxiesFail {
			iptablesProvider.cookieProxy.listen = failingListen
		}
		_ = runFirewallPass(iptablesProvider, services, routes)
		jumps := map[string]string{}
		for _, service := range services {
			for _, chain := range natFake.jumpTargets(service.VirtualIP) {
				if other, used := jumps[chain]; used || len(chain) > iptablesChainNameLimit || len(natFake.natRules(chain)) == 0 {
					t.Errorf("round %d: chain %q of %.40q, also of %.40q, or empty or too long", round, chain, service.ServiceName, other)
				}
				jumps[chain] = service.ServiceName
			}
		}
		assertNoSharedRecentList(t, natFake)
		_ = iptablesProvider.Cleanup(context.Background())
	}
}
