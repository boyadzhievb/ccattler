// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_turns_test.go checks who is tried when some allocations or releases hang: those that have not failed
// come first, and no failed one is passed over for ever (M360 D11).
package runtime

import (
	"context"
	"testing"
	"time"
)

// turnCycle is the time one cycle of an agent takes in these tests: longer than the first pauses.
const turnCycle = 30 * time.Second

// TestHealthyInstancesAreNotStarved: with three instances whose plugin call hangs, asked first, four others run
// within four cycles with their own addresses, and every hanging one is tried and later tried again.
func TestHealthyInstancesAreNotStarved(t *testing.T) {
	hanging, healthy := []string{"web-a", "web-b", "web-c"}, []string{"web-d", "web-e", "web-f", "web-g"}
	all := append(append([]string{}, hanging...), healthy...)
	for _, operation := range []string{"add", "delete"} {
		t.Run(operation, func(t *testing.T) {
			machine := newFakeMachine(t)
			addresses := make(map[string]string)
			for _, instanceID := range all {
				mustStart(t, machine.newRuntime(), instanceID)
				addresses[instanceID] = machine.addressOf(t, instanceID)
				if operation == "add" {
					mustSucceed(t, machine.newRuntime().Stop(context.Background(), instanceID))
				} else {
					machine.removeContainerOf(instanceID) // its network is left to release
				}
			}
			containerdRuntime := machine.newRuntime()
			containerdRuntime.allocationTimeout, containerdRuntime.releaseTimeout = 100*time.Millisecond, 100*time.Millisecond
			containerdRuntime.releaseBudget = 50 * time.Millisecond
			for _, instanceID := range hanging {
				if operation == "add" {
					machine.setupHang[instanceID] = true
				} else {
					machine.BreakPlugin(instanceID, true)
				}
			}
			calls := func(instanceID string) int {
				if operation == "add" {
					return machine.setups[instanceID]
				}
				return machine.deletes(instanceID)
			}
			machine.setups = map[string]int{}
			running := make(map[string]bool)
			cycle := func() {
				for _, instanceID := range all {
					if !running[instanceID] {
						running[instanceID] = containerdRuntime.Start(context.Background(), networkTestSpec(instanceID)) == nil
					}
				}
				containerdRuntime.sweeper.endCycle()
				machine.advance(turnCycle)
			}
			for range 4 {
				cycle()
			}
			for _, instanceID := range healthy {
				if !running[instanceID] || machine.addressOf(t, instanceID) != addresses[instanceID] {
					t.Errorf("%s does not run with its address after 4 cycles", instanceID)
				}
			}
			for _, instanceID := range hanging {
				if calls(instanceID) == 0 {
					t.Errorf("%s was never tried", instanceID)
				}
			}
			for range 12 {
				cycle()
			}
			for _, instanceID := range hanging {
				if calls(instanceID) < 2 {
					t.Errorf("%s was tried %d times, want to be tried again", instanceID, calls(instanceID))
				}
			}
		})
	}
	t.Run("sweep", func(t *testing.T) {
		machine := newFakeMachine(t)
		for _, instanceID := range all {
			machine.orphan(t, instanceID)
		}
		containerdRuntime := machine.newRuntime()
		containerdRuntime.releaseTimeout, containerdRuntime.releaseBudget = 100*time.Millisecond, 50*time.Millisecond
		for _, instanceID := range hanging {
			machine.BreakPlugin(instanceID, true)
		}
		cycle := func() {
			containerdRuntime.SweepNetworkLeftovers(context.Background(), map[string]bool{})
			machine.advance(turnCycle)
		}
		for range 3 { // two readings a minute apart, then the queue is worked
			cycle()
		}
		for range 4 {
			cycle()
		}
		for _, instanceID := range healthy {
			if held := machine.holds(instanceID); len(held) != 0 {
				t.Errorf("%s still holds %v", instanceID, held)
			}
		}
		for range 12 {
			cycle()
		}
		for _, instanceID := range hanging {
			if machine.deletes(instanceID) < 2 {
				t.Errorf("%s was tried %d times, want to be tried again", instanceID, machine.deletes(instanceID))
			}
		}
	})
}
