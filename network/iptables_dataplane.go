// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/netip"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/boyadzhievb/ccattler/logging"
)

// iptablesMainChain is the top-level CCattler chain in the nat table.
// All VIP DNAT rules live in per-service sub-chains jumped to from here.
const iptablesMainChain = "CCA_SERVICES"

// iptablesServiceChainPrefix begins the name of a per-service chain (hashedFirewallName).
const iptablesServiceChainPrefix = "CCA-S-"

// iptablesMissingStatus is the exit status with which a check says that what it looks for is not there. Any
// other failure, a held lock among them, says nothing about it.
const iptablesMissingStatus = 1

// recentListPrefix begins the name of an xt_recent client list of a source-ip sticky route.
const recentListPrefix = "cca_rt_"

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

// probabilityDecimals is how precisely a statistic probability is written; the kernel keeps 31 bits.
const probabilityDecimals = 10

// iptablesLockWaitSeconds is how long every iptables command waits for the xtables lock of another program,
// the check of the node's egress rule among them (M376). iptables-nft has no such lock and accepts the option.
const iptablesLockWaitSeconds = 5

// stickyClientSeconds is how long a sticky gate remembers a client, counted from its first connection.
const stickyClientSeconds = 1800

// recentListSeparator stands between the gate and the instance in what names a client list. An instance's
// address and port never hold it, so no two pairs of gate and instance give the same text.
const recentListSeparator = "\x00"

// iptablesRouteChainPrefix begins the name of a per-route chain (hashedFirewallName).
const iptablesRouteChainPrefix = "CCA-R-"

// IptablesDataPlane programs iptables nat-table DNAT rules for VIP-based
// load balancing, analogous to kube-proxy in iptables mode. For each
// service VIP it creates a per-service chain whose DNAT rules choose a backend
// at random (iptables statistic module, --mode random). VIP addresses are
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
	// initialized tracks whether the last check found or added every shared rule.
	initialized bool
	// sharedRulesSetUp tracks whether the shared rules were all in place once, so that adding one is a repair.
	sharedRulesSetUp bool
}

// CheckIptablesAvailable probes whether the iptables CLI is installed and can
// read the nat table. Returns nil if the iptables data plane can run.
func CheckIptablesAvailable() error {
	if _, err := exec.LookPath("iptables"); err != nil {
		return fmt.Errorf("iptables binary not found: %w", err)
	}
	output, runErr := iptablesCommand("-t", "nat", "-S").CombinedOutput()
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

		chainName := hashedFirewallName(iptablesServiceChainPrefix, serviceConfig.ServiceName)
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
// routes reuse the service VIP's own chain (no extra rules needed).
// Cookie-sticky routes are handled by the cookie proxy, not iptables.
func (iptablesDataPlane *IptablesDataPlane) ReconcileRouteDataPlane(ctx context.Context, routeConfigs []RouteDataPlaneConfig) error {
	iptablesDataPlane.mutex.Lock()
	defer iptablesDataPlane.mutex.Unlock()

	// The service part of the pass has just checked the shared rules; they are set up here if it has not.
	var failures []error
	if !iptablesDataPlane.initialized {
		failures = append(failures, iptablesDataPlane.ensureGlobalChainAndJumpRules())
	}
	iptablesDataPlane.cookieProxy.ReconcileRoutes(routeConfigs)

	desiredRouteChains := make(map[string]bool)
	unreplacedChains := make(map[string]bool)

	for _, routeConfig := range routeConfigs {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" {
			continue
		}

		chainName := hashedFirewallName(iptablesRouteChainPrefix, routeConfig.RouteName)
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

// reconcileSourceIPStickyChain writes the chain of a source-ip sticky gate, which pins each client address to
// an instance with xt_recent: a remembered client goes to its instance, a new one to one chosen at random.
// The lists are named after gate and instance, so they keep their meaning when instances come and go.
func (iptablesDataPlane *IptablesDataPlane) reconcileSourceIPStickyChain(routeConfig RouteDataPlaneConfig, chainName string) error {
	backendCount := len(routeConfig.Backends)
	rememberedRules := make([][]string, 0, 2*backendCount)
	choosingRules := make([][]string, 0, backendCount)
	for backendIndex, backend := range routeConfig.Backends {
		destination, err := dnatDestination(backend)
		if err != nil {
			return fmt.Errorf("replacing chain %s: %w", chainName, err)
		}
		listName := hashedFirewallName(recentListPrefix, routeConfig.RouteName+recentListSeparator+destination)

		rememberedRules = append(rememberedRules, []string{"-p", "tcp",
			"-m", "recent", "--name", listName, "--rcheck", "--seconds", strconv.Itoa(stickyClientSeconds),
			"-j", "DNAT", "--to-destination", destination})

		choosing := append([]string{"-p", "tcp"}, randomShareMatch(backendCount-backendIndex)...)
		choosingRules = append(choosingRules, append(choosing, "-m", "recent", "--name", listName, "--set",
			"-j", "DNAT", "--to-destination", destination))
	}

	if err := replaceChain(chainName, append(rememberedRules, choosingRules...)); err != nil {
		return err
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
	proxyPort, proxyError := iptablesDataPlane.cookieProxy.requiredListenPort(routeConfig)
	if proxyPort == 0 {
		return proxyError
	}

	proxyDestination := fmt.Sprintf("127.0.0.1:%d", proxyPort)
	if err := replaceChain(chainName, [][]string{{"-p", "tcp", "-j", "DNAT", "--to-destination", proxyDestination}}); err != nil {
		return err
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
	iptablesDataPlane.sharedRulesSetUp = false
	return nil
}

// ensureGlobalChainAndJumpRules checks CCA_SERVICES, its jumps, the masquerade rule and the isolation rules,
// and adds what is missing. Each is attempted, and it counts as initialized only when all of them are in place.
func (iptablesDataPlane *IptablesDataPlane) ensureGlobalChainAndJumpRules() error {
	var restored []string
	var failures []error
	for _, rule := range sharedIptablesRules() {
		added, err := ensureIptablesRule(rule.check, rule.add)
		if added {
			restored = append(restored, rule.name)
		}
		failures = append(failures, err)
	}
	if iptablesDataPlane.sharedRulesSetUp && len(restored) > 0 {
		logging.Default().Warn("restored missing iptables rules", "rules", strings.Join(restored, ", "))
	}

	failure := errors.Join(failures...)
	iptablesDataPlane.initialized = failure == nil
	if failure != nil {
		return fmt.Errorf("setting up global chain: %w", failure)
	}
	iptablesDataPlane.sharedRulesSetUp = true
	return nil
}

// iptablesSharedRule is a chain or rule that every node has, whatever its services.
type iptablesSharedRule struct {
	name  string   // name says which it is in the log.
	check []string // check are the arguments that look for it.
	add   []string // add are the arguments that add it at its place.
}

// sharedIptablesRules returns, in the order they are set up: the main chain, the jumps to it, the masquerade,
// and the rate-limited LOG and the DROP that keep the container bridge from the etcd ports.
func sharedIptablesRules() []iptablesSharedRule {
	etcdTraffic := []string{"-i", ContainerBridgeInterface, "-p", "tcp",
		"-m", "multiport", "--dports", fmt.Sprintf("%d,%d", etcdClientPort, etcdPeerPort)}
	logArgs := slices.Concat([]string{"INPUT"}, etcdTraffic,
		[]string{"-m", "limit", "--limit", "1/min", "-j", "LOG", "--log-prefix", "cca:etcd-blocked: "})
	dropArgs := slices.Concat([]string{"INPUT"}, etcdTraffic, []string{"-j", "DROP"})
	jump := []string{"-j", iptablesMainChain}

	return []iptablesSharedRule{
		{"main chain", []string{"-t", "nat", "-S", iptablesMainChain}, []string{"-t", "nat", "-N", iptablesMainChain}},
		{"PREROUTING jump", append([]string{"-t", "nat", "-C", "PREROUTING"}, jump...),
			append([]string{"-t", "nat", "-I", "PREROUTING", "1"}, jump...)},
		{"OUTPUT jump", append([]string{"-t", "nat", "-C", "OUTPUT"}, jump...),
			append([]string{"-t", "nat", "-I", "OUTPUT", "1"}, jump...)},
		{"masquerade", masqueradeRuleArgs("-C"), masqueradeRuleArgs("-A")},
		{"etcd log rule", append([]string{"-C"}, logArgs...), append([]string{"-I"}, logArgs...)},
		{"etcd drop rule", append([]string{"-C"}, dropArgs...), append([]string{"-A"}, dropArgs...)},
	}
}

// masqueradeRuleArgs are the arguments that do action with the POSTROUTING rule that masquerades DNAT'd
// packets leaving other interfaces than loopback. Without it a remote host cannot answer the VIP source
// address. This mirrors kube-proxy's masquerade.
func masqueradeRuleArgs(action string) []string {
	return []string{"-t", "nat", action, "POSTROUTING",
		"!", "-o", "lo", "-m", "conntrack", "--ctstate", "DNAT", "-j", "MASQUERADE"}
}

// ensureIptablesRule runs add when check says that what it looks for is missing, and reports whether it did.
// A check that fails in another way adds nothing, or every such pass would add a copy.
func ensureIptablesRule(check, add []string) (bool, error) {
	output, checkError := iptablesCommand(check...).CombinedOutput()
	if checkError == nil {
		return false, nil
	}
	var exitError *exec.ExitError
	if !errors.As(checkError, &exitError) || exitError.ExitCode() != iptablesMissingStatus {
		return false, fmt.Errorf("iptables %s: %s: %w", strings.Join(check, " "), strings.TrimSpace(string(output)), checkError)
	}
	if err := runIptablesStrict(add...); err != nil {
		return false, err
	}
	return true, nil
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

// randomShareMatch is the match of the rule that takes one of the remaining backends, each as likely as
// the others. Nothing is counted, so writing the rules again changes no share. The last one takes the rest.
func randomShareMatch(remainingBackends int) []string {
	if remainingBackends <= 1 {
		return nil
	}
	probability := strconv.FormatFloat(1/float64(remainingBackends), 'f', probabilityDecimals, 64)
	return []string{"-m", "statistic", "--mode", "random", "--probability", probability}
}

// dnatDestination is the address and port of a backend as a rule names them. Only an IPv4 address and a port
// number pass, so a stored value cannot add to or break a line of iptables-restore.
func dnatDestination(backend DataPlaneBackend) (string, error) {
	address, err := netip.ParseAddr(backend.Address)
	if err != nil || !address.Is4() {
		return "", fmt.Errorf("backend address %q is not an IPv4 address", backend.Address)
	}
	if backend.Port < 1 || backend.Port > math.MaxUint16 {
		return "", fmt.Errorf("backend %s has no valid port: %d", address, backend.Port)
	}
	return netip.AddrPortFrom(address, uint16(backend.Port)).String(), nil //nolint:gosec // range checked above
}

// replaceChain gives a chain of the nat table exactly these rules in one step, creating it when missing: the
// kernel takes all or nothing, so no packet meets an empty chain and the client lists in use stay. Every
// word of a rule must be made or checked here: the input is lines of text.
func replaceChain(chainName string, rules [][]string) error {
	var input strings.Builder
	fmt.Fprintf(&input, "*nat\n:%s - [0:0]\n", chainName)
	for _, rule := range rules {
		fmt.Fprintf(&input, "-A %s %s\n", chainName, strings.Join(rule, " "))
	}
	input.WriteString("COMMIT\n")

	restore := exec.Command("iptables-restore", "--noflush", //nolint:gosec // constant arguments
		fmt.Sprintf("--wait=%d", iptablesLockWaitSeconds))
	restore.Stdin = strings.NewReader(input.String())
	if output, err := restore.CombinedOutput(); err != nil {
		return fmt.Errorf("replacing chain %s: %s: %w", chainName, strings.TrimSpace(string(output)), err)
	}
	return nil
}

// reconcileServiceChain gives the per-service chain DNAT rules that choose one of the backends at random.
// The chain is replaced on every call to ensure convergence.
func (iptablesDataPlane *IptablesDataPlane) reconcileServiceChain(serviceConfig ServiceVIPConfig, chainName string) error {
	protocol := serviceConfig.EffectiveProtocol()
	if protocol != "tcp" && protocol != "udp" {
		return fmt.Errorf("replacing chain %s: protocol %q is neither tcp nor udp", chainName, protocol)
	}

	rules := make([][]string, 0, len(serviceConfig.Backends))
	for backendIndex, backend := range serviceConfig.Backends {
		destination, err := dnatDestination(backend)
		if err != nil {
			return fmt.Errorf("replacing chain %s: %w", chainName, err)
		}
		rule := append([]string{"-p", protocol}, randomShareMatch(len(serviceConfig.Backends)-backendIndex)...)
		rules = append(rules, append(rule, "-j", "DNAT", "--to-destination", destination))
	}
	if err := replaceChain(chainName, rules); err != nil {
		return err
	}

	if err := ensureJumpFromMainToService(serviceConfig.VirtualIP, serviceConfig.Port, protocol, chainName); err != nil {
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

// removeMasqueradeForDNAT removes the POSTROUTING MASQUERADE rule added
// with the shared rules.
func removeMasqueradeForDNAT() {
	_ = runIptables(masqueradeRuleArgs("-D")...)
}

// ensureJumpFromMainToService adds a rule in CCA_SERVICES that jumps to the per-service chain when the
// destination matches the VIP:port:protocol, unless it is there.
func ensureJumpFromMainToService(virtualIP string, port int, protocol string, serviceChain string) error {
	ruleArgs := []string{iptablesMainChain,
		"-d", virtualIP + "/32", "-p", protocol, "--dport", strconv.Itoa(port), "-j", serviceChain}
	_, err := ensureIptablesRule(append([]string{"-t", "nat", "-C"}, ruleArgs...),
		append([]string{"-t", "nat", "-A"}, ruleArgs...))
	return err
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
	output, err := iptablesCommand("-t", "nat", "-S", iptablesMainChain).CombinedOutput()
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

// iptablesCommand is an iptables command that waits for the xtables lock instead of failing when it is held.
// Every iptables command of the data plane is made here.
func iptablesCommand(arguments ...string) *exec.Cmd {
	waiting := append([]string{"-w", strconv.Itoa(iptablesLockWaitSeconds)}, arguments...)
	return exec.Command("iptables", waiting...) //nolint:gosec // iptables commands with validated arguments
}

// runIptables executes an iptables command for callers that ignore its failure, as the removals at cleanup do.
func runIptables(arguments ...string) error {
	return iptablesCommand(arguments...).Run()
}

// runIptablesStrict executes an iptables command and returns any error.
// Used for operations that must succeed (like adding a rule to an
// existing chain).
func runIptablesStrict(arguments ...string) error {
	output, err := iptablesCommand(arguments...).CombinedOutput()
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
