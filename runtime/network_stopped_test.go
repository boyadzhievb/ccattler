// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_stopped_test.go drives the release of the addresses of instances that will not run again, through the
// agent and the controllers (M360 D16).
package runtime_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// sweepGap is longer than the time between two readings of the machine.
const sweepGap = 61 * time.Second

// minutes runs steps a reading apart.
func (cluster *networkCluster) minutes(t *testing.T, count int) {
	t.Helper()
	for range count {
		cluster.machine.Advance(sweepGap)
		cluster.step(t)
	}
}

// instancesOf returns the service's instances with their states.
func (cluster *networkCluster) instancesOf(t *testing.T, service string) map[string]string {
	t.Helper()
	states := map[string]string{}
	for _, entry := range cluster.instances(t) {
		instanceID, state, _ := strings.Cut(entry, "=")
		if cluster.value(types.KeyObservedInstanceService(instanceID)) == service {
			states[instanceID] = state
		}
	}
	return states
}

// TestReplacedInstancesFreeTheirAddresses: a service whose instances keep failing, more of them than the range has
// addresses, with their placements still there, leaves addresses for another service.
func TestReplacedInstancesFreeTheirAddresses(t *testing.T) {
	const replicas, addresses = 4, 20 // addresses is what the node's range holds
	cluster := newNetworkCluster(t)
	cluster.machine.LimitAddresses(addresses)
	cluster.deploy(t, "noisy", strconv.Itoa(replicas), false)
	replaced := map[string]bool{}
	for stalled := 0; len(replaced) <= addresses+replicas && stalled < 6; stalled++ {
		cluster.steps(t)
		for instanceID, state := range cluster.instancesOf(t, "noisy") {
			if state == string(types.InstanceRunning) && !replaced[instanceID] {
				replaced[instanceID], stalled = true, 0
				cluster.put(t, "observed/instance/"+instanceID+"/probe/startup", "failed") // the probe scheduler's
			}
		}
		cluster.minutes(t, 1)
	}
	if len(replaced) <= addresses {
		t.Errorf("only %d instances of noisy ever ran", len(replaced))
	}
	cluster.deploy(t, "victim", "1", false)
	cluster.until(t, "victim runs", func() bool {
		cluster.machine.Advance(sweepGap)
		for instanceID := range cluster.instancesOf(t, "victim") {
			return cluster.running(instanceID)
		}
		return false
	})
	cluster.minutes(t, 20)
	reserved := 0
	for instanceID := range replaced {
		reserved += len(cluster.machine.Address(instanceID))
		if cluster.value(types.KeyPlacementInstance(instanceID)) == "" {
			t.Fatalf("%s has no placement: the test shows nothing", instanceID)
		}
	}
	if reserved > replicas {
		t.Errorf("replaced instances still hold %d addresses", reserved)
	}
}

// TestStoppedForGoodFreesAddress: the controller's mark frees the address of a placed instance, after two
// readings; an observed state alone does not.
func TestStoppedForGoodFreesAddress(t *testing.T) {
	cluster := newNetworkCluster(t)
	instanceID := cluster.runOne(t)
	cluster.controllers = nil
	cluster.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstanceFailed))
	cluster.minutes(t, 6)
	if len(cluster.machine.Address(instanceID)) != 1 {
		t.Fatalf("an observed state freed the address: %v", cluster.machine.Holds(instanceID))
	}
	cluster.put(t, types.KeyDerivedInstanceControllerStopped(instanceID), "true")
	cluster.minutes(t, 6)
	if held := cluster.machine.Holds(instanceID); len(held) != 0 {
		t.Errorf("stopped for good, still holds %v", held)
	}
}
