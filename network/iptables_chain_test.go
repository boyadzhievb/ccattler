// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// natTableScript is a stand-in for iptables that keeps the nat table: "chains" lists the user chains, "nat"
// the rules. It refuses chain names over 28 characters and the removal of a referenced chain, and writes to
// "gaps" every change after which an address of "watch" has no jump to a chain with rules.
const natTableScript = `#!/bin/sh
directory=${0%/*}
[ "$1" = -w ] && shift 2 # the wait for the xtables lock is no part of what the command does
line="${0##*/} $*"
echo "$line" >>"$directory/commands"
if echo "$line" | grep -qEf "$directory/fail"; then echo "Operation not permitted: $line" >&2; exit 1; fi
nat="$directory/nat" chains="$directory/chains"
if [ "${0##*/}" = iptables-restore ]; then
  # All of the input or nothing: a declared chain is emptied and filled in the same step.
  input="$directory/input"
  cat >"$input"
  cat "$input" >>"$directory/commands"
  if refused=$(grep -m1 -Ef "$directory/fail" "$input"); then echo "Operation not permitted: $refused" >&2; exit 1; fi
  while read -r declared rest; do
    case "$declared" in
    :*) chain=${declared#:}
        [ ${#chain} -le 28 ] || { echo "chain name too long" >&2; exit 2; }
        grep -qxF -- "$chain" "$chains" || echo "$chain" >>"$chains"
        grep -v -- "^-A $chain " "$nat" >"$nat.new"; cat "$nat.new" >"$nat" ;;
    -A) echo "$declared $rest" >>"$nat" ;;
    esac
  done <"$input"
  action=restore
else
[ "$1" = -t ] || exit 0
action=$3 chain=$4
shift 4
rule="-A $chain${*:+ $*}"
fi
known() { case "$chain" in PREROUTING|OUTPUT|POSTROUTING) return 0;; esac; grep -qxF -- "$chain" "$chains"; }
missing() { echo "iptables: No chain/target/match by that name." >&2; exit 1; }
rewrite() { cat "$nat.new" >"$nat"; }
case "$action" in
-N) [ ${#chain} -le 28 ] || { echo "chain name too long" >&2; exit 2; }
    known && { echo "Chain already exists." >&2; exit 1; }
    echo "$chain" >>"$chains" ;;
-F) known || missing; grep -v -- "^-A $chain " "$nat" >"$nat.new"; rewrite ;;
-X) known || missing
    if grep -qE -- "-j $chain\$" "$nat"; then echo "CHAIN_DEL failed (Device or resource busy)" >&2; exit 1; fi
    grep -vxF -- "$chain" "$chains" >"$chains.new"; cat "$chains.new" >"$chains" ;;
-A) known || missing; echo "$rule" >>"$nat" ;;
-I) shift; { echo "-A $chain $*"; cat "$nat"; } >"$nat.new"; rewrite ;;
-C) grep -qxF -- "$rule" "$nat" || exit 1 ;;
-D) removed=; : >"$nat.new"
    while IFS= read -r existing; do
      if [ -z "$removed" ] && [ "$existing" = "$rule" ]; then removed=1; continue; fi
      echo "$existing" >>"$nat.new"
    done <"$nat"
    rewrite; [ -n "$removed" ] || missing ;;
-S) known || missing; echo "-N $chain"; grep -- "^-A $chain " "$nat"; exit 0 ;;
esac
while IFS= read -r address; do
  served=
  for target in $(grep -- "^-A CCA_SERVICES -d $address/32 " "$nat" | while read -r all; do echo "${all##* -j }"; done); do
    grep -q -- "^-A $target " "$nat" && served=1
  done
  [ -n "$served" ] || echo "$address after: $line" >>"$directory/gaps"
done <"$directory/watch"
exit 0
`

// newNatTable is a fake firewall whose iptables keeps the nat table.
func newNatTable(t *testing.T) *fakeFirewall {
	t.Helper()
	fake := newFakeFirewall(t, "ip")
	for _, name := range []string{"iptables", "iptables-restore"} {
		writeError := os.WriteFile(filepath.Join(fake.directory, name), []byte(natTableScript), 0o700) //nolint:gosec // an executable stand-in
		if writeError != nil {
			t.Fatal(writeError)
		}
	}
	for _, file := range []string{"nat", "chains", "watch", "gaps"} {
		fake.set(t, file)
	}
	return fake
}

// lines returns the lines of one of the fake's files.
func (fake *fakeFirewall) lines(file string) []string {
	content, _ := os.ReadFile(filepath.Join(fake.directory, file)) //nolint:gosec // the test's own file
	return strings.FieldsFunc(string(content), func(character rune) bool { return character == '\n' })
}

// jumpTargets returns the targets of the CCA_SERVICES rules for the address, in order.
func (fake *fakeFirewall) jumpTargets(virtualIP string) []string {
	var targets []string
	for _, rule := range fake.lines("nat") {
		if strings.HasPrefix(rule, "-A CCA_SERVICES -d "+virtualIP+"/32 ") {
			fields := strings.Fields(rule)
			targets = append(targets, fields[len(fields)-1])
		}
	}
	return targets
}

// namedService returns a service with one backend at the numbered address.
func namedService(name string, number int) ServiceVIPConfig {
	return ServiceVIPConfig{ServiceName: name, VirtualIP: fmt.Sprintf("10.200.0.%d", number), Port: 80,
		Backends: []DataPlaneBackend{{Address: fmt.Sprintf("10.100.1.%d", number), Port: 80}}}
}

// namedRoute returns a source-ip sticky route at the numbered address.
func namedRoute(name string, number int) RouteDataPlaneConfig {
	return RouteDataPlaneConfig{RouteName: name, ServiceName: "web", VirtualIP: fmt.Sprintf("10.200.0.%d", number),
		Port: 8080, StickyMethod: "source-ip", Backends: []DataPlaneBackend{{Address: "10.100.1.2", Port: 80}}}
}

// TestIptablesLongAndSimilarNames: every service and sticky route gets its own chain that iptables accepts,
// the same after a restart of the agent (F1).
func TestIptablesLongAndSimilarNames(t *testing.T) {
	fake := newNatTable(t)
	beginning := strings.Repeat("a", 60)
	var services []ServiceVIPConfig
	for index, name := range []string{strings.Repeat("s", 63), beginning + "-one", beginning + "-two",
		"team/payments.api", "team/payments_api", "team.payments/api"} {
		services = append(services, namedService(name, index+1))
	}
	routes := []RouteDataPlaneConfig{namedRoute(strings.Repeat("r", 180), 101), namedRoute("public.web", 102),
		namedRoute("public_web", 103)}
	var first []string
	for restart := range 2 {
		if passError := runFirewallPass(NewIptablesDataPlane(), services, routes); passError != nil {
			t.Fatalf("after restart %d: %v", restart, passError)
		}
		var targets []string
		for number := range 104 {
			targets = append(targets, fake.jumpTargets(fmt.Sprintf("10.200.0.%d", number))...)
		}
		distinct := slices.Compact(slices.Sorted(slices.Values(targets)))
		if len(targets) != 9 || len(distinct) != 9 {
			t.Fatalf("jump targets %v: want nine different chains, one per service and route", targets)
		}
		if restart == 1 && !slices.Equal(first, targets) {
			t.Errorf("the names changed after a restart: %v, then %v", first, targets)
		}
		first = targets
	}
}

// TestIptablesJumpRemovalMatchesTheExactChain: removing the jumps to a chain keeps those of chains whose
// name only begins with it (F3).
func TestIptablesJumpRemovalMatchesTheExactChain(t *testing.T) {
	fake := newNatTable(t)
	kept := []string{"-A CCA_SERVICES -d 10.200.0.2/32 -j CCA_SVC_shop-01", "-A CCA_SERVICES -d 10.200.0.3/32 -j CCA_SVC_shop-02"}
	fake.set(t, "chains", "CCA_SERVICES")
	fake.set(t, "nat", kept[0], "-A CCA_SERVICES -d 10.200.0.1/32 -j CCA_SVC_shop", kept[1])
	if removeError := removeJumpRuleFromMainChain("CCA_SVC_shop"); removeError != nil {
		t.Fatal(removeError)
	}
	if rules := fake.lines("nat"); !slices.Equal(rules, kept) {
		t.Errorf("rules left: %q, want %q", rules, kept)
	}
}

// TestIptablesRemovedServiceKeepsTheOthers: after a service is removed, every service whose name begins with
// its name still has its jump rule after every pass (F3).
func TestIptablesRemovedServiceKeepsTheOthers(t *testing.T) {
	for _, others := range []int{2, 20} {
		t.Run(fmt.Sprintf("%d others", others), func(t *testing.T) {
			fake := newNatTable(t)
			provider := NewIptablesDataPlane()
			services := []ServiceVIPConfig{namedService("shop", 1)}
			for index := 1; index <= others; index++ {
				services = append(services, namedService(fmt.Sprintf("shop-%02d", index), index+1))
			}
			if passError := runFirewallPass(provider, services, nil); passError != nil {
				t.Fatal(passError)
			}
			for pass := range 3 {
				if passError := runFirewallPass(provider, services[1:], nil); passError != nil {
					t.Errorf("pass %d: %v", pass, passError)
				}
				for _, service := range services[1:] {
					if targets := fake.jumpTargets(service.VirtualIP); len(targets) != 1 {
						t.Errorf("pass %d: %s has the jumps %v, want one", pass, service.ServiceName, targets)
					}
				}
				if targets := fake.jumpTargets(services[0].VirtualIP); len(targets) != 0 {
					t.Errorf("pass %d: the removed service still has %v", pass, targets)
				}
			}
		})
	}
}

// TestIptablesRestoreTakesOnlyCheckedValues: no stored address, port, protocol or gate name adds a line to
// what iptables-restore reads; a bad one fails its own chain only.
func TestIptablesRestoreTakesOnlyCheckedValues(t *testing.T) {
	const injected = "\nCOMMIT\n*filter\n-A INPUT -j DROP\n\""
	cases := map[string]func(service *ServiceVIPConfig){
		"address":      func(service *ServiceVIPConfig) { service.Backends[0].Address += injected },
		"a name":       func(service *ServiceVIPConfig) { service.Backends[0].Address = "backend.example" },
		"IPv6 address": func(service *ServiceVIPConfig) { service.Backends[0].Address = "fd00::1" },
		"no port":      func(service *ServiceVIPConfig) { service.Backends[0].Port = 0 },
		"port too big": func(service *ServiceVIPConfig) { service.Backends[0].Port = 65536 },
		"protocol":     func(service *ServiceVIPConfig) { service.Protocol = "tcp" + injected },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newNatTable(t)
			services := []ServiceVIPConfig{namedService("api", 1), namedService("web", 2)}
			spoil(&services[0])
			apiChain := hashedFirewallName(iptablesServiceChainPrefix, "api")
			passError := NewIptablesDataPlane().ReconcileVIPDataPlane(context.Background(), services)
			if passError == nil || !strings.Contains(passError.Error(), apiChain) {
				t.Errorf("error %v, want one that names the chain %s", passError, apiChain)
			}
			if fake.commands("-A INPUT -j DROP") != 0 || len(fake.natRules(apiChain)) != 0 {
				t.Errorf("the refused value reached iptables-restore: %q", fake.lines("commands"))
			}
			if len(fake.natRules(hashedFirewallName(iptablesServiceChainPrefix, "web"))) != 1 {
				t.Error("the other service's chain is not written")
			}
		})
	}
	t.Run("gate name", func(t *testing.T) {
		fake := newNatTable(t)
		route := namedRoute("gate"+injected, 101)
		if passError := runFirewallPass(NewIptablesDataPlane(), nil, []RouteDataPlaneConfig{route}); passError != nil {
			t.Fatal(passError)
		}
		rules := fake.natRules(hashedFirewallName(iptablesRouteChainPrefix, route.RouteName))
		if fake.commands("-A INPUT -j DROP") != 0 || len(rules) != 2 {
			t.Errorf("rules of the gate: %q", rules)
		}
	})
}

// foreignRules are rules and chains of somebody else, one of them named like an earlier CCattler chain.
var foreignRules = []string{
	"-A PREROUTING -p tcp --dport 2222 -j CCA_SVC_mine",
	"-A CCA_SVC_mine -j RETURN",
	"-A OUTPUT -j CCA_SVCX",
	"-A CCA_SVCX -j RETURN",
}

// installEarlierRelease runs the commands an agent before M372 ran for these services and the route "public".
func installEarlierRelease(t *testing.T, fake *fakeFirewall, services ...ServiceVIPConfig) {
	t.Helper()
	run := func(arguments ...string) {
		if output, runError := exec.Command("iptables", append([]string{"-t", "nat"}, arguments...)...).CombinedOutput(); runError != nil { //nolint:gosec // test setup
			t.Fatalf("%v: %s", arguments, output)
		}
	}
	run("-N", "CCA_SERVICES")
	run("-I", "PREROUTING", "1", "-j", "CCA_SERVICES")
	run("-I", "OUTPUT", "1", "-j", "CCA_SERVICES")
	chain := func(name, virtualIP, port string) {
		run("-N", name)
		run("-A", name, "-p", "tcp", "-j", "DNAT", "--to-destination", "10.100.9.9:80")
		run("-A", "CCA_SERVICES", "-d", virtualIP+"/32", "-p", "tcp", "--dport", port, "-j", name)
	}
	for _, service := range services {
		chain("CCA_SVC_"+service.ServiceName, service.VirtualIP, "80")
	}
	chain("CCA_RT_public", "10.200.0.101", "8080")
	run("-N", "CCA_SVC_mine")
	run("-N", "CCA_SVCX")
	for _, rule := range foreignRules {
		fields := strings.Fields(rule)
		run(fields...)
	}
}

// earlierJumps returns the CCA_SERVICES rules that jump to a chain of an earlier release.
func (fake *fakeFirewall) earlierJumps() []string {
	return slices.DeleteFunc(fake.lines("nat"), func(rule string) bool {
		return !strings.HasPrefix(rule, "-A CCA_SERVICES ") ||
			!strings.Contains(rule, "-j CCA_SVC_") && !strings.Contains(rule, "-j CCA_RT_")
	})
}

// assertForeignUntouched: every rule of somebody else is still there.
func assertForeignUntouched(t *testing.T, fake *fakeFirewall) {
	t.Helper()
	for _, rule := range foreignRules {
		if !slices.Contains(fake.lines("nat"), rule) {
			t.Errorf("the foreign rule %q is gone", rule)
		}
	}
}

// TestIptablesUpgradeReplacesEarlierChains: the chains of an earlier release are removed once the new ones are
// in place, no address is without a chain meanwhile, and nothing of somebody else changes (F1).
func TestIptablesUpgradeReplacesEarlierChains(t *testing.T) {
	fake := newNatTable(t)
	services := []ServiceVIPConfig{namedService("shop", 1), namedService("shop-01", 2)}
	installEarlierRelease(t, fake, append(slices.Clone(services), namedService("deleted-meanwhile", 3))...)
	fake.set(t, "watch", "10.200.0.1", "10.200.0.2", "10.200.0.101")
	provider := NewIptablesDataPlane()
	routes := []RouteDataPlaneConfig{namedRoute("public", 101)}
	if passError := runFirewallPass(provider, services, routes); passError != nil {
		t.Fatal(passError)
	}
	if gaps := fake.lines("gaps"); len(gaps) != 0 {
		t.Errorf("an address had no chain: %q", gaps)
	}
	fake.set(t, "watch")
	if passError := runFirewallPass(provider, services, routes); passError != nil {
		t.Fatalf("second pass: %v", passError)
	}
	if left := fake.earlierJumps(); len(left) != 0 {
		t.Errorf("earlier jumps left: %q", left)
	}
	for _, chain := range []string{"CCA_SVC_shop", "CCA_SVC_shop-01", "CCA_SVC_deleted-meanwhile", "CCA_RT_public"} {
		if slices.Contains(fake.lines("chains"), chain) {
			t.Errorf("the chain %s is left", chain)
		}
	}
	for _, virtualIP := range []string{"10.200.0.1", "10.200.0.2", "10.200.0.101"} {
		if targets := fake.jumpTargets(virtualIP); len(targets) != 1 {
			t.Errorf("%s has the jumps %v, want one", virtualIP, targets)
		}
	}
	assertForeignUntouched(t, fake)
}

// TestIptablesUpgradeKeepsAnEarlierChainWithoutReplacement: while a new chain cannot be programmed, the
// earlier one of that service stays, also when another whose name begins the same is removed (F1, F3).
func TestIptablesUpgradeKeepsAnEarlierChainWithoutReplacement(t *testing.T) {
	fake := newNatTable(t)
	services := []ServiceVIPConfig{namedService("shop", 1), namedService("shop-01", 2)}
	installEarlierRelease(t, fake, services...)
	fake.set(t, "fail", "-A CCA-S-.*10.100.1.2:")
	provider := NewIptablesDataPlane()
	for pass := range 2 {
		if passError := runFirewallPass(provider, services, nil); passError == nil {
			t.Fatalf("pass %d succeeded", pass)
		}
		if targets := fake.jumpTargets("10.200.0.2"); !slices.Equal(targets, []string{"CCA_SVC_shop-01"}) {
			t.Errorf("pass %d: the failed service has the jumps %v, want the earlier one", pass, targets)
		}
		if targets := fake.jumpTargets("10.200.0.1"); len(targets) != 1 || targets[0] == "CCA_SVC_shop" {
			t.Errorf("pass %d: the other service has the jumps %v, want the new one only", pass, targets)
		}
	}
	fake.set(t, "fail")
	if passError := runFirewallPass(provider, services, nil); passError != nil {
		t.Fatal(passError)
	}
	if left := fake.earlierJumps(); len(left) != 0 {
		t.Errorf("earlier jumps left: %q", left)
	}
}

// TestIptablesReferencedEarlierChain: an earlier chain that a foreign rule jumps to cannot be removed. The
// pass fails and names it, the new chain serves the address, and it succeeds once the rule is gone (F1).
func TestIptablesReferencedEarlierChain(t *testing.T) {
	fake := newNatTable(t)
	services := []ServiceVIPConfig{namedService("shop", 1)}
	installEarlierRelease(t, fake, services...)
	reference := []string{"PREROUTING", "-p", "tcp", "--dport", "9999", "-j", "CCA_SVC_shop"}
	if runError := runIptablesStrict(append([]string{"-t", "nat", "-A"}, reference...)...); runError != nil {
		t.Fatal(runError)
	}
	provider := NewIptablesDataPlane()
	for pass := range 2 {
		passError := runFirewallPass(provider, services, nil)
		if passError == nil || !strings.Contains(passError.Error(), "CCA_SVC_shop") {
			t.Fatalf("pass %d: error %v, want one that names the chain", pass, passError)
		}
		if targets := fake.jumpTargets("10.200.0.1"); len(targets) != 1 || targets[0] == "CCA_SVC_shop" {
			t.Errorf("pass %d: jumps %v, want the new chain only", pass, targets)
		}
	}
	assertForeignUntouched(t, fake)
	if runError := runIptablesStrict(append([]string{"-t", "nat", "-D"}, reference...)...); runError != nil {
		t.Fatalf("the foreign rule was changed: %v", runError)
	}
	if passError := runFirewallPass(provider, services, nil); passError != nil {
		t.Errorf("after the foreign rule was removed: %v", passError)
	}
}

// TestIptablesCleanupRemovesEarlierChains: an agent stopped before its first pass leaves no earlier chain.
func TestIptablesCleanupRemovesEarlierChains(t *testing.T) {
	fake := newNatTable(t)
	installEarlierRelease(t, fake, namedService("shop", 1))
	if cleanupError := NewIptablesDataPlane().Cleanup(context.Background()); cleanupError != nil {
		t.Fatal(cleanupError)
	}
	for _, chain := range []string{"CCA_SVC_shop", "CCA_RT_public", "CCA_SERVICES"} {
		if slices.Contains(fake.lines("chains"), chain) {
			t.Errorf("the chain %s is left", chain)
		}
	}
	assertForeignUntouched(t, fake)
}

// TestNftablesLongNames: a 63-character service has a chain that the ruleset defines and dispatches to.
func TestNftablesLongNames(t *testing.T) {
	name := strings.Repeat("s", 63)
	ruleset := NewNftablesDataPlane().GenerateVIPRuleset([]ServiceVIPConfig{namedService(name, 1)})
	chain := hashedFirewallName(nftablesServiceChainPrefix, name)
	if !strings.Contains(ruleset, "chain "+chain+" {") || !strings.Contains(ruleset, "goto "+chain) || len(chain) > 255 {
		t.Errorf("the chain of the service is missing:\n%s", ruleset)
	}
}
