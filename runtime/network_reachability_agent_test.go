// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_reachability_agent_test.go drives an address that does not answer through the agent and the
// controllers (M367): the instance waits and nothing replaces it.
package runtime_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/types"
)

// TestUnreachableRestartIsNotReplaced: spec container-network, "No answer". A stateful instance whose restarted
// container does not answer stays pending with the reason, keeps its ID and address, and is not replaced.
func TestUnreachableRestartIsNotReplaced(t *testing.T) {
	cluster := newNetworkCluster(t)
	nodeFailure := controllers.NewNodeFailureController()
	cluster.controllers = append(cluster.controllers, nodeFailure, controllers.NewRolloutController())
	cluster.deploy(t, "db", "2", true)
	cluster.until(t, "both run", func() bool { return cluster.running("db-0") && cluster.running("db-1") })
	address := cluster.machine.Address("db-0")
	placement := cluster.value(types.KeyPlacementInstance("db-0"))
	cluster.machine.Silence(true)
	cluster.put(t, types.KeyObservedInstanceState("db-0"), string(types.InstanceStopped)) // what cca restart writes
	reason := func() string { return cluster.value(types.KeyObservedInstanceStatusReason("db-0")) }
	cluster.until(t, "db-0 says why it waits", func() bool { return strings.Contains(reason(), "does not answer") })
	adds := cluster.machine.Adds("db-0")
	incarnation := cluster.value(types.KeyDerivedInstanceIncarnation("db-0")) // cca restart itself may count one
	for cycle := range 40 {
		cluster.machine.Advance(time.Minute)
		cluster.step(t)
		if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstancePending) {
			t.Fatalf("cycle %s: db-0 is %q", strconv.Itoa(cycle), state)
		}
		if !strings.Contains(reason(), address[0]) || strings.Contains(reason(), "not released") {
			t.Fatalf("cycle %d: reason %q", cycle, reason())
		}
	}
	if cluster.machine.Adds("db-0") <= adds {
		t.Error("db-0 is not tried again")
	}
	instances := cluster.instances(t)
	slices.Sort(instances)
	if !slices.Equal(instances, []string{"db-0=pending", "db-1=running"}) || len(cluster.failed) > 0 {
		t.Errorf("instances %v, ever failed %v", instances, cluster.failed)
	}
	if !slices.Equal(cluster.machine.Address("db-0"), address) ||
		cluster.value(types.KeyDerivedInstanceIncarnation("db-0")) != incarnation ||
		cluster.value(types.KeyPlacementInstance("db-0")) != placement {
		t.Errorf("db-0 changed: address %v", cluster.machine.Address("db-0"))
	}
	cluster.deploy(t, "web", "1", false) // another instance starts meanwhile
	cluster.until(t, "web runs", func() bool {
		return slices.ContainsFunc(cluster.instances(t), func(instance string) bool {
			return !strings.HasPrefix(instance, "db-") && strings.HasSuffix(instance, "=running")
		})
	})
	cluster.machine.Silence(false)
	cluster.until(t, "db-0 runs again", func() bool {
		cluster.machine.Advance(time.Minute)
		return cluster.running("db-0")
	})
	if !slices.Equal(cluster.machine.Address("db-0"), address) {
		t.Errorf("db-0 has %v, was %v", cluster.machine.Address("db-0"), address)
	}
}

// TestEnabledNodeRespectsNetworkSafeguards: spec node-drain with M367: after a drain the enabled node's instance
// waits while its network does not answer, keeps its ID and address, and is not replaced (M368 D3).
func TestEnabledNodeRespectsNetworkSafeguards(t *testing.T) {
	cluster := newNetworkCluster(t)
	cluster.controllers = append(cluster.controllers, controllers.NewDrainController())
	cluster.deploy(t, "db", "1", true)
	cluster.until(t, "it runs", func() bool { return cluster.running("db-0") })
	address := cluster.machine.Address("db-0")
	placement := cluster.value(types.KeyPlacementInstance("db-0"))
	mark := types.KeyDerivedNodeDrainEvict(networkNodeID, "db-0")
	cluster.put(t, types.KeyDesiredNodeAdministrativeState(networkNodeID), string(types.NodeAdministrativeDraining))
	cluster.until(t, "db-0 is evicted", func() bool {
		return cluster.value(mark) != "" && !cluster.running("db-0") &&
			cluster.value(types.KeyObservedInstanceState("db-0")) == string(types.InstancePending)
	})
	cluster.steps(t)
	cluster.machine.Silence(true)
	adds := cluster.machine.Adds("db-0")

	if deleteError := cluster.store.Delete(t.Context(), types.KeyDesiredNodeAdministrativeState(networkNodeID)); deleteError != nil {
		t.Fatal(deleteError)
	}

	reason := func() string { return cluster.value(types.KeyObservedInstanceStatusReason("db-0")) }
	cluster.until(t, "db-0 says why it waits", func() bool { return strings.Contains(reason(), "does not answer") })
	cluster.steps(t)
	if cluster.value(mark) != "" {
		t.Error("the mark is still there")
	}
	if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstancePending) {
		t.Errorf("db-0 is %q", state)
	}
	if instances := cluster.instances(t); !slices.Equal(instances, []string{"db-0=pending"}) || len(cluster.failed) > 0 {
		t.Errorf("instances %v, ever failed %v", instances, cluster.failed)
	}
	if cluster.machine.Adds("db-0") <= adds || !strings.Contains(reason(), address[0]) ||
		cluster.value(types.KeyPlacementInstance("db-0")) != placement {
		t.Errorf("db-0 was not tried at its address again: reason %q", reason())
	}
	cluster.machine.Silence(false)
	cluster.until(t, "db-0 runs again", func() bool {
		cluster.machine.Advance(time.Minute)
		return cluster.running("db-0")
	})
	if !slices.Equal(cluster.machine.Address("db-0"), address) {
		t.Errorf("db-0 has %v, was %v", cluster.machine.Address("db-0"), address)
	}
}
