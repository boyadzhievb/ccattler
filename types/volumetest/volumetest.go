// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package volumetest is test support: it writes a whole volume record in one
// transaction, which no production code does since M326 (every production write
// of a record is a conditional transaction, types/volume_record.go). Only tests
// import it, as only tests import store/etcdtest; production builds never link it
// (go list -deps ./cmd/... shows no types/volumetest). It is untagged on purpose, so that
// its importers stay in the ordinary `go test ./...` run; volumetest_guard_test.go enforces
// that no production file imports it and no release executable depends on it.
package volumetest

import (
	"context"
	"fmt"
	"strconv"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// WriteObservedVolume writes a volume's observed state as flat key-value pairs
// under the observed/volume/ prefix, in one transaction without compares: every
// key is saved or none (M320).
func WriteObservedVolume(ctx context.Context, stateStore store.StateStore, volume types.Volume) error {
	puts := []struct{ key, val string }{
		{types.KeyObservedVolume(volume.Name), ""},
		{types.KeyObservedVolumeState(volume.Name), string(volume.State)},
		{types.KeyObservedVolumeSize(volume.Name), volume.Size},
	}
	if volume.Node != "" {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeNode(volume.Name), volume.Node})
	}
	if volume.Instance != "" {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeInstance(volume.Name), volume.Instance})
	}
	if volume.MountPath != "" {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeMountPath(volume.Name), volume.MountPath})
	}
	if volume.MigrationSource != "" {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeMigrationSource(volume.Name), volume.MigrationSource})
	}
	if volume.UsedBytes > 0 {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeUsedBytes(volume.Name), fmt.Sprintf("%d", volume.UsedBytes)})
	}
	if volume.CapacityBytes > 0 {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeCapacityBytes(volume.Name), fmt.Sprintf("%d", volume.CapacityBytes)})
	}
	if volume.ReplicaCount > 0 {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeReplicaCount(volume.Name), strconv.Itoa(volume.ReplicaCount)})
	}
	if volume.ReplicaState != "" {
		puts = append(puts, struct{ key, val string }{types.KeyObservedVolumeReplicaState(volume.Name), string(volume.ReplicaState)})
	}
	operations := make([]store.Op, 0, len(puts))
	for _, putEntry := range puts {
		operations = append(operations, store.Op{Type: store.OpPut, Key: putEntry.key, Value: []byte(putEntry.val)})
	}
	if _, transactionError := stateStore.Transaction(ctx, nil, operations, nil); transactionError != nil {
		return fmt.Errorf("writing volume %s: %w", volume.Name, transactionError)
	}
	return nil
}
