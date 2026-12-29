// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/netip"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/backoff"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// vxlanInterfaceName is the name of the VXLAN tunnel interface created on each node.
const vxlanInterfaceName = "cca-vxlan0"

// vxlanVNI is the VXLAN Network Identifier shared by all nodes in the cluster.
const vxlanVNI = 42

// vxlanDestinationPort is the UDP port used for VXLAN encapsulated traffic.
const vxlanDestinationPort = 4789

// vxlanBridgeMTU is the MTU for the VXLAN interface, reduced from the standard
// 1500 to accommodate VXLAN encapsulation overhead (50 bytes for outer headers).
const vxlanBridgeMTU = 1450

// maxSubnetAllocationAttempts limits the number of CAS retries when allocating
// a new subnet to avoid infinite loops under high contention.
const maxSubnetAllocationAttempts = 10

// subnetRetryMaxDelay is the longest pause between two attempts to learn this node's subnet.
const subnetRetryMaxDelay = 30 * time.Second

// subnetAllocationRangeStart is the first third-octet value available for
// per-node subnet allocation within the cluster CIDR.
const subnetAllocationRangeStart = 1

// subnetAllocationRangeEnd is the last third-octet value (exclusive) for
// per-node subnet allocation. Values 1..254 give 254 possible /24 subnets.
const subnetAllocationRangeEnd = 255

// VXLANReconciler manages a VXLAN tunnel mesh between nodes. It creates a
// VXLAN interface on the host, programs routes and FDB entries for remote
// node subnets, and publishes this node's subnet to the fact store.
type VXLANReconciler struct {
	nodeID           string           // nodeID is the unique identifier for the node this reconciler manages.
	factStore        store.StateStore // factStore is the fact store for reading peer node info and writing subnet facts.
	advertiseAddress string           // advertiseAddress is this node's LAN-routable IP used as the VXLAN tunnel endpoint.
	clusterCIDR      string           // clusterCIDR is the cluster-wide CIDR from which per-node /24 subnets are carved.
	initialized      bool             // initialized tracks whether the VXLAN interface has been created on this host.

	nodeSubnet            string                          // nodeSubnet is the subnet first learnt, at the start; it is not followed.
	containerNetwork      runtime.ContainerNetworkCreator // containerNetwork is set when the runtime needs it created first.
	containerNetworkReady bool                            // containerNetworkReady is set by the first successful creation.
}

// NewVXLANReconciler creates a VXLANReconciler for the given node, wired to the
// provided fact store. The advertiseAddress is used as the local VXLAN tunnel
// endpoint. The clusterCIDR defines the IP range for subnet allocation.
func NewVXLANReconciler(nodeID string, factStore store.StateStore, advertiseAddress string, clusterCIDR string) *VXLANReconciler {
	return &VXLANReconciler{
		nodeID:           nodeID,
		factStore:        factStore,
		advertiseAddress: advertiseAddress,
		clusterCIDR:      clusterCIDR,
	}
}

// Reconcile performs a single VXLAN reconciliation pass. It ensures the VXLAN
// interface exists with its address, discovers peer nodes from the fact store, programs routes and FDB
// entries for each remote node's subnet, and removes stale routes.
// The error joins what failed on this machine; rp_filter and leftovers do not count (M372).
func (vxlanReconciler *VXLANReconciler) Reconcile(ctx context.Context) error {
	if vxlanReconciler.advertiseAddress == "" {
		return nil
	}

	if !vxlanReconciler.initialized {
		if initError := vxlanReconciler.ensureVXLANInterfaceExists(ctx); initError != nil {
			logging.Default().Error("vxlan: failed to create interface",
				"node", vxlanReconciler.nodeID, "error", initError.Error())
			return fmt.Errorf("creating the VXLAN interface: %w", initError)
		}
		vxlanReconciler.initialized = true
	}

	// Re-apply rp_filter=0 on every pass because systemd-sysctl's wildcard
	// rule (net.ipv4.conf.*.rp_filter=2 in 50-default.conf) can override
	// the value we set during interface creation.
	if rpFilterError := disableReversePathFilter(ctx, vxlanInterfaceName); rpFilterError != nil {
		logging.Default().Warn("vxlan: failed to disable rp_filter",
			"node", vxlanReconciler.nodeID, "error", rpFilterError.Error())
	}

	if !interfaceAlreadyExists(ctx, vxlanInterfaceName) {
		if ctx.Err() != nil {
			return ctx.Err() // the command was cut off: nothing is known about the interface (M372)
		}
		logging.Default().Warn("vxlan: interface missing, recreating on the next pass",
			"node", vxlanReconciler.nodeID, "interface", vxlanInterfaceName)
		vxlanReconciler.initialized = false
		return fmt.Errorf("the VXLAN interface %s is missing", vxlanInterfaceName)
	}

	macError := vxlanReconciler.ensureCorrectMACAddress(ctx)
	repairError := vxlanReconciler.ensureInterfaceUpWithMTU(ctx)
	if repairError != nil {
		logging.Default().Error("vxlan: failed to repair interface",
			"node", vxlanReconciler.nodeID, "error", repairError.Error())
	}

	// Before the routes, which go with the last address; they are programmed also when this failed.
	addressError := vxlanReconciler.ensureTunnelSetUp(ctx)
	if addressError != nil {
		logging.Default().Error("vxlan: failed to set up the tunnel address",
			"node", vxlanReconciler.nodeID, "error", addressError.Error())
	}

	peerNodes, discoverError := vxlanReconciler.discoverPeerNodes(ctx)
	if discoverError != nil {
		logging.Default().Error("vxlan: failed to discover peer nodes",
			"node", vxlanReconciler.nodeID, "error", discoverError.Error())
		return errors.Join(macError, repairError, addressError, discoverError)
	}

	peerError := vxlanReconciler.programPeerRoutes(ctx, peerNodes)
	vxlanReconciler.removeStaleRoutes(ctx, peerNodes)
	return errors.Join(macError, repairError, addressError, peerError)
}

// Cleanup removes the VXLAN interface from the host. Called during agent shutdown. An interface that a
// cut-off pass left behind without recording it is removed too (M372).
func (vxlanReconciler *VXLANReconciler) Cleanup(ctx context.Context) {
	if !vxlanReconciler.initialized && !interfaceAlreadyExists(ctx, vxlanInterfaceName) {
		return
	}
	if deleteError := executeIPLinkDelete(ctx, vxlanInterfaceName); deleteError != nil {
		logging.Default().Error("vxlan: failed to delete interface on cleanup",
			"node", vxlanReconciler.nodeID, "error", deleteError.Error())
	}
	vxlanReconciler.initialized = false
}

// EnsureSubnetPublished returns this node's subnet, allocating and publishing one only when the store says that
// there is none; the first one is kept for the tunnel address (M375 D3). An error means the range is unknown:
// nothing may be decided from it (M360 D12).
func (vxlanReconciler *VXLANReconciler) EnsureSubnetPublished(ctx context.Context) (string, error) {
	subnet, readError := vxlanReconciler.allocateNextFreeSubnet(ctx)
	if readError != nil {
		return "", readError
	}
	if vxlanReconciler.nodeSubnet == "" {
		vxlanReconciler.nodeSubnet = subnet
	}
	logging.Default().Info("vxlan: subnet published",
		"node", vxlanReconciler.nodeID, "subnet", subnet)
	return subnet, nil
}

// AwaitSubnet tries until this node's subnet is known, with growing pauses; only the context ends the wait.
func (vxlanReconciler *VXLANReconciler) AwaitSubnet(ctx context.Context, firstPause time.Duration) (string, error) {
	for attempt := 1; ; attempt++ {
		subnet, readError := vxlanReconciler.EnsureSubnetPublished(ctx)
		if readError == nil {
			return subnet, nil
		}
		pause := backoff.Delay(firstPause, subnetRetryMaxDelay, attempt)
		logging.Default().Warn("vxlan: waiting until this node's subnet is known; no container is started or stopped",
			"node", vxlanReconciler.nodeID, "error", readError.Error(), "retry_in", pause.String())
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(pause):
		}
	}
}

// publishedSubnet reads this node's subnet: "" with the revision to replace when there is none. Every other
// failure to read it, and a value that is no subnet, is an error.
func (vxlanReconciler *VXLANReconciler) publishedSubnet(ctx context.Context) (string, int64, error) {
	subnetFact, getError := vxlanReconciler.factStore.Get(ctx, types.KeyNetworkNodeSubnet(vxlanReconciler.nodeID))
	if errors.Is(getError, store.ErrKeyNotFound) {
		return "", 0, nil
	}
	if getError != nil {
		return "", 0, fmt.Errorf("read this node's subnet: %w", getError)
	}
	if len(subnetFact.Value) == 0 {
		return "", subnetFact.Revision, nil
	}
	if _, _, parseError := net.ParseCIDR(string(subnetFact.Value)); parseError != nil {
		return "", 0, fmt.Errorf("this node's subnet cannot be read: %w", parseError)
	}
	return string(subnetFact.Value), subnetFact.Revision, nil
}

// peerNodeInfo holds the address and subnet of a remote node for VXLAN routing.
type peerNodeInfo struct {
	nodeID           string // nodeID is the unique identifier of the peer node.
	advertiseAddress string // advertiseAddress is the peer's LAN-routable IP (VXLAN tunnel endpoint).
	subnetCIDR       string // subnetCIDR is the peer's container subnet in CIDR notation (e.g. "10.100.3.0/24").
}

// ensureVXLANInterfaceExists creates the VXLAN interface if it does not already
// exist, sets it up and configures the MTU. An existing interface is repaired
// instead of trusted as complete.
func (vxlanReconciler *VXLANReconciler) ensureVXLANInterfaceExists(ctx context.Context) error {
	if interfaceAlreadyExists(ctx, vxlanInterfaceName) {
		return vxlanReconciler.ensureInterfaceUpWithMTU(ctx)
	}

	physicalInterface, detectError := detectPhysicalInterfaceForAddress(vxlanReconciler.advertiseAddress)
	if detectError != nil {
		return fmt.Errorf("detecting physical interface for %s: %w", vxlanReconciler.advertiseAddress, detectError)
	}

	if createError := executeVXLANCreate(ctx, physicalInterface, vxlanReconciler.advertiseAddress); createError != nil {
		return fmt.Errorf("creating VXLAN interface: %w", createError)
	}

	derivedMAC := deriveVXLANMACAddress(vxlanReconciler.nodeID)
	if macError := executeIPLinkSetAddress(ctx, vxlanInterfaceName, derivedMAC); macError != nil {
		logging.Default().Warn("vxlan: failed to set VTEP MAC address",
			"node", vxlanReconciler.nodeID, "mac", derivedMAC, "error", macError.Error())
	} else {
		logging.Default().Info("vxlan: VTEP MAC derived from node ID",
			"node", vxlanReconciler.nodeID, "mac", derivedMAC)
	}

	if setUpError := executeIPLinkSetUp(ctx, vxlanInterfaceName); setUpError != nil {
		return fmt.Errorf("setting VXLAN interface up: %w", setUpError)
	}

	if mtuError := executeIPLinkSetMTU(ctx, vxlanInterfaceName, vxlanBridgeMTU); mtuError != nil {
		return fmt.Errorf("setting VXLAN MTU: %w", mtuError)
	}

	if rpFilterError := disableReversePathFilter(ctx, vxlanInterfaceName); rpFilterError != nil {
		logging.Default().Warn("vxlan: failed to disable rp_filter — cross-node traffic from hosts may be dropped",
			"node", vxlanReconciler.nodeID, "error", rpFilterError.Error())
	}

	// The device's one address, the first of the node's subnet, is set by ensureTunnelSetUp (M375). The
	// container bridge (cca0) is the containers' gateway (.1). Cross-node routes use onlink gateways with
	// static neighbors (Flannel model), eliminating runtime ARP resolution.

	logging.Default().Info("vxlan: interface created",
		"node", vxlanReconciler.nodeID, "interface", vxlanInterfaceName,
		"mac", derivedMAC, "vni", fmt.Sprintf("%d", vxlanVNI),
		"mtu", fmt.Sprintf("%d", vxlanBridgeMTU))
	return nil
}

// vxlanInterfaceRepairs reports which settings of an existing VXLAN interface
// differ from the expected state: administratively up and vxlanBridgeMTU.
func vxlanInterfaceRepairs(interfaceFlags net.Flags, interfaceMTU int) (needsUp bool, needsMTU bool) {
	return interfaceFlags&net.FlagUp == 0, interfaceMTU != vxlanBridgeMTU
}

// ensureInterfaceUpWithMTU brings the VXLAN interface up and sets its MTU
// when they differ from the expected state. An agent stopped between
// "ip link add" and "ip link set up" leaves the device down; the next agent
// sees it exists, and without this repair every route fails with "Nexthop
// device is not up" (deploy run 41662762813). No ip command runs when the
// interface is already correct.
func (vxlanReconciler *VXLANReconciler) ensureInterfaceUpWithMTU(ctx context.Context) error {
	vxlanInterface, lookupError := net.InterfaceByName(vxlanInterfaceName)
	if lookupError != nil {
		return fmt.Errorf("looking up %s: %w", vxlanInterfaceName, lookupError)
	}
	needsUp, needsMTU := vxlanInterfaceRepairs(vxlanInterface.Flags, vxlanInterface.MTU)
	if needsMTU {
		if mtuError := executeIPLinkSetMTU(ctx, vxlanInterfaceName, vxlanBridgeMTU); mtuError != nil {
			return fmt.Errorf("setting VXLAN MTU: %w", mtuError)
		}
	}
	if needsUp {
		logging.Default().Warn("vxlan: interface was down, bringing it up",
			"node", vxlanReconciler.nodeID, "interface", vxlanInterfaceName)
		if setUpError := executeIPLinkSetUp(ctx, vxlanInterfaceName); setUpError != nil {
			return fmt.Errorf("setting VXLAN interface up: %w", setUpError)
		}
	}
	return nil
}

// ensureCorrectMACAddress reads the current MAC address of the VXLAN interface
// and corrects it if it does not match the deterministic MAC derived from the
// node ID. Agent restarts can race during cleanup/creation, leaving the device
// with a random kernel-assigned MAC while peers expect the deterministic one.
func (vxlanReconciler *VXLANReconciler) ensureCorrectMACAddress(ctx context.Context) error {
	expectedMAC := deriveVXLANMACAddress(vxlanReconciler.nodeID)
	currentMAC, readError := readInterfaceMACAddress(vxlanInterfaceName)
	if readError != nil {
		return nil // the repair that follows reports a missing interface
	}
	if strings.EqualFold(currentMAC, expectedMAC) {
		return nil
	}
	logging.Default().Warn("vxlan: VTEP MAC mismatch, correcting",
		"node", vxlanReconciler.nodeID, "current", currentMAC, "expected", expectedMAC)
	macError := executeIPLinkSetAddress(ctx, vxlanInterfaceName, expectedMAC)
	if macError != nil {
		logging.Default().Error("vxlan: failed to correct VTEP MAC address",
			"node", vxlanReconciler.nodeID, "expected", expectedMAC, "error", macError.Error())
	}
	return macError
}

// readInterfaceMACAddress returns the hardware address of the named interface.
func readInterfaceMACAddress(interfaceName string) (string, error) {
	networkInterface, lookupError := net.InterfaceByName(interfaceName)
	if lookupError != nil {
		return "", lookupError
	}
	return networkInterface.HardwareAddr.String(), nil
}

// discoverPeerNodes reads observed node addresses and network subnet facts
// from the store to build a list of all peer nodes with their VXLAN tunnel
// endpoints and container subnets. The local node is excluded from the result.
func (vxlanReconciler *VXLANReconciler) discoverPeerNodes(ctx context.Context) ([]peerNodeInfo, error) {
	addressFacts, addressScanError := vxlanReconciler.factStore.Scan(ctx, types.ScanObservedNodes)
	if addressScanError != nil {
		return nil, fmt.Errorf("scanning observed nodes: %w", addressScanError)
	}

	nodeAddressMap := buildNodeAddressMap(addressFacts)

	subnetFacts, subnetScanError := vxlanReconciler.factStore.Scan(ctx, types.ScanNetworkNodeSubnets)
	if subnetScanError != nil {
		return nil, fmt.Errorf("scanning network subnets: %w", subnetScanError)
	}

	nodeSubnetMap := buildNodeSubnetMap(subnetFacts)

	var peerNodes []peerNodeInfo
	for peerNodeID, peerAddress := range nodeAddressMap {
		if peerNodeID == vxlanReconciler.nodeID {
			continue
		}
		peerSubnet, hasSubnet := nodeSubnetMap[peerNodeID]
		if !hasSubnet || peerSubnet == "" {
			continue
		}
		peerNodes = append(peerNodes, peerNodeInfo{
			nodeID:           peerNodeID,
			advertiseAddress: peerAddress,
			subnetCIDR:       peerSubnet,
		})
	}

	sort.Slice(peerNodes, func(indexI, indexJ int) bool {
		return peerNodes[indexI].nodeID < peerNodes[indexJ].nodeID
	})

	return peerNodes, nil
}

// buildNodeAddressMap extracts node IDs and their advertise addresses from
// observed node address facts. The key format is "observed/node/{nodeID}/address".
func buildNodeAddressMap(addressFacts []store.Fact) map[string]string {
	nodeAddressMap := make(map[string]string)
	for _, addressFact := range addressFacts {
		peerNodeID, attribute, _ := strings.Cut(strings.TrimPrefix(addressFact.Key, types.ScanObservedNodes), "/")
		if attribute == "address" { // exactly: a volume conflict key may end in the same word
			nodeAddressMap[peerNodeID] = string(addressFact.Value)
		}
	}
	return nodeAddressMap
}

// buildNodeSubnetMap extracts node IDs and their subnet CIDRs from network
// node subnet facts. The key format is "network/node/{nodeID}/subnet".
func buildNodeSubnetMap(subnetFacts []store.Fact) map[string]string {
	nodeSubnetMap := make(map[string]string)
	for _, subnetFact := range subnetFacts {
		relativePath := strings.TrimPrefix(subnetFact.Key, types.ScanNetworkNodeSubnets)
		if strings.HasSuffix(relativePath, "/subnet") {
			peerNodeID := strings.TrimSuffix(relativePath, "/subnet")
			nodeSubnetMap[peerNodeID] = string(subnetFact.Value)
		}
	}
	return nodeSubnetMap
}

// programPeerRoutes programs each remote node. A peer whose subnet or address is unusable or not IPv4 is
// skipped and is no failure; a command that fails on this machine, or no IPv4 address of its own, is (M372).
func (vxlanReconciler *VXLANReconciler) programPeerRoutes(ctx context.Context, peerNodes []peerNodeInfo) error {
	if len(peerNodes) > 0 && !isIPv4Address(vxlanReconciler.advertiseAddress) {
		return fmt.Errorf("this node's advertise address %q is not IPv4: the tunnels to other nodes need one",
			vxlanReconciler.advertiseAddress)
	}
	var failures []error
	for _, peer := range peerNodes {
		_, parsedSubnet, cidrError := net.ParseCIDR(peer.subnetCIDR)
		if cidrError != nil || !isIPv4Address(parsedSubnet.IP.String()) {
			logging.Default().Error("vxlan: invalid peer subnet CIDR, skipping",
				"peer", peer.nodeID, "subnet", peer.subnetCIDR)
			continue
		}
		if !isIPv4Address(peer.advertiseAddress) {
			logging.Default().Error("vxlan: invalid peer address, skipping",
				"peer", peer.nodeID, "address", peer.advertiseAddress)
			continue
		}
		failures = append(failures, vxlanReconciler.programPeer(ctx, peer, parsedSubnet.IP.String()))
	}
	return errors.Join(failures...)
}

// isIPv4Address reports whether the text is an IPv4 address; an IPv4-mapped IPv6 address is not one.
func isIPv4Address(text string) bool {
	address, parseError := netip.ParseAddr(text)
	return parseError == nil && address.Is4()
}

// programPeer programs one remote node using the Flannel model: an onlink route via the subnet's base address
// as gateway, a permanent neighbor mapping it to the peer's deterministic VXLAN MAC, and FDB entries for both
// BUM flooding and unicast encapsulation. This eliminates reliance on proxy ARP.
func (vxlanReconciler *VXLANReconciler) programPeer(ctx context.Context, peer peerNodeInfo, gatewayAddress string) error {
	peerVXLANMAC := deriveVXLANMACAddress(peer.nodeID)

	neighError := executeIPNeighReplace(ctx, gatewayAddress, peerVXLANMAC)
	if neighError != nil {
		logging.Default().Error("vxlan: failed to program neighbor",
			"node", vxlanReconciler.nodeID, "peer", peer.nodeID,
			"gateway", gatewayAddress, "mac", peerVXLANMAC,
			"error", neighError.Error())
	}
	routeError := executeIPRouteReplaceOnlink(ctx, peer.subnetCIDR, gatewayAddress)
	if routeError != nil {
		logging.Default().Error("vxlan: failed to program route",
			"node", vxlanReconciler.nodeID, "peer", peer.nodeID,
			"subnet", peer.subnetCIDR, "error", routeError.Error())
	}
	floodError := executeBridgeFDBAppend(ctx, peer.advertiseAddress)
	if floodError != nil {
		logging.Default().Error("vxlan: failed to program FDB flood entry",
			"node", vxlanReconciler.nodeID, "peer", peer.nodeID,
			"dst", peer.advertiseAddress, "error", floodError.Error())
	}
	unicastError := executeBridgeFDBReplaceUnicast(ctx, peerVXLANMAC, peer.advertiseAddress)
	if unicastError != nil {
		logging.Default().Error("vxlan: failed to program unicast FDB entry",
			"node", vxlanReconciler.nodeID, "peer", peer.nodeID,
			"mac", peerVXLANMAC, "dst", peer.advertiseAddress,
			"error", unicastError.Error())
	}
	return errors.Join(neighError, routeError, floodError, unicastError)
}

// removeStaleRoutes removes routes and associated neighbor entries for remote
// subnets that no longer correspond to any active peer node. It reads the
// current route table for the VXLAN interface and deletes entries whose
// destination subnet is not in the active peer set.
func (vxlanReconciler *VXLANReconciler) removeStaleRoutes(ctx context.Context, activePeerNodes []peerNodeInfo) {
	activeSubnets := make(map[string]bool, len(activePeerNodes))
	for _, peer := range activePeerNodes {
		activeSubnets[peer.subnetCIDR] = true
	}

	installedSubnets, listError := listVXLANRouteSubnets(ctx)
	if listError != nil {
		logging.Default().Error("vxlan: failed to list installed routes",
			"node", vxlanReconciler.nodeID, "error", listError.Error())
		return
	}

	for _, installedSubnet := range installedSubnets {
		if !activeSubnets[installedSubnet] {
			if deleteError := executeIPRouteDelete(ctx, installedSubnet); deleteError != nil {
				logging.Default().Error("vxlan: failed to remove stale route",
					"node", vxlanReconciler.nodeID, "subnet", installedSubnet,
					"error", deleteError.Error())
			} else {
				logging.Default().Info("vxlan: removed stale route",
					"node", vxlanReconciler.nodeID, "subnet", installedSubnet)
			}
			gatewayAddress := subnetBaseAddress(installedSubnet)
			if gatewayAddress != "" {
				if neighError := executeIPNeighDelete(ctx, gatewayAddress); neighError != nil {
					logging.Default().Warn("vxlan: failed to remove stale neighbor",
						"node", vxlanReconciler.nodeID, "gateway", gatewayAddress,
						"error", neighError.Error())
				}
			}
		}
	}
}

// allocateNextFreeSubnet returns the published subnet of this node, or claims the next free third octet with a
// CAS transaction. A lost race never replaces a range this node has: it is read again.
func (vxlanReconciler *VXLANReconciler) allocateNextFreeSubnet(ctx context.Context) (string, error) {
	for attempt := 0; attempt < maxSubnetAllocationAttempts; attempt++ {
		published, revision, readError := vxlanReconciler.publishedSubnet(ctx)
		if readError != nil || published != "" {
			return published, readError
		}
		clusterBaseFirst, clusterBaseSecond, parseError := parseClusterCIDRBaseOctets(vxlanReconciler.clusterCIDR)
		if parseError != nil {
			return "", parseError
		}
		scanResult, scanError := vxlanReconciler.factStore.ScanWithRevision(ctx, types.ScanNetworkNodeSubnets)
		if scanError != nil {
			return "", fmt.Errorf("scanning existing subnets: %w", scanError)
		}

		occupiedOctets := collectOccupiedThirdOctets(scanResult.Facts)
		nextFreeOctet := findNextFreeThirdOctetForNode(occupiedOctets, vxlanReconciler.nodeID)
		if nextFreeOctet < 0 {
			return "", fmt.Errorf("all /24 subnets in %s are allocated", vxlanReconciler.clusterCIDR)
		}

		subnetCIDR := fmt.Sprintf("%d.%d.%d.0/24", clusterBaseFirst, clusterBaseSecond, nextFreeOctet)
		subnetKey := types.KeyNetworkNodeSubnet(vxlanReconciler.nodeID)

		committed, txnError := vxlanReconciler.factStore.Transaction(ctx,
			[]store.Compare{{Key: subnetKey, Revision: revision}},
			[]store.Op{{Type: store.OpPut, Key: subnetKey, Value: []byte(subnetCIDR)}},
			nil,
		)
		if txnError != nil {
			return "", fmt.Errorf("subnet allocation transaction: %w", txnError)
		}
		if committed {
			return subnetCIDR, nil
		}
	}

	return "", fmt.Errorf("subnet allocation failed after %d attempts", maxSubnetAllocationAttempts)
}

// parseClusterCIDRBaseOctets extracts the first two octets from a /16 CIDR
// string (e.g. "10.100.0.0/16" yields 10 and 100). Returns an error if the
// CIDR is not exactly /16, since subnet carving assumes 254 /24 subnets.
func parseClusterCIDRBaseOctets(clusterCIDR string) (int, int, error) {
	parsedIP, parsedNet, parseError := net.ParseCIDR(clusterCIDR)
	if parseError != nil {
		return 0, 0, fmt.Errorf("parsing cluster CIDR %q: %w", clusterCIDR, parseError)
	}
	ipv4 := parsedIP.To4()
	if ipv4 == nil {
		return 0, 0, fmt.Errorf("cluster CIDR %q is not IPv4", clusterCIDR)
	}
	prefixLength, _ := parsedNet.Mask.Size()
	if prefixLength != 16 {
		return 0, 0, fmt.Errorf("cluster CIDR %q must be a /16 (got /%d)", clusterCIDR, prefixLength)
	}
	return int(ipv4[0]), int(ipv4[1]), nil
}

// collectOccupiedThirdOctets parses existing subnet facts and returns a set
// of third-octet values that are already allocated.
func collectOccupiedThirdOctets(subnetFacts []store.Fact) map[int]bool {
	occupied := make(map[int]bool)
	for _, subnetFact := range subnetFacts {
		subnetCIDR := string(subnetFact.Value)
		parsedIP, _, parseError := net.ParseCIDR(subnetCIDR)
		if parseError != nil {
			continue
		}
		ipv4 := parsedIP.To4()
		if ipv4 == nil {
			continue
		}
		occupied[int(ipv4[2])] = true
	}
	return occupied
}

// findNextFreeThirdOctetForNode returns the first unused third-octet value
// starting from a deterministic offset derived from the node ID. This prevents
// two nodes starting simultaneously from racing for the same octet.
func findNextFreeThirdOctetForNode(occupiedOctets map[int]bool, nodeID string) int {
	allocationRange := subnetAllocationRangeEnd - subnetAllocationRangeStart
	startOctet := hashNodeIDToOctetOffset(nodeID, allocationRange)
	for offset := 0; offset < allocationRange; offset++ {
		candidate := subnetAllocationRangeStart + ((startOctet + offset) % allocationRange)
		if !occupiedOctets[candidate] {
			return candidate
		}
	}
	return -1
}

// hashNodeIDToOctetOffset returns a deterministic offset in [0, rangeSize)
// based on the node ID, so different nodes start searching from different
// octets and are unlikely to collide on the same candidate.
func hashNodeIDToOctetOffset(nodeID string, rangeSize int) int {
	hasher := fnv.New32a()
	hasher.Write([]byte(nodeID))
	hashValue := hasher.Sum32()
	return int(hashValue % uint32(rangeSize)) //nolint:gosec // rangeSize is always 1..254, safe for uint32
}

// interfaceAlreadyExists checks whether a network interface with the given
// name exists on the host by running "ip link show".
func interfaceAlreadyExists(ctx context.Context, interfaceName string) bool {
	checkCommand := exec.CommandContext(ctx, "ip", "link", "show", interfaceName) //nolint:gosec // ip commands with validated interface name
	return checkCommand.Run() == nil
}

// detectPhysicalInterfaceForAddress returns the name of the network interface
// that has the given IP address assigned. This is used to determine the
// underlay device for the VXLAN tunnel.
func detectPhysicalInterfaceForAddress(advertiseAddress string) (string, error) {
	networkInterfaces, listError := net.Interfaces()
	if listError != nil {
		return "", fmt.Errorf("listing network interfaces: %w", listError)
	}
	for _, networkInterface := range networkInterfaces {
		interfaceAddresses, addrError := networkInterface.Addrs()
		if addrError != nil {
			continue
		}
		for _, interfaceAddress := range interfaceAddresses {
			addressIP, _, parseError := net.ParseCIDR(interfaceAddress.String())
			if parseError != nil {
				continue
			}
			if addressIP.String() == advertiseAddress {
				return networkInterface.Name, nil
			}
		}
	}
	return "", fmt.Errorf("no interface found with address %s", advertiseAddress)
}

// deriveVXLANMACAddress generates a deterministic locally-administered MAC
// address from the node ID. The 0x02 bit in the first octet marks it as
// locally assigned (IEEE 802). This prevents MAC collisions on cloned VMs.
func deriveVXLANMACAddress(nodeID string) string {
	hasher := fnv.New32a()
	hasher.Write([]byte(nodeID))
	hashValue := hasher.Sum32()
	octet1 := byte(hashValue >> 24)     //nolint:gosec // truncation is intentional for MAC derivation
	octet2 := byte(hashValue >> 16)     //nolint:gosec // truncation is intentional for MAC derivation
	octet3 := byte(hashValue >> 8)      //nolint:gosec // truncation is intentional for MAC derivation
	octet4 := byte(hashValue)           //nolint:gosec // truncation is intentional for MAC derivation
	octet5 := byte(hashValue>>4) ^ 0xab //nolint:gosec // truncation is intentional for MAC derivation
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", octet1, octet2, octet3, octet4, octet5)
}

// executeIPLinkSetAddress sets the hardware (MAC) address on a network interface.
func executeIPLinkSetAddress(ctx context.Context, interfaceName string, macAddress string) error {
	addrCommand := exec.CommandContext(ctx, "ip", "link", "set", interfaceName, "address", macAddress) //nolint:gosec // ip commands with validated arguments
	if output, runError := addrCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeVXLANCreate runs the ip command to create the VXLAN interface with
// the configured VNI, destination port, underlay device, and local address.
func executeVXLANCreate(ctx context.Context, physicalInterface string, localAddress string) error {
	createCommand := exec.CommandContext(ctx, "ip", "link", "add", //nolint:gosec // ip commands with validated arguments
		vxlanInterfaceName, "type", "vxlan",
		"id", fmt.Sprintf("%d", vxlanVNI),
		"dstport", fmt.Sprintf("%d", vxlanDestinationPort),
		"dev", physicalInterface,
		"local", localAddress,
	)
	if output, runError := createCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPLinkSetUp runs the ip command to bring a network interface up.
func executeIPLinkSetUp(ctx context.Context, interfaceName string) error {
	setUpCommand := exec.CommandContext(ctx, "ip", "link", "set", interfaceName, "up") //nolint:gosec // ip commands with validated interface name
	if output, runError := setUpCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPLinkSetMTU runs the ip command to set the MTU on a network interface.
func executeIPLinkSetMTU(ctx context.Context, interfaceName string, mtuValue int) error {
	setMTUCommand := exec.CommandContext(ctx, "ip", "link", "set", interfaceName, "mtu", fmt.Sprintf("%d", mtuValue)) //nolint:gosec // ip commands with validated arguments
	if output, runError := setMTUCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPLinkDelete runs the ip command to remove a network interface.
func executeIPLinkDelete(ctx context.Context, interfaceName string) error {
	deleteCommand := exec.CommandContext(ctx, "ip", "link", "del", interfaceName) //nolint:gosec // ip commands with validated interface name
	if output, runError := deleteCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPRouteReplaceOnlink adds or replaces a route for a remote subnet
// using the onlink gateway model. The gateway is the subnet's base address
// (e.g. 10.86.128.0) resolved via a permanent neighbor entry to the peer's
// VXLAN MAC. The onlink flag tells the kernel the gateway is reachable on
// the VXLAN link without needing it to be in a connected subnet.
func executeIPRouteReplaceOnlink(ctx context.Context, destinationSubnet string, gatewayAddress string) error {
	routeCommand := exec.CommandContext(ctx, "ip", "route", "replace", //nolint:gosec // ip commands with validated arguments
		destinationSubnet, "via", gatewayAddress, "dev", vxlanInterfaceName, "onlink")
	if output, runError := routeCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPNeighReplace programs a permanent static neighbor (ARP) entry on
// the VXLAN interface, mapping a gateway IP to the peer node's deterministic
// VXLAN MAC address. This eliminates runtime ARP resolution for cross-node
// traffic.
func executeIPNeighReplace(ctx context.Context, ipAddress string, macAddress string) error {
	neighCommand := exec.CommandContext(ctx, "ip", "neigh", "replace", //nolint:gosec // ip commands with validated arguments
		ipAddress, "dev", vxlanInterfaceName, "lladdr", macAddress, "nud", "permanent")
	if output, runError := neighCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeIPNeighDelete removes a neighbor entry from the VXLAN interface.
func executeIPNeighDelete(ctx context.Context, ipAddress string) error {
	neighCommand := exec.CommandContext(ctx, "ip", "neigh", "del", //nolint:gosec // ip commands with validated arguments
		ipAddress, "dev", vxlanInterfaceName)
	if output, runError := neighCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// subnetBaseAddress extracts the network base address from a CIDR string.
// For example, "10.86.128.0/24" returns "10.86.128.0". Returns an empty
// string if the CIDR is invalid.
func subnetBaseAddress(subnetCIDR string) string {
	_, parsedNetwork, parseError := net.ParseCIDR(subnetCIDR)
	if parseError != nil {
		return ""
	}
	return parsedNetwork.IP.String()
}

// executeIPRouteDelete runs the ip command to remove a route for a subnet
// from the VXLAN interface.
func executeIPRouteDelete(ctx context.Context, destinationSubnet string) error {
	deleteCommand := exec.CommandContext(ctx, "ip", "route", "del", //nolint:gosec // ip commands with validated arguments
		destinationSubnet, "dev", vxlanInterfaceName)
	if output, runError := deleteCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// disableReversePathFilter sets rp_filter=0 on a network interface and on
// the "all" pseudo-interface. Both must be zero because the effective
// rp_filter value is max(all, interface). Required on the VXLAN device
// because host-originated traffic to overlay IPs uses the underlay source
// IP (e.g. 192.168.124.x), which rp_filter rejects even in loose mode
// (rp_filter=2) when the packet arrives on cca-vxlan0 since the reverse
// path for the underlay IP goes through enp2s0, not cca-vxlan0.
func disableReversePathFilter(ctx context.Context, interfaceName string) error {
	for _, target := range []string{interfaceName, "all"} {
		sysctlCommand := exec.CommandContext(ctx, "sysctl", "-w", //nolint:gosec // sysctl with validated interface name
			fmt.Sprintf("net.ipv4.conf.%s.rp_filter=0", target))
		if output, runError := sysctlCommand.CombinedOutput(); runError != nil {
			return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
		}
	}
	return nil
}

// executeBridgeFDBAppend adds an FDB entry for the all-zero MAC on the VXLAN
// interface. Skips if the entry already exists to avoid duplicates (append is
// not idempotent). Uses "append" because some kernels reject "replace" on
// all-zero MAC catch-all entries used for BUM traffic forwarding.
func executeBridgeFDBAppend(ctx context.Context, destinationAddress string) error {
	if bridgeFDBEntryExists(ctx, destinationAddress) {
		return nil
	}
	fdbCommand := exec.CommandContext(ctx, "bridge", "fdb", "append", //nolint:gosec // bridge commands with validated arguments
		"00:00:00:00:00:00", "dev", vxlanInterfaceName, "dst", destinationAddress)
	if output, runError := fdbCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// executeBridgeFDBReplaceUnicast programs a unicast FDB entry mapping a
// specific peer VXLAN MAC to its VTEP underlay address. Unlike the all-zero
// BUM flood entries, unicast entries ensure known-destination traffic is sent
// directly to the correct VTEP without flooding.
func executeBridgeFDBReplaceUnicast(ctx context.Context, macAddress string, destinationAddress string) error {
	fdbCommand := exec.CommandContext(ctx, "bridge", "fdb", "replace", //nolint:gosec // bridge commands with validated arguments
		macAddress, "dev", vxlanInterfaceName, "dst", destinationAddress)
	if output, runError := fdbCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}

// bridgeFDBEntryExists checks whether an FDB entry for the given destination
// already exists on the VXLAN interface.
func bridgeFDBEntryExists(ctx context.Context, destinationAddress string) bool {
	listCommand := exec.CommandContext(ctx, "bridge", "fdb", "show", "dev", vxlanInterfaceName) //nolint:gosec // bridge commands with constant device name
	output, runError := listCommand.CombinedOutput()
	if runError != nil {
		return false
	}
	searchPattern := "dst " + destinationAddress
	return strings.Contains(string(output), searchPattern)
}

// listVXLANRouteSubnets reads the kernel routing table for routes that use
// the VXLAN interface and returns the destination subnet CIDRs.
func listVXLANRouteSubnets(ctx context.Context) ([]string, error) {
	listCommand := exec.CommandContext(ctx, "ip", "route", "show", "dev", vxlanInterfaceName) //nolint:gosec // ip commands with constant device name
	routeOutput, runError := listCommand.CombinedOutput()
	if runError != nil {
		return nil, fmt.Errorf("listing routes: %s: %w", strings.TrimSpace(string(routeOutput)), runError)
	}

	var subnets []string
	for _, routeLine := range strings.Split(strings.TrimSpace(string(routeOutput)), "\n") {
		routeLine = strings.TrimSpace(routeLine)
		if routeLine == "" {
			continue
		}
		// Route lines look like: "10.100.2.0/24 via 192.168.1.2 onlink"
		routeFields := strings.Fields(routeLine)
		if len(routeFields) > 0 {
			subnets = append(subnets, routeFields[0])
		}
	}
	return subnets, nil
}
