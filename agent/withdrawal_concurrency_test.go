// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// slowStoreDelay is how long every call of a slowStore takes.
const slowStoreDelay = 50 * time.Millisecond

// slowStore answers each call after slowStoreDelay and, as a stand-in for the endpoint controller, removes an
// instance's endpoint as soon as a write made it pending.
type slowStore struct {
	store.StateStore
	mutex     *sync.Mutex          // mutex guards the fields below.
	pendingAt map[string]time.Time // pendingAt is when each instance became pending.
	removedAt *time.Time           // removedAt is when the last endpoint was removed.
}

// Get reads after the delay.
func (slow slowStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if waitError := slow.delay(ctx); waitError != nil {
		return nil, waitError
	}
	return slow.StateStore.Get(ctx, key)
}

// Scan scans after the delay.
func (slow slowStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if waitError := slow.delay(ctx); waitError != nil {
		return nil, waitError
	}
	return slow.StateStore.Scan(ctx, prefix)
}

// Transaction commits after the delay and follows a pending state with the removal of the endpoint.
func (slow slowStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	if waitError := slow.delay(ctx); waitError != nil {
		return false, waitError
	}
	swapped, transactionError := slow.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	if !swapped || transactionError != nil {
		return swapped, transactionError
	}
	for _, change := range onSuccess {
		if string(change.Value) != string(types.InstancePending) {
			continue
		}
		instanceID := strings.Split(strings.TrimPrefix(change.Key, types.ScanObservedInstances), "/")[0]
		slow.mutex.Lock()
		slow.pendingAt[instanceID] = time.Now()
		if slow.Delete(ctx, types.KeyEndpoint("db", instanceID, restartPort)) == nil {
			*slow.removedAt = time.Now()
		}
		slow.mutex.Unlock()
	}
	return swapped, nil
}

// delay waits slowStoreDelay, or ends with the context.
func (slow slowStore) delay(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(slowStoreDelay):
		return nil
	}
}

// slowNode returns an agent on a slow store with count running instances placed on it; those for which
// endpointed says so have an endpoint.
func slowNode(t *testing.T, count int, endpointed func(index int) bool) (*Agent, slowStore) {
	t.Helper()
	memory := store.NewMemoryStore()
	t.Cleanup(func() { _ = memory.Close() })
	for index := range count {
		instanceID := fmt.Sprintf("instance-%03d", index)
		facts := map[string]string{
			types.KeyPlacementNodeInstance("node-1", instanceID): instanceID,
			types.KeyObservedInstanceState(instanceID):           string(types.InstanceRunning),
		}
		if endpointed(index) {
			facts[types.KeyEndpoint("db", instanceID, restartPort)] = "10.100.1.1"
		}
		for key, value := range facts {
			if _, putError := memory.Put(context.Background(), key, []byte(value)); putError != nil {
				t.Fatal(putError)
			}
		}
	}
	slow := slowStore{StateStore: memory, mutex: &sync.Mutex{}, pendingAt: map[string]time.Time{}, removedAt: new(time.Time)}
	return &Agent{nodeID: "node-1", store: slow, instanceFacts: instanceFactWriter{factStore: slow, nodeID: "node-1"}}, slow
}

// TestStoppingAgentWithdrawalKeepsSettleTime: with 100 instances and 50 ms per store call, all are pending, and
// the full settle time passes after the last endpoint, within the withdrawal limit.
func TestStoppingAgentWithdrawalKeepsSettleTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logged bytes.Buffer
		previous := logging.Default()
		logging.SetDefault(logging.New(&logged, logging.LevelWarn, logging.FormatHuman))
		defer logging.SetDefault(previous)
		nodeAgent, slow := slowNode(t, 100, func(int) bool { return true })
		began := time.Now()

		nodeAgent.withdrawFromService(context.Background())

		if len(slow.pendingAt) != 100 {
			t.Errorf("%d instances are pending, want 100", len(slow.pendingAt))
		}
		if settled := time.Since(*slow.removedAt); settled < endpointRemovalSettleTime {
			t.Errorf("returned %s after the last endpoint, want %s", settled, endpointRemovalSettleTime)
		}
		if elapsed := time.Since(began); elapsed >= agentStopWithdrawalLimit || logged.Len() != 0 {
			t.Errorf("took %s, logged %q; want less than %s and nothing", elapsed, logged.String(), agentStopWithdrawalLimit)
		}
	})
}

// TestStoppingAgentWithdrawalTakesEndpointedFirst: instances with an endpoint are recorded before the others,
// also when their IDs sort last.
func TestStoppingAgentWithdrawalTakesEndpointedFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count, firstEndpointed = 60, 55
		nodeAgent, slow := slowNode(t, count, func(index int) bool { return index >= firstEndpointed })

		nodeAgent.withdrawFromService(context.Background())

		var lastEndpointed, firstOther time.Time
		for index := range count {
			recorded, isRecorded := slow.pendingAt[fmt.Sprintf("instance-%03d", index)]
			switch {
			case !isRecorded:
				t.Fatalf("instance %d is not pending when the withdrawal has returned", index)
			case index >= firstEndpointed && recorded.After(lastEndpointed):
				lastEndpointed = recorded
			case index < firstEndpointed && (firstOther.IsZero() || recorded.Before(firstOther)):
				firstOther = recorded
			}
		}
		if lastEndpointed.After(firstOther) {
			t.Errorf("the last endpointed one was recorded %s after another", lastEndpointed.Sub(firstOther))
		}
	})
}

// TestFirstCycleWithdrawsMissingContainersInTime: a first cycle records 100 instances without a container at a
// slow store in a few rounds, not one after another; a later cycle keeps the order one at a time.
func TestFirstCycleWithdrawsMissingContainersInTime(t *testing.T) {
	for name, testCase := range map[string]struct {
		recorded bool          // recorded says that a first pass has already succeeded.
		limit    time.Duration // limit is the longest the pass may take.
		atLeast  time.Duration // atLeast is the shortest it takes.
	}{
		"first": {limit: 3 * time.Second},
		"later": {recorded: true, limit: time.Minute, atLeast: 20 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				nodeAgent, slow := slowNode(t, 100, func(int) bool { return false })
				nodeAgent.containerlessRecorded = testCase.recorded
				view := cycleView{incarnations: map[string]instanceIncarnation{}}
				for index := range 100 {
					view.incarnations[fmt.Sprintf("instance-%03d", index)] = instanceIncarnation{}
				}
				began := time.Now()

				nodeAgent.recordMissingContainers(context.Background(), view, nil)

				if elapsed := time.Since(began); elapsed > testCase.limit || elapsed < testCase.atLeast {
					t.Errorf("the pass took %s, want between %s and %s", elapsed, testCase.atLeast, testCase.limit)
				}
				if len(slow.pendingAt) != 100 || !nodeAgent.containerlessRecorded {
					t.Errorf("%d pending, containerlessRecorded %v", len(slow.pendingAt), nodeAgent.containerlessRecorded)
				}
			})
		})
	}
}
