// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// NetworkController watches endpoint facts and desired service configurations
// to produce service-level networking facts: a stable virtual IP (VIP) per
// service and a DNS name-to-VIP mapping. The existing EndpointController
// handles instance-to-endpoint mapping; this controller handles the
// service-to-VIP aggregation layer above it.
type NetworkController struct {
	// vipBaseFirstOctet is the first octet of the VIP CIDR pool (default 10).
	vipBaseFirstOctet int
	// vipBaseSecondOctet is the second octet of the VIP CIDR pool (default 200).
	vipBaseSecondOctet int
	// vipBaseThirdOctet is the third octet of the VIP CIDR pool (default 0).
	vipBaseThirdOctet int
}

// NewNetworkController returns a NetworkController that allocates VIPs from
// the default 10.200.0.0/24 pool.
func NewNetworkController() *NetworkController {
	return &NetworkController{
		vipBaseFirstOctet:  10,
		vipBaseSecondOctet: 200,
		vipBaseThirdOctet:  0,
	}
}

// NewNetworkControllerWithCIDR returns a NetworkController that allocates VIPs
// from the given CIDR (e.g. "10.200.0.0/24"). The first three octets of the
// network address define the VIP base. Falls back to defaults on parse error.
func NewNetworkControllerWithCIDR(vipCIDR string) *NetworkController {
	networkIP, _, parseError := net.ParseCIDR(vipCIDR)
	if parseError != nil {
		fmt.Fprintf(os.Stderr, "warning: invalid --vip-cidr %q, using default\n", vipCIDR)
		return NewNetworkController()
	}
	ipv4Address := networkIP.To4()
	if ipv4Address == nil {
		fmt.Fprintf(os.Stderr, "warning: --vip-cidr %q is not IPv4, using default\n", vipCIDR)
		return NewNetworkController()
	}
	return &NetworkController{
		vipBaseFirstOctet:  int(ipv4Address[0]),
		vipBaseSecondOctet: int(ipv4Address[1]),
		vipBaseThirdOctet:  int(ipv4Address[2]),
	}
}

// Name returns "network", identifying this controller in logs and runner
// bookkeeping.
func (networkController *NetworkController) Name() string { return "network" }

// Watch returns the fact prefixes the network controller monitors: desired
// services (for exposed port info), existing VIPs (to avoid re-allocation),
// and network/dns/ (to delete the service DNS facts of releases before M230).
func (networkController *NetworkController) Watch() []string {
	return []string{
		types.ScanDesiredServices,
		types.ScanNetworkVIPs,
		types.ScanNetworkDNS,
	}
}

// Reconcile examines desired service port configurations and existing VIP
// facts, then emits changes to create missing VIPs for services that declare
// an exposed port, remove VIPs of deleted services, and delete pre-M230
// service DNS facts (D10: DNS resolves the VIP key directly). VIPs are
// allocated when the service is defined, not when endpoints appear, so DNS
// resolves before backends are ready.
func (networkController *NetworkController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	servicePorts := extractServiceExposedPorts(facts)
	definedServiceNames := collectDefinedServiceNamesFromFacts(facts)
	existingVIPs, _ := collectExistingVIPAllocations(facts)
	nextVIPFourthOctet := determineNextVIPFourthOctet(existingVIPs)

	var changes []Change

	sortedServiceNames := make([]string, 0, len(servicePorts))
	for serviceName := range servicePorts {
		sortedServiceNames = append(sortedServiceNames, serviceName)
	}
	sort.Strings(sortedServiceNames)

	for _, serviceName := range sortedServiceNames {
		exposedPort := servicePorts[serviceName][0]

		if _, hasVIP := existingVIPs[serviceName]; !hasVIP {
			vipAddress := fmt.Sprintf("%d.%d.%d.%d",
				networkController.vipBaseFirstOctet,
				networkController.vipBaseSecondOctet,
				networkController.vipBaseThirdOctet,
				nextVIPFourthOctet,
			)
			nextVIPFourthOctet++

			logging.Default().Info("allocating VIP for service",
				"service", serviceName, "vip", vipAddress,
				"port", strconv.Itoa(exposedPort))
			changes = append(changes, groupedChanges("vip-create/"+serviceName,
				Change{
					Type:  store.OpPut,
					Key:   types.KeyNetworkVIPService(serviceName),
					Value: []byte(vipAddress),
				},
				Change{
					Type:  store.OpPut,
					Key:   types.KeyNetworkVIPServicePort(serviceName),
					Value: []byte(strconv.Itoa(exposedPort)),
				},
			)...)
		}
	}

	changes = append(changes, buildStaleVIPRemovalChanges(existingVIPs, definedServiceNames)...)
	changes = append(changes, buildLegacyServiceDNSDeletions(facts)...)
	return changes, nil
}

// collectExistingVIPAllocations scans VIP facts and returns maps of service
// names to their allocated VIP addresses and their exposed ports.
func collectExistingVIPAllocations(facts []store.Fact) (existingVIPs map[string]string, existingVIPPorts map[string]string) {
	existingVIPs = make(map[string]string)
	existingVIPPorts = make(map[string]string)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanNetworkVIPs) {
		serviceName, isPortKey, isVIPKey := types.SplitServiceVIPKey(fact.Key)
		switch {
		case !isVIPKey:
		case isPortKey:
			existingVIPPorts[serviceName] = string(fact.Value)
		default:
			existingVIPs[serviceName] = string(fact.Value)
		}
	}
	return existingVIPs, existingVIPPorts
}

// controllerOwnedDNSSubPrefixes lists network/dns/ sub-namespaces written by
// other controllers (hostname-dns, stateful-dns). They are not service DNS
// records; deleting them as stale made their owners re-create them forever.
var controllerOwnedDNSSubPrefixes = []string{
	types.ScanNetworkDNSHostnames,
	types.ScanNetworkDNSInstances,
}

// isControllerOwnedDNSKey reports whether a DNS key belongs to another
// controller's sub-namespace rather than to a service.
func isControllerOwnedDNSKey(factKey string) bool {
	for _, subPrefix := range controllerOwnedDNSSubPrefixes {
		if strings.HasPrefix(factKey, subPrefix) {
			return true
		}
	}
	return false
}

// legacyServiceDNSDeletesPerCycle caps the pre-M230 service DNS deletions of
// one cycle, keeping the controller under MaxTransactionChanges; the deletes
// re-trigger the watch, so the rest go in the next cycles.
const legacyServiceDNSDeletesPerCycle = MaxTransactionChanges / 2

// buildLegacyServiceDNSDeletions deletes the network/dns/{service} facts
// releases before M230 wrote (D10), in key order and at most
// legacyServiceDNSDeletesPerCycle per cycle, never touching the hostname and
// stateful-instance sub-namespaces owned by other controllers.
func buildLegacyServiceDNSDeletions(facts []store.Fact) []Change {
	var deletions []Change
	for _, fact := range store.FactsWithPrefix(facts, types.ScanNetworkDNS) {
		if len(deletions) == legacyServiceDNSDeletesPerCycle {
			break
		}
		if !isControllerOwnedDNSKey(fact.Key) {
			deletions = append(deletions, Change{Type: store.OpDelete, Key: fact.Key})
		}
	}
	return deletions
}

// determineNextVIPFourthOctet finds the highest fourth-octet value among
// existing VIPs and returns the next available value for allocation.
func determineNextVIPFourthOctet(existingVIPs map[string]string) int {
	nextVIPFourthOctet := 1
	for _, vipAddress := range existingVIPs {
		vipParts := strings.Split(vipAddress, ".")
		if len(vipParts) == 4 {
			fourthOctet, _ := strconv.Atoi(vipParts[3])
			if fourthOctet >= nextVIPFourthOctet {
				nextVIPFourthOctet = fourthOctet + 1
			}
		}
	}
	return nextVIPFourthOctet
}

// collectDefinedServiceNamesFromFacts extracts the set of service names
// that still have a desired/service/ definition. Used to distinguish
// "service temporarily has zero endpoints" from "service was deleted".
// Names come from types.SplitServiceFactKey, so a nested service is defined
// by its own keys and never by its parent's (M230).
func collectDefinedServiceNamesFromFacts(facts []store.Fact) map[string]bool {
	definedServiceNames := make(map[string]bool)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		if serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey {
			definedServiceNames[serviceName] = true
		}
	}
	return definedServiceNames
}

// buildStaleVIPRemovalChanges generates Delete changes for the VIPs of
// services whose definition has been deleted. VIPs are NOT removed for
// services that temporarily have zero endpoints (e.g. during node failure
// recovery) — only when the service itself is gone.
func buildStaleVIPRemovalChanges(existingVIPs map[string]string, definedServiceNames map[string]bool) []Change {
	var changes []Change

	sortedVIPNames := make([]string, 0, len(existingVIPs))
	for serviceName := range existingVIPs {
		sortedVIPNames = append(sortedVIPNames, serviceName)
	}
	sort.Strings(sortedVIPNames)

	for _, serviceName := range sortedVIPNames {
		if !definedServiceNames[serviceName] {
			logging.Default().Info("removing VIP for deleted service",
				"service", serviceName, "vip", existingVIPs[serviceName])
			changes = append(changes, groupedChanges("vip-remove/"+serviceName,
				Change{Type: store.OpDelete, Key: types.KeyNetworkVIPService(serviceName)},
				Change{Type: store.OpDelete, Key: types.KeyNetworkVIPServicePort(serviceName)},
			)...)
		}
	}
	return changes
}
