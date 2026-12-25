// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"context"
	"fmt"
	"sort"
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

// ReadVolumeRecords reads every volume's record under observed/volume/ in one snapshot, in volume-name order.
// A shared volume's attachment keys are part of its record (see AttachmentInstancesOnNode). A failed read is an error,
// never an empty list: the teardown stops on it (M326 decision 4).
func ReadVolumeRecords(ctx context.Context, stateStore store.StateStore) ([]*ExclusiveVolumeRecord, error) {
	scanResult, scanError := stateStore.ScanPrefixesAtOneRevision(ctx, []string{ScanObservedVolumes})
	if scanError != nil {
		return nil, fmt.Errorf("reading the volume records: %w", scanError)
	}
	recordsByName := make(map[string]*ExclusiveVolumeRecord)
	for _, fact := range scanResult.Facts {
		volumeName, _, _ := strings.Cut(strings.TrimPrefix(fact.Key, ScanObservedVolumes), "/")
		if !strings.HasPrefix(fact.Key, ScanObservedVolumes) || volumeName == "" {
			continue
		}
		record, known := recordsByName[volumeName]
		if !known {
			record = &ExclusiveVolumeRecord{VolumeName: volumeName, facts: make(map[string]store.Fact)}
			recordsByName[volumeName] = record
		}
		record.facts[fact.Key] = fact
	}
	volumeNames := make([]string, 0, len(recordsByName))
	for volumeName := range recordsByName {
		volumeNames = append(volumeNames, volumeName)
	}
	sort.Strings(volumeNames)
	records := make([]*ExclusiveVolumeRecord, 0, len(volumeNames))
	for _, volumeName := range volumeNames {
		records = append(records, recordsByName[volumeName])
	}
	return records, nil
}

// AttachmentInstancesOnNode returns, in sorted order, the instances that hold a shared attachment key of this
// volume on the node.
func (record *ExclusiveVolumeRecord) AttachmentInstancesOnNode(nodeID string) []string {
	prefix := ScanObservedVolumeNodeAttachments(record.VolumeName, nodeID)
	var instanceIDs []string
	for key := range record.facts {
		if strings.HasPrefix(key, prefix) {
			instanceIDs = append(instanceIDs, strings.TrimPrefix(key, prefix))
		}
	}
	sort.Strings(instanceIDs)
	return instanceIDs
}

// value returns the value stored at key, empty when the key is absent.
func (record *ExclusiveVolumeRecord) value(key string) string {
	return string(record.facts[key].Value)
}

// has reports whether the key exists in the record.
func (record *ExclusiveVolumeRecord) has(key string) bool {
	_, exists := record.facts[key]
	return exists
}

// revision returns the revision the key was read at, 0 when it is absent.
func (record *ExclusiveVolumeRecord) revision(key string) int64 {
	return record.facts[key].Revision
}

// State returns the recorded lifecycle state, empty when none is recorded.
func (record *ExclusiveVolumeRecord) State() VolumeState {
	return VolumeState(record.value(KeyObservedVolumeState(record.VolumeName)))
}

// Node returns the node the volume is recorded attached to, empty when none.
func (record *ExclusiveVolumeRecord) Node() string {
	return record.value(KeyObservedVolumeNode(record.VolumeName))
}

// Instance returns the instance the record names as its claimant, empty when
// none is recorded (a released volume names no instance).
func (record *ExclusiveVolumeRecord) Instance() string {
	return record.value(KeyObservedVolumeInstance(record.VolumeName))
}

// Locality returns the recorded locality, empty when none is recorded.
func (record *ExclusiveVolumeRecord) Locality() VolumeLocality {
	return VolumeLocality(record.value(KeyObservedVolumeLocality(record.VolumeName)))
}

// homeNode returns the node recorded as holding a node-local volume's data.
func (record *ExclusiveVolumeRecord) homeNode() string {
	return record.value(KeyObservedVolumeHomeNode(record.VolumeName))
}

// migrationSource returns the node the volume was force-detached from.
func (record *ExclusiveVolumeRecord) migrationSource() string {
	return record.value(KeyObservedVolumeMigrationSource(record.VolumeName))
}

// MountPath returns the recorded host path, empty when none.
func (record *ExclusiveVolumeRecord) MountPath() string {
	return record.value(KeyObservedVolumeMountPath(record.VolumeName))
}

// DataNode returns the node that holds the node-local data of this record.
func (record *ExclusiveVolumeRecord) DataNode() string {
	return VolumeDataNode(record.homeNode(), record.Node(), record.migrationSource())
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
	compares := append(recordCompares(record), guards...)
	puts := []struct{ key, value string }{
		{KeyObservedVolume(volumeName), ""},
		{KeyObservedVolumeState(volumeName), string(VolumeAttached)},
		{KeyObservedVolumeSize(volumeName), record.value(KeyObservedVolumeSize(volumeName))},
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
	if !IsNetworkLocality(attachment.Locality) && !record.has(KeyObservedVolumeHomeNode(volumeName)) {
		puts = append(puts, struct{ key, value string }{KeyObservedVolumeHomeNode(volumeName), attachment.NodeID})
	}
	operations := make([]store.Op, 0, len(puts)+1)
	for _, put := range puts {
		operations = append(operations, store.Op{Type: store.OpPut, Key: put.key, Value: []byte(put.value)})
	}
	if record.has(KeyObservedVolumeMigrationSource(volumeName)) {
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
	if !IsNetworkLocality(locality) && !record.has(homeNodeKey) {
		operations = append(operations, store.Op{Type: store.OpPut, Key: homeNodeKey, Value: []byte(nodeID)})
	}
	if !record.has(localityKey) {
		operations = append(operations, store.Op{Type: store.OpPut, Key: localityKey, Value: []byte(locality)})
	}
	if len(operations) == 0 {
		return nil, nil, false
	}
	compares := []store.Compare{
		{Key: homeNodeKey, Revision: record.revision(homeNodeKey)},
		{Key: localityKey, Revision: record.revision(localityKey)},
		{Key: KeyObservedVolumeState(volumeName), Revision: record.revision(KeyObservedVolumeState(volumeName))},
		{Key: KeyObservedVolumeNode(volumeName), Revision: record.revision(KeyObservedVolumeNode(volumeName))},
	}
	return append(compares, guards...), operations, true
}

// recordCompares returns one compare per key of the record at the revision read (0 for an absent key).
func recordCompares(record *ExclusiveVolumeRecord) []store.Compare {
	keys := ExclusiveVolumeRecordKeys(record.VolumeName)
	compares := make([]store.Compare, 0, len(keys)+2)
	for _, key := range keys {
		compares = append(compares, store.Compare{Key: key, Revision: record.revision(key)})
	}
	return compares
}

// BuildVolumeReleaseTransaction returns the compares and operation that save state detaching on a record
// attached to this node, keeping node and instance (M326 decision 6, step 1). It compares every record key at
// the revision read, so a changed record refuses it.
func BuildVolumeReleaseTransaction(record *ExclusiveVolumeRecord) ([]store.Compare, []store.Op) {
	return recordCompares(record), []store.Op{
		{Type: store.OpPut, Key: KeyObservedVolumeState(record.VolumeName), Value: []byte(VolumeDetaching)},
	}
}

// BuildVolumeReleaseFinalizeTransaction returns the compares and operations that finish a release: state
// available and the instance deleted; node, host path, home node and locality stay (M326 decision 6, step 6).
// It compares every record key at the revisions of the fresh read.
func BuildVolumeReleaseFinalizeTransaction(record *ExclusiveVolumeRecord) ([]store.Compare, []store.Op) {
	return recordCompares(record), []store.Op{
		{Type: store.OpPut, Key: KeyObservedVolumeState(record.VolumeName), Value: []byte(VolumeAvailable)},
		{Type: store.OpDelete, Key: KeyObservedVolumeInstance(record.VolumeName)},
	}
}

// BuildVolumeHandOverTransaction returns the compares and operations that hand the record to another
// instance placed on this node: state attached and the target instance. Besides the record it compares the
// target's placement and its service's declaration of the volume at the revisions read (M326 decision 5).
// The last result is false when either revision is 0: the target is then not known to qualify, so no
// hand-over exists.
func BuildVolumeHandOverTransaction(record *ExclusiveVolumeRecord, nodeID string, targetInstanceID string, placementRevision int64,
	declarationKey string, declarationRevision int64) ([]store.Compare, []store.Op, bool) {
	if placementRevision <= 0 || declarationRevision <= 0 {
		return nil, nil, false
	}
	compares := append(recordCompares(record),
		store.Compare{Key: KeyPlacementNodeInstance(nodeID, targetInstanceID), Revision: placementRevision},
		store.Compare{Key: declarationKey, Revision: declarationRevision})
	return compares, []store.Op{
		{Type: store.OpPut, Key: KeyObservedVolumeState(record.VolumeName), Value: []byte(VolumeAttached)},
		{Type: store.OpPut, Key: KeyObservedVolumeInstance(record.VolumeName), Value: []byte(targetInstanceID)},
	}, true
}
