// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The iptables rules every node has, whatever its services (M373, designs D10 and D11), with a stand-in for
// the tools.

package network

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// sharedRuleFailure is a shared rule, or a service's jump, with the commands that check and add it.
type sharedRuleFailure struct {
	check string // check is the pattern of the command that looks for the rule.
	add   string // add is the pattern of the command that adds it.
}

// sharedRuleFailures are the rules whose check or addition can fail.
var sharedRuleFailures = map[string]sharedRuleFailure{
	"main chain":       {"-t nat -S CCA_SERVICES", "-t nat -N CCA_SERVICES"},
	"prerouting jump":  {"-C PREROUTING", "-I PREROUTING"},
	"output jump":      {"-C OUTPUT", "-I OUTPUT"},
	"masquerade":       {"-C POSTROUTING", "-A POSTROUTING"},
	"etcd log rule":    {"-C INPUT .*-j LOG", "-I INPUT .*-j LOG"},
	"etcd drop rule":   {"-C INPUT .*-j DROP", "-A INPUT .*-j DROP"},
	"a service's jump": {"-t nat -C CCA_SERVICES", "-t nat -A CCA_SERVICES"},
}

// matching returns how many of the recorded commands match the pattern.
func (fake *fakeFirewall) matching(pattern string) int {
	expression := regexp.MustCompile(pattern)
	return len(slices.DeleteFunc(fake.lines("commands"), func(line string) bool { return !expression.MatchString(line) }))
}

// TestSharedRuleFailureFailsThePass: a shared rule that cannot be checked or added fails the pass, no copy is
// added, and the next good pass succeeds (spec "A shared rule cannot be checked or restored").
func TestSharedRuleFailureFailsThePass(t *testing.T) {
	for name, rule := range sharedRuleFailures {
		t.Run(name+" cannot be checked", func(t *testing.T) {
			assertSharedRuleFails(t, rule.check, func(fake *fakeFirewall) { fake.set(t, "locked", rule.check) }, rule.add, 0)
		})
		t.Run(name+" is refused", func(t *testing.T) {
			assertSharedRuleFails(t, rule.add, func(fake *fakeFirewall) { fake.set(t, "fail", rule.check, rule.add) }, rule.add, 2)
		})
	}
}

// assertSharedRuleFails breaks a rule after a good pass, wants two passes to fail alike and name the command,
// and counts the additions of the two.
func assertSharedRuleFails(t *testing.T, named string, breakRule func(*fakeFirewall), add string, wantedAdditions int) {
	t.Helper()
	fake := newFakeFirewall(t, "iptables", "ip")
	provider := NewIptablesDataPlane()
	if passError := runFirewallPass(provider, firewallServices[:1], nil); passError != nil {
		t.Fatal(passError)
	}
	additions := fake.matching(add)
	breakRule(fake)
	for pass := range 2 {
		passError := provider.ReconcileVIPDataPlane(context.Background(), firewallServices[:1])
		// The pattern's words name the rule: the chain, and the target of an isolation rule.
		for _, word := range strings.Split(named, " .*") {
			if passError == nil || !strings.Contains(passError.Error(), word) {
				t.Errorf("pass %d returned %v, want an error that names %q", pass+1, passError, word)
			}
		}
	}
	if added := fake.matching(add) - additions; added != wantedAdditions {
		t.Errorf("%d additions while it failed, want %d", added, wantedAdditions)
	}
	fake.set(t, "locked")
	fake.set(t, "fail")
	if passError := runFirewallPass(provider, firewallServices[:1], nil); passError != nil {
		t.Errorf("after the repair: %v", passError)
	}
}

// repeatedPassChecks are the checks of the shared rules, each run once in a pass.
var repeatedPassChecks = []string{"-t nat -S CCA_SERVICES", "-C PREROUTING", "-C OUTPUT", "-C POSTROUTING",
	"-C INPUT .*-j LOG", "-C INPUT .*-j DROP"}

// TestCountIptablesVIPCommandsMatchesAPass: the benchmark's number is what a repeated pass runs for the
// services, apart from the checks of the shared rules.
func TestCountIptablesVIPCommandsMatchesAPass(t *testing.T) {
	services := append(GenerateSyntheticServiceConfigs(10, 3), ServiceVIPConfig{ServiceName: "empty", VirtualIP: "10.200.9.9", Port: 80})
	fake := newFakeFirewall(t, "iptables", "ip")
	provider := NewIptablesDataPlane()
	if passError := provider.ReconcileVIPDataPlane(context.Background(), services); passError != nil {
		t.Fatal(passError)
	}
	fake.set(t, "commands")
	if passError := provider.ReconcileVIPDataPlane(context.Background(), services); passError != nil {
		t.Fatal(passError)
	}
	ran := fake.matching(`^iptables(-restore)? `)
	for _, check := range repeatedPassChecks {
		ran -= min(1, fake.matching(check))
	}
	if counted := CountIptablesVIPCommands(services); counted != ran {
		t.Errorf("counted %d commands, a pass ran %d:\n%s", counted, ran, strings.Join(fake.lines("commands"), "\n"))
	}
}
