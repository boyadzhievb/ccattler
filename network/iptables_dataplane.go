// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/boyadzhievb/ccattler/logging"
)

// iptablesMainChain is the top-level CCattler chain in the nat table.
// All VIP DNAT rules live in per-service sub-chains jumped to from here.
const iptablesMainChain = "CCA_SERVICES"

// iptablesServiceChainPrefix begins the name of a per-service chain; a hash of the service name follows.
const iptablesServiceChainPrefix = "CCA-S-"

// chainNameHashBytes is how much of the name's SHA-256 a chain name keeps (16 hex characters). With the
// prefix that is 22 characters; iptables allows 28.
const chainNameHashBytes = 8

// legacyServiceChainPrefix and legacyRouteChainPrefix began the chain names before M372, followed by the
// service or route name. Such chains are removed once their replacement is in place.
const (
	legacyServiceChainPrefix = "CCA_SVC_"
	legacyRouteChainPrefix   = "CCA_RT_"
)

// vipDummyInterface is the name of the dummy network interface used to
// assign VIP addresses so the kernel accepts packets destined for them.
const vipDummyInterface = "cca-vip0"

// maxJumpRuleRemovalAttempts is the maximum number of iterations when
// removing all jump rules from CCA_SERVICES that target a given
// per-service chain. Multiple passes are needed because iptables -D
// removes only one matching rule per invocation.
const maxJumpRuleRemovalAttempts = 20

// iptablesRouteChainPrefix begins the name of a per-route chain; a hash of the route name follows.
const iptablesRouteChainPrefix = "CCA-R-"

// IptablesDataPlane programs iptables nat-table DNAT rules for VIP-based
// load balancing, analogous to kube-proxy in iptables mode. For each
// service VIP it creates a per-service chain with round-robin DNAT rules
// using the iptables statistic module (--mode nth). VIP addresses are
// assigned to a dummy interface (cca0) so the kernel accepts the packets.
//
// Chain layout:
//
//	PREROUTING → CCA_SERVICES → CCA-S-<hash of "web"> → DNAT to backends
//	OUTPUT     → CCA_SERVICES → CCA-S-<hash of "web"> → DNAT to backends
//	                           → CCA-R-<hash of route> → DNAT with xt_recent (source-ip sticky)
type IptablesDataPlane struct {
	// mutex serializes reconciliation calls.
	mutex sync.Mutex
	// activeServiceChains tracks which per-service chains currently exist
	// in iptables, so stale chains can be detected and removed.
	activeServiceChains map[string]bool
	// activeRouteChains tracks which per-route chains currently exist.
	activeRouteChains map[string]bool
	// legacyServiceChains holds the service chains of an earlier release that are still to be removed.
	legacyServiceChains map[string]bool
	// legacyRouteChains holds the route chains of an earlier release that are still to be removed.
	legacyRouteChains map[string]bool
	// activeVIPAddresses tracks which VIP addresses are currently assigned
	// to the dummy interface, so stale addresses can be removed.
	activeVIPAddresses map[string]bool
	// cookieProxy manages per-route cookie-sticky reverse proxy listeners.
	cookieProxy *CookieStickyProxy
	// initialized tracks whether the global chain and jump rules have been set up.
	initialized bool
}

// CheckIptablesAvailable probes whether the iptables CLI is installed and can
// read the nat table. Returns nil if the iptables data plane can run.
func CheckIptablesAvailable() error {
	if _, err := exec.LookPath("iptables"); err != nil {
		return fmt.Errorf("iptables binary not found: %w", err)
	}
	output, runErr := exec.Command("iptables", "-t", "nat", "-S").CombinedOutput()
	if runErr != nil {
		return fmt.Errorf("iptables nat table not usable: %w (output: %s)", runErr, string(output))
	}
	return nil
}

// NewIptablesDataPlane creates an IptablesDataPlane ready to program
// iptables DNAT rules on the local host.
func NewIptablesDataPlane() *IptablesDataPlane {
	return &IptablesDataPlane{
		activeServiceChains: make(map[string]bool),
		activeRouteChains:   make(map[string]bool),
		legacyServiceChains: make(map[string]bool),
		legacyRouteChains:   make(map[string]bool),
		activeVIPAddresses:  make(map[string]bool),
		cookieProxy:         NewCookieStickyProxy(),
	}
}

// ReconcileVIPDataPlane ensures iptables rules and VIP addresses match the desired service configurations,
// removing stale ones. Idempotent. Everything that can be programmed is, and every failure is returned.
func (iptablesDataPlane *IptablesDataPlane) ReconcileVIPDataPlane(ctx context.Context, serviceConfigs []ServiceVIPConfig) error {
	iptablesDataPlane.mutex.Lock()
	defer iptablesDataPlane.mutex.Unlock()

	failures := []error{iptablesDataPlane.ensureGlobalChainAndJumpRules()}

	if err := iptablesDataPlane.ensureDummyInterface(); err != nil {
		return errors.Join(append(failures, fmt.Errorf("setting up dummy interface: %w", err))...)
	}

	desiredServiceChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)
	unreplacedChains := make(map[string]bool)

	for _, serviceConfig := range serviceConfigs {
		desiredVIPAddresses[serviceConfig.VirtualIP] = true
		failures = append(failures, iptablesDataPlane.ensureVIPAddress(serviceConfig.VirtualIP))
		if len(serviceConfig.Backends) == 0 {
			continue
		}

		chainName := iptablesChainName(iptablesServiceChainPrefix, serviceConfig.ServiceName)
		desiredServiceChains[chainName] = true
		if err := iptablesDataPlane.reconcileServiceChain(serviceConfig, chainName); err != nil {
			failures = append(failures, err)
			unreplacedChains[legacyServiceChainPrefix+sanitizeChainName(serviceConfig.ServiceName)] = true
		}
	}

	failures = append(failures,
		removeLegacyChains(iptablesDataPlane.legacyServiceChains, legacyServiceChainPrefix, unreplacedChains),
		removeStaleChains(iptablesDataPlane.activeServiceChains, desiredServiceChains))
	iptablesDataPlane.removeStaleVIPAddresses(desiredVIPAddresses)

	return errors.Join(failures...)
}

// ReconcileRouteDataPlane programs iptables chains for route-based traffic
// distribution. For source-ip sticky routes, it creates per-route chains
// that use xt_recent to pin client IPs to specific backends. Non-sticky
// routes reuse the service VIP's round-robin chain (no extra rules needed).
// Cookie-sticky routes are handled by the cookie proxy, not iptables.
func (iptablesDataPlane *IptablesDataPlane) ReconcileRouteDataPlane(ctx context.Context, routeConfigs []RouteDataPlaneConfig) error {
	iptablesDataPlane.mutex.Lock()
	defer iptablesDataPlane.mutex.Unlock()

	failures := []error{iptablesDataPlane.ensureGlobalChainAndJumpRules()}
	iptablesDataPlane.cookieProxy.ReconcileRoutes(routeConfigs)

	desiredRouteChains := make(map[string]bool)
	unreplacedChains := make(map[string]bool)

	for _, routeConfig := range routeConfigs {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" {
			continue
		}

		chainName := iptablesChainName(iptablesRouteChainPrefix, routeConfig.RouteName)
		var err error
		switch routeConfig.StickyMethod {
		case "source-ip":
			desiredRouteChains[chainName] = true
			err = iptablesDataPlane.reconcileSourceIPStickyChain(routeConfig, chainName)

		case "cookie":
			desiredRouteChains[chainName] = true
			err = iptablesDataPlane.reconcileCookieStickyChain(routeConfig, chainName)
		}
		if err != nil {
			failures = append(failures, err)
			unreplacedChains[legacyRouteChainPrefix+sanitizeChainName(routeConfig.RouteName)] = true
		}
	}

	failures = append(failures,
		removeLegacyChains(iptablesDataPlane.legacyRouteChains, legacyRouteChainPrefix, unreplacedChains),
		removeStaleChains(iptablesDataPlane.activeRouteChains, desiredRouteChains))

	return errors.Join(failures...)
}

// reconcileSourceIPStickyChain creates a per-route iptables chain that uses
// the xt_recent module to pin each client source IP to a specific backend.
// The first packet from a new client is DNAT'd round-robin; subsequent
// packets from the same source IP are DNAT'd to the same backend.
func (iptablesDataPlane *IptablesDataPlane) reconcileSourceIPStickyChain(routeConfig RouteDataPlaneConfig, chainName string) error {
	_ = runIptables("-t", "nat", "-N", chainName)

	if err := runIptablesStrict("-t", "nat", "-F", chainName); err != nil {
		return fmt.Errorf("flushing chain %s: %w", chainName, err)
	}

	for backendIndex, backend := range routeConfig.Backends {
		destination := fmt.Sprintf("%s:%d", backend.Address, backend.Port)
		recentListName := fmt.Sprintf("cca_rt_%s_%d", sanitizeChainName(routeConfig.RouteName), backendIndex)

		if err := runIptablesStrict("-t", "nat", "-A", chainName,
			"-p", "tcp",
			"-m", "recent", "--name", recentListName, "--rcheck", "--seconds", "1800",
			"-j", "DNAT", "--to-destination", destination); err != nil {
			return fmt.Errorf("adding recent-check rule for %s: %w", destination, err)
		}
	}

	backendCount := len(routeConfig.Backends)
	for backendIndex, backend := range routeConfig.Backends {
		destination := fmt.Sprintf("%s:%d", backend.Address, backend.Port)
		recentListName := fmt.Sprintf("cca_rt_%s_%d", sanitizeChainName(routeConfig.RouteName), backendIndex)
		remainingBackends := backendCount - backendIndex

		if remainingBackends > 1 {
			if err := runIptablesStrict("-t", "nat", "-A", chainName,
				"-p", "tcp",
				"-m", "statistic", "--mode", "nth",
				"--every", fmt.Sprintf("%d", remainingBackends), "--packet", "0",
				"-m", "recent", "--name", recentListName, "--set",
				"-j", "DNAT", "--to-destination", destination); err != nil {
				return fmt.Errorf("adding sticky DNAT rule for %s: %w", destination, err)
			}
		} else {
			if err := runIptablesStrict("-t", "nat", "-A", chainName,
				"-p", "tcp",
				"-m", "recent", "--name", recentListName, "--set",
				"-j", "DNAT", "--to-destination", destination); err != nil {
				return fmt.Errorf("adding final sticky DNAT rule for %s: %w", destination, err)
			}
		}
	}

	if err := ensureJumpFromMainToService(routeConfig.VirtualIP, routeConfig.Port, "tcp", chainName); err != nil {
		return fmt.Errorf("adding jump to %s: %w", chainName, err)
	}

	iptablesDataPlane.activeRouteChains[chainName] = true
	return nil
}

// reconcileCookieStickyChain creates a per-route iptables chain that DNATs
// VIP:port traffic to the local cookie proxy listener port. The cookie proxy
// handles L7 sticky session logic (reading/writing cookies, selecting backends).
func (iptablesDataPlane *IptablesDataPlane) reconcileCookieStickyChain(routeConfig RouteDataPlaneConfig, chainName string) error {
	proxyPort := iptablesDataPlane.cookieProxy.ListenPort(routeConfig.RouteName)
	if proxyPort == 0 {
		if routeConfig.CookieConfig == nil {
			return nil
		}
		return fmt.Errorf("no cookie proxy is listening for route %s", routeConfig.RouteName)
	}

	_ = runIptables("-t", "nat", "-N", chainName)

	if err := runIptablesStrict("-t", "nat", "-F", chainName); err != nil {
		return fmt.Errorf("flushing chain %s: %w", chainName, err)
	}

	proxyDestination := fmt.Sprintf("127.0.0.1:%d", proxyPort)
	if err := runIptablesStrict("-t", "nat", "-A", chainName,
		"-p", "tcp",
		"-j", "DNAT", "--to-destination", proxyDestination); err != nil {
		return fmt.Errorf("adding cookie proxy DNAT rule for %s: %w", proxyDestination, err)
	}

	if err := ensureJumpFromMainToService(routeConfig.VirtualIP, routeConfig.Port, "tcp", chainName); err != nil {
		return fmt.Errorf("adding jump to %s: %w", chainName, err)
	}

	iptablesDataPlane.activeRouteChains[chainName] = true
	return nil
}

// Cleanup removes all CCattler-managed iptables chains, rules, and the
// dummy interface. Safe to call even if nothing was set up.
func (iptablesDataPlane *IptablesDataPlane) Cleanup(_ context.Context) error {
	iptablesDataPlane.mutex.Lock()
	defer iptablesDataPlane.mutex.Unlock()

	iptablesDataPlane.cookieProxy.Cleanup()

	_ = removeStaleChains(iptablesDataPlane.activeRouteChains, nil)
	iptablesDataPlane.activeRouteChains = make(map[string]bool)
	_ = removeStaleChains(iptablesDataPlane.activeServiceChains, nil)
	iptablesDataPlane.activeServiceChains = make(map[string]bool)
	_ = removeLegacyChains(iptablesDataPlane.legacyRouteChains, legacyRouteChainPrefix, nil)
	_ = removeLegacyChains(iptablesDataPlane.legacyServiceChains, legacyServiceChainPrefix, nil)

	removeJumpFromBuiltinChain("PREROUTING", iptablesMainChain)
	removeJumpFromBuiltinChain("OUTPUT", iptablesMainChain)
	_ = flushAndDeleteChain(iptablesMainChain)
	removeMasqueradeForDNAT()

	for vipAddress := range iptablesDataPlane.activeVIPAddresses {
		removeVIPAddressFromInterface(vipAddress)
	}
	iptablesDataPlane.activeVIPAddresses = make(map[string]bool)

	deleteDummyInterface()
	iptablesDataPlane.initialized = false
	return nil
}

// ensureGlobalChainAndJumpRules creates CCA_SERVICES, its jumps, the masquerade rule and the isolation rules.
// Each is attempted, and it counts as initialized only when all of them are in place.
func (iptablesDataPlane *IptablesDataPlane) ensureGlobalChainAndJumpRules() error {
	if iptablesDataPlane.initialized {
		return nil
	}

	_ = runIptables("-t", "nat", "-N", iptablesMainChain)

	failure := errors.Join(
		ensureJumpToChain("PREROUTING", iptablesMainChain),
		ensureJumpToChain("OUTPUT", iptablesMainChain),
		ensureMasqueradeForDNAT(),
		ensureContainerIsolationRules(),
	)
	if failure != nil {
		return fmt.Errorf("setting up global chain: %w", failure)
	}

	iptablesDataPlane.initialized = true
	return nil
}

// ensureContainerIsolationRules blocks container bridge traffic to the etcd ports with a rate-limited LOG and
// an unconditional DROP in INPUT. Each rule is added only when it is missing, so a retry adds nothing twice.
func ensureContainerIsolationRules() error {
	matchArgs := []string{"-i", ContainerBridgeInterface, "-p", "tcp",
		"-m", "multiport", "--dports", fmt.Sprintf("%d,%d", etcdClientPort, etcdPeerPort)}
	logArgs := append(slices.Clone(matchArgs),
		"-m", "limit", "--limit", "1/min", "-j", "LOG", "--log-prefix", "cca:etcd-blocked: ")
	dropArgs := append(slices.Clone(matchArgs), "-j", "DROP")

	return errors.Join(
		ensureInputRule("-I", logArgs),
		ensureInputRule("-A", dropArgs),
	)
}

// ensureInputRule adds a rule to the filter table's INPUT chain with addAction unless it is already there.
func ensureInputRule(addAction string, ruleArgs []string) error {
	if runIptablesFilter("-C", "INPUT", ruleArgs) == nil {
		return nil
	}
	if err := runIptablesFilter(addAction, "INPUT", ruleArgs); err != nil {
		return fmt.Errorf("adding etcd isolation rule: %w", err)
	}
	return nil
}

// runIptablesFilter runs an iptables command in the filter table.
func runIptablesFilter(action string, chain string, ruleArgs []string) error {
	fullArgs := append([]string{action, chain}, ruleArgs...)
	output, err := exec.Command("iptables", fullArgs...).CombinedOutput() //nolint:gosec // iptables commands with validated arguments
	if err != nil {
		return fmt.Errorf("iptables %s %s: %s: %w", action, chain, strings.TrimSpace(string(output)), err)
	}
	return nil
}

// ensureDummyInterface creates the cca-vip0 dummy interface (VIPs) and brings it up.
// The "ip link add" is idempotent — "already exists" is ignored, but other
// errors (permission denied, unsupported type) are surfaced.
func (iptablesDataPlane *IptablesDataPlane) ensureDummyInterface() error {
	if err := runCommandIdempotent("ip", "link", "add", vipDummyInterface, "type", "dummy"); err != nil {
		return fmt.Errorf("creating dummy interface %s: %w", vipDummyInterface, err)
	}
	if err := runCommandStrict("ip", "link", "set", vipDummyInterface, "up"); err != nil {
		return fmt.Errorf("bringing up %s: %w", vipDummyInterface, err)
	}
	return nil
}

// ensureVIPAddress adds a /32 VIP address to the dummy interface. Idempotent —
// "already exists" is ignored, but other errors (interface missing, permission
// denied) are returned.
func (iptablesDataPlane *IptablesDataPlane) ensureVIPAddress(virtualIP string) error {
	if err := runCommandIdempotent("ip", "addr", "add", virtualIP+"/32", "dev", vipDummyInterface); err != nil {
		return fmt.Errorf("adding VIP %s to %s: %w", virtualIP, vipDummyInterface, err)
	}
	iptablesDataPlane.activeVIPAddresses[virtualIP] = true
	return nil
}

// reconcileServiceChain creates or updates the per-service iptables chain
// with round-robin DNAT rules for the given backends. The chain is flushed
// and rebuilt on every call to ensure convergence.
func (iptablesDataPlane *IptablesDataPlane) reconcileServiceChain(serviceConfig ServiceVIPConfig, chainName string) error {
	_ = runIptables("-t", "nat", "-N", chainName)

	if err := runIptablesStrict("-t", "nat", "-F", chainName); err != nil {
		return fmt.Errorf("flushing chain %s: %w", chainName, err)
	}

	protocol := serviceConfig.EffectiveProtocol()
	backendCount := len(serviceConfig.Backends)
	for backendIndex, backend := range serviceConfig.Backends {
		destination := fmt.Sprintf("%s:%d", backend.Address, backend.Port)
		remainingBackends := backendCount - backendIndex

		if remainingBackends > 1 {
			if err := runIptablesStrict("-t", "nat", "-A", chainName,
				"-p", protocol,
				"-m", "statistic", "--mode", "nth",
				"--every", fmt.Sprintf("%d", remainingBackends), "--packet", "0",
				"-j", "DNAT", "--to-destination", destination); err != nil {
				return fmt.Errorf("adding DNAT rule for %s: %w", destination, err)
			}
		} else {
			if err := runIptablesStrict("-t", "nat", "-A", chainName,
				"-p", protocol,
				"-j", "DNAT", "--to-destination", destination); err != nil {
				return fmt.Errorf("adding final DNAT rule for %s: %w", destination, err)
			}
		}
	}

	if err := ensureJumpFromMainToService(serviceConfig.VirtualIP, serviceConfig.Port, serviceConfig.EffectiveProtocol(), chainName); err != nil {
		return fmt.Errorf("adding jump to %s: %w", chainName, err)
	}

	iptablesDataPlane.activeServiceChains[chainName] = true
	return nil
}

// removeLegacyChains removes the chains of an earlier release that CCA_SERVICES jumps to with this prefix,
// except those without a replacement yet. Only CCattler adds rules there, so their targets are its chains.
// One that cannot be removed stays pending and fails every pass until it can.
func removeLegacyChains(pendingChains map[string]bool, prefix string, unreplacedChains map[string]bool) error {
	rules, err := listMainChainRules()
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if target := jumpTarget(rule); strings.HasPrefix(target, prefix) {
			pendingChains[target] = true
		}
	}
	return removeStaleChains(pendingChains, unreplacedChains)
}

// removeStaleChains removes the active chains that are not desired, in name order. A chain that cannot be
// removed stays active, so the next pass tries again.
func removeStaleChains(activeChains, desiredChains map[string]bool) error {
	var failures []error
	for _, chainName := range slices.Sorted(maps.Keys(activeChains)) {
		if desiredChains[chainName] {
			continue
		}
		err := removeJumpRuleFromMainChain(chainName)
		if err == nil {
			err = flushAndDeleteChain(chainName)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("removing chain %s: %w", chainName, err))
			continue
		}
		delete(activeChains, chainName)
		logging.Default().Info("removed stale chain", "chain", chainName)
	}
	return errors.Join(failures...)
}

// removeStaleVIPAddresses removes VIP addresses from the dummy interface
// that are no longer assigned to any service.
func (iptablesDataPlane *IptablesDataPlane) removeStaleVIPAddresses(desiredAddresses map[string]bool) {
	for vipAddress := range iptablesDataPlane.activeVIPAddresses {
		if !desiredAddresses[vipAddress] {
			removeVIPAddressFromInterface(vipAddress)
			delete(iptablesDataPlane.activeVIPAddresses, vipAddress)
			logging.Default().Info("removed stale VIP", "vip", vipAddress)
		}
	}
}

// ensureMasqueradeForDNAT adds a POSTROUTING MASQUERADE rule for DNAT'd
// packets leaving non-loopback interfaces. Without this, cross-host DNAT'd
// packets retain the VIP source address which the remote host cannot route
// back to. This mirrors kube-proxy's masquerade behavior.
func ensureMasqueradeForDNAT() error {
	masqueradeArgs := []string{"-t", "nat", "-C", "POSTROUTING",
		"!", "-o", "lo", "-m", "conntrack", "--ctstate", "DNAT",
		"-j", "MASQUERADE"}
	if runIptables(masqueradeArgs...) == nil {
		return nil
	}
	insertArgs := []string{"-t", "nat", "-A", "POSTROUTING",
		"!", "-o", "lo", "-m", "conntrack", "--ctstate", "DNAT",
		"-j", "MASQUERADE"}
	return runIptablesStrict(insertArgs...)
}

// removeMasqueradeForDNAT removes the POSTROUTING MASQUERADE rule added
// by ensureMasqueradeForDNAT.
func removeMasqueradeForDNAT() {
	_ = runIptables("-t", "nat", "-D", "POSTROUTING",
		"!", "-o", "lo", "-m", "conntrack", "--ctstate", "DNAT",
		"-j", "MASQUERADE")
}

// ensureJumpToChain inserts a jump rule from a builtin chain (PREROUTING or
// OUTPUT) to the target chain if one does not already exist.
func ensureJumpToChain(builtinChain string, targetChain string) error {
	checkResult := runIptables("-t", "nat", "-C", builtinChain, "-j", targetChain)
	if checkResult == nil {
		return nil
	}
	return runIptablesStrict("-t", "nat", "-I", builtinChain, "1", "-j", targetChain)
}

// ensureJumpFromMainToService adds a rule in CCA_SERVICES that jumps to
// the per-service chain when the destination matches the VIP:port:protocol.
// Uses -C to check first so duplicates are not created.
func ensureJumpFromMainToService(virtualIP string, port int, protocol string, serviceChain string) error {
	ruleArgs := []string{"-t", "nat", "-C", iptablesMainChain,
		"-d", virtualIP + "/32", "-p", protocol, "--dport", fmt.Sprintf("%d", port),
		"-j", serviceChain}
	if runIptables(ruleArgs...) == nil {
		return nil
	}
	insertArgs := []string{"-t", "nat", "-A", iptablesMainChain,
		"-d", virtualIP + "/32", "-p", protocol, "--dport", fmt.Sprintf("%d", port),
		"-j", serviceChain}
	return runIptablesStrict(insertArgs...)
}

// removeJumpRuleFromMainChain removes all rules in CCA_SERVICES that jump
// to exactly the given chain.
func removeJumpRuleFromMainChain(serviceChain string) error {
	for attempt := 0; attempt < maxJumpRuleRemovalAttempts; attempt++ {
		rules, err := listMainChainRules()
		if err != nil {
			return err
		}
		index := slices.IndexFunc(rules, func(rule string) bool { return jumpTarget(rule) == serviceChain })
		if index < 0 {
			return nil
		}
		ruleSpec := strings.TrimPrefix(rules[index], "-A "+iptablesMainChain+" ")
		deleteArgs := append([]string{"-t", "nat", "-D", iptablesMainChain}, strings.Fields(ruleSpec)...)
		if err := runIptablesStrict(deleteArgs...); err != nil {
			return err
		}
	}
	return fmt.Errorf("rules jumping to %s remain after %d removals", serviceChain, maxJumpRuleRemovalAttempts)
}

// listMainChainRules returns the lines that list CCA_SERVICES, none when the chain does not exist.
func listMainChainRules() ([]string, error) {
	output, err := exec.Command("iptables", "-t", "nat", "-S", iptablesMainChain).CombinedOutput()
	if err != nil {
		failure := fmt.Errorf("listing %s: %s: %w", iptablesMainChain, strings.TrimSpace(string(output)), err)
		return nil, ignoreMissingChain(failure)
	}
	return strings.Split(string(output), "\n"), nil
}

// jumpTarget returns the chain or target a listed rule jumps to, "" without one.
func jumpTarget(rule string) string {
	fields := strings.Fields(rule)
	index := slices.Index(fields, "-j")
	if index < 0 || index+1 >= len(fields) {
		return ""
	}
	return fields[index+1]
}

// ignoreMissingChain drops an error that only says the chain is already gone.
func ignoreMissingChain(err error) error {
	if err == nil || strings.Contains(err.Error(), "No chain/target/match by that name") ||
		strings.Contains(err.Error(), "does not exist") {
		return nil
	}
	return err
}

// removeJumpFromBuiltinChain removes a jump rule from a builtin chain.
func removeJumpFromBuiltinChain(builtinChain string, targetChain string) {
	_ = runIptables("-t", "nat", "-D", builtinChain, "-j", targetChain)
}

// flushAndDeleteChain flushes and deletes an iptables chain from the nat table.
// A chain that is already gone is no failure.
func flushAndDeleteChain(chainName string) error {
	if err := ignoreMissingChain(runIptablesStrict("-t", "nat", "-F", chainName)); err != nil {
		return err
	}
	return ignoreMissingChain(runIptablesStrict("-t", "nat", "-X", chainName))
}

// removeVIPAddressFromInterface removes a /32 VIP address from the dummy interface.
func removeVIPAddressFromInterface(virtualIP string) {
	runCommand("ip", "addr", "del", virtualIP+"/32", "dev", vipDummyInterface)
}

// deleteDummyInterface removes the cca-vip0 dummy network interface.
func deleteDummyInterface() {
	runCommand("ip", "link", "del", vipDummyInterface)
}

// iptablesChainName returns the chain of a service or route: the prefix and a hash of the full name, so it
// fits iptables' limit, is the same after a restart and differs for names that only look alike.
func iptablesChainName(prefix, fullName string) string {
	digest := sha256.Sum256([]byte(fullName))
	return prefix + hex.EncodeToString(digest[:chainNameHashBytes])
}

// sanitizeChainName replaces characters that are invalid in iptables chain
// names with underscores. Chain names may contain letters, digits, hyphens,
// and underscores.
func sanitizeChainName(serviceName string) string {
	var sanitized strings.Builder
	for _, character := range serviceName {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' {
			sanitized.WriteRune(character)
		} else {
			sanitized.WriteRune('_')
		}
	}
	return sanitized.String()
}

// runIptables executes an iptables command, ignoring errors (used for
// idempotent operations like -N on an existing chain). Returns the error
// for callers that need to check existence via -C.
func runIptables(arguments ...string) error {
	return exec.Command("iptables", arguments...).Run() //nolint:gosec // iptables commands with validated arguments
}

// runIptablesStrict executes an iptables command and returns any error.
// Used for operations that must succeed (like adding a rule to an
// existing chain).
func runIptablesStrict(arguments ...string) error {
	output, err := exec.Command("iptables", arguments...).CombinedOutput() //nolint:gosec // iptables commands with validated arguments
	if err != nil {
		return fmt.Errorf("iptables %s: %s: %w", strings.Join(arguments, " "), strings.TrimSpace(string(output)), err)
	}
	return nil
}

// runCommand executes a system command, ignoring errors (used for
// idempotent operations like creating an interface that may already exist).
func runCommand(name string, arguments ...string) {
	_ = exec.Command(name, arguments...).Run() //nolint:gosec // iptables commands with validated arguments
}

// runCommandStrict executes a system command and returns any error.
func runCommandStrict(name string, arguments ...string) error {
	output, err := exec.Command(name, arguments...).CombinedOutput() //nolint:gosec // iptables commands with validated arguments
	if err != nil {
		return fmt.Errorf("%s %s: %s: %w", name, strings.Join(arguments, " "), strings.TrimSpace(string(output)), err)
	}
	return nil
}

// runCommandIdempotent executes a system command and ignores "File exists"
// and "already assigned" errors, which indicate the resource already exists.
// All other errors are returned. Used for idempotent "create" operations
// (ip link add, ip addr add) where the resource may survive process restarts.
func runCommandIdempotent(name string, arguments ...string) error {
	output, err := exec.Command(name, arguments...).CombinedOutput() //nolint:gosec // system commands with validated arguments
	if err != nil {
		outputString := string(output)
		if strings.Contains(outputString, "File exists") || strings.Contains(outputString, "already assigned") {
			return nil
		}
		return fmt.Errorf("%s %s: %s: %w", name, strings.Join(arguments, " "), strings.TrimSpace(outputString), err)
	}
	return nil
}
