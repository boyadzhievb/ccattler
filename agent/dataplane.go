// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// DataPlaneReconciler encapsulates data plane reconciliation logic, reading
// VIP and endpoint facts from the store and programming DNAT rules via the
// data plane provider. Extracted from Agent to isolate the data plane concern.
type DataPlaneReconciler struct {
	nodeID            string                    // nodeID is the unique identifier for the node this reconciler manages.
	factStore         store.StateStore          // factStore is the fact store used to read VIP, endpoint, and node facts.
	dataPlaneProvider network.DataPlaneProvider // dataPlaneProvider programs VIP DNAT rules on the host.
	advertiseAddress  string                    // advertiseAddress is this node's LAN-routable IP for cross-host data plane.
}

// NewDataPlaneReconciler creates a DataPlaneReconciler wired to the given
// fact store and data plane provider for the specified node.
func NewDataPlaneReconciler(nodeID string, factStore store.StateStore, dataPlaneProvider network.DataPlaneProvider, advertiseAddress string) *DataPlaneReconciler {
	return &DataPlaneReconciler{
		nodeID:            nodeID,
		factStore:         factStore,
		dataPlaneProvider: dataPlaneProvider,
		advertiseAddress:  advertiseAddress,
	}
}

// Reconcile reads VIP and endpoint facts from the store, resolves
// each endpoint to a routable backend address, and calls the data plane
// provider to program nftables DNAT rules. Also reads route facts and
// programs route-specific forwarding (sticky sessions). For local
// instances, the backend is the container IP:port (reachable via bridge).
// For remote instances with VXLAN overlay, the backend is the container's
// overlay IP:port (routable cross-node via VXLAN tunnel). Falls back to
// node advertise address + host port when overlay IPs are unavailable.
// The error joins everything that could not be read or programmed (M372).
func (dataPlaneReconciler *DataPlaneReconciler) Reconcile(ctx context.Context) error {
	if dataPlaneReconciler.dataPlaneProvider == nil {
		return nil
	}

	staleNodeSet := dataPlaneReconciler.identifyStaleNodes(ctx)
	reading := &instanceNodeReading{asked: make(map[string]bool), nodes: make(map[string]string)}
	serviceVIPConfigs, err := dataPlaneReconciler.buildServiceVIPConfigs(ctx, staleNodeSet, reading)
	if err != nil {
		logging.Default().Error("dataplane: failed to build VIP configs", "agent", dataPlaneReconciler.nodeID, "error", err.Error())
		return errors.Join(reading.failure(), err)
	}

	vipError := dataPlaneReconciler.dataPlaneProvider.ReconcileVIPDataPlane(ctx, serviceVIPConfigs)
	if vipError != nil {
		logging.Default().Error("dataplane: reconcile error", "agent", dataPlaneReconciler.nodeID, "error", vipError.Error())
	}

	routeError := dataPlaneReconciler.reconcileRoutes(ctx, serviceVIPConfigs, staleNodeSet, reading)
	return errors.Join(vipError, routeError, reading.failure())
}

// reconcileRoutes programs the routes of the gates and then the policies.
func (dataPlaneReconciler *DataPlaneReconciler) reconcileRoutes(ctx context.Context, serviceVIPConfigs []network.ServiceVIPConfig,
	staleNodeSet map[string]bool, reading *instanceNodeReading) error {
	routeConfigs, err := dataPlaneReconciler.buildRouteDataPlaneConfigs(ctx, serviceVIPConfigs, staleNodeSet, reading)
	if err != nil {
		logging.Default().Error("dataplane: failed to build route configs", "agent", dataPlaneReconciler.nodeID, "error", err.Error())
		return err
	}

	// Always reconcile, also with no routes: providers clear deleted routes
	// (nftables dispatch overrides, iptables chains, cookie proxy listeners)
	// only when they are given the current, possibly empty, list.
	routeError := dataPlaneReconciler.dataPlaneProvider.ReconcileRouteDataPlane(ctx, routeConfigs)
	if routeError != nil {
		logging.Default().Error("dataplane: route reconcile error", "agent", dataPlaneReconciler.nodeID, "error", routeError.Error())
	}

	policyReconciler, supportsPolicy := dataPlaneReconciler.dataPlaneProvider.(network.DataPlanePolicyReconciler)
	if !supportsPolicy {
		return routeError
	}
	policyError := policyReconciler.ReconcilePolicies(ctx)
	if policyError != nil {
		logging.Default().Error("dataplane: policy reconcile error", "agent", dataPlaneReconciler.nodeID, "error", policyError.Error())
	}
	return errors.Join(routeError, policyError)
}

// instanceNodeReading is one cycle's reading of the observed nodes of instances.
type instanceNodeReading struct {
	asked map[string]bool   // asked holds the instances already read, also without a result
	nodes map[string]string // nodes holds the node of each instance that has a readable node fact
	// readErrors are the reads that failed: the cycle programs what it could, and reports them (M372).
	readErrors []error
}

// failure joins the failed reads, nil without one.
func (reading *instanceNodeReading) failure() error {
	return errors.Join(reading.readErrors...)
}

// readInstanceNodes reads, all at once, the nodes of the instances the cycle has not asked for yet. After a
// failed read its instances stay unknown for the cycle, which keeps their backends.
func (dataPlaneReconciler *DataPlaneReconciler) readInstanceNodes(ctx context.Context, reading *instanceNodeReading, instanceIDs []string) {
	var missingIDs []string
	for _, instanceID := range instanceIDs {
		if !reading.asked[instanceID] {
			reading.asked[instanceID] = true
			missingIDs = append(missingIDs, instanceID)
		}
	}
	instanceNodes, readError := network.ObservedInstanceNodes(ctx, dataPlaneReconciler.factStore, missingIDs)
	if readError != nil {
		logging.Default().Warn("dataplane: keeping backends with unread nodes", "agent", dataPlaneReconciler.nodeID,
			"error", readError.Error())
		reading.readErrors = append(reading.readErrors, readError)
	}
	maps.Copy(reading.nodes, instanceNodes)
}

// buildServiceVIPConfigs scans VIP facts and endpoint facts to construct
// the complete set of service VIP configurations for the data plane.
// Backends on nodes with stale heartbeats are excluded.
func (dataPlaneReconciler *DataPlaneReconciler) buildServiceVIPConfigs(ctx context.Context, staleNodeSet map[string]bool,
	reading *instanceNodeReading) ([]network.ServiceVIPConfig, error) {
	vipFacts, err := dataPlaneReconciler.factStore.Scan(ctx, types.ScanNetworkVIPs)
	if err != nil {
		return nil, fmt.Errorf("scanning VIP facts: %w", err)
	}

	serviceVIPMap := make(map[string]*network.ServiceVIPConfig)
	for _, vipFact := range vipFacts {
		serviceName, isPortKey, isVIPKey := types.SplitServiceVIPKey(vipFact.Key)
		if !isVIPKey {
			continue
		}
		if isPortKey {
			if existingConfig, exists := serviceVIPMap[serviceName]; exists {
				parsedPort, _ := strconv.Atoi(string(vipFact.Value))
				existingConfig.Port = parsedPort
			}
			continue
		}

		parsedPort := 0
		portFact, portErr := dataPlaneReconciler.factStore.Get(ctx, types.KeyNetworkVIPServicePort(serviceName))
		if portErr != nil && !errors.Is(portErr, store.ErrKeyNotFound) {
			reading.readErrors = append(reading.readErrors, fmt.Errorf("reading the port of %s: %w", serviceName, portErr))
		}
		if portErr == nil {
			portValue, parseError := strconv.Atoi(string(portFact.Value))
			if parseError != nil {
				logging.Default().Warn("corrupt VIP port fact", "service", serviceName, "value", string(portFact.Value))
				continue
			}
			parsedPort = portValue
		}

		serviceVIPMap[serviceName] = &network.ServiceVIPConfig{
			ServiceName: serviceName,
			VirtualIP:   string(vipFact.Value),
			Port:        parsedPort,
		}
	}

	sortedServiceNames := make([]string, 0, len(serviceVIPMap))
	for serviceName := range serviceVIPMap {
		sortedServiceNames = append(sortedServiceNames, serviceName)
	}
	sort.Strings(sortedServiceNames)

	var serviceVIPConfigs []network.ServiceVIPConfig
	for _, serviceName := range sortedServiceNames {
		vipConfig := serviceVIPMap[serviceName]

		backends, resolveError := dataPlaneReconciler.resolveServiceBackends(ctx, serviceName, vipConfig.Port, staleNodeSet, reading)
		if resolveError != nil {
			logging.Default().Error("dataplane: failed to resolve backends", "agent", dataPlaneReconciler.nodeID, "service", serviceName, "error", resolveError.Error())
			reading.readErrors = append(reading.readErrors, resolveError)
		}
		vipConfig.Backends = backends
		serviceVIPConfigs = append(serviceVIPConfigs, *vipConfig)
	}

	return serviceVIPConfigs, nil
}

// identifyStaleNodes returns the nodes without a recent heartbeat, as network.StaleNodes tells them, and
// logs each. With unreadable heartbeats no node counts as stale.
func (dataPlaneReconciler *DataPlaneReconciler) identifyStaleNodes(ctx context.Context) map[string]bool {
	staleNodes, readError := network.StaleNodes(ctx, dataPlaneReconciler.factStore, dataPlaneReconciler.nodeID, time.Now())
	if readError != nil {
		return nil
	}
	staleNodeSet := make(map[string]bool, len(staleNodes))
	for _, nodeID := range slices.Sorted(maps.Keys(staleNodes)) {
		logging.Default().Info("dataplane: excluding stale node from backends",
			"agent", dataPlaneReconciler.nodeID, "stale_node", nodeID,
			"since_heartbeat", staleNodes[nodeID].Round(time.Second).String())
		staleNodeSet[nodeID] = true
	}
	return staleNodeSet
}

// buildRouteDataPlaneConfigs reads desired route facts and derived backend
// facts to construct route configurations for the data plane. It resolves
// each route's target service to its VIP (from the already-built VIP configs)
// and parses sticky session settings.
func (dataPlaneReconciler *DataPlaneReconciler) buildRouteDataPlaneConfigs(ctx context.Context, serviceVIPConfigs []network.ServiceVIPConfig,
	staleNodeSet map[string]bool, reading *instanceNodeReading) ([]network.RouteDataPlaneConfig, error) {
	desiredRouteFacts, err := dataPlaneReconciler.factStore.Scan(ctx, types.ScanDesiredRoutes)
	if err != nil {
		return nil, fmt.Errorf("scanning desired routes: %w", err)
	}
	if len(desiredRouteFacts) == 0 {
		return nil, nil
	}

	serviceVIPLookup := make(map[string]network.ServiceVIPConfig, len(serviceVIPConfigs))
	for _, vipConfig := range serviceVIPConfigs {
		serviceVIPLookup[vipConfig.ServiceName] = vipConfig
	}

	derivedRouteFacts, err := dataPlaneReconciler.factStore.Scan(ctx, types.ScanDerivedRoutes)
	if err != nil {
		return nil, fmt.Errorf("scanning derived routes: %w", err)
	}

	parsedRoutes := parseRouteFactsForDataPlane(desiredRouteFacts, derivedRouteFacts)

	var routeConfigs []network.RouteDataPlaneConfig
	for _, parsedRoute := range parsedRoutes {
		vipConfig, hasVIP := serviceVIPLookup[parsedRoute.serviceName]
		if !hasVIP || vipConfig.VirtualIP == "" {
			continue
		}
		parsedRoute.backendAddresses = dataPlaneReconciler.withoutStaleBackends(ctx, parsedRoute, staleNodeSet, reading)
		routeConfig := buildRouteConfigFromEntry(parsedRoute, vipConfig)
		routeConfigs = append(routeConfigs, routeConfig)
	}

	return routeConfigs, nil
}

// withoutStaleBackends drops the route's addresses that only instances on stale nodes have, as the VIP path
// drops those instances (M356). An address with no known instance or node, or also a live one's, stays.
func (dataPlaneReconciler *DataPlaneReconciler) withoutStaleBackends(ctx context.Context, route dataPlaneRouteEntry,
	staleNodeSet map[string]bool, reading *instanceNodeReading) []string {
	if len(staleNodeSet) == 0 {
		return route.backendAddresses
	}
	endpoints, scanError := dataPlaneReconciler.scanServiceEndpoints(ctx, route.serviceName)
	if scanError != nil {
		logging.Default().Error("dataplane: failed to read route endpoints", "agent", dataPlaneReconciler.nodeID,
			"service", route.serviceName, "error", scanError.Error())
		reading.readErrors = append(reading.readErrors, scanError)
		return route.backendAddresses
	}
	dataPlaneReconciler.readInstanceNodes(ctx, reading, endpointInstanceIDs(endpoints))
	staleAddresses, liveAddresses := make(map[string]bool), make(map[string]bool)
	for _, endpoint := range endpoints {
		if nodeID, known := reading.nodes[endpoint.instanceID]; known && staleNodeSet[nodeID] {
			staleAddresses[endpoint.address] = true
		} else {
			liveAddresses[endpoint.address] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(route.backendAddresses), func(address string) bool {
		return staleAddresses[address] && !liveAddresses[address]
	})
}

// buildRouteConfigFromEntry converts a parsed route entry and its service's VIP
// config into a RouteDataPlaneConfig with resolved backends and cookie settings.
func buildRouteConfigFromEntry(parsedRoute dataPlaneRouteEntry, vipConfig network.ServiceVIPConfig) network.RouteDataPlaneConfig {
	routePort := parsedRoute.servicePort
	if routePort == 0 {
		routePort = vipConfig.Port
	}

	routeConfig := network.RouteDataPlaneConfig{
		RouteName:    parsedRoute.routeName,
		ServiceName:  parsedRoute.serviceName,
		VirtualIP:    vipConfig.VirtualIP,
		Port:         routePort,
		StickyMethod: parsedRoute.stickyMethod,
		Backends:     parseBackendAddressList(parsedRoute.backendAddresses),
	}

	if parsedRoute.stickyMethod == "cookie" {
		routeConfig.CookieConfig = &network.RouteCookieConfig{
			Name:     parsedRoute.cookieName,
			Secure:   parsedRoute.cookieSecure,
			HTTPOnly: parsedRoute.cookieHTTPOnly,
			SameSite: parsedRoute.cookieSameSite,
		}
	}

	return routeConfig
}

// parseBackendAddressList converts a list of "host:port" strings into
// DataPlaneBackend structs, skipping malformed entries.
func parseBackendAddressList(addresses []string) []network.DataPlaneBackend {
	var backends []network.DataPlaneBackend
	for _, backendAddress := range addresses {
		colonIndex := strings.LastIndex(backendAddress, ":")
		if colonIndex < 0 {
			continue
		}
		backendIP := backendAddress[:colonIndex]
		backendPort, _ := strconv.Atoi(backendAddress[colonIndex+1:])
		if backendPort <= 0 {
			continue
		}
		backends = append(backends, network.DataPlaneBackend{
			Address: backendIP,
			Port:    backendPort,
		})
	}
	return backends
}

// dataPlaneRouteEntry holds the parsed fields from desired + derived route facts.
type dataPlaneRouteEntry struct {
	routeName        string
	serviceName      string
	servicePort      int
	stickyMethod     string
	cookieName       string
	cookieSecure     bool
	cookieHTTPOnly   bool
	cookieSameSite   string
	backendAddresses []string
}

// parseRouteFactsForDataPlane extracts route definitions from desired and
// derived route facts into structured entries for data plane programming.
func parseRouteFactsForDataPlane(desiredFacts []store.Fact, derivedFacts []store.Fact) []dataPlaneRouteEntry {
	routeEntries := make(map[string]*dataPlaneRouteEntry)

	for _, fact := range desiredFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDesiredRoutes)
		pathParts := strings.SplitN(relativePath, "/", 2)
		routeName := pathParts[0]

		if routeEntries[routeName] == nil {
			routeEntries[routeName] = &dataPlaneRouteEntry{routeName: routeName}
		}
		entry := routeEntries[routeName]

		if len(pathParts) == 1 {
			continue
		}

		fieldPath := pathParts[1]
		fieldValue := string(fact.Value)
		switch fieldPath {
		case "service":
			entry.serviceName = fieldValue
		case "port":
			entry.servicePort, _ = strconv.Atoi(fieldValue)
		case "sticky":
			entry.stickyMethod = fieldValue
		case "cookie/name":
			entry.cookieName = fieldValue
		case "cookie/secure":
			entry.cookieSecure = fieldValue == "true"
		case "cookie/httponly":
			entry.cookieHTTPOnly = fieldValue == "true"
		case "cookie/samesite":
			entry.cookieSameSite = fieldValue
		}
	}

	for _, fact := range derivedFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDerivedRoutes)
		pathParts := strings.SplitN(relativePath, "/", 2)
		routeName := pathParts[0]

		if routeEntries[routeName] == nil {
			continue
		}

		if len(pathParts) == 2 && pathParts[1] == "backends" {
			backendsValue := string(fact.Value)
			if backendsValue != "" {
				routeEntries[routeName].backendAddresses = strings.Split(backendsValue, ",")
			}
		}
	}

	var sortedEntries []dataPlaneRouteEntry
	sortedRouteNames := make([]string, 0, len(routeEntries))
	for routeName := range routeEntries {
		sortedRouteNames = append(sortedRouteNames, routeName)
	}
	sort.Strings(sortedRouteNames)

	for _, routeName := range sortedRouteNames {
		entry := routeEntries[routeName]
		if entry.serviceName != "" {
			sortedEntries = append(sortedEntries, *entry)
		}
	}

	return sortedEntries
}

// serviceEndpoint is one endpoint fact of a service.
type serviceEndpoint struct {
	instanceID    string // instanceID is the instance serving the endpoint
	containerPort int    // containerPort is the port in the key, 0 when it is not a number
	address       string // address is the fact's host:port
}

// scanServiceEndpoints returns the service's endpoints in key order.
func (dataPlaneReconciler *DataPlaneReconciler) scanServiceEndpoints(ctx context.Context, serviceName string) ([]serviceEndpoint, error) {
	endpointFacts, scanError := dataPlaneReconciler.factStore.Scan(ctx, fmt.Sprintf("%s%s/", types.ScanEndpoints, serviceName))
	if scanError != nil {
		return nil, fmt.Errorf("scanning endpoints for %s: %w", serviceName, scanError)
	}
	endpoints := make([]serviceEndpoint, 0, len(endpointFacts))
	for _, endpointFact := range endpointFacts {
		// The prefix scan also returns nested services' endpoints
		// (payments/checkout under payments); split from the end (M230).
		endpointServiceName, instanceID, portText, isEndpointKey := types.SplitServiceEndpointKey(endpointFact.Key)
		if !isEndpointKey || endpointServiceName != serviceName {
			continue
		}
		containerPort, _ := strconv.Atoi(portText)
		endpoints = append(endpoints, serviceEndpoint{instanceID: instanceID, containerPort: containerPort, address: string(endpointFact.Value)})
	}
	return endpoints, nil
}

// endpointInstanceIDs returns the instance of each endpoint, in order.
func endpointInstanceIDs(endpoints []serviceEndpoint) []string {
	instanceIDs := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		instanceIDs = append(instanceIDs, endpoint.instanceID)
	}
	return instanceIDs
}

// resolveServiceBackends resolves a service's endpoints for the VIP's container
// port (multi-port services have one endpoint per instance per port) to routable
// backends: local via container IP, remote via overlay IP or node host port.
// Backends on stale-heartbeat nodes are excluded so traffic shifts quickly.
func (dataPlaneReconciler *DataPlaneReconciler) resolveServiceBackends(ctx context.Context, serviceName string, vipPort int,
	staleNodeSet map[string]bool, reading *instanceNodeReading) ([]network.DataPlaneBackend, error) {
	endpoints, scanError := dataPlaneReconciler.scanServiceEndpoints(ctx, serviceName)
	if scanError != nil {
		return nil, scanError
	}
	endpoints = slices.DeleteFunc(endpoints, func(endpoint serviceEndpoint) bool {
		otherPort := vipPort > 0 && endpoint.containerPort > 0 && endpoint.containerPort != vipPort
		return otherPort || !strings.Contains(endpoint.address, ":")
	})
	dataPlaneReconciler.readInstanceNodes(ctx, reading, endpointInstanceIDs(endpoints))

	var backends []network.DataPlaneBackend
	for _, endpoint := range endpoints {
		colonIndex := strings.LastIndex(endpoint.address, ":")
		endpointIP := endpoint.address[:colonIndex]
		endpointPort, _ := strconv.Atoi(endpoint.address[colonIndex+1:])

		instanceNodeID, known := reading.nodes[endpoint.instanceID]
		switch {
		case !known:
			backends = append(backends, network.DataPlaneBackend{Address: endpointIP, Port: endpointPort})
		case staleNodeSet[instanceNodeID]:
		case instanceNodeID == dataPlaneReconciler.nodeID:
			backends = append(backends,
				dataPlaneReconciler.resolveLocalBackend(ctx, endpoint.instanceID, endpoint.containerPort, endpointIP, endpointPort))
		default:
			remoteBackend := dataPlaneReconciler.resolveRemoteBackend(ctx, endpoint.instanceID, instanceNodeID, endpoint.containerPort)
			if remoteBackend.Port > 0 {
				backends = append(backends, remoteBackend)
			}
		}
	}

	return backends, nil
}

// resolveHostPort looks up the host port for an instance, trying the
// per-container-port key first, then falling back to the legacy single-port key.
func resolveHostPort(ctx context.Context, factStore store.StateStore, instanceID string, containerPort int) int {
	if containerPort > 0 {
		portFact, err := factStore.Get(ctx, types.KeyObservedInstanceHostPortForPort(instanceID, containerPort))
		if err == nil {
			hostPort, parseErr := strconv.Atoi(string(portFact.Value))
			if parseErr == nil && hostPort > 0 {
				return hostPort
			}
		}
	}
	portFact, err := factStore.Get(ctx, types.KeyObservedInstanceHostPort(instanceID))
	if err == nil {
		hostPort, parseErr := strconv.Atoi(string(portFact.Value))
		if parseErr == nil && hostPort > 0 {
			logging.Default().Warn("resolved host port via legacy single-port key, per-port key missing",
				"instance", instanceID, "containerPort", strconv.Itoa(containerPort))
			return hostPort
		}
	}
	return 0
}

// resolveLocalBackend returns a backend for an instance on this node. It
// reads the container's bridge IP from the observed instance IP fact so that
// DNAT targets the container directly via the bridge, avoiding hairpin NAT.
// Falls back to the endpoint address if the container IP is not available.
func (dataPlaneReconciler *DataPlaneReconciler) resolveLocalBackend(ctx context.Context, instanceID string, containerPort int, fallbackIP string, fallbackPort int) network.DataPlaneBackend {
	containerIPFact, err := dataPlaneReconciler.factStore.Get(ctx, types.KeyObservedInstanceIP(instanceID))
	if err == nil && len(containerIPFact.Value) > 0 {
		backendPort := containerPort
		if backendPort <= 0 {
			backendPort = fallbackPort
		}
		return network.DataPlaneBackend{
			Address: string(containerIPFact.Value),
			Port:    backendPort,
		}
	}
	return network.DataPlaneBackend{
		Address: fallbackIP,
		Port:    fallbackPort,
	}
}

// resolveRemoteBackend determines the routable address for an instance running
// on a different node. When VXLAN overlay is active, the instance's container
// IP is directly routable cross-node via the tunnel — use that with the
// container port. Falls back to node advertise address + host port for
// non-overlay deployments where container IPs are not routable.
func (dataPlaneReconciler *DataPlaneReconciler) resolveRemoteBackend(ctx context.Context, instanceID string, remoteNodeID string, containerPort int) network.DataPlaneBackend {
	containerIPFact, overlayError := dataPlaneReconciler.factStore.Get(ctx, types.KeyObservedInstanceIP(instanceID))
	if overlayError == nil && len(containerIPFact.Value) > 0 && containerPort > 0 {
		return network.DataPlaneBackend{
			Address: string(containerIPFact.Value),
			Port:    containerPort,
		}
	}

	nodeAddressFact, err := dataPlaneReconciler.factStore.Get(ctx, types.KeyObservedNodeAddress(remoteNodeID))
	if err != nil {
		logging.Default().Debug("remote backend: no advertise address for node", "node", remoteNodeID, "instance", instanceID)
		return network.DataPlaneBackend{}
	}
	nodeAddress := string(nodeAddressFact.Value)

	hostPort := resolveHostPort(ctx, dataPlaneReconciler.factStore, instanceID, containerPort)
	if hostPort <= 0 {
		logging.Default().Debug("remote backend: no host port for instance", "instance", instanceID, "node", remoteNodeID)
		return network.DataPlaneBackend{}
	}

	return network.DataPlaneBackend{Address: nodeAddress, Port: hostPort}
}

// PublishAdvertiseAddress writes this node's routable address to the
// store so other nodes' data plane providers can resolve cross-host
// backend addresses.
func (dataPlaneReconciler *DataPlaneReconciler) PublishAdvertiseAddress(ctx context.Context) {
	if dataPlaneReconciler.advertiseAddress == "" {
		return
	}
	if _, putError := dataPlaneReconciler.factStore.Put(ctx, types.KeyObservedNodeAddress(dataPlaneReconciler.nodeID), []byte(dataPlaneReconciler.advertiseAddress)); putError != nil {
		logging.Default().Error("failed to publish advertise address", "node", dataPlaneReconciler.nodeID, "error", putError.Error())
	}
}

// hostPortChanges returns the puts of per-container-port host port mappings,
// in container-port order, for a guarded write: each containerPort gets its own
// key so the endpoint controller can resolve the host port of multi-port services.
func hostPortChanges(instanceID string, portMappings map[int]int) []store.Op {
	containerPorts := make([]int, 0, len(portMappings))
	for containerPort, hostPort := range portMappings {
		if hostPort > 0 {
			containerPorts = append(containerPorts, containerPort)
		}
	}
	sort.Ints(containerPorts)
	changes := make([]store.Op, 0, len(containerPorts))
	for _, containerPort := range containerPorts {
		changes = append(changes, store.Op{Type: store.OpPut, Key: types.KeyObservedInstanceHostPortForPort(instanceID, containerPort),
			Value: []byte(strconv.Itoa(portMappings[containerPort]))})
	}
	return changes
}
