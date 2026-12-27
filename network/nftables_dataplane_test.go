// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"strings"
	"testing"
)

func TestNftablesBuildVIPRulesetSingleService(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{
			ServiceName: "web",
			VirtualIP:   "10.200.0.1",
			Port:        80,
			Backends: []DataPlaneBackend{
				{Address: "192.168.1.10", Port: 8080},
				{Address: "192.168.1.11", Port: 8080},
			},
		},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.Contains(ruleset, "table ip cca") {
		t.Error("ruleset should contain table declaration")
	}
	if !strings.Contains(ruleset, "chain prerouting") {
		t.Error("ruleset should contain prerouting chain")
	}
	if !strings.Contains(ruleset, "chain output") {
		t.Error("ruleset should contain output chain")
	}
	if !strings.Contains(ruleset, "chain postrouting") {
		t.Error("ruleset should contain postrouting chain")
	}
	if !strings.Contains(ruleset, "ct status dnat masquerade") {
		t.Error("ruleset should contain masquerade rule for DNAT'd packets")
	}
	if !strings.Contains(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "web")) {
		t.Error("ruleset should contain the per-service chain of web")
	}
	if !strings.Contains(ruleset, "numgen random mod 2") {
		t.Error("ruleset should contain a random numgen choice with mod 2 for 2 backends")
	}
	if !strings.Contains(ruleset, "10.200.0.1 . tcp . 80 : goto "+hashedFirewallName(nftablesServiceChainPrefix, "web")) {
		t.Error("ruleset should contain verdict map entry dispatching VIP to service chain")
	}

	if !desiredServiceChains[hashedFirewallName(nftablesServiceChainPrefix, "web")] {
		t.Error("desiredServiceChains should contain the chain of web")
	}
	if !desiredVIPAddresses["10.200.0.1"] {
		t.Error("desiredVIPAddresses should contain 10.200.0.1")
	}
}

func TestNftablesBuildVIPRulesetSingleBackend(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{
			ServiceName: "redis",
			VirtualIP:   "10.200.0.2",
			Port:        6379,
			Backends: []DataPlaneBackend{
				{Address: "192.168.1.20", Port: 6379},
			},
		},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if strings.Contains(ruleset, "numgen") {
		t.Error("single-backend service should use direct dnat, not numgen")
	}
	if !strings.Contains(ruleset, "dnat to 192.168.1.20:6379") {
		t.Error("ruleset should contain direct dnat to the single backend")
	}
}

func TestNftablesBuildVIPRulesetEmptyBackendsSkipped(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{
			ServiceName: "empty",
			VirtualIP:   "10.200.0.3",
			Port:        80,
			Backends:    []DataPlaneBackend{},
		},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if strings.Contains(ruleset, hashedFirewallName(nftablesServiceChainPrefix, "empty")) {
		t.Error("service with no backends should not generate a chain")
	}
	if len(desiredServiceChains) != 0 {
		t.Errorf("desiredServiceChains should be empty, got %d entries", len(desiredServiceChains))
	}
}

func TestNftablesBuildVIPRulesetMultipleServices(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{
			ServiceName: "web",
			VirtualIP:   "10.200.0.1",
			Port:        80,
			Backends:    []DataPlaneBackend{{Address: "10.0.0.1", Port: 8080}},
		},
		{
			ServiceName: "api",
			VirtualIP:   "10.200.0.2",
			Port:        443,
			Protocol:    "tcp",
			Backends: []DataPlaneBackend{
				{Address: "10.0.0.2", Port: 9090},
				{Address: "10.0.0.3", Port: 9090},
				{Address: "10.0.0.4", Port: 9090},
			},
		},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.Contains(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "web")) {
		t.Error("should contain the chain of web")
	}
	if !strings.Contains(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "api")) {
		t.Error("should contain the chain of api")
	}
	if !strings.Contains(ruleset, "numgen random mod 3") {
		t.Error("api service with 3 backends should have numgen mod 3")
	}
	if len(desiredServiceChains) != 2 {
		t.Errorf("desiredServiceChains should have 2 entries, got %d", len(desiredServiceChains))
	}
}

func TestNftablesBuildVIPRulesetDeterministicOrder(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "zeta", VirtualIP: "10.200.0.3", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.3", Port: 80}}},
		{ServiceName: "alpha", VirtualIP: "10.200.0.1", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 80}}},
		{ServiceName: "mid", VirtualIP: "10.200.0.2", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.2", Port: 80}}},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	alphaIndex := strings.Index(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "alpha"))
	midIndex := strings.Index(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "mid"))
	zetaIndex := strings.Index(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "zeta"))

	if alphaIndex < 0 || alphaIndex > midIndex || midIndex > zetaIndex {
		t.Error("service chains should be ordered alphabetically by service name")
	}
}

func TestNftablesBuildVIPRulesetUDPProtocol(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{
			ServiceName: "dns",
			VirtualIP:   "10.200.0.10",
			Port:        53,
			Protocol:    "udp",
			Backends: []DataPlaneBackend{
				{Address: "10.0.0.1", Port: 53},
			},
		},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.Contains(ruleset, "10.200.0.10 . udp . 53 : goto "+hashedFirewallName(nftablesServiceChainPrefix, "dns")) {
		t.Error("UDP service should have udp in the verdict map entry")
	}
}

func TestNftablesBuildRouteRulesetSourceIPSticky(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	routeConfigs := []RouteDataPlaneConfig{
		{
			RouteName:    "web-public",
			ServiceName:  "web",
			VirtualIP:    "10.200.0.1",
			Port:         80,
			StickyMethod: "source-ip",
			Backends: []DataPlaneBackend{
				{Address: "10.0.0.1", Port: 8080},
				{Address: "10.0.0.2", Port: 8080},
			},
		},
	}

	nftablesDataPlane.lastRouteConfigs = routeConfigs
	ruleset, _, routeChains, _ := nftablesDataPlane.buildDesiredRuleset()
	chainName := hashedFirewallName(nftablesRouteChainPrefix, "web-public")

	if !strings.Contains(ruleset, "table ip cca {") {
		t.Error("route ruleset must be wrapped in table ip cca block")
	}
	if !strings.Contains(ruleset, "chain "+chainName+" {") {
		t.Error("should contain the route chain")
	}
	if !strings.Contains(ruleset, "jhash ip saddr mod 2 seed 0xcca") {
		t.Error("source-ip sticky should use jhash on source address")
	}
	if !routeChains.names[chainName] {
		t.Error("the route chain names should contain the chain")
	}
}

func TestNftablesBuildRouteRulesetEmptyReturnsEmpty(t *testing.T) {
	routeChains := NewNftablesDataPlane().buildRouteChains(nil)

	if routeChains.definitions != "" || len(routeChains.names) != 0 || len(routeChains.dispatch) != 0 {
		t.Errorf("empty route config should produce no chains, got %+v", routeChains)
	}
}

func TestNftablesRouteOverridesVIPDispatch(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "web", VirtualIP: "10.200.0.1", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 8080}, {Address: "10.0.0.2", Port: 8080}}},
	}
	routeConfigs := []RouteDataPlaneConfig{
		{
			RouteName:    "web-public",
			ServiceName:  "web",
			VirtualIP:    "10.200.0.1",
			Port:         80,
			StickyMethod: "source-ip",
			Backends: []DataPlaneBackend{
				{Address: "10.0.0.1", Port: 8080},
				{Address: "10.0.0.2", Port: 8080},
			},
		},
	}

	nftablesDataPlane.lastServiceConfigs, nftablesDataPlane.lastRouteConfigs = serviceConfigs, routeConfigs
	ruleset, _, routeChains, _ := nftablesDataPlane.buildDesiredRuleset()
	serviceChain := hashedFirewallName(nftablesServiceChainPrefix, "web")
	routeChain := hashedFirewallName(nftablesRouteChainPrefix, "web-public")

	if !strings.Contains(ruleset, "10.200.0.1 . tcp . 80 : goto "+routeChain) {
		t.Error("dispatch map should use the route chain instead of the service chain when a route exists")
	}
	if !strings.Contains(ruleset, "chain "+serviceChain+" {") {
		t.Error("service chain should still be generated for fallback")
	}
	if !strings.Contains(ruleset, "chain "+routeChain+" {") {
		t.Error("route chain should be included in the same atomic ruleset")
	}
	if !strings.Contains(ruleset, "jhash ip saddr mod 2 seed 0xcca") {
		t.Error("route chain should use jhash for source-ip sticky")
	}
	if !routeChains.names[routeChain] {
		t.Error("the route chain names should contain the chain")
	}
}

func TestNftablesBuildVIPRulesetAtomicFlush(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "web", VirtualIP: "10.200.0.1", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 80}}},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.HasPrefix(ruleset, "table ip cca {}\ndelete table ip cca\n") {
		t.Error("ruleset should begin with create+delete for safe table replacement")
	}
}

func TestNftablesNewProviderInitializesCleanState(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()

	if nftablesDataPlane.initialized {
		t.Error("new provider should not be initialized")
	}
	if len(nftablesDataPlane.activeServiceChains) != 0 {
		t.Error("new provider should have no active service chains")
	}
	if len(nftablesDataPlane.activeRouteChains) != 0 {
		t.Error("new provider should have no active route chains")
	}
	if len(nftablesDataPlane.activeVIPAddresses) != 0 {
		t.Error("new provider should have no active VIP addresses")
	}
}

func TestNftablesBuildVIPRulesetVerdictMapHooksPresent(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "web", VirtualIP: "10.200.0.1", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 80}}},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.Contains(ruleset, "hook prerouting priority -100") {
		t.Error("prerouting chain should hook at dstnat priority (-100)")
	}
	if !strings.Contains(ruleset, "hook output priority -100") {
		t.Error("output chain should hook at dstnat priority (-100) for host-originated traffic")
	}
	if !strings.Contains(ruleset, "hook postrouting priority 100") {
		t.Error("postrouting chain should hook at srcnat priority (100)")
	}
}

func TestNftablesEffectiveProtocolDefault(t *testing.T) {
	serviceConfig := ServiceVIPConfig{ServiceName: "test", Protocol: ""}
	if serviceConfig.EffectiveProtocol() != "tcp" {
		t.Errorf("empty protocol should default to tcp, got %q", serviceConfig.EffectiveProtocol())
	}
}

func TestNftablesEffectiveProtocolExplicit(t *testing.T) {
	serviceConfig := ServiceVIPConfig{ServiceName: "test", Protocol: "udp"}
	if serviceConfig.EffectiveProtocol() != "udp" {
		t.Errorf("explicit udp should remain udp, got %q", serviceConfig.EffectiveProtocol())
	}
}

func TestNftablesContainerIsolationChainPresent(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "web", VirtualIP: "10.200.0.1", Port: 80,
			Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 80}}},
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	ruleset := nftablesDataPlane.buildVIPRuleset(serviceConfigs, desiredServiceChains, desiredVIPAddresses, nftablesRouteChains{})

	if !strings.Contains(ruleset, "chain container_isolation") {
		t.Error("ruleset should contain container_isolation filter chain")
	}
	if !strings.Contains(ruleset, "type filter hook input priority 0") {
		t.Error("container_isolation chain should be an input filter chain")
	}
	if !strings.Contains(ruleset, `iifname "cca0" tcp dport 2379-2380`) {
		t.Error("container_isolation should block etcd ports from the container bridge")
	}
	if !strings.Contains(ruleset, "counter drop") {
		t.Error("container_isolation should drop and count blocked packets")
	}
	if !strings.Contains(ruleset, `log prefix "cca:etcd-blocked: "`) {
		t.Error("container_isolation should log blocked packets with prefix")
	}
	if !strings.Contains(ruleset, "limit rate 1/minute") {
		t.Error("container_isolation should rate-limit logging to avoid journal flooding")
	}
}

// TestFirewallNamesMatchTheDocumentedCommand: a name is what the command in the troubleshooting page prints,
// printf %s <name> | openssl dgst -sha256 -binary | base32 | cut -c1-22.
func TestFirewallNamesMatchTheDocumentedCommand(t *testing.T) {
	if got := hashedFirewallName("svc_", "shop"); got != "svc_RWIADUZMNJYD3FMSDJ3RCU" {
		t.Errorf("hashedFirewallName(svc_, shop) = %q", got)
	}
}

// TestNftablesDeletingLastRouteRestoresServiceDispatch removes the only
// sticky route and checks that the next VIP ruleset dispatches to the
// service chain again, with no route chain left.
func TestNftablesDeletingLastRouteRestoresServiceDispatch(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	stickyRoute := RouteDataPlaneConfig{
		RouteName: "web-public", ServiceName: "web",
		VirtualIP: "10.200.0.1", Port: 80, StickyMethod: "source-ip",
		Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 8080}},
	}
	ctx := context.Background()
	_ = nftablesDataPlane.ReconcileRouteDataPlane(ctx, []RouteDataPlaneConfig{stickyRoute})
	_ = nftablesDataPlane.ReconcileRouteDataPlane(ctx, nil)

	nftablesDataPlane.lastServiceConfigs = []ServiceVIPConfig{{
		ServiceName: "web", VirtualIP: "10.200.0.1", Port: 80,
		Backends: []DataPlaneBackend{{Address: "10.0.0.1", Port: 8080}},
	}}
	ruleset, _, routeChains, _ := nftablesDataPlane.buildDesiredRuleset()

	routeChain := hashedFirewallName(nftablesRouteChainPrefix, "web-public")
	if strings.Contains(ruleset, routeChain) || len(routeChains.names) != 0 {
		t.Fatalf("deleted route must leave no dispatch or chain:\n%s", ruleset)
	}
	if !strings.Contains(ruleset, "10.200.0.1 . tcp . 80 : goto "+hashedFirewallName(nftablesServiceChainPrefix, "web")) {
		t.Fatalf("VIP must dispatch to the service chain again:\n%s", ruleset)
	}
}
