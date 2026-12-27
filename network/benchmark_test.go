// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"strings"
	"testing"
)

func TestGenerateSyntheticServiceConfigsCount(t *testing.T) {
	serviceConfigs := GenerateSyntheticServiceConfigs(100, 3)
	if len(serviceConfigs) != 100 {
		t.Errorf("expected 100 service configs, got %d", len(serviceConfigs))
	}
	for _, serviceConfig := range serviceConfigs {
		if len(serviceConfig.Backends) != 3 {
			t.Errorf("expected 3 backends for %s, got %d",
				serviceConfig.ServiceName, len(serviceConfig.Backends))
		}
		if serviceConfig.Protocol != "tcp" {
			t.Errorf("expected tcp protocol for %s, got %s",
				serviceConfig.ServiceName, serviceConfig.Protocol)
		}
	}
}

func TestGenerateSyntheticServiceConfigsUniqueVIPs(t *testing.T) {
	serviceConfigs := GenerateSyntheticServiceConfigs(500, 2)
	seenVIPs := make(map[string]bool)
	for _, serviceConfig := range serviceConfigs {
		if seenVIPs[serviceConfig.VirtualIP] {
			t.Errorf("duplicate VIP: %s", serviceConfig.VirtualIP)
		}
		seenVIPs[serviceConfig.VirtualIP] = true
	}
}

func TestCountIptablesVIPCommandsScaling(t *testing.T) {
	tenServices := GenerateSyntheticServiceConfigs(10, 3)
	hundredServices := GenerateSyntheticServiceConfigs(100, 3)

	tenCount := CountIptablesVIPCommands(tenServices)
	hundredCount := CountIptablesVIPCommands(hundredServices)

	// 10 services × (restore + jump check) + 1 listing of the main chain = 21
	if tenCount != 21 {
		t.Errorf("10 services: expected 21 commands, got %d", tenCount)
	}
	if hundredCount != 201 {
		t.Errorf("100 services: expected 201 commands, got %d", hundredCount)
	}

	// Must scale linearly
	if hundredCount <= tenCount {
		t.Error("iptables command count must grow with service count")
	}
}

func TestGenerateVIPRulesetProducesValidRuleset(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()
	serviceConfigs := GenerateSyntheticServiceConfigs(10, 3)

	ruleset := nftablesDataPlane.GenerateVIPRuleset(serviceConfigs)

	if !strings.Contains(ruleset, "table ip cca") {
		t.Error("ruleset should contain table declaration")
	}
	if !strings.Contains(ruleset, "map vip_dispatch") {
		t.Error("ruleset should contain verdict map")
	}
	if !strings.Contains(ruleset, "chain "+hashedFirewallName(nftablesServiceChainPrefix, "svc-0000")+" {") {
		t.Error("ruleset should contain per-service chains")
	}
	if !strings.Contains(ruleset, "numgen random mod 3") {
		t.Error("ruleset should contain a random numgen choice for 3 backends")
	}
}

func TestGenerateVIPRulesetScaling(t *testing.T) {
	nftablesDataPlane := NewNftablesDataPlane()

	smallRuleset := nftablesDataPlane.GenerateVIPRuleset(
		GenerateSyntheticServiceConfigs(10, 3))
	largeRuleset := nftablesDataPlane.GenerateVIPRuleset(
		GenerateSyntheticServiceConfigs(100, 3))

	if len(largeRuleset) <= len(smallRuleset) {
		t.Error("larger service count should produce larger ruleset")
	}

	smallChainCount := strings.Count(smallRuleset, "chain svc_")
	largeChainCount := strings.Count(largeRuleset, "chain svc_")
	if smallChainCount != 10 {
		t.Errorf("expected 10 service chains, got %d", smallChainCount)
	}
	if largeChainCount != 100 {
		t.Errorf("expected 100 service chains, got %d", largeChainCount)
	}
}

func TestCountIptablesVIPCommandsEmptyBackends(t *testing.T) {
	serviceConfigs := []ServiceVIPConfig{
		{ServiceName: "empty", VirtualIP: "10.200.0.1", Port: 80},
	}
	commandCount := CountIptablesVIPCommands(serviceConfigs)
	// A service without backends costs nothing: only the listing of the main chain is left.
	if commandCount != 1 {
		t.Errorf("expected 1 command for an empty service, got %d", commandCount)
	}
}
