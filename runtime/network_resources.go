// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_resources.go reads what the machine holds in the network, by instance ID, and which of it a record of
// CCattler names (M360 D3). It only reads. A damaged or empty file proves nothing.
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/types"
)

const (
	// cniInterfaceName is the interface the CNI library names in a container.
	cniInterfaceName = "eth0"

	// reservationLineBreak separates the holder from the interface in an address reservation.
	reservationLineBreak = "\r\n"
)

// networkResources is what the machine holds in the network under one instance ID.
type networkResources struct {
	recorded       bool     // recorded is true when its record is readable and names exactly these resources.
	attachmentPath string   // attachmentPath is the CNI library's stored attachment, "" without one.
	attached       bool     // attached is true when that attachment is CCattler's for this ID.
	namespacePath  string   // namespacePath is its network namespace, "" without one.
	reservations   []string // reservations are the address reservation files it holds, sorted.
	address        string   // address is the one its record keeps, "" without.
	neverRan       bool     // neverRan is true when its record proves that no container ever had that address.
	damagedRecord  string   // damagedRecord is its record file that cannot be understood, "" without.
}

// owned reports whether a record of CCattler names these resources: its own, or the library's for it (D3).
func (resources *networkResources) owned() bool { return resources.recorded || resources.attached }

// paths returns the files of the resources.
func (resources *networkResources) paths() []string {
	var paths []string
	for _, path := range append([]string{resources.namespacePath, resources.attachmentPath}, resources.reservations...) {
		if path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

// networkInventory is one reading of the machine's network resources.
type networkInventory struct {
	byID map[string]*networkResources // byID holds what is named after an instance ID.
	// unattributed are resources that name no instance ID of CCattler's network; Name is their holder, "" unknown.
	unattributed []types.NetworkLeftover
}

// of returns the ID's entry, made if needed.
func (inventory *networkInventory) of(instanceID string) *networkResources {
	if inventory.byID[instanceID] == nil {
		inventory.byID[instanceID] = &networkResources{}
	}
	return inventory.byID[instanceID]
}

// readNetworkResources reads namespaces, records, stored attachments and the address reservations of CCattler's
// network. A directory that cannot be listed is an error: unknown is never absent.
func (containerdRuntime *ContainerdRuntime) readNetworkResources() (*networkInventory, error) {
	inventory := &networkInventory{byID: make(map[string]*networkResources)}
	for _, read := range []func(*networkInventory) error{containerdRuntime.readNamespaces, containerdRuntime.readRecords,
		containerdRuntime.readAttachments, containerdRuntime.readReservations} {
		if readError := read(inventory); readError != nil {
			return nil, fmt.Errorf("read the network resources: %w", readError)
		}
	}
	for instanceID, resources := range inventory.byID {
		if !resources.recorded && resources.damagedRecord == "" && len(resources.paths()) == 0 {
			delete(inventory.byID, instanceID)
		}
	}
	if readError := containerdRuntime.attributeDestroyed(inventory); readError != nil {
		return nil, fmt.Errorf("read the network resources: %w", readError)
	}
	return inventory, nil
}

// attributeDestroyed gives a reservation whose content was destroyed to the one record that names its address.
func (containerdRuntime *ContainerdRuntime) attributeDestroyed(inventory *networkInventory) error {
	claims := inventory.addressClaims()
	for _, resources := range inventory.byID {
		if !resources.recorded || claims[resources.address] != 1 {
			continue
		}
		path := containerdRuntime.reservationPath(resources.address)
		holder, exists, readError := reservationHolder(path)
		if readError != nil {
			return readError
		}
		if exists && holder == "" {
			resources.reservations = append(resources.reservations, path)
			inventory.unattributed = slices.DeleteFunc(inventory.unattributed, func(leftover types.NetworkLeftover) bool {
				return leftover.Path == path
			})
		}
	}
	return nil
}

// listNames returns the names in a directory; a missing directory has none. A directory in a file's place is
// named too: reading it fails, and it does not pass for absent.
func listNames(directory string) ([]string, error) {
	entries, listError := os.ReadDir(directory)
	if errors.Is(listError, fs.ErrNotExist) {
		return nil, nil
	}
	if listError != nil {
		return nil, listError
	}
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name()
	}
	return names, nil
}

// readNamespaces adds the namespaces named as CCattler names them.
func (containerdRuntime *ContainerdRuntime) readNamespaces(inventory *networkInventory) error {
	directory := containerdRuntime.host.namespaceDirectory
	names, listError := listNames(directory)
	for _, name := range names {
		instanceID, isNamed := strings.CutPrefix(name, namespaceNamePrefix)
		if isNamed && InstanceIDPattern.MatchString(instanceID) {
			inventory.of(instanceID).namespacePath = filepath.Join(directory, name)
		}
	}
	return listError
}

// readRecords adds CCattler's records. One whose content does not match its name and place proves nothing.
func (containerdRuntime *ContainerdRuntime) readRecords(inventory *networkInventory) error {
	directory := containerdRuntime.host.recordDirectory
	if directoryError := prepareLockDirectory(directory); directoryError != nil {
		return directoryError // a directory that others can write proves nothing
	}
	names, listError := listNames(directory)
	for _, name := range names {
		instanceID, isRecord := strings.CutSuffix(name, networkRecordSuffix)
		if !isRecord || !InstanceIDPattern.MatchString(instanceID) {
			continue
		}
		record, recorded, readError := containerdRuntime.readRecord(instanceID)
		var damaged *damagedRecordError
		switch {
		case errors.As(readError, &damaged):
			inventory.of(instanceID).damagedRecord = damaged.path
		case readError != nil:
			return readError
		case recorded:
			resources := inventory.of(instanceID)
			resources.recorded, resources.address, resources.neverRan = true, record.Address, record.NeverRan
		}
	}
	return listError
}

// runtimePath names a path below /var/run as the same one below /run.
func runtimePath(path string) string {
	if rest, linked := strings.CutPrefix(path, "/var/run/"); linked {
		return "/run/" + rest
	}
	return path
}

// isNamespaceOf reports whether the path is the one CCattler gives the instance's namespace.
func (containerdRuntime *ContainerdRuntime) isNamespaceOf(path string, instanceID string) bool {
	return runtimePath(path) == runtimePath(containerdRuntime.namespacePath(instanceID))
}

// readAttachments adds the CNI library's stored attachments of CCattler's network.
func (containerdRuntime *ContainerdRuntime) readAttachments(inventory *networkInventory) error {
	directory := containerdRuntime.host.attachmentDirectory
	names, listError := listNames(directory)
	for _, name := range names {
		rest, ofNetwork := strings.CutPrefix(name, containerdRuntime.networkName+"-")
		instanceID, ofInterface := strings.CutSuffix(rest, "-"+cniInterfaceName)
		if !ofNetwork || !ofInterface || !InstanceIDPattern.MatchString(instanceID) {
			continue
		}
		if attachError := containerdRuntime.readAttachment(inventory, instanceID, filepath.Join(directory, name)); attachError != nil {
			return attachError
		}
	}
	return listError
}

// readAttachment adds one stored attachment. One that cannot be read is an error, not "not ours".
func (containerdRuntime *ContainerdRuntime) readAttachment(inventory *networkInventory, instanceID string, path string) error {
	content, readError := os.ReadFile(path) // #nosec G304 — the attachment directory and a listed name
	if errors.Is(readError, fs.ErrNotExist) {
		return nil
	}
	if readError != nil {
		return readError
	}
	var attachment struct {
		NetworkName string `json:"networkName"` // NetworkName is the CNI network.
		ContainerID string `json:"containerId"` // ContainerID is the CNI container ID.
		Namespace   string `json:"netns"`       // Namespace is the namespace's path.
	}
	resources := inventory.of(instanceID)
	resources.attachmentPath = path
	resources.attached = json.Unmarshal(content, &attachment) == nil &&
		attachment.NetworkName == containerdRuntime.networkName && attachment.ContainerID == instanceID &&
		containerdRuntime.isNamespaceOf(attachment.Namespace, instanceID)
	return nil
}

// readReservations adds the address reservations of CCattler's network by the holder their content names.
func (containerdRuntime *ContainerdRuntime) readReservations(inventory *networkInventory) error {
	return containerdRuntime.eachReservation(containerdRuntime.networkName, func(path string, holder string) {
		if InstanceIDPattern.MatchString(holder) {
			resources := inventory.of(holder)
			resources.reservations = append(resources.reservations, path)
			return
		}
		inventory.unattributed = append(inventory.unattributed,
			types.NetworkLeftover{Path: path, Reason: "address reservation without a readable holder"})
	})
}

// eachReservation calls visit for every address reservation of a network, in address file order, with its
// holder; "" for content that names none. One removed meanwhile is left out, one that cannot be read is an error.
func (containerdRuntime *ContainerdRuntime) eachReservation(network string, visit func(path string, holder string)) error {
	directory := filepath.Join(containerdRuntime.host.reservationDirectory, network)
	names, listError := listNames(directory)
	for _, name := range names {
		if net.ParseIP(name) == nil {
			continue // the plugin's lock and last-reserved files
		}
		path := filepath.Join(directory, name)
		content, readError := os.ReadFile(path) // #nosec G304 — an address file of the plugin's directory
		if errors.Is(readError, fs.ErrNotExist) {
			continue
		}
		if readError != nil {
			return readError
		}
		holder, _, _ := strings.Cut(strings.TrimSpace(string(content)), reservationLineBreak)
		visit(path, holder)
	}
	return listError
}

// readOtherNetworks returns the reservations of every network but CCattler's: reported when no container holds
// them, never touched.
func (containerdRuntime *ContainerdRuntime) readOtherNetworks() ([]types.NetworkLeftover, error) {
	entries, listError := os.ReadDir(containerdRuntime.host.reservationDirectory)
	if errors.Is(listError, fs.ErrNotExist) {
		return nil, nil
	}
	if listError != nil {
		return nil, listError
	}
	var found []types.NetworkLeftover
	for _, entry := range entries {
		network := entry.Name()
		if !entry.IsDir() || network == containerdRuntime.networkName {
			continue
		}
		visitError := containerdRuntime.eachReservation(network, func(path string, holder string) {
			found = append(found, types.NetworkLeftover{Name: holder, Path: path,
				Reason: "address reservation of network " + network + ", not CCattler's"})
		})
		if visitError != nil {
			return nil, visitError
		}
	}
	return found, nil
}
