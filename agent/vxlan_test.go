// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestVXLANInterfaceRepairs covers the state an agent stopped mid-creation
// leaves behind: the interface exists but is down (deploy run 41662762813).
func TestVXLANInterfaceRepairs(t *testing.T) {
	testCases := []struct {
		name         string
		flags        net.Flags
		mtu          int
		wantNeedsUp  bool
		wantNeedsMTU bool
	}{
		{"created but never set up", net.FlagBroadcast | net.FlagMulticast, vxlanBridgeMTU, true, false},
		{"down with default MTU", net.FlagBroadcast, 1500, true, true},
		{"up with wrong MTU", net.FlagUp | net.FlagBroadcast, 1500, false, true},
		{"correct", net.FlagUp | net.FlagBroadcast | net.FlagMulticast, vxlanBridgeMTU, false, false},
	}
	for _, testCase := range testCases {
		needsUp, needsMTU := vxlanInterfaceRepairs(testCase.flags, testCase.mtu)
		if needsUp != testCase.wantNeedsUp || needsMTU != testCase.wantNeedsMTU {
			t.Errorf("%s: got up=%v mtu=%v, want up=%v mtu=%v", testCase.name, needsUp, needsMTU, testCase.wantNeedsUp, testCase.wantNeedsMTU)
		}
	}
}

// unreadableStore is a store whose reads of one kind fail, as configured.
type unreadableStore struct {
	store.StateStore       // StateStore does the rest.
	getError         error // getError fails every Get.
	scanError        error // scanError fails the scan an allocation needs.
	refuseCommit     bool  // refuseCommit makes every allocation lose.
}

// Get fails when configured to.
func (unreadable *unreadableStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if unreadable.getError != nil {
		return nil, unreadable.getError
	}
	return unreadable.StateStore.Get(ctx, key)
}

// ScanWithRevision fails when configured to.
func (unreadable *unreadableStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	if unreadable.scanError != nil {
		return nil, unreadable.scanError
	}
	return unreadable.StateStore.ScanWithRevision(ctx, prefix)
}

// Transaction commits nothing when configured to.
func (unreadable *unreadableStore) Transaction(ctx context.Context, compares []store.Compare, success []store.Op,
	failure []store.Op) (bool, error) {
	if unreadable.refuseCommit {
		return false, nil
	}
	return unreadable.StateStore.Transaction(ctx, compares, success, failure)
}

// TestUnknownRangeChangesNothing: a range that cannot be read, understood or allocated is neither allocated over
// nor guessed; once it is read it is the one published before.
func TestUnknownRangeChangesNothing(t *testing.T) {
	const published = "10.100.7.0/24"
	key := types.KeyNetworkNodeSubnet("node-a")
	for name, fail := range map[string]func(*unreadableStore){
		"read fails":         func(unreadable *unreadableStore) { unreadable.getError = errors.New("deadline exceeded") },
		"first read fails":   func(unreadable *unreadableStore) { unreadable.getError = errors.New("deadline exceeded") },
		"unparsable":         func(unreadable *unreadableStore) { _, _ = unreadable.Put(context.Background(), key, []byte("10.1")) },
		"scan fails":         func(unreadable *unreadableStore) { unreadable.scanError = errors.New("unavailable") },
		"allocation refused": func(unreadable *unreadableStore) { unreadable.refuseCommit = true },
	} {
		t.Run(name, func(t *testing.T) {
			unreadable := &unreadableStore{StateStore: store.NewMemoryStore()}
			allocating := name == "scan fails" || name == "allocation refused" || name == "first read fails"
			if !allocating {
				_, _ = unreadable.Put(context.Background(), key, []byte(published))
			}
			fail(unreadable)
			before, _ := unreadable.StateStore.Get(context.Background(), key)
			reconciler := NewVXLANReconciler("node-a", unreadable, "", "10.100.0.0/16")
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if subnet, waitError := reconciler.AwaitSubnet(ctx, time.Millisecond); waitError == nil || subnet != "" {
				t.Fatalf("got %q, %v; want to wait until stopped", subnet, waitError)
			}
			after, _ := unreadable.StateStore.Get(context.Background(), key)
			if (before == nil) != (after == nil) || (before != nil && string(before.Value) != string(after.Value)) {
				t.Fatalf("the published range changed from %v to %v", before, after)
			}
			unreadable.getError, unreadable.scanError, unreadable.refuseCommit = nil, nil, false
			if !allocating {
				_, _ = unreadable.Put(context.Background(), key, []byte(published))
			}
			subnet, readError := reconciler.AwaitSubnet(context.Background(), time.Millisecond)
			if readError != nil || subnet == "" || (!allocating && subnet != published) {
				t.Fatalf("got %q, %v", subnet, readError)
			}
		})
	}
}
