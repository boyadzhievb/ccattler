// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"

	"github.com/boyadzhievb/ccattler/logging"
)

// nftablesTableName is the nftables table that holds all CCattler rules.
const nftablesTableName = "cca"

// nftablesVIPDispatchMap is the verdict map that dispatches VIP:proto:port
// to per-service chains with O(1) hash lookup.
const nftablesVIPDispatchMap = "vip_dispatch"

// nftablesServiceChainPrefix is prepended to the sanitized service name
// to form per-service chain names (e.g. "svc_web").
const nftablesServiceChainPrefix = "svc_"

// nftablesRouteChainPrefix is prepended to the sanitized route name
// to form per-route chain names (e.g. "rt_web_public").
const nftablesRouteChainPrefix = "rt_"

// ContainerBridgeInterface is the Linux bridge that containers attach to
// via veth pairs. Traffic from this interface to control plane ports is
// blocked by the container isolation chain.
const ContainerBridgeInterface = "cca0"

// etcdClientPort is the etcd client API port, blocked from containers.
const etcdClientPort = 2379

// etcdPeerPort is the etcd peer communication port, blocked from containers.
const etcdPeerPort = 2380

// maxNftablesMessageLength bounds how much of nft's output an error carries.
const maxNftablesMessageLength = 500

// NftablesDataPlane programs nftables nat-table rules for VIP-based load
// balancing using hash set lookups. This replaces the iptables provider's
// linear chain walk with O(1) verdict map dispatching. Full kernel
// conntrack integration — DNAT, MASQUERADE, and return-path NAT all use
// standard nftables statements.
//
// Table layout:
//
//	table ip cca {
//	    chain prerouting { type nat hook prerouting priority dstnat; }
//	    chain output     { type nat hook output priority dstnat; }
//	    chain postrouting { type nat hook postrouting priority srcnat; masquerade }
//	    map vip_dispatch { type ipv4_addr . inet_proto . inet_service : verdict }
//	    chain svc_web { dnat to numgen inc mod N map { ... } }
//	    chain rt_web_public { jhash ip saddr ... }
//	}
type NftablesDataPlane struct {
	// mutex serializes reconciliation calls.
	mutex sync.Mutex
	// activeServiceChains tracks which per-service chains currently exist.
	activeServiceChains map[string]bool
	// activeRouteChains tracks which per-route chains currently exist.
	activeRouteChains map[string]bool
	// activeVIPAddresses tracks VIP addresses assigned to the dummy interface.
	activeVIPAddresses map[string]bool
	// lastRouteConfigs stores the most recent route configs so VIP reconcile
	// can include route chains and dispatch overrides in the atomic ruleset.
	lastRouteConfigs []RouteDataPlaneConfig
	// lastServiceConfigs stores the most recent service configs, to build the ruleset when the routes change.
	lastServiceConfigs []ServiceVIPConfig
	// appliedRuleset is the ruleset nft last accepted.
	appliedRuleset string
	// cookieProxy manages per-route cookie-sticky reverse proxy listeners.
	cookieProxy *CookieStickyProxy
	// initialized tracks whether the nftables table has been created.
	initialized bool
}

// NewNftablesDataPlane creates a NftablesDataPlane ready to program
// nftables DNAT rules on the local host.
func NewNftablesDataPlane() *NftablesDataPlane {
	return &NftablesDataPlane{
		activeServiceChains: make(map[string]bool),
		activeRouteChains:   make(map[string]bool),
		activeVIPAddresses:  make(map[string]bool),
		cookieProxy:         NewCookieStickyProxy(),
	}
}

// ReconcileVIPDataPlane applies the complete ruleset for the desired services and routes atomically, then
// assigns the VIP addresses and removes stale ones. Every failure is returned.
func (nftablesDataPlane *NftablesDataPlane) ReconcileVIPDataPlane(ctx context.Context, serviceConfigs []ServiceVIPConfig) error {
	nftablesDataPlane.mutex.Lock()
	defer nftablesDataPlane.mutex.Unlock()

	if err := nftablesDataPlane.ensureDummyInterface(); err != nil {
		return fmt.Errorf("setting up dummy interface: %w", err)
	}

	nftablesDataPlane.lastServiceConfigs = serviceConfigs
	ruleset, desiredServiceChains, desiredRouteChains, desiredVIPAddresses := nftablesDataPlane.buildDesiredRuleset()
	failures := []error{nftablesDataPlane.applyDesiredRuleset(ruleset, desiredServiceChains, desiredRouteChains)}

	for _, serviceConfig := range serviceConfigs {
		failures = append(failures, nftablesDataPlane.ensureVIPAddress(serviceConfig.VirtualIP))
	}

	nftablesDataPlane.removeStaleVIPAddresses(desiredVIPAddresses)

	return errors.Join(failures...)
}

// buildDesiredRuleset builds the one ruleset of the last service and route configs, and returns it with the
// service chains, route chains and VIP addresses it stands for.
func (nftablesDataPlane *NftablesDataPlane) buildDesiredRuleset() (string, map[string]bool, map[string]bool, map[string]bool) {
	desiredServiceChains := make(map[string]bool)
	desiredRouteChains := make(map[string]bool)
	desiredVIPAddresses := make(map[string]bool)

	routeDispatchOverrides := buildRouteDispatchOverrides(nftablesDataPlane.lastRouteConfigs)
	ruleset := nftablesDataPlane.buildVIPRuleset(
		nftablesDataPlane.lastServiceConfigs, desiredServiceChains, desiredVIPAddresses, routeDispatchOverrides)
	nftablesDataPlane.appendRouteChains(&ruleset, nftablesDataPlane.lastRouteConfigs, desiredRouteChains)

	return ruleset, desiredServiceChains, desiredRouteChains, desiredVIPAddresses
}

// applyDesiredRuleset applies the ruleset and, once nft accepted it, records what it holds.
func (nftablesDataPlane *NftablesDataPlane) applyDesiredRuleset(
	ruleset string, desiredServiceChains, desiredRouteChains map[string]bool,
) error {
	if err := applyNftablesRuleset(ruleset); err != nil {
		return fmt.Errorf("applying nftables ruleset: %w", err)
	}

	nftablesDataPlane.initialized = true
	nftablesDataPlane.appliedRuleset = ruleset
	nftablesDataPlane.activeServiceChains = desiredServiceChains
	nftablesDataPlane.activeRouteChains = desiredRouteChains

	return nil
}

// vipPortKey builds a lookup key for VIP+port dispatch overrides.
func vipPortKey(virtualIP string, port int) string {
	return fmt.Sprintf("%s:%d", virtualIP, port)
}

// buildRouteDispatchOverrides creates a map from VIP:port to route chain name.
// When a route exists for a VIP+port, the VIP dispatch map should goto the
// route chain instead of the service chain.
func buildRouteDispatchOverrides(routeConfigs []RouteDataPlaneConfig) map[string]string {
	overrides := make(map[string]string, len(routeConfigs))
	for _, routeConfig := range routeConfigs {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" || routeConfig.StickyMethod == "" {
			continue
		}
		chainName := nftablesRouteChainPrefix + sanitizeNftablesChainName(routeConfig.RouteName)
		overrides[vipPortKey(routeConfig.VirtualIP, routeConfig.Port)] = chainName
	}
	return overrides
}

// appendRouteChains appends route chain definitions to an existing ruleset
// string, inserting them before the closing table brace. This keeps route
// chains in the same atomic ruleset as VIP chains.
func (nftablesDataPlane *NftablesDataPlane) appendRouteChains(
	ruleset *string, routeConfigs []RouteDataPlaneConfig, desiredRouteChains map[string]bool,
) {
	if len(routeConfigs) == 0 {
		return
	}

	var chainsBuilder strings.Builder
	sortedRoutes := make([]RouteDataPlaneConfig, len(routeConfigs))
	copy(sortedRoutes, routeConfigs)
	sort.Slice(sortedRoutes, func(i, j int) bool {
		return sortedRoutes[i].RouteName < sortedRoutes[j].RouteName
	})

	for _, routeConfig := range sortedRoutes {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" {
			continue
		}
		switch routeConfig.StickyMethod {
		case "source-ip":
			chainName := nftablesRouteChainPrefix + sanitizeNftablesChainName(routeConfig.RouteName)
			desiredRouteChains[chainName] = true
			writeSourceIPStickyChain(&chainsBuilder, routeConfig, chainName)
		case "cookie":
			chainName := nftablesRouteChainPrefix + sanitizeNftablesChainName(routeConfig.RouteName)
			desiredRouteChains[chainName] = true
			proxyPort := nftablesDataPlane.cookieProxy.ListenPort(routeConfig.RouteName)
			if proxyPort > 0 {
				writeCookieProxyChain(&chainsBuilder, chainName, proxyPort)
			}
		}
	}

	chainContent := chainsBuilder.String()
	if chainContent == "" {
		return
	}

	// Insert route chains before the closing "}\n" of the table block.
	closingBrace := "}\n"
	if idx := strings.LastIndex(*ruleset, closingBrace); idx >= 0 {
		*ruleset = (*ruleset)[:idx] + chainContent + closingBrace
	}
}

// ReconcileRouteDataPlane updates the cookie proxy and applies the ruleset again when the routes changed it.
// Route chains stay part of the one atomic ruleset, so the next table recreate keeps them.
func (nftablesDataPlane *NftablesDataPlane) ReconcileRouteDataPlane(ctx context.Context, routeConfigs []RouteDataPlaneConfig) error {
	nftablesDataPlane.mutex.Lock()
	defer nftablesDataPlane.mutex.Unlock()

	nftablesDataPlane.cookieProxy.ReconcileRoutes(routeConfigs)
	nftablesDataPlane.lastRouteConfigs = routeConfigs

	ruleset, desiredServiceChains, desiredRouteChains, _ := nftablesDataPlane.buildDesiredRuleset()
	if ruleset == nftablesDataPlane.appliedRuleset {
		return nil
	}

	return nftablesDataPlane.applyDesiredRuleset(ruleset, desiredServiceChains, desiredRouteChains)
}

// Cleanup removes all nftables state managed by CCattler: the entire cca
// table, dummy interface, VIP addresses, and cookie proxy listeners.
func (nftablesDataPlane *NftablesDataPlane) Cleanup(ctx context.Context) error {
	nftablesDataPlane.mutex.Lock()
	defer nftablesDataPlane.mutex.Unlock()

	_ = runNft("delete", "table", "ip", nftablesTableName)

	for vipAddress := range nftablesDataPlane.activeVIPAddresses {
		removeVIPAddressFromInterface(vipAddress)
	}

	deleteDummyInterface()
	nftablesDataPlane.cookieProxy.Cleanup()

	nftablesDataPlane.activeServiceChains = make(map[string]bool)
	nftablesDataPlane.activeRouteChains = make(map[string]bool)
	nftablesDataPlane.activeVIPAddresses = make(map[string]bool)
	nftablesDataPlane.initialized = false
	nftablesDataPlane.appliedRuleset = ""

	return nil
}

// buildVIPRuleset generates a complete nftables ruleset for the given
// service configurations. Route dispatch overrides redirect VIP+port
// entries to route chains instead of service chains when routes are active.
func (nftablesDataPlane *NftablesDataPlane) buildVIPRuleset(
	serviceConfigs []ServiceVIPConfig,
	desiredServiceChains map[string]bool,
	desiredVIPAddresses map[string]bool,
	routeDispatchOverrides map[string]string,
) string {
	var rulesetBuilder strings.Builder

	fmt.Fprintf(&rulesetBuilder, "table ip %s {}\n", nftablesTableName)
	fmt.Fprintf(&rulesetBuilder, "delete table ip %s\n", nftablesTableName)
	fmt.Fprintf(&rulesetBuilder, "table ip %s {\n", nftablesTableName)

	fmt.Fprintf(&rulesetBuilder, "    map %s {\n", nftablesVIPDispatchMap)
	rulesetBuilder.WriteString("        type ipv4_addr . inet_proto . inet_service : verdict\n")
	rulesetBuilder.WriteString("    }\n\n")

	rulesetBuilder.WriteString("    chain prerouting {\n")
	rulesetBuilder.WriteString("        type nat hook prerouting priority -100; policy accept;\n")
	fmt.Fprintf(&rulesetBuilder, "        ip daddr . ip protocol . th dport vmap @%s\n", nftablesVIPDispatchMap)
	rulesetBuilder.WriteString("    }\n\n")

	rulesetBuilder.WriteString("    chain output {\n")
	rulesetBuilder.WriteString("        type nat hook output priority -100; policy accept;\n")
	fmt.Fprintf(&rulesetBuilder, "        ip daddr . ip protocol . th dport vmap @%s\n", nftablesVIPDispatchMap)
	rulesetBuilder.WriteString("    }\n\n")

	writePostRoutingChain(&rulesetBuilder)
	writeContainerIsolationChain(&rulesetBuilder)

	var dispatchEntries []string

	sortedConfigs := make([]ServiceVIPConfig, len(serviceConfigs))
	copy(sortedConfigs, serviceConfigs)
	sort.Slice(sortedConfigs, func(i, j int) bool {
		return sortedConfigs[i].ServiceName < sortedConfigs[j].ServiceName
	})

	for _, serviceConfig := range sortedConfigs {
		desiredVIPAddresses[serviceConfig.VirtualIP] = true
		if len(serviceConfig.Backends) == 0 {
			continue
		}

		serviceChainName := nftablesServiceChainPrefix + sanitizeNftablesChainName(serviceConfig.ServiceName)
		desiredServiceChains[serviceChainName] = true

		protocol := serviceConfig.EffectiveProtocol()
		dispatchTarget := serviceChainName
		overrideKey := vipPortKey(serviceConfig.VirtualIP, serviceConfig.Port)
		if routeChain, hasOverride := routeDispatchOverrides[overrideKey]; hasOverride {
			dispatchTarget = routeChain
		}
		dispatchEntries = append(dispatchEntries,
			fmt.Sprintf("        %s . %s . %d : goto %s",
				serviceConfig.VirtualIP, protocol, serviceConfig.Port, dispatchTarget))

		fmt.Fprintf(&rulesetBuilder, "    chain %s {\n", serviceChainName)
		writeBackendDNATRules(&rulesetBuilder, serviceConfig.Backends, protocol)
		rulesetBuilder.WriteString("    }\n\n")
	}

	writeVerdictMapWithElements(&rulesetBuilder, dispatchEntries)

	rulesetBuilder.WriteString("}\n")
	return rulesetBuilder.String()
}

// writeContainerIsolationChain writes an input filter chain that blocks
// container-originated traffic from reaching etcd ports. Logs drops at
// rate 1/minute to avoid journal flooding, and unconditionally drops with
// a counter so `nft list table ip cca` shows blocked packet counts.
func writeContainerIsolationChain(rulesetBuilder *strings.Builder) {
	rulesetBuilder.WriteString("    chain container_isolation {\n")
	rulesetBuilder.WriteString("        type filter hook input priority 0; policy accept;\n")
	fmt.Fprintf(rulesetBuilder,
		"        iifname \"%s\" tcp dport { %d, %d } limit rate 1/minute log prefix \"cca:etcd-blocked: \"\n",
		ContainerBridgeInterface, etcdClientPort, etcdPeerPort)
	fmt.Fprintf(rulesetBuilder,
		"        iifname \"%s\" tcp dport { %d, %d } counter drop\n",
		ContainerBridgeInterface, etcdClientPort, etcdPeerPort)
	rulesetBuilder.WriteString("    }\n\n")
}

// writePostRoutingChain writes the postrouting masquerade chain.
func writePostRoutingChain(rulesetBuilder *strings.Builder) {
	rulesetBuilder.WriteString("    chain postrouting {\n")
	rulesetBuilder.WriteString("        type nat hook postrouting priority 100; policy accept;\n")
	rulesetBuilder.WriteString("        ct status dnat masquerade\n")
	rulesetBuilder.WriteString("    }\n\n")
}

// writeVerdictMapWithElements writes the populated verdict map when there
// are dispatch entries to include.
func writeVerdictMapWithElements(rulesetBuilder *strings.Builder, dispatchEntries []string) {
	if len(dispatchEntries) == 0 {
		return
	}
	fmt.Fprintf(rulesetBuilder, "    map %s {\n", nftablesVIPDispatchMap)
	rulesetBuilder.WriteString("        type ipv4_addr . inet_proto . inet_service : verdict\n")
	rulesetBuilder.WriteString("        elements = {\n")
	for entryIndex, entry := range dispatchEntries {
		if entryIndex < len(dispatchEntries)-1 {
			rulesetBuilder.WriteString(entry + ",\n")
		} else {
			rulesetBuilder.WriteString(entry + "\n")
		}
	}
	rulesetBuilder.WriteString("        }\n")
	rulesetBuilder.WriteString("    }\n\n")
}

// writeBackendDNATRules writes nftables DNAT rules for the given backends
// using numgen round-robin into the provided builder. Includes an explicit
// transport protocol match so nftables accepts the :port syntax — older
// nftables (e.g. 1.0.2 on Ubuntu 22.04) requires this context.
func writeBackendDNATRules(rulesetBuilder *strings.Builder, backends []DataPlaneBackend, protocol string) {
	if len(backends) == 1 {
		fmt.Fprintf(rulesetBuilder, "        meta l4proto %s dnat to %s:%d\n",
			protocol, backends[0].Address, backends[0].Port)
		return
	}

	fmt.Fprintf(rulesetBuilder, "        meta l4proto %s dnat to numgen inc mod %d map {\n", protocol, len(backends))
	for backendIndex, backend := range backends {
		separator := ","
		if backendIndex == len(backends)-1 {
			separator = ""
		}
		fmt.Fprintf(rulesetBuilder, "            %d : %s . %d%s\n",
			backendIndex, backend.Address, backend.Port, separator)
	}
	rulesetBuilder.WriteString("        }\n")
}

// buildRouteRuleset generates nftables rules for route-specific chains.
// Chains are wrapped in the cca table block so nft -f accepts them.
func (nftablesDataPlane *NftablesDataPlane) buildRouteRuleset(
	routeConfigs []RouteDataPlaneConfig,
	desiredRouteChains map[string]bool,
) string {
	if len(routeConfigs) == 0 {
		return ""
	}

	var chainsBuilder strings.Builder

	sortedRoutes := make([]RouteDataPlaneConfig, len(routeConfigs))
	copy(sortedRoutes, routeConfigs)
	sort.Slice(sortedRoutes, func(i, j int) bool {
		return sortedRoutes[i].RouteName < sortedRoutes[j].RouteName
	})

	for _, routeConfig := range sortedRoutes {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" {
			continue
		}

		switch routeConfig.StickyMethod {
		case "source-ip":
			chainName := nftablesRouteChainPrefix + sanitizeNftablesChainName(routeConfig.RouteName)
			desiredRouteChains[chainName] = true
			writeSourceIPStickyChain(&chainsBuilder, routeConfig, chainName)

		case "cookie":
			chainName := nftablesRouteChainPrefix + sanitizeNftablesChainName(routeConfig.RouteName)
			desiredRouteChains[chainName] = true
			proxyPort := nftablesDataPlane.cookieProxy.ListenPort(routeConfig.RouteName)
			if proxyPort > 0 {
				writeCookieProxyChain(&chainsBuilder, chainName, proxyPort)
			}
		}
	}

	chainContent := chainsBuilder.String()
	if chainContent == "" {
		return ""
	}

	var rulesetBuilder strings.Builder
	fmt.Fprintf(&rulesetBuilder, "table ip %s {\n", nftablesTableName)
	rulesetBuilder.WriteString(chainContent)
	rulesetBuilder.WriteString("}\n")
	return rulesetBuilder.String()
}

// writeSourceIPStickyChain writes an nftables chain that uses jhash on
// the source IP for consistent backend selection.
func writeSourceIPStickyChain(rulesetBuilder *strings.Builder, routeConfig RouteDataPlaneConfig, chainName string) {
	fmt.Fprintf(rulesetBuilder, "    chain %s {\n", chainName)

	if len(routeConfig.Backends) == 1 {
		fmt.Fprintf(rulesetBuilder, "        meta l4proto tcp dnat to %s:%d\n",
			routeConfig.Backends[0].Address, routeConfig.Backends[0].Port)
	} else {
		fmt.Fprintf(rulesetBuilder, "        meta l4proto tcp dnat to jhash ip saddr mod %d map {\n", len(routeConfig.Backends))
		for backendIndex, backend := range routeConfig.Backends {
			separator := ","
			if backendIndex == len(routeConfig.Backends)-1 {
				separator = ""
			}
			fmt.Fprintf(rulesetBuilder, "            %d : %s . %d%s\n",
				backendIndex, backend.Address, backend.Port, separator)
		}
		rulesetBuilder.WriteString("        }\n")
	}

	rulesetBuilder.WriteString("    }\n\n")
}

// writeCookieProxyChain writes an nftables chain that redirects traffic
// to the local cookie proxy port. The protocol match is required because
// nftables needs a transport protocol context for the port in redirect.
func writeCookieProxyChain(rulesetBuilder *strings.Builder, chainName string, proxyPort int) {
	fmt.Fprintf(rulesetBuilder, "    chain %s {\n", chainName)
	fmt.Fprintf(rulesetBuilder, "        meta l4proto tcp redirect to :%d\n", proxyPort)
	rulesetBuilder.WriteString("    }\n\n")
}

// sanitizeNftablesChainName replaces characters that are invalid in nftables
// chain names with underscores. Unlike iptables, nftables treats hyphens as
// the subtraction operator, so only letters, digits, and underscores are safe.
func sanitizeNftablesChainName(serviceName string) string {
	var sanitized strings.Builder
	for _, character := range serviceName {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '_' {
			sanitized.WriteRune(character)
		} else {
			sanitized.WriteRune('_')
		}
	}
	return sanitized.String()
}

// ensureDummyInterface creates the cca-vip0 dummy interface (VIPs) and brings it up.
func (nftablesDataPlane *NftablesDataPlane) ensureDummyInterface() error {
	if err := runCommandIdempotent("ip", "link", "add", vipDummyInterface, "type", "dummy"); err != nil {
		return fmt.Errorf("creating dummy interface %s: %w", vipDummyInterface, err)
	}
	if err := runCommandStrict("ip", "link", "set", vipDummyInterface, "up"); err != nil {
		return fmt.Errorf("bringing up %s: %w", vipDummyInterface, err)
	}
	return nil
}

// ensureVIPAddress assigns a /32 VIP address to the cca-vip0 dummy interface.
func (nftablesDataPlane *NftablesDataPlane) ensureVIPAddress(virtualIP string) error {
	if nftablesDataPlane.activeVIPAddresses[virtualIP] {
		return nil
	}
	if err := runCommandIdempotent("ip", "addr", "add", virtualIP+"/32", "dev", vipDummyInterface); err != nil {
		return fmt.Errorf("adding VIP %s to %s: %w", virtualIP, vipDummyInterface, err)
	}
	nftablesDataPlane.activeVIPAddresses[virtualIP] = true
	return nil
}

// removeStaleVIPAddresses removes VIP addresses from the dummy interface
// that are no longer assigned to any service.
func (nftablesDataPlane *NftablesDataPlane) removeStaleVIPAddresses(desiredAddresses map[string]bool) {
	for vipAddress := range nftablesDataPlane.activeVIPAddresses {
		if !desiredAddresses[vipAddress] {
			removeVIPAddressFromInterface(vipAddress)
			delete(nftablesDataPlane.activeVIPAddresses, vipAddress)
			logging.Default().Info("removed stale VIP", "vip", vipAddress)
		}
	}
}

// applyNftablesRuleset writes the ruleset to a temp file and applies it
// atomically with nft -f. The entire ruleset either succeeds or fails
// as one transaction.
func applyNftablesRuleset(ruleset string) error {
	tempFile, err := os.CreateTemp("", "cca-nft-*.conf")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tempFilePath := tempFile.Name()
	defer func() { _ = os.Remove(tempFilePath) }()

	if _, writeErr := tempFile.WriteString(ruleset); writeErr != nil {
		_ = tempFile.Close()
		return fmt.Errorf("writing ruleset: %w", writeErr)
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		return fmt.Errorf("closing ruleset file: %w", closeErr)
	}

	output, applyErr := exec.Command("nft", "-f", tempFilePath).CombinedOutput() //nolint:gosec // nft path comes from validated temp file
	if applyErr != nil {
		return fmt.Errorf("nft -f failed: %s: %w", nftablesMessage(string(output), tempFilePath), applyErr)
	}

	return nil
}

// nftablesMessage shortens nft's output to its start, without the temporary file's name, which would make
// the same failure read differently on every pass.
func nftablesMessage(output, rulesetPath string) string {
	message := strings.TrimSpace(strings.ReplaceAll(output, rulesetPath, "ruleset"))
	if len(message) > maxNftablesMessageLength {
		message = message[:maxNftablesMessageLength] + "..."
	}
	return message
}

// runNft executes an nft command and returns any error.
func runNft(nftArgs ...string) error {
	output, err := exec.Command("nft", nftArgs...).CombinedOutput() //nolint:gosec // nft commands with validated arguments
	if err != nil {
		return fmt.Errorf("nft %s: %w (output: %s)", strings.Join(nftArgs, " "), err, string(output))
	}
	return nil
}

// CheckNftablesAvailable probes whether the system supports nftables
// by attempting to list tables. Returns nil if nftables is available.
func CheckNftablesAvailable() error {
	_, err := exec.LookPath("nft")
	if err != nil {
		return fmt.Errorf("nft binary not found: %w", err)
	}
	output, runErr := exec.Command("nft", "list", "tables").CombinedOutput()
	if runErr != nil {
		return fmt.Errorf("nftables not supported by kernel: %w (output: %s)", runErr, string(output))
	}
	return nil
}
