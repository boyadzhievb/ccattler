// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"encoding/binary"
	"fmt"
	"net/netip"

	"github.com/boyadzhievb/ccattler/network"
)

// longestServiceAddressPoolPrefix is the longest prefix that leaves a usable
// address: a /31 and a /32 hold only the network and broadcast addresses.
const longestServiceAddressPoolPrefix = 30

// ServiceAddressPool is the range service virtual addresses come from (M213):
// the addresses of one IPv4 prefix without its network and broadcast address.
type ServiceAddressPool struct {
	prefix      netip.Prefix // prefix is the configured range, masked
	firstUsable netip.Addr   // firstUsable is the address after the network address
	lastUsable  netip.Addr   // lastUsable is the address before the broadcast address
}

// ParseServiceAddressPool parses a --vip-cidr value and refuses one that is not
// an IPv4 range with at least one usable address.
func ParseServiceAddressPool(cidr string) (ServiceAddressPool, error) {
	prefix, parseError := netip.ParsePrefix(cidr)
	if parseError != nil {
		return ServiceAddressPool{}, fmt.Errorf("not an address range: %w", parseError)
	}
	if !prefix.Addr().Is4() || prefix.Bits() > longestServiceAddressPoolPrefix {
		return ServiceAddressPool{}, fmt.Errorf("not an IPv4 range with a usable address (/%d or shorter)",
			longestServiceAddressPoolPrefix)
	}
	return newServiceAddressPool(prefix), nil
}

// newServiceAddressPool builds the pool of an IPv4 prefix that has usable addresses.
func newServiceAddressPool(prefix netip.Prefix) ServiceAddressPool {
	masked := prefix.Masked()
	networkAddress := masked.Addr().As4()
	hostBits := ^uint32(0) >> masked.Bits()
	var broadcastAddress [4]byte
	binary.BigEndian.PutUint32(broadcastAddress[:], binary.BigEndian.Uint32(networkAddress[:])|hostBits)
	return ServiceAddressPool{
		prefix:      masked,
		firstUsable: masked.Addr().Next(),
		lastUsable:  netip.AddrFrom4(broadcastAddress).Prev(),
	}
}

// defaultServiceAddressPool is the pool used without --vip-cidr.
func defaultServiceAddressPool() ServiceAddressPool {
	return newServiceAddressPool(netip.MustParsePrefix(network.DefaultVIPCIDR))
}

// isUsable reports whether a service may be given the address.
func (pool ServiceAddressPool) isUsable(address netip.Addr) bool {
	return address.Is4() && !address.Less(pool.firstUsable) && !pool.lastUsable.Less(address)
}

// serviceAddressAllocator hands out free addresses of a pool in one
// reconciliation; its work is bounded by the used addresses, not the pool size.
type serviceAddressAllocator struct {
	pool            ServiceAddressPool  // pool is the range allocated from
	usedAddresses   map[netip.Addr]bool // usedAddresses are the usable pool addresses that are taken
	highestUsed     netip.Addr          // highestUsed is the highest of them, invalid when none
	lowestCandidate netip.Addr          // lowestCandidate is where the search for a released address continues
}

// newServiceAddressAllocator marks the stored addresses that lie in the pool as used.
func newServiceAddressAllocator(pool ServiceAddressPool, storedAddresses map[string]string) *serviceAddressAllocator {
	allocator := &serviceAddressAllocator{
		pool:            pool,
		usedAddresses:   make(map[netip.Addr]bool, len(storedAddresses)),
		lowestCandidate: pool.firstUsable,
	}
	for _, storedAddress := range storedAddresses {
		if address, parseError := netip.ParseAddr(storedAddress); parseError == nil && pool.isUsable(address) {
			allocator.markUsed(address)
		}
	}
	return allocator
}

// markUsed records a usable pool address as taken.
func (allocator *serviceAddressAllocator) markUsed(address netip.Addr) {
	allocator.usedAddresses[address] = true
	if !allocator.highestUsed.IsValid() || allocator.highestUsed.Less(address) {
		allocator.highestUsed = address
	}
}

// takeFreeAddress returns the address after the highest used one, else the
// lowest free one (design D3), and false when the pool is full.
func (allocator *serviceAddressAllocator) takeFreeAddress() (netip.Addr, bool) {
	nextAddress := allocator.pool.firstUsable
	if allocator.highestUsed.IsValid() {
		nextAddress = allocator.highestUsed.Next()
	}
	if allocator.pool.isUsable(nextAddress) {
		allocator.markUsed(nextAddress)
		return nextAddress, true
	}
	for ; allocator.pool.isUsable(allocator.lowestCandidate); allocator.lowestCandidate = allocator.lowestCandidate.Next() {
		if !allocator.usedAddresses[allocator.lowestCandidate] {
			allocator.markUsed(allocator.lowestCandidate)
			return allocator.lowestCandidate, true
		}
	}
	return netip.Addr{}, false
}
