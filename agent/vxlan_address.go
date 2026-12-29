// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// vxlan_address.go keeps the tunnel interface's own address (M375): the source of what the node sends into
// the tunnel, for itself or masqueraded for its containers and service addresses.

package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// containerNetworkTimeout bounds the creation of the runtime's container network within one network pass.
const containerNetworkTimeout = 10 * time.Second

// ensureTunnelSetUp creates the container network of a runtime that needs it first, then keeps the address.
// While the network cannot be created, no address is set (nerdctl refuses a subnet that holds one).
func (vxlanReconciler *VXLANReconciler) ensureTunnelSetUp(ctx context.Context) error {
	if vxlanReconciler.containerNetwork != nil && !vxlanReconciler.containerNetworkReady {
		limited, cancel := context.WithTimeout(ctx, containerNetworkTimeout)
		defer cancel()
		// Called only while the network is missing: an address left by a killed agent would block it.
		removeLeft := func(ctx context.Context) error { return vxlanReconciler.removeOtherAddresses(ctx, netip.Prefix{}) }
		if networkError := vxlanReconciler.containerNetwork.EnsureContainerNetwork(limited, removeLeft); networkError != nil {
			return fmt.Errorf("creating the container network before the tunnel address: %w", networkError)
		}
		vxlanReconciler.containerNetworkReady = true
	}
	return vxlanReconciler.ensureTunnelAddress(ctx)
}

// ensureTunnelAddress adds the wanted address when it is missing and only then removes every other IPv4
// address, so that the interface is never without one and keeps its routes. A right one costs no command.
func (vxlanReconciler *VXLANReconciler) ensureTunnelAddress(ctx context.Context) error {
	wanted, subnetError := tunnelAddressOfSubnet(vxlanReconciler.nodeSubnet)
	if subnetError != nil {
		return subnetError
	}
	present, readError := tunnelInterfaceAddresses()
	if readError != nil {
		return readError
	}
	if !slices.Contains(present, wanted) {
		if addError := executeIPAddress(ctx, "add", wanted); addError != nil {
			return fmt.Errorf("setting the tunnel address %s: %w", wanted, addError)
		}
		logging.Default().Info("vxlan: tunnel address set",
			"node", vxlanReconciler.nodeID, "address", wanted.String())
	}
	return vxlanReconciler.removeOtherAddresses(ctx, wanted)
}

// removeOtherAddresses removes every IPv4 address of the tunnel interface but keep; the zero value keeps none.
// The interface is this agent's, so any other one is a leftover.
func (vxlanReconciler *VXLANReconciler) removeOtherAddresses(ctx context.Context, keep netip.Prefix) error {
	present, readError := tunnelInterfaceAddresses()
	if readError != nil {
		return readError
	}
	var failures []error
	for _, address := range present {
		if address == keep {
			continue
		}
		logging.Default().Warn("vxlan: removing an address from the tunnel interface",
			"node", vxlanReconciler.nodeID, "address", address.String())
		if deleteError := executeIPAddress(ctx, "del", address); deleteError != nil {
			failures = append(failures, fmt.Errorf("removing the tunnel address %s: %w", address, deleteError))
		}
	}
	return errors.Join(failures...)
}

// tunnelAddressOfSubnet is the first address of the node's subnet, alone (/32): no container is given it, and
// every other node routes the subnet here.
func tunnelAddressOfSubnet(subnetCIDR string) (netip.Prefix, error) {
	subnet, parseError := netip.ParsePrefix(subnetCIDR)
	if parseError != nil || !subnet.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("this node's subnet %q is not known: the tunnel address cannot be set", subnetCIDR)
	}
	return netip.PrefixFrom(subnet.Masked().Addr(), subnet.Addr().BitLen()), nil
}

// tunnelInterfaceAddresses reads the IPv4 addresses of the tunnel interface; IPv6 ones are left alone.
func tunnelInterfaceAddresses() ([]netip.Prefix, error) {
	tunnel, lookupError := net.InterfaceByName(vxlanInterfaceName)
	if lookupError != nil {
		return nil, fmt.Errorf("looking up %s: %w", vxlanInterfaceName, lookupError)
	}
	interfaceAddresses, readError := tunnel.Addrs()
	if readError != nil {
		return nil, fmt.Errorf("reading the addresses of %s: %w", vxlanInterfaceName, readError)
	}
	var addresses []netip.Prefix
	for _, interfaceAddress := range interfaceAddresses {
		prefix, parseError := netip.ParsePrefix(interfaceAddress.String())
		if parseError == nil && prefix.Addr().Is4() {
			addresses = append(addresses, prefix)
		}
	}
	return addresses, nil
}

// executeIPAddress adds ("add") or removes ("del") an address of the tunnel interface.
func executeIPAddress(ctx context.Context, operation string, address netip.Prefix) error {
	addressCommand := exec.CommandContext(ctx, "ip", "addr", operation, address.String(), "dev", vxlanInterfaceName) //nolint:gosec // validated arguments
	if output, runError := addressCommand.CombinedOutput(); runError != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), runError)
	}
	return nil
}
