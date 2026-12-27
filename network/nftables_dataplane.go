// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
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

// nftablesServiceChainPrefix begins the name of a per-service chain (hashedFirewallName).
const nftablesServiceChainPrefix = "svc_"

// nftablesRouteChainPrefix begins the name of a per-route chain (hashedFirewallName).
const nftablesRouteChainPrefix = "rt_"

// ContainerBridgeInterface is the Linux bridge that containers attach to
// via veth pairs. Traffic from this interface to control plane ports is
// blocked by the container isolation chain.
const ContainerBridgeInterface = "cca0"

// etcdClientPort is the etcd client API port, blocked from containers.
const etcdClientPort = 2379

// etcdPeerPort is the etcd peer communication port, blocked from containers.
const etcdPeerPort = 2380

// nftablesStickyHashSeed is the seed of every source-ip gate on every node. Without one the kernel draws a new
// seed for each rule it is given, and every rewrite would move the clients (M373, design D8).
const nftablesStickyHashSeed = 0xcca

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
//	    chain svc_<hash of "web"> { numgen random mod N 0 dnat to ...; dnat to ... }
//	    chain rt_<hash of route> { jhash ip saddr mod N seed S I dnat to ... }
//	}
//
// The first pass replaces the table. Later passes keep it and its map and rewrite their content in one
// transaction: a connection that looks into a map that is being replaced can be refused.
type NftablesDataPlane struct {
	// mutex serializes reconciliation calls.
	mutex sync.Mutex
	// activeServiceChains tracks which per-service chains currently exist.
	activeServiceChains map[string]bool
	// activeRouteChains tracks which per-route chains currently exist.
	activeRouteChains map[string]bool
	// activeDispatch is the verdict map's entries as nft last accepted them: the chain of each address.
	activeDispatch map[nftablesDispatchKey]string
	// activeVIPAddresses tracks VIP addresses assigned to the dummy interface.
	activeVIPAddresses map[string]bool
	// lastRouteConfigs stores the most recent route configs so VIP reconcile
	// can include route chains and dispatch overrides in the atomic ruleset.
	lastRouteConfigs []RouteDataPlaneConfig
	// lastServiceConfigs stores the most recent service configs, to build the ruleset when the routes change.
	lastServiceConfigs []ServiceVIPConfig
	// appliedRuleset is the wanted table of the last accepted pass, written as a whole replacement.
	appliedRuleset string
	// cookieProxy manages per-route cookie-sticky reverse proxy listeners.
	cookieProxy *CookieStickyProxy
	// initialized tracks whether the table is as the active fields say, so that a pass can rewrite it in place.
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

// ReconcileVIPDataPlane writes the rules of the desired services and routes in one transaction, then
// assigns the VIP addresses and removes stale ones. Every failure is returned.
func (nftablesDataPlane *NftablesDataPlane) ReconcileVIPDataPlane(ctx context.Context, serviceConfigs []ServiceVIPConfig) error {
	nftablesDataPlane.mutex.Lock()
	defer nftablesDataPlane.mutex.Unlock()

	if err := nftablesDataPlane.ensureDummyInterface(); err != nil {
		return fmt.Errorf("setting up dummy interface: %w", err)
	}

	nftablesDataPlane.lastServiceConfigs = serviceConfigs
	// A gate without a proxy is reported by the route pass, which knows the current gates.
	ruleset, table, _, desiredVIPAddresses := nftablesDataPlane.buildDesiredRuleset()
	failures := []error{nftablesDataPlane.applyDesiredRuleset(ruleset, table)}

	for _, serviceConfig := range serviceConfigs {
		failures = append(failures, nftablesDataPlane.ensureVIPAddress(serviceConfig.VirtualIP))
	}

	nftablesDataPlane.removeStaleVIPAddresses(desiredVIPAddresses)

	return errors.Join(failures...)
}

// buildDesiredRuleset builds the one table of the last service and route configs, and returns it written as a
// whole replacement, with its parts, its route chains and its VIP addresses.
func (nftablesDataPlane *NftablesDataPlane) buildDesiredRuleset() (string, nftablesTable, nftablesRouteChains, map[string]bool) {
	desiredVIPAddresses := make(map[string]bool)

	routeChains := nftablesDataPlane.buildRouteChains(nftablesDataPlane.lastRouteConfigs)
	table := nftablesDataPlane.buildTable(
		nftablesDataPlane.lastServiceConfigs, make(map[string]bool), desiredVIPAddresses, routeChains)

	return table.replacementText(), table, routeChains, desiredVIPAddresses
}

// checkDistinctAddresses fails when two services with instances share an address, protocol and port: the map
// holds one entry for them, and neither may win.
func checkDistinctAddresses(serviceConfigs []ServiceVIPConfig) error {
	holders := make(map[nftablesDispatchKey]string)
	sortedConfigs := slices.SortedFunc(slices.Values(serviceConfigs), func(first, second ServiceVIPConfig) int {
		return strings.Compare(first.ServiceName, second.ServiceName)
	})
	for _, serviceConfig := range sortedConfigs {
		if len(serviceConfig.Backends) == 0 {
			continue
		}
		key := nftablesDispatchKey{serviceConfig.VirtualIP, serviceConfig.EffectiveProtocol(), serviceConfig.Port}
		if holder, taken := holders[key]; taken {
			return fmt.Errorf("services %s and %s are both on %s, the rules are left as they are",
				holder, serviceConfig.ServiceName, key)
		}
		holders[key] = serviceConfig.ServiceName
	}
	return nil
}

// applyDesiredRuleset rewrites the content of the table that is there. On the first pass, and when nft refuses
// that, it replaces the table with ruleset. Only what nft accepted is recorded.
func (nftablesDataPlane *NftablesDataPlane) applyDesiredRuleset(ruleset string, table nftablesTable) error {
	if err := checkDistinctAddresses(nftablesDataPlane.lastServiceConfigs); err != nil {
		return err
	}
	if nftablesDataPlane.initialized {
		updateError := applyNftablesRuleset(table.updateText(nftablesTable{
			serviceChains: nftablesDataPlane.activeServiceChains,
			routeChains:   nftablesDataPlane.activeRouteChains,
			dispatch:      nftablesDataPlane.activeDispatch,
		}))
		if updateError == nil {
			nftablesDataPlane.recordAppliedTable(ruleset, table)
			return nil
		}
		logging.Default().Warn("nftables refused the rewrite, replacing the table", "error", updateError.Error())
	} else {
		logging.Default().Info("replacing the nftables table", "table", nftablesTableName)
	}

	if err := applyNftablesRuleset(ruleset); err != nil {
		return fmt.Errorf("applying nftables ruleset: %w", err)
	}
	nftablesDataPlane.recordAppliedTable(ruleset, table)

	return nil
}

// recordAppliedTable remembers what the table holds now that nft accepted it.
func (nftablesDataPlane *NftablesDataPlane) recordAppliedTable(ruleset string, table nftablesTable) {
	nftablesDataPlane.initialized = true
	nftablesDataPlane.appliedRuleset = ruleset
	nftablesDataPlane.activeServiceChains = table.serviceChains
	nftablesDataPlane.activeRouteChains = table.routeChains
	nftablesDataPlane.activeDispatch = table.dispatch
}

// vipPortKey builds a lookup key for VIP+port dispatch overrides.
func vipPortKey(virtualIP string, port int) string {
	return fmt.Sprintf("%s:%d", virtualIP, port)
}

// nftablesRouteChains are the sticky gate chains of one ruleset. They are built before the dispatch map, and
// the map takes its targets from them, so it names no chain that is not defined.
type nftablesRouteChains struct {
	definitions  string            // definitions holds the chain blocks.
	names        map[string]bool   // names are the chains defined.
	dispatch     map[string]string // dispatch maps "VIP:port" to a chain in definitions.
	missingProxy error             // missingProxy names the cookie gates left out for want of a proxy.
}

// buildRouteChains writes the chain of every sticky route that can have one, in route name order. The address
// of a route without a chain stays with its service's own chain.
func (nftablesDataPlane *NftablesDataPlane) buildRouteChains(routeConfigs []RouteDataPlaneConfig) nftablesRouteChains {
	chains := nftablesRouteChains{names: make(map[string]bool), dispatch: make(map[string]string)}
	var definitions strings.Builder
	var missingProxies []error

	sortedRoutes := slices.Clone(routeConfigs)
	slices.SortFunc(sortedRoutes, func(first, second RouteDataPlaneConfig) int {
		return strings.Compare(first.RouteName, second.RouteName)
	})

	for _, routeConfig := range sortedRoutes {
		if len(routeConfig.Backends) == 0 || routeConfig.VirtualIP == "" {
			continue
		}
		chainName := hashedFirewallName(nftablesRouteChainPrefix, routeConfig.RouteName)
		switch routeConfig.StickyMethod {
		case "source-ip":
			writeSourceIPStickyChain(&definitions, routeConfig, chainName)
		case "cookie":
			proxyPort, proxyError := nftablesDataPlane.cookieProxy.requiredListenPort(routeConfig)
			if proxyPort == 0 {
				missingProxies = append(missingProxies, proxyError)
				continue
			}
			writeCookieProxyChain(&definitions, chainName, proxyPort)
		default:
			continue
		}
		chains.names[chainName] = true
		chains.dispatch[vipPortKey(routeConfig.VirtualIP, routeConfig.Port)] = chainName
	}

	chains.definitions = definitions.String()
	chains.missingProxy = errors.Join(missingProxies...)
	return chains
}

// ReconcileRouteDataPlane updates the cookie proxy and writes the rules again when the routes changed them.
// Route chains are part of the one table, so every later pass writes them too.
func (nftablesDataPlane *NftablesDataPlane) ReconcileRouteDataPlane(ctx context.Context, routeConfigs []RouteDataPlaneConfig) error {
	nftablesDataPlane.mutex.Lock()
	defer nftablesDataPlane.mutex.Unlock()

	nftablesDataPlane.cookieProxy.ReconcileRoutes(routeConfigs)
	nftablesDataPlane.lastRouteConfigs = routeConfigs

	ruleset, table, routeChains, _ := nftablesDataPlane.buildDesiredRuleset()
	// Services on one address can give the text of the applied table, and still have to fail the pass.
	if ruleset == nftablesDataPlane.appliedRuleset && checkDistinctAddresses(nftablesDataPlane.lastServiceConfigs) == nil {
		return routeChains.missingProxy
	}

	return errors.Join(routeChains.missingProxy, nftablesDataPlane.applyDesiredRuleset(ruleset, table))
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
	nftablesDataPlane.activeDispatch = nil
	nftablesDataPlane.activeVIPAddresses = make(map[string]bool)
	nftablesDataPlane.initialized = false
	nftablesDataPlane.appliedRuleset = ""

	return nil
}

// nftablesDispatchKey is the key of one verdict map entry.
type nftablesDispatchKey struct {
	address  string // address is the VIP.
	protocol string // protocol is "tcp" or "udp".
	port     int    // port is the port on the VIP.
}

// String is the key as nft writes it.
func (key nftablesDispatchKey) String() string {
	return fmt.Sprintf("%s . %s . %d", key.address, key.protocol, key.port)
}

// sortedDispatchKeys returns the entries' keys by address, port and protocol.
func sortedDispatchKeys(dispatch map[nftablesDispatchKey]string) []nftablesDispatchKey {
	return slices.SortedFunc(maps.Keys(dispatch), func(first, second nftablesDispatchKey) int {
		return cmp.Or(strings.Compare(first.address, second.address), cmp.Compare(first.port, second.port),
			strings.Compare(first.protocol, second.protocol))
	})
}

// nftablesTable is what the CCattler table holds, apart from its fixed chains.
type nftablesTable struct {
	gateAndServiceRules string                         // gateAndServiceRules holds the chain blocks with their rules.
	serviceChains       map[string]bool                // serviceChains are the per-service chains.
	routeChains         map[string]bool                // routeChains are the sticky gate chains.
	dispatch            map[nftablesDispatchKey]string // dispatch is the chain each address leads to.
}

// nftablesBaseChain is a chain every table has.
type nftablesBaseChain struct {
	name  string   // name is the chain's name.
	hook  string   // hook attaches the chain to the kernel.
	rules []string // rules are the same on every pass.
}

// nftablesBaseChains returns the hooked chains: dispatch for arriving and local connections, masquerade, and
// the isolation of etcd from containers, which logs at most once a minute and counts what it drops. The ports
// are a range: a set would be replaced at every pass, like a map.
func nftablesBaseChains() []nftablesBaseChain {
	dispatchRule := []string{"ip daddr . ip protocol . th dport vmap @" + nftablesVIPDispatchMap}
	etcdTraffic := fmt.Sprintf("iifname \"%s\" tcp dport %d-%d ", ContainerBridgeInterface, etcdClientPort, etcdPeerPort)
	return []nftablesBaseChain{
		{"prerouting", "type nat hook prerouting priority -100; policy accept;", dispatchRule},
		{"output", "type nat hook output priority -100; policy accept;", dispatchRule},
		{"postrouting", "type nat hook postrouting priority 100; policy accept;", []string{"ct status dnat masquerade"}},
		{"container_isolation", "type filter hook input priority 0; policy accept;", []string{
			etcdTraffic + "limit rate 1/minute log prefix \"cca:etcd-blocked: \"",
			etcdTraffic + "counter drop",
		}},
	}
}

// writeChain writes one chain block with the given lines.
func writeChain(rulesetBuilder *strings.Builder, chainName string, lines ...string) {
	fmt.Fprintf(rulesetBuilder, "    chain %s {\n", chainName)
	for _, line := range lines {
		fmt.Fprintf(rulesetBuilder, "        %s\n", line)
	}
	rulesetBuilder.WriteString("    }\n\n")
}

// writeTableStart opens the table block and declares the verdict map, without entries.
func writeTableStart(rulesetBuilder *strings.Builder) {
	fmt.Fprintf(rulesetBuilder, "table ip %s {\n", nftablesTableName)
	fmt.Fprintf(rulesetBuilder, "    map %s {\n", nftablesVIPDispatchMap)
	rulesetBuilder.WriteString("        type ipv4_addr . inet_proto . inet_service : verdict\n")
	rulesetBuilder.WriteString("    }\n\n")
}

// writeAllChains writes the table block with every chain and its rules, and leaves it open.
func (table nftablesTable) writeAllChains(rulesetBuilder *strings.Builder) {
	writeTableStart(rulesetBuilder)
	for _, baseChain := range nftablesBaseChains() {
		writeChain(rulesetBuilder, baseChain.name, append([]string{baseChain.hook}, baseChain.rules...)...)
	}
	rulesetBuilder.WriteString(table.gateAndServiceRules)
}

// entryElements lists the entries of the keys as elements of the verdict map.
func (table nftablesTable) entryElements(keys []nftablesDispatchKey) string {
	elements := make([]string, len(keys))
	for index, key := range keys {
		elements[index] = fmt.Sprintf("        %s : goto %s", key, table.dispatch[key])
	}
	return strings.Join(elements, ",\n")
}

// replacementText is the transaction that puts this table in the place of whatever table there is.
func (table nftablesTable) replacementText() string {
	var rulesetBuilder strings.Builder

	fmt.Fprintf(&rulesetBuilder, "table ip %s {}\n", nftablesTableName)
	fmt.Fprintf(&rulesetBuilder, "delete table ip %s\n", nftablesTableName)
	table.writeAllChains(&rulesetBuilder)
	if keys := sortedDispatchKeys(table.dispatch); len(keys) > 0 {
		fmt.Fprintf(&rulesetBuilder, "    map %s {\n", nftablesVIPDispatchMap)
		rulesetBuilder.WriteString("        type ipv4_addr . inet_proto . inet_service : verdict\n")
		fmt.Fprintf(&rulesetBuilder, "        elements = {\n%s\n        }\n", table.entryElements(keys))
		rulesetBuilder.WriteString("    }\n\n")
	}
	rulesetBuilder.WriteString("}\n")

	return rulesetBuilder.String()
}

// updateText is the transaction that turns the previous table into this one and keeps the table and its map:
// declare what is missing, empty and fill every chain, then change the entries, then drop unwanted chains.
func (table nftablesTable) updateText(previous nftablesTable) string {
	var rulesetBuilder strings.Builder

	table.writeEmptiedChains(&rulesetBuilder)
	table.writeAllChains(&rulesetBuilder)
	rulesetBuilder.WriteString("}\n")
	table.writeEntryChanges(&rulesetBuilder, previous.dispatch)
	table.writeChainRemovals(&rulesetBuilder, previous)

	return rulesetBuilder.String()
}

// writeEmptiedChains declares the table, its map and its chains, which creates the missing ones, and empties
// every chain.
func (table nftablesTable) writeEmptiedChains(rulesetBuilder *strings.Builder) {
	chainNames := slices.Concat(slices.Sorted(maps.Keys(table.serviceChains)), slices.Sorted(maps.Keys(table.routeChains)))

	writeTableStart(rulesetBuilder)
	for _, baseChain := range nftablesBaseChains() {
		writeChain(rulesetBuilder, baseChain.name, baseChain.hook)
	}
	for _, chainName := range chainNames {
		writeChain(rulesetBuilder, chainName)
	}
	rulesetBuilder.WriteString("}\n")

	for _, baseChain := range nftablesBaseChains() {
		chainNames = append(chainNames, baseChain.name)
	}
	for _, chainName := range chainNames {
		fmt.Fprintf(rulesetBuilder, "flush chain ip %s %s\n", nftablesTableName, chainName)
	}
}

// writeEntryChanges deletes the entries that are no longer wanted or lead elsewhere now, and adds every wanted
// one: adding an entry that is there is no error, and a missing one comes back.
func (table nftablesTable) writeEntryChanges(rulesetBuilder *strings.Builder, previous map[nftablesDispatchKey]string) {
	var outdated []string
	for _, key := range sortedDispatchKeys(previous) {
		if table.dispatch[key] != previous[key] {
			outdated = append(outdated, key.String())
		}
	}
	if len(outdated) > 0 {
		fmt.Fprintf(rulesetBuilder, "delete element ip %s %s { %s }\n",
			nftablesTableName, nftablesVIPDispatchMap, strings.Join(outdated, ", "))
	}
	if keys := sortedDispatchKeys(table.dispatch); len(keys) > 0 {
		fmt.Fprintf(rulesetBuilder, "add element ip %s %s {\n%s\n}\n",
			nftablesTableName, nftablesVIPDispatchMap, table.entryElements(keys))
	}
}

// writeChainRemovals deletes the chains of the previous table that are no longer wanted. It comes after the
// entry changes: the kernel keeps a chain an entry leads to.
func (table nftablesTable) writeChainRemovals(rulesetBuilder *strings.Builder, previous nftablesTable) {
	for _, chains := range []map[string]bool{previous.serviceChains, previous.routeChains} {
		for _, chainName := range slices.Sorted(maps.Keys(chains)) {
			if !table.serviceChains[chainName] && !table.routeChains[chainName] {
				fmt.Fprintf(rulesetBuilder, "flush chain ip %s %s\n", nftablesTableName, chainName)
				fmt.Fprintf(rulesetBuilder, "delete chain ip %s %s\n", nftablesTableName, chainName)
			}
		}
	}
}

// buildVIPRuleset writes the whole replacement of the table for the given services. The VIP+port of a route
// chain goes to that chain instead of the service chain.
func (nftablesDataPlane *NftablesDataPlane) buildVIPRuleset(
	serviceConfigs []ServiceVIPConfig,
	desiredServiceChains map[string]bool,
	desiredVIPAddresses map[string]bool,
	routeChains nftablesRouteChains,
) string {
	return nftablesDataPlane.buildTable(serviceConfigs, desiredServiceChains, desiredVIPAddresses, routeChains).replacementText()
}

// buildTable returns the table for the given services and route chains.
func (nftablesDataPlane *NftablesDataPlane) buildTable(
	serviceConfigs []ServiceVIPConfig,
	desiredServiceChains map[string]bool,
	desiredVIPAddresses map[string]bool,
	routeChains nftablesRouteChains,
) nftablesTable {
	var rulesBuilder strings.Builder

	dispatch := writeServiceChains(
		&rulesBuilder, serviceConfigs, desiredServiceChains, desiredVIPAddresses, routeChains.dispatch)
	rulesBuilder.WriteString(routeChains.definitions)

	return nftablesTable{gateAndServiceRules: rulesBuilder.String(), serviceChains: desiredServiceChains,
		routeChains: routeChains.names, dispatch: dispatch}
}

// writeServiceChains writes a chain per service with backends, in name order, and returns their dispatch
// entries. It records the chains and every service's VIP address.
func writeServiceChains(
	rulesetBuilder *strings.Builder,
	serviceConfigs []ServiceVIPConfig,
	desiredServiceChains, desiredVIPAddresses map[string]bool,
	routeDispatch map[string]string,
) map[nftablesDispatchKey]string {
	dispatch := make(map[nftablesDispatchKey]string)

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

		serviceChainName := hashedFirewallName(nftablesServiceChainPrefix, serviceConfig.ServiceName)
		desiredServiceChains[serviceChainName] = true

		protocol := serviceConfig.EffectiveProtocol()
		dispatchTarget := serviceChainName
		if routeChain, hasRoute := routeDispatch[vipPortKey(serviceConfig.VirtualIP, serviceConfig.Port)]; hasRoute {
			dispatchTarget = routeChain
		}
		dispatch[nftablesDispatchKey{serviceConfig.VirtualIP, protocol, serviceConfig.Port}] = dispatchTarget

		writeChain(rulesetBuilder, serviceChainName, randomDNATRules(serviceConfig.Backends, protocol)...)
	}

	return dispatch
}

// dnatRules writes one rule per backend; all but the last take the connections their condition matches. The
// explicit protocol match lets older nftables (1.0.2) accept the :port syntax.
func dnatRules(backends []DataPlaneBackend, protocol string, condition func(backendIndex int) string) []string {
	rules := make([]string, len(backends))
	for backendIndex, backend := range backends {
		matched := ""
		if backendIndex < len(backends)-1 {
			matched = condition(backendIndex) + " "
		}
		rules[backendIndex] = fmt.Sprintf("meta l4proto %s %sdnat to %s:%d", protocol, matched, backend.Address, backend.Port)
	}
	return rules
}

// randomDNATRules chooses at random for each connection with equal shares: rule i takes one of the backends
// still left. No rule holds a counter or a map, which a rewrite would start again or replace.
func randomDNATRules(backends []DataPlaneBackend, protocol string) []string {
	return dnatRules(backends, protocol, func(backendIndex int) string {
		return fmt.Sprintf("numgen random mod %d 0", len(backends)-backendIndex)
	})
}

// writeSourceIPStickyChain writes a chain that chooses the backend by a hash of the client's address.
func writeSourceIPStickyChain(rulesetBuilder *strings.Builder, routeConfig RouteDataPlaneConfig, chainName string) {
	writeChain(rulesetBuilder, chainName, dnatRules(routeConfig.Backends, "tcp", func(backendIndex int) string {
		return fmt.Sprintf("jhash ip saddr mod %d seed %#x %d",
			len(routeConfig.Backends), nftablesStickyHashSeed, backendIndex)
	})...)
}

// writeCookieProxyChain writes an nftables chain that redirects traffic
// to the local cookie proxy port. The protocol match is required because
// nftables needs a transport protocol context for the port in redirect.
func writeCookieProxyChain(rulesetBuilder *strings.Builder, chainName string, proxyPort int) {
	writeChain(rulesetBuilder, chainName, fmt.Sprintf("meta l4proto tcp redirect to :%d", proxyPort))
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
