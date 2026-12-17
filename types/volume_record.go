// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

// ExclusiveVolumeRecord is one read of an exclusive volume's attachment record:
// every key of ExclusiveVolumeRecordKeys that exists, with its value and the
// revision it was last written at (M320 design decision 1). Absent keys have
// revision 0, which is what a compare on an absent key expects.
type ExclusiveVolumeRecord struct {
	VolumeName string                // VolumeName is the volume the record belongs to.
	facts      map[string]store.Fact // facts maps a record key to the fact read; absent keys are missing.
}

// ReadExclusiveVolumeRecord reads the volume's record in one snapshot: the
// root key and every key below it. Keys of another volume that merely share the
// name prefix are dropped. A failed read is an error, never an empty record.
func ReadExclusiveVolumeRecord(ctx context.Context, stateStore store.StateStore, volumeName string) (*ExclusiveVolumeRecord, error) {
	rootKey := KeyObservedVolume(volumeName)
	scanResult, scanError := stateStore.ScanPrefixesAtOneRevision(ctx, []string{rootKey})
	if scanError != nil {
		return nil, fmt.Errorf("reading the record of volume %s: %w", volumeName, scanError)
	}
	record := &ExclusiveVolumeRecord{VolumeName: volumeName, facts: make(map[string]store.Fact)}
	for _, fact := range scanResult.Facts {
		if fact.Key == rootKey || strings.HasPrefix(fact.Key, rootKey+"/") {
			record.facts[fact.Key] = fact
		}
	}
	return record, nil
}

// Value returns the value stored at key, empty when the key is absent.
func (record *ExclusiveVolumeRecord) Value(key string) string {
	return string(record.facts[key].Value)
}

// Has reports whether the key exists in the record.
func (record *ExclusiveVolumeRecord) Has(key string) bool {
	_, exists := record.facts[key]
	return exists
}

// Revision returns the revision the key was read at, 0 when it is absent.
func (record *ExclusiveVolumeRecord) Revision(key string) int64 {
	return record.facts[key].Revision
}

// Exists reports whether the volume's root key exists.
func (record *ExclusiveVolumeRecord) Exists() bool {
	return record.Has(KeyObservedVolume(record.VolumeName))
}

// State returns the recorded lifecycle state, empty when none is recorded.
func (record *ExclusiveVolumeRecord) State() VolumeState {
	return VolumeState(record.Value(KeyObservedVolumeState(record.VolumeName)))
}

// Node returns the node the volume is recorded attached to, empty when none.
func (record *ExclusiveVolumeRecord) Node() string {
	return record.Value(KeyObservedVolumeNode(record.VolumeName))
}

// HomeNode returns the node recorded as holding a node-local volume's data.
func (record *ExclusiveVolumeRecord) HomeNode() string {
	return record.Value(KeyObservedVolumeHomeNode(record.VolumeName))
}

// MigrationSource returns the node the volume was force-detached from.
func (record *ExclusiveVolumeRecord) MigrationSource() string {
	return record.Value(KeyObservedVolumeMigrationSource(record.VolumeName))
}

// MountPath returns the recorded host path, empty when none.
func (record *ExclusiveVolumeRecord) MountPath() string {
	return record.Value(KeyObservedVolumeMountPath(record.VolumeName))
}

// Locality returns the recorded locality, empty for a record written before M320.
func (record *ExclusiveVolumeRecord) Locality() VolumeLocality {
	return VolumeLocality(record.Value(KeyObservedVolumeLocality(record.VolumeName)))
}

// DataNode returns the node that holds the node-local data of this record.
func (record *ExclusiveVolumeRecord) DataNode() string {
	return VolumeDataNode(record.HomeNode(), record.Node(), record.MigrationSource())
}

// VolumeDataNode returns the node that holds a node-local volume's data: the
// home node, else the recorded attachment node, else the migration source, else
// empty (no node holds data). The recorded node comes before the migration
// source because an older agent can leave both, and the node is the later
// attach (M320 design decision 3). The agent, the storage controller and the
// scheduler all use it, so they cannot disagree.
func VolumeDataNode(homeNode string, attachmentNode string, migrationSource string) string {
	switch {
	case homeNode != "":
		return homeNode
	case attachmentNode != "":
		return attachmentNode
	default:
		return migrationSource
	}
}

// IsNetworkLocality reports whether a recorded locality says the data is
// reachable from every node. An absent or unknown value counts as node-local:
// unknown is the unsafe case (M320 design decision 4).
func IsNetworkLocality(locality VolumeLocality) bool {
	return locality == VolumeLocalityNetwork
}

// ExclusiveVolumeAttachment is what an agent records for one exclusive attach.
type ExclusiveVolumeAttachment struct {
	NodeID        string         // NodeID is the node the volume is attached to.
	InstanceID    string         // InstanceID is the instance that mounts it.
	MountPath     string         // MountPath is the host path the provider returned.
	UsedBytes     int64          // UsedBytes is the provider's usage figure; 0 when unknown.
	CapacityBytes int64          // CapacityBytes is the provider's capacity figure; 0 when unknown.
	Locality      VolumeLocality // Locality is the provider's locality, from NodeLocal().
}

// BuildVolumeAttachTransaction returns the compares and operations of the one
// transaction that saves an attachment (M320 design decisions 1 and 3). It
// compares every key of ExclusiveVolumeRecordKeys at the revision read (0 for an
// absent key), plus guards, so any change since the read fails it. It puts the
// whole attachment, the home node only for a node-local volume that has none,
// and deletes the migration source when one is recorded.
func BuildVolumeAttachTransaction(record *ExclusiveVolumeRecord, attachment ExclusiveVolumeAttachment, guards []store.Compare) ([]store.Compare, []store.Op) {
	volumeName := record.VolumeName
	compares := make([]store.Compare, 0, len(ExclusiveVolumeRecordKeys(volumeName))+len(guards))
	for _, key := range ExclusiveVolumeRecordKeys(volumeName) {
		compares = append(compares, store.Compare{Key: key, Revision: record.Revision(key)})
	}
	compares = append(compares, guards...)
	puts := []struct{ key, value string }{
		{KeyObservedVolume(volumeName), ""},
		{KeyObservedVolumeState(volumeName), string(VolumeAttached)},
		{KeyObservedVolumeSize(volumeName), record.Value(KeyObservedVolumeSize(volumeName))},
		{KeyObservedVolumeNode(volumeName), attachment.NodeID},
		{KeyObservedVolumeInstance(volumeName), attachment.InstanceID},
		{KeyObservedVolumeMountPath(volumeName), attachment.MountPath},
		{KeyObservedVolumeLocality(volumeName), string(attachment.Locality)},
	}
	if attachment.UsedBytes > 0 {
		puts = append(puts, struct{ key, value string }{KeyObservedVolumeUsedBytes(volumeName), strconv.FormatInt(attachment.UsedBytes, 10)})
	}
	if attachment.CapacityBytes > 0 {
		puts = append(puts, struct{ key, value string }{KeyObservedVolumeCapacityBytes(volumeName), strconv.FormatInt(attachment.CapacityBytes, 10)})
	}
	if !IsNetworkLocality(attachment.Locality) && !record.Has(KeyObservedVolumeHomeNode(volumeName)) {
		puts = append(puts, struct{ key, value string }{KeyObservedVolumeHomeNode(volumeName), attachment.NodeID})
	}
	operations := make([]store.Op, 0, len(puts)+1)
	for _, put := range puts {
		operations = append(operations, store.Op{Type: store.OpPut, Key: put.key, Value: []byte(put.value)})
	}
	if record.Has(KeyObservedVolumeMigrationSource(volumeName)) {
		operations = append(operations, store.Op{Type: store.OpDelete, Key: KeyObservedVolumeMigrationSource(volumeName)})
	}
	return compares, operations
}

// BuildVolumeRepairTransaction returns the compares and operations that
// restore a missing home node (node-local only) and a missing locality on a
// record attached to nodeID (M320 design decision 7). The compares are the home
// node and locality at the revisions read, the state and node at theirs, and the
// guards. The last result is false when the record needs nothing.
func BuildVolumeRepairTransaction(record *ExclusiveVolumeRecord, nodeID string, locality VolumeLocality, guards []store.Compare) ([]store.Compare, []store.Op, bool) {
	volumeName := record.VolumeName
	homeNodeKey, localityKey := KeyObservedVolumeHomeNode(volumeName), KeyObservedVolumeLocality(volumeName)
	var operations []store.Op
	if !IsNetworkLocality(locality) && !record.Has(homeNodeKey) {
		operations = append(operations, store.Op{Type: store.OpPut, Key: homeNodeKey, Value: []byte(nodeID)})
	}
	if !record.Has(localityKey) {
		operations = append(operations, store.Op{Type: store.OpPut, Key: localityKey, Value: []byte(locality)})
	}
	if len(operations) == 0 {
		return nil, nil, false
	}
	compares := []store.Compare{
		{Key: homeNodeKey, Revision: record.Revision(homeNodeKey)},
		{Key: localityKey, Revision: record.Revision(localityKey)},
		{Key: KeyObservedVolumeState(volumeName), Revision: record.Revision(KeyObservedVolumeState(volumeName))},
		{Key: KeyObservedVolumeNode(volumeName), Revision: record.Revision(KeyObservedVolumeNode(volumeName))},
	}
	return append(compares, guards...), operations, true
}
