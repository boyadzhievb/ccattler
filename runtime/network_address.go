// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_address.go keeps an instance's address on its node for as long as it is placed there (M360 D12): the
// record names it, the reservation is kept or restored, and a new container asks for exactly that address.
package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	gocni "github.com/containerd/go-cni"

	"github.com/boyadzhievb/ccattler/logging"
)

const (
	// addressLockFile is the lock that every address allocation and every release holds, exclusively.
	addressLockFile = "container-address.lock"

	// networkAllocationTimeout bounds the wait for that lock and the allocation itself.
	networkAllocationTimeout = 15 * time.Second

	// hardwareAddressBytes is the length of an Ethernet MAC address.
	hardwareAddressBytes = 6

	// multicastAddressBit is set in the first byte of a MAC that names a group, not one interface.
	multicastAddressBit = 1
)

// addressError means that the instance's own address cannot be reclaimed safely: the start waits.
type addressError struct {
	address string // address is the one the instance had, "" when several claim to be it.
	reason  string // reason says who or what is in the way.
}

// Error names the address and the reason.
func (unreclaimable *addressError) Error() string {
	return "the instance's address " + unreclaimable.address + " cannot be reclaimed: " + unreclaimable.reason
}

// lockAddresses takes the machine-wide address lock within the allocation's time.
func (containerdRuntime *ContainerdRuntime) lockAddresses(ctx context.Context) (func(), error) {
	lockContext, cancelLock := context.WithTimeout(ctx, containerdRuntime.allocationTimeout)
	defer cancelLock()
	return lockMachineFile(lockContext, containerdRuntime.host.lockDirectory, addressLockFile, true)
}

// inSubnet reports whether the address belongs to the node's current subnet.
func (containerdRuntime *ContainerdRuntime) inSubnet(address string) bool {
	_, subnet, parseError := net.ParseCIDR(containerdRuntime.networkCIDR)
	return parseError == nil && subnet.Contains(net.ParseIP(address))
}

// reservationPath is the allocator's file for the address in CCattler's network.
func (containerdRuntime *ContainerdRuntime) reservationPath(address string) string {
	return filepath.Join(containerdRuntime.host.reservationDirectory, containerdRuntime.networkName, address)
}

// reservationContent is what the allocator writes into the file of an instance's address.
func reservationContent(instanceID string) []byte {
	return []byte(instanceID + reservationLineBreak + cniInterfaceName)
}

// reservationHolder reads who holds the file: false without a file, "" for content that names no instance. A
// file that cannot be read is an error: it may name anyone.
func reservationHolder(path string) (string, bool, error) {
	content, readError := os.ReadFile(path) // #nosec G304 — an address file of the plugin's directory
	if errors.Is(readError, fs.ErrNotExist) {
		return "", false, nil
	}
	if readError != nil {
		return "", false, fmt.Errorf("read the address reservation: %w", readError)
	}
	holder, _, _ := strings.Cut(strings.TrimSpace(string(content)), reservationLineBreak)
	if !InstanceIDPattern.MatchString(holder) {
		holder = ""
	}
	return holder, true, nil
}

// addressConflict says who else holds the instance's address, nil when it can be reclaimed: it is free, its
// own, or destroyed with only its record naming it.
func (containerdRuntime *ContainerdRuntime) addressConflict(instanceID string, address string) error {
	holder, exists, readError := reservationHolder(containerdRuntime.reservationPath(address))
	if readError != nil || !exists || holder == instanceID {
		return readError
	}
	if holder == "" {
		inventory, inventoryError := containerdRuntime.readNetworkResources()
		if inventoryError != nil || inventory.addressClaims()[address] == 1 {
			return inventoryError
		}
		holder = "an unreadable reservation that another record names too"
	}
	return &addressError{address: address, reason: "it is reserved by " + holder}
}

// allocationBlocked says why the instance's network cannot be set up now, before anything is made for it: a
// record or reservation that cannot be read, a taken address, an allocation's pause, or no time left.
func (containerdRuntime *ContainerdRuntime) allocationBlocked(instanceID string) error {
	record, recorded, readError := containerdRuntime.readRecord(instanceID)
	if readError != nil {
		return readError
	}
	if recorded && record.Address != "" && containerdRuntime.inSubnet(record.Address) {
		if conflict := containerdRuntime.addressConflict(instanceID, record.Address); conflict != nil {
			return conflict
		}
	}
	return containerdRuntime.sweeper.admitAllocation(instanceID, containerdRuntime.host.now(), containerdRuntime.releaseBudget)
}

// addressClaims counts the records that name each address.
func (inventory *networkInventory) addressClaims() map[string]int {
	claims := make(map[string]int)
	for _, resources := range inventory.byID {
		if resources.recorded && resources.address != "" {
			claims[resources.address]++
		}
	}
	return claims
}

// restoreReservations puts back the reservations missing for recorded addresses, so that no allocation can give
// a recorded address away. The caller holds the address lock.
func (containerdRuntime *ContainerdRuntime) restoreReservations() error {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return readError
	}
	claims := inventory.addressClaims()
	for _, instanceID := range slices.Sorted(maps.Keys(inventory.byID)) {
		resources := inventory.byID[instanceID]
		if !resources.recorded || !containerdRuntime.inSubnet(resources.address) {
			continue
		}
		path := containerdRuntime.reservationPath(resources.address)
		holder, exists, restoreError := reservationHolder(path) // read again: only what is read now is overwritten
		switch {
		case restoreError != nil:
		case !exists:
			restoreError = createFileDurably(path, reservationContent(instanceID))
		case holder == "" && claims[resources.address] == 1:
			restoreError = writeFileDurably(path, reservationContent(instanceID)) // destroyed: the record proves it
		}
		if restoreError != nil {
			return fmt.Errorf("restore the reservation of %s for %s: %w", resources.address, instanceID, restoreError)
		}
	}
	return nil
}

// usableHardwareAddress returns the MAC in its usual form, "" unless it is a 6-byte unicast address.
func usableHardwareAddress(text string) string {
	parsed, parseError := net.ParseMAC(text)
	if parseError != nil || len(parsed) != hardwareAddressBytes || parsed[0]&multicastAddressBit != 0 {
		return ""
	}
	return parsed.String()
}

// hardwareAddressFromCNIResult is the MAC of the interface inside the container's namespace, "" without one.
func hardwareAddressFromCNIResult(result *gocni.Result) string {
	if result == nil {
		return ""
	}
	inside := result.Interfaces[cniInterfaceName]
	if inside == nil || inside.Sandbox == "" {
		return ""
	}
	return usableHardwareAddress(inside.Mac)
}

// setUpNetwork connects the namespace and returns the address; one that was given back must answer. A setup
// that has to wait is tried again after a growing pause. The wait for the answer ends with answering.
func (containerdRuntime *ContainerdRuntime) setUpNetwork(ctx context.Context, answering context.Context,
	instanceID string, netnsPath string) (string, error) {
	address, reclaimed, setupError := containerdRuntime.allocateAddress(ctx, instanceID, netnsPath)
	if setupError == nil && reclaimed {
		setupError = containerdRuntime.confirmReachable(answering, instanceID, address)
	}
	var startError *StartError
	if setupError == nil || (errors.As(setupError, &startError) && startError.PreviousContainer == PreviousNetworkNotReleased) {
		containerdRuntime.sweeper.noteAllocation(instanceID, setupError, containerdRuntime.host.now())
	}
	return address, setupError
}

// allocateAddress gives the namespace the recorded address again, reclaimed is then true, or a new one that is
// recorded durably before the task starts. All of it under the address lock.
func (containerdRuntime *ContainerdRuntime) allocateAddress(ctx context.Context, instanceID string,
	netnsPath string) (address string, reclaimed bool, setupError error) {
	// A range that cannot be read is not a changed one.
	if _, _, parseError := net.ParseCIDR(containerdRuntime.networkCIDR); parseError != nil {
		return "", false, networkWaitError(instanceID, fmt.Errorf("the node's address range is unknown: %w", parseError))
	}
	unlock, lockError := containerdRuntime.lockAddresses(ctx)
	if lockError != nil {
		return "", false, networkWaitError(instanceID, lockError)
	}
	defer unlock()
	if restoreError := containerdRuntime.restoreReservations(); restoreError != nil {
		return "", false, networkWaitError(instanceID, restoreError)
	}
	record, recorded, readError := containerdRuntime.readRecord(instanceID)
	if readError != nil {
		return "", false, networkWaitError(instanceID, readError)
	}
	allocationContext, cancelAllocation := context.WithTimeout(ctx, containerdRuntime.allocationTimeout)
	defer cancelAllocation()
	switch {
	case recorded && record.Address != "" && containerdRuntime.inSubnet(record.Address):
		setupError = containerdRuntime.giveBackAddress(allocationContext, instanceID, netnsPath, record.recordedAddress)
		return record.Address, true, setupError
	case recorded && record.Address != "":
		address, setupError = containerdRuntime.readdress(allocationContext, instanceID, netnsPath, record.recordedAddress)
	default:
		address, setupError = containerdRuntime.firstAllocation(allocationContext, instanceID, netnsPath)
	}
	return address, false, setupError
}

// giveBackAddress reclaims the recorded address with its MAC and records what is really used; another MAC than
// asked for is warned about, not refused. The caller holds the address lock.
func (containerdRuntime *ContainerdRuntime) giveBackAddress(ctx context.Context, instanceID string, netnsPath string,
	previous recordedAddress) error {
	requested := usableHardwareAddress(previous.HardwareAddress)
	assigned, reclaimError := containerdRuntime.reclaimAddress(ctx, instanceID, netnsPath, previous.Address, requested)
	if reclaimError != nil {
		return networkWaitError(instanceID, reclaimError)
	}
	kept := previous
	kept.AddressRange, kept.NeverRan = containerdRuntime.networkCIDR, false
	kept.HardwareAddress = cmp.Or(assigned, requested) // an unusable one is not kept
	if requested != "" && assigned != "" && assigned != requested {
		logging.Default().Warn("the network plugin gave another MAC", "instance", instanceID,
			"address", previous.Address, "asked_for", requested, "given", assigned)
	}
	return containerdRuntime.rememberAddress(instanceID, kept)
}

// firstAllocation allocates for an ID without a recorded address, and records with it that no container has had
// it (D16), also for what a failed allocation left reserved. The caller holds the address lock.
func (containerdRuntime *ContainerdRuntime) firstAllocation(ctx context.Context, instanceID string,
	netnsPath string) (string, error) {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return "", networkWaitError(instanceID, readError)
	}
	heldBefore := len(inventory.of(instanceID).reservations)
	result, setupError := containerdRuntime.cniNetwork.Setup(ctx, instanceID, netnsPath)
	if setupError != nil {
		if heldBefore == 0 {
			containerdRuntime.rememberLeftAllocation(instanceID)
		}
		if ctx.Err() != nil {
			return "", networkWaitError(instanceID, fmt.Errorf("the address allocation did not end: %w", setupError))
		}
		return "", &StartError{ID: instanceID, Reason: fmt.Sprintf("CNI setup: %v", setupError)}
	}
	assigned := extractIPFromCNIResult(result)
	return assigned, containerdRuntime.rememberAddress(instanceID,
		recordedAddress{Address: assigned, AddressRange: containerdRuntime.networkCIDR, NeverRan: true,
			HardwareAddress: hardwareAddressFromCNIResult(result)})
}

// rememberLeftAllocation records the one address a failed first allocation left reserved, as never used. Without
// that record it stays reserved until the instance is finished.
func (containerdRuntime *ContainerdRuntime) rememberLeftAllocation(instanceID string) {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError == nil {
		left := inventory.of(instanceID).reservations
		if len(left) != 1 {
			return
		}
		readError = containerdRuntime.rememberAddress(instanceID, recordedAddress{Address: filepath.Base(left[0]),
			AddressRange: containerdRuntime.networkCIDR, NeverRan: true})
	}
	if readError != nil {
		logging.Default().Warn("an allocated address is not recorded", "instance", instanceID, "error", readError.Error())
	}
}

// readdress gives an instance whose address the node's range no longer contains a new one, records why, and
// warns. Without a new address the instance waits.
func (containerdRuntime *ContainerdRuntime) readdress(ctx context.Context, instanceID string, netnsPath string,
	previous recordedAddress) (string, error) {
	earlierRange := previous.AddressRange
	if earlierRange == "" {
		earlierRange = "an earlier range"
	}
	reason := "the node's address range changed from " + earlierRange + " to " + containerdRuntime.networkCIDR
	result, setupError := containerdRuntime.cniNetwork.Setup(ctx, instanceID, netnsPath)
	if setupError != nil {
		return "", networkWaitError(instanceID, fmt.Errorf("%s, and no new address can be reserved in place of %s: %w",
			reason, previous.Address, setupError))
	}
	assigned := extractIPFromCNIResult(result)
	if rememberError := containerdRuntime.rememberAddress(instanceID, recordedAddress{Address: assigned,
		AddressRange: containerdRuntime.networkCIDR, PreviousAddress: previous.Address, ReaddressReason: reason,
		HardwareAddress: hardwareAddressFromCNIResult(result)}); rememberError != nil {
		return "", rememberError
	}
	logging.Default().Warn("the instance has a new address", "instance", instanceID, "node", containerdRuntime.nodeName,
		"previous_address", previous.Address, "new_address", assigned, "reason", reason)
	return assigned, nil
}

// reclaimAddress removes the instance's own reservation and asks for exactly its address, and MAC when one is
// given; it returns the MAC set. After an error the reservation is back.
func (containerdRuntime *ContainerdRuntime) reclaimAddress(ctx context.Context, instanceID string, netnsPath string,
	address string, hardwareAddress string) (string, error) {
	if conflict := containerdRuntime.addressConflict(instanceID, address); conflict != nil {
		return "", conflict
	}
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return "", readError
	}
	for _, path := range inventory.of(instanceID).reservations {
		if removeError := removeFile(path); removeError != nil {
			return "", removeError
		}
	}
	arguments := []gocni.NamespaceOpts{gocni.WithArgs("IgnoreUnknown", "1"), gocni.WithArgs("IP", address)}
	if hardwareAddress != "" {
		arguments = append(arguments, gocni.WithArgs("MAC", hardwareAddress))
	}
	result, setupError := containerdRuntime.cniNetwork.Setup(ctx, instanceID, netnsPath, arguments...)
	if setupError == nil && extractIPFromCNIResult(result) == address {
		return hardwareAddressFromCNIResult(result), nil
	}
	reason := "the allocator gave " + extractIPFromCNIResult(result) + " instead"
	if setupError != nil {
		reason = setupError.Error()
	} else if removeError := containerdRuntime.cniNetwork.Remove(ctx, instanceID, netnsPath); removeError != nil {
		reason += "; undoing it failed: " + removeError.Error()
	}
	if restoreError := containerdRuntime.restoreReservations(); restoreError != nil {
		reason += "; " + restoreError.Error()
	}
	return "", &addressError{address: address, reason: reason}
}

// rememberAddress writes the address into the record and syncs its reservation: a power loss then loses
// neither. Without a reservation of the instance's own, or when they cannot be written, the start waits.
func (containerdRuntime *ContainerdRuntime) rememberAddress(instanceID string, addressing recordedAddress) error {
	path := containerdRuntime.reservationPath(addressing.Address)
	keepError := fmt.Errorf("the allocator gave no reservation of the instance's own")
	holder, exists, readError := reservationHolder(path)
	if readError != nil {
		keepError = readError
	} else if addressing.Address != "" && exists && holder == instanceID {
		keepError = containerdRuntime.writeNetworkRecord(instanceID, addressing)
		if keepError == nil {
			keepError = errors.Join(syncPath(path), syncPath(filepath.Dir(path)))
		}
	}
	if keepError != nil {
		return networkWaitError(instanceID, fmt.Errorf("keep the address %q: %w", addressing.Address, keepError))
	}
	return nil
}
