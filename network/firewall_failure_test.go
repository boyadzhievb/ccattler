// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeFirewallScript stands in for ip, nft and iptables. A command fails when it, or the ruleset it applies,
// matches a line of "fail" (status 1) or of "locked" (status 4, as for a held lock); a line of "gone" answers that
// the chain does not exist. It remembers the LOG rule.
const fakeFirewallScript = `#!/bin/sh
directory=${0%/*}
[ "$1" = -w ] && shift 2 # the wait for the xtables lock is no part of what the command does
line="${0##*/} $*"
echo "$line" >>"$directory/commands"
input=
if [ "${0##*/}" = iptables-restore ]; then input="$directory/input"; cat >"$input"; cat "$input" >>"$directory/commands"; fi
if [ "${0##*/}" = nft ] && [ "$1" = -f ]; then cat "$2" >>"$directory/rulesets"; fi
subject() { echo "$line"; if [ "$1" = -f ]; then cat "$2"; fi; if [ -n "$input" ]; then cat "$input"; fi; }
if subject "$@" | grep -qEf "$directory/gone"; then echo "iptables: No chain/target/match by that name." >&2; exit 1; fi
if subject "$@" | grep -qEf "$directory/locked"; then echo "Cannot lock: $line" >&2; exit 4; fi
if subject "$@" | grep -qEf "$directory/fail"; then echo "Operation not permitted: $line" >&2; exit 1; fi
case "$*" in
"-C INPUT"*"-j LOG"*) [ -f "$directory/logged" ] || exit 1 ;;
"-I INPUT"*) : >"$directory/logged" ;;
"-t nat -D CCA_SERVICES"*) : >"$directory/rules" ;;
"-t nat -S CCA_SERVICES") if [ -f "$directory/rules" ]; then cat "$directory/rules"; fi ;;
esac
exit 0
`

// fakeFirewall is a directory with stand-ins for the tools of the selected backend.
type fakeFirewall struct {
	directory string // directory is the only entry of PATH.
}

// newFakeFirewall makes PATH hold only the named tools, so a tool not named is not installed.
func newFakeFirewall(t *testing.T, tools ...string) *fakeFirewall {
	t.Helper()
	fake := &fakeFirewall{directory: t.TempDir()}
	for _, name := range []string{"grep", "cat"} {
		path, lookupError := exec.LookPath(name)
		if lookupError != nil {
			t.Fatal(lookupError)
		}
		if linkError := os.Symlink(path, filepath.Join(fake.directory, name)); linkError != nil {
			t.Fatal(linkError)
		}
	}
	if slices.Contains(tools, "iptables") {
		tools = append(tools, "iptables-restore") // it comes with iptables
	}
	for _, name := range tools {
		writeError := os.WriteFile(filepath.Join(fake.directory, name), []byte(fakeFirewallScript), 0o700) //nolint:gosec // an executable stand-in
		if writeError != nil {
			t.Fatal(writeError)
		}
	}
	fake.set(t, "fail")
	fake.set(t, "gone")
	fake.set(t, "locked")
	t.Setenv("PATH", fake.directory)
	return fake
}

// set writes the lines of one of the fake's files.
func (fake *fakeFirewall) set(t *testing.T, file string, lines ...string) {
	t.Helper()
	content := strings.Join(lines, "\n")
	if content != "" {
		content += "\n"
	}
	if writeError := os.WriteFile(filepath.Join(fake.directory, file), []byte(content), 0o600); writeError != nil {
		t.Fatal(writeError)
	}
}

// commands returns how many run commands contain the part.
func (fake *fakeFirewall) commands(part string) int {
	content, _ := os.ReadFile(filepath.Join(fake.directory, "commands")) //nolint:gosec // the test's own file
	total := 0
	for _, line := range strings.Split(string(content), "\n") {
		if line != "" && strings.Contains(line, part) {
			total++
		}
	}
	return total
}

// firewallServices are two services; the second shows that a failure of the first stops nothing.
var firewallServices = []ServiceVIPConfig{
	{ServiceName: "api", VirtualIP: "10.200.0.1", Port: 80, Backends: []DataPlaneBackend{{Address: "10.100.1.2", Port: 80}}},
	{ServiceName: "web", VirtualIP: "10.200.0.2", Port: 80, Backends: []DataPlaneBackend{{Address: "10.100.1.3", Port: 80}}},
}

// firewallRoute returns a gate route on the first service with the sticky method.
func firewallRoute(stickyMethod string) []RouteDataPlaneConfig {
	route := RouteDataPlaneConfig{RouteName: "public", ServiceName: "api", VirtualIP: "10.200.0.1", Port: 80,
		StickyMethod: stickyMethod, Backends: []DataPlaneBackend{{Address: "10.100.1.2", Port: 80}}}
	if stickyMethod == "cookie" {
		route.CookieConfig = &RouteCookieConfig{Name: "sticky"}
	}
	return []RouteDataPlaneConfig{route}
}

// runFirewallPass is what one pass of the agent asks of a provider.
func runFirewallPass(provider DataPlaneProvider, services []ServiceVIPConfig, routes []RouteDataPlaneConfig) error {
	vipError := provider.ReconcileVIPDataPlane(context.Background(), services)
	return errors.Join(vipError, provider.ReconcileRouteDataPlane(context.Background(), routes))
}

// firewallFailure is one thing that cannot be programmed.
type firewallFailure struct {
	sticky string   // sticky is the method of the gate route, "" without one.
	fail   []string // fail are the patterns of the commands that fail.
	stale  bool     // stale means everything is programmed first and then removed by an empty pass.
	rest   string   // rest is a command that must still run, "" when none is expected.
}

// assertFailedUntilRepaired: two passes fail alike while the cause remains, and the next succeeds.
func assertFailedUntilRepaired(t *testing.T, fake *fakeFirewall, provider DataPlaneProvider, failure firewallFailure) {
	t.Helper()
	t.Cleanup(func() { _ = provider.Cleanup(context.Background()) })
	services, routes := firewallServices, []RouteDataPlaneConfig(nil)
	if failure.sticky != "" {
		routes = firewallRoute(failure.sticky)
	}
	if failure.stale {
		if passError := runFirewallPass(provider, services, routes); passError != nil {
			t.Fatalf("setup: %v", passError)
		}
		services, routes = nil, nil
	}
	fake.set(t, "fail", failure.fail...)
	first := runFirewallPass(provider, services, routes)
	second := runFirewallPass(provider, services, routes)
	if first == nil || second == nil {
		t.Fatalf("passes reported %v, then %v, want both failed", first, second)
	}
	third := runFirewallPass(provider, services, routes)
	if third == nil || third.Error() != second.Error() {
		t.Errorf("the reason changes from pass to pass:\n %v\n %v", second, third)
	}
	if !strings.Contains(second.Error(), "Operation not permitted") {
		t.Errorf("the command's message is missing: %v", second)
	}
	if failure.rest != "" && fake.commands(failure.rest) == 0 {
		t.Errorf("%q was not run", failure.rest)
	}
	fake.set(t, "fail")
	if passError := runFirewallPass(provider, services, routes); passError != nil {
		t.Errorf("after the repair: %v", passError)
	}
}

// TestFirewallFailureIsFailedSetup: spec node-network, "A firewall operation fails".
func TestFirewallFailureIsFailedSetup(t *testing.T) {
	apiChain, webChain := hashedFirewallName(iptablesServiceChainPrefix, "api"), hashedFirewallName(iptablesServiceChainPrefix, "web")
	routeChain := hashedFirewallName(iptablesRouteChainPrefix, "public")
	iptablesCases := map[string]firewallFailure{
		"a service address":    {fail: []string{"^ip addr add 10.200.0.1"}, rest: "-A " + webChain},
		"a service chain":      {fail: []string{"-A " + apiChain}, rest: "-A " + webChain},
		"a source-ip chain":    {sticky: "source-ip", fail: []string{"-A " + routeChain}},
		"a cookie chain":       {sticky: "cookie", fail: []string{"-A " + routeChain}},
		"the isolation rule":   {fail: []string{"-C INPUT .*DROP", "-A INPUT .*DROP"}, rest: "-A " + webChain},
		"the jump from output": {fail: []string{"-C OUTPUT", "-I OUTPUT"}, rest: "-A " + webChain},
		"a stale chain":        {fail: []string{"-X " + apiChain}, stale: true, rest: "-X " + webChain},
		"a stale route chain":  {sticky: "source-ip", fail: []string{"-X " + routeChain}, stale: true},
		"a stale jump rule":    {fail: []string{"-t nat -D CCA_SERVICES"}, stale: true},
	}
	for name, failure := range iptablesCases {
		t.Run("iptables/"+name, func(t *testing.T) {
			fake := newFakeFirewall(t, "iptables", "ip")
			fake.set(t, "rules", "-A CCA_SERVICES -d 10.200.0.1/32 -j "+apiChain)
			if name != "a stale jump rule" {
				fake.set(t, "rules")
			}
			assertFailedUntilRepaired(t, fake, NewIptablesDataPlane(), failure)
		})
	}
	nftablesCases := map[string]firewallFailure{
		"a service address": {fail: []string{"^ip addr add 10.200.0.1"}, rest: "addr add 10.200.0.2"},
		"the ruleset":       {fail: []string{"^nft -f"}},
		"a source-ip chain": {sticky: "source-ip", fail: []string{"chain " + hashedFirewallName(nftablesRouteChainPrefix, "public")}},
		"a cookie chain":    {sticky: "cookie", fail: []string{"redirect to"}},
	}
	for name, failure := range nftablesCases {
		t.Run("nftables/"+name, func(t *testing.T) {
			assertFailedUntilRepaired(t, newFakeFirewall(t, "nft", "ip"), NewNftablesDataPlane(), failure)
		})
	}
}

// TestFirewallFailureIsFailedSetupWithoutPilingUpRules: a failing isolation rule is retried every second, and
// no rule is added again each time. A chain that is already gone is no failure.
func TestFirewallFailureIsFailedSetupWithoutPilingUpRules(t *testing.T) {
	fake := newFakeFirewall(t, "iptables", "ip")
	provider := NewIptablesDataPlane()
	fake.set(t, "fail", "-C INPUT .*DROP", "-A INPUT .*DROP")
	for range 3 {
		if passError := runFirewallPass(provider, firewallServices, nil); passError == nil {
			t.Fatal("the pass succeeded without the isolation rule")
		}
	}
	if inserted := fake.commands("-I INPUT"); inserted != 1 {
		t.Errorf("the LOG rule was inserted %d times, want once", inserted)
	}

	fake.set(t, "fail")
	if passError := runFirewallPass(provider, firewallServices, nil); passError != nil {
		t.Fatal(passError)
	}
	fake.set(t, "gone", "-[FX] "+iptablesServiceChainPrefix)
	if passError := runFirewallPass(provider, nil, nil); passError != nil {
		t.Errorf("a chain that is already gone failed the pass: %v", passError)
	}
}

// TestFirewallFailureIsFailedSetupInTheSamePass: nftables applies changed gate routes in the pass that brings
// them, and applies nothing twice while they stay.
func TestFirewallFailureIsFailedSetupInTheSamePass(t *testing.T) {
	fake := newFakeFirewall(t, "nft", "ip")
	provider := NewNftablesDataPlane()
	for pass, wantedApplies := range []int{2, 3, 4} {
		if passError := runFirewallPass(provider, firewallServices, firewallRoute("source-ip")); passError != nil {
			t.Fatal(passError)
		}
		if applied := fake.commands("nft -f"); applied != wantedApplies {
			t.Errorf("after pass %d: %d applies, want %d", pass+1, applied, wantedApplies)
		}
	}
}

// TestUnselectedFirewallBackendIsNoFailure: spec node-network, "The other backend is missing".
func TestUnselectedFirewallBackendIsNoFailure(t *testing.T) {
	cases := map[string]struct {
		tools    []string                 // tools are the installed ones.
		provider func() DataPlaneProvider // provider is the selected backend.
	}{
		"nftables without iptables": {[]string{"nft", "ip"}, func() DataPlaneProvider { return NewNftablesDataPlane() }},
		"iptables without nft":      {[]string{"iptables", "ip"}, func() DataPlaneProvider { return NewIptablesDataPlane() }},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			newFakeFirewall(t, testCase.tools...)
			provider := testCase.provider()
			t.Cleanup(func() { _ = provider.Cleanup(context.Background()) })
			for _, sticky := range []string{"source-ip", "cookie"} {
				if passError := runFirewallPass(provider, firewallServices, firewallRoute(sticky)); passError != nil {
					t.Errorf("%s: %v", sticky, passError)
				}
			}
		})
	}
}
