// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// serviceAddressFacts is what one reconciliation reads to assign addresses.
type serviceAddressFacts struct {
	exposedPorts map[string][]int  // exposedPorts holds the ports of services that expose one
	addresses    map[string]string // addresses holds the stored address by service
	reasons      map[string]string // reasons holds the stored reason by service without an address
}

// isIPv4Address reports whether a stored value is an address a machine could use.
func isIPv4Address(storedValue string) bool {
	address, parseError := netip.ParseAddr(storedValue)
	return parseError == nil && address.Is4()
}

// servicesNeedingAddress returns, sorted, the services that expose a port and
// have no address, and the declared ones whose stored value is no address (D5).
func servicesNeedingAddress(facts serviceAddressFacts, definedServiceNames map[string]bool) []string {
	needing := make(map[string]bool)
	for serviceName := range facts.exposedPorts {
		if _, hasAddress := facts.addresses[serviceName]; !hasAddress {
			needing[serviceName] = true
		}
	}
	for serviceName, storedAddress := range facts.addresses {
		if definedServiceNames[serviceName] && !isIPv4Address(storedAddress) {
			needing[serviceName] = true
		}
	}
	return slices.Sorted(maps.Keys(needing))
}

// buildServiceAddressChanges gives each service that needs one a free address or
// records why it has none, and removes the reasons that no longer apply.
func (networkController *NetworkController) buildServiceAddressChanges(facts serviceAddressFacts, definedServiceNames map[string]bool) []Change {
	allocator := newServiceAddressAllocator(networkController.addressPool, facts.addresses)
	var changes []Change
	needing := servicesNeedingAddress(facts, definedServiceNames)
	for _, serviceName := range needing {
		if address, free := allocator.takeFreeAddress(); free {
			changes = append(changes, buildAddressAssignmentChanges(serviceName, address, facts)...)
		} else {
			changes = append(changes, networkController.buildUnassignedServiceChanges(serviceName, facts)...)
		}
	}
	return append(changes, buildObsoleteReasonRemovals(facts.reasons, needing)...)
}

// buildAddressAssignmentChanges stores a service's address and port as one group
// and drops its reason.
func buildAddressAssignmentChanges(serviceName string, address netip.Addr, facts serviceAddressFacts) []Change {
	if previousValue, replaced := facts.addresses[serviceName]; replaced {
		logging.Default().Warn("replacing a stored service address that is not an IPv4 address",
			"service", serviceName, "old_value", previousValue, "vip", address.String())
	}
	changes := []Change{{Type: store.OpPut, Key: types.KeyNetworkVIPService(serviceName), Value: []byte(address.String())}}
	if ports := facts.exposedPorts[serviceName]; len(ports) > 0 {
		logging.Default().Info("allocating VIP for service",
			"service", serviceName, "vip", address.String(), "port", strconv.Itoa(ports[0]))
		changes = append(changes, Change{Type: store.OpPut, Key: types.KeyNetworkVIPServicePort(serviceName),
			Value: []byte(strconv.Itoa(ports[0]))})
	}
	if _, hasReason := facts.reasons[serviceName]; hasReason {
		changes = append(changes, Change{Type: store.OpDelete, Key: types.KeyNetworkVIPUnassigned(serviceName)})
	}
	return groupedChanges("vip-create/"+serviceName, changes...)
}

// buildUnassignedServiceChanges removes an unusable stored value and states the
// reason once, for a service the full pool has no address for (D4, D5).
func (networkController *NetworkController) buildUnassignedServiceChanges(serviceName string, facts serviceAddressFacts) []Change {
	var changes []Change
	if previousValue, unusable := facts.addresses[serviceName]; unusable {
		logging.Default().Warn("removing a stored service address that is not an IPv4 address, the pool is full",
			"service", serviceName, "old_value", previousValue)
		changes = append(changes,
			Change{Type: store.OpDelete, Key: types.KeyNetworkVIPService(serviceName)},
			Change{Type: store.OpDelete, Key: types.KeyNetworkVIPServicePort(serviceName)})
	}
	reason := fmt.Sprintf("no free address in the service address pool %s", networkController.addressPool.prefix)
	storedReason, hasReason := facts.reasons[serviceName]
	exposesPort := len(facts.exposedPorts[serviceName]) > 0
	switch {
	case exposesPort && storedReason != reason:
		logging.Default().Warn("service has no address", "service", serviceName, "reason", reason)
		changes = append(changes, Change{Type: store.OpPut, Key: types.KeyNetworkVIPUnassigned(serviceName), Value: []byte(reason)})
	case !exposesPort && hasReason:
		changes = append(changes, Change{Type: store.OpDelete, Key: types.KeyNetworkVIPUnassigned(serviceName)})
	}
	return groupedChanges("vip-create/"+serviceName, changes...)
}

// buildObsoleteReasonRemovals deletes the reasons of services that wait for no
// address: they have one, are deleted or expose no port.
func buildObsoleteReasonRemovals(reasons map[string]string, needing []string) []Change {
	stillNeeding := make(map[string]bool, len(needing))
	for _, serviceName := range needing {
		stillNeeding[serviceName] = true
	}
	var removals []Change
	for _, serviceName := range slices.Sorted(maps.Keys(reasons)) {
		if !stillNeeding[serviceName] {
			removals = append(removals, Change{Type: store.OpDelete, Key: types.KeyNetworkVIPUnassigned(serviceName)})
		}
	}
	return removals
}

// collectUnassignedServiceReasons maps each service without an address to its
// stored reason.
func collectUnassignedServiceReasons(facts []store.Fact) map[string]string {
	reasons := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanNetworkVIPUnassigned) {
		if serviceName, isReasonKey := types.SplitServiceVIPUnassignedKey(fact.Key); isReasonKey {
			reasons[serviceName] = string(fact.Value)
		}
	}
	return reasons
}
