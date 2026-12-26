// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_judgement_test.go checks which facts make an instance finished for the network sweep (M360 D16).
package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// oneKeyUnreadableStore fails to read one key.
type oneKeyUnreadableStore struct {
	store.StateStore
	key string // key is the one that cannot be read.
}

// Get fails for the key.
func (failing oneKeyUnreadableStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == failing.key {
		return nil, errors.New("the store does not answer")
	}
	return failing.StateStore.Get(ctx, key)
}

// TestInstanceJudgement: only a missing placement, or the controller's mark on an ID that does not return, is
// finished; whatever cannot be read is unknown.
func TestInstanceJudgement(t *testing.T) {
	const instanceID = "db-1"
	placement := types.KeyPlacementNodeInstance("node-1", instanceID)
	mark := types.KeyDerivedInstanceControllerStopped(instanceID)
	ordinal := types.KeyObservedInstanceOrdinal(instanceID)
	service := types.KeyObservedInstanceService(instanceID)
	count := types.KeyEffectiveServiceInstances("db")
	image := types.KeyDesiredServiceImage("db")
	stopped := map[string]string{placement: "", mark: "true"}
	stateful := map[string]string{placement: "", mark: "true", ordinal: "1", service: "db", count: "1", image: "db:1"}
	with := func(base map[string]string, key string, value string) map[string]string {
		changed := map[string]string{key: value}
		for other, kept := range base {
			if other != key {
				changed[other] = kept
			}
		}
		return changed
	}
	without := func(base map[string]string, keys ...string) map[string]string {
		changed := with(base, keys[0], "")
		for _, key := range keys {
			delete(changed, key)
		}
		return changed
	}
	cases := map[string]struct {
		facts      map[string]string
		unreadable string
		want       runtime.InstanceVerdict
	}{
		"not placed":                 {facts: map[string]string{}, want: runtime.InstanceFinished},
		"placement unreadable":       {facts: stopped, unreadable: placement, want: runtime.InstanceUnknown},
		"placed, no mark":            {facts: without(stopped, mark), want: runtime.InstanceMayRun},
		"only observed stopped":      {facts: with(without(stopped, mark), types.KeyObservedInstanceState(instanceID), "stopped"), want: runtime.InstanceMayRun},
		"only observed failed":       {facts: with(without(stopped, mark), types.KeyObservedInstanceState(instanceID), "failed"), want: runtime.InstanceMayRun},
		"mark with another value":    {facts: with(stopped, mark, "false"), want: runtime.InstanceMayRun},
		"mark unreadable":            {facts: stopped, unreadable: mark, want: runtime.InstanceUnknown},
		"incarnation unreadable":     {facts: stopped, unreadable: types.KeyDerivedInstanceIncarnation(instanceID), want: runtime.InstanceUnknown},
		"stopped":                    {facts: stopped, want: runtime.InstanceFinished},
		"stateful, returns":          {facts: with(stateful, count, "2"), want: runtime.InstanceMayRun},
		"stateful, scaled down":      {facts: stateful, want: runtime.InstanceFinished},
		"ordinal unreadable":         {facts: stateful, unreadable: ordinal, want: runtime.InstanceUnknown},
		"ordinal not a number":       {facts: with(stateful, ordinal, "x"), want: runtime.InstanceUnknown},
		"service of it unknown":      {facts: without(stateful, service), want: runtime.InstanceUnknown},
		"count unreadable":           {facts: stateful, unreadable: count, want: runtime.InstanceUnknown},
		"count not a number":         {facts: with(stateful, count, "x"), want: runtime.InstanceUnknown},
		"count missing":              {facts: without(stateful, count), want: runtime.InstanceUnknown},
		"the service is gone":        {facts: without(stateful, count, image), want: runtime.InstanceFinished},
		"declaration unreadable too": {facts: without(stateful, count, image), unreadable: image, want: runtime.InstanceUnknown},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			memory := store.NewMemoryStore()
			defer func() { _ = memory.Close() }()
			for key, value := range testCase.facts {
				if _, putError := memory.Put(context.Background(), key, []byte(value)); putError != nil {
					t.Fatal(putError)
				}
			}
			nodeAgent := New("node-1", oneKeyUnreadableStore{StateStore: memory, key: testCase.unreadable}, runtime.NewSimulatorRuntime())
			if got := nodeAgent.judgeInstance(context.Background(), instanceID).Verdict; got != testCase.want {
				t.Errorf("verdict %d, want %d", got, testCase.want)
			}
		})
	}
}
