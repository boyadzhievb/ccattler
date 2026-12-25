// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_bounds_test.go checks that allocations that fail cost bounded time and create nothing they need not,
// and that what cannot be read is never taken for absent or destroyed (M360 D12).
package runtime

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// startWaits starts the instance and fails unless it is told to wait; it returns the reason.
func startWaits(t *testing.T, containerdRuntime *ContainerdRuntime, instanceID string) string {
	t.Helper()
	var startError *StartError
	startFailure := containerdRuntime.Start(context.Background(), networkTestSpec(instanceID))
	if !errors.As(startFailure, &startError) || startError.PreviousContainer != PreviousNetworkNotReleased {
		t.Fatalf("%s: start error %v, want waiting", instanceID, startFailure)
	}
	return startError.Reason
}

// stopped starts and stops the instances: each is left with its recorded address.
func (machine *fakeMachine) stopped(t *testing.T, instanceIDs ...string) map[string]string {
	t.Helper()
	addresses := make(map[string]string)
	for _, instanceID := range instanceIDs {
		mustStart(t, machine.newRuntime(), instanceID)
		addresses[instanceID] = machine.addressOf(t, instanceID)
		mustSucceed(t, machine.newRuntime().Stop(context.Background(), instanceID))
	}
	return addresses
}

// TestHangingAllocationIsBounded: a hanging allocation costs one attempt per cycle and per ID only after its
// pause; others run, and every instance gets its own address once the plugin works.
func TestHangingAllocationIsBounded(t *testing.T) {
	machine := newFakeMachine(t)
	hanging := []string{"web-a", "web-b", "web-c"}
	addresses := machine.stopped(t, hanging...)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.allocationTimeout, containerdRuntime.releaseBudget = 200*time.Millisecond, 100*time.Millisecond
	machine.setups = map[string]int{}
	for _, instanceID := range hanging {
		machine.setupHang[instanceID] = true
	}
	cycle := func() {
		for _, instanceID := range hanging {
			startWaits(t, containerdRuntime, instanceID)
		}
		containerdRuntime.sweeper.endCycle()
	}
	cycle()
	if total := machine.setups["web-a"] + machine.setups["web-b"] + machine.setups["web-c"]; total != 1 {
		t.Fatalf("%d allocations that hang in one cycle", total)
	}
	cycle()
	if machine.setups["web-a"] != 1 {
		t.Errorf("web-a allocated %d times within its pause", machine.setups["web-a"])
	}
	cycle()
	for _, instanceID := range hanging {
		if machine.setups[instanceID] != 1 {
			t.Errorf("%s allocated %d times, want once before its pause ends", instanceID, machine.setups[instanceID])
		}
	}
	mustStart(t, containerdRuntime, "web-new")
	machine.setupHang = map[string]bool{}
	machine.advance(networkRetryMaxDelay)
	for _, instanceID := range hanging {
		mustStart(t, containerdRuntime, instanceID)
		if again := machine.addressOf(t, instanceID); again != addresses[instanceID] {
			t.Errorf("%s has %s, had %s", instanceID, again, addresses[instanceID])
		}
	}
}

// TestConflictCreatesNothing: an address seen to be taken makes the instance wait before a namespace or a
// container is made, and it starts in the first cycle in which the address is free.
func TestConflictCreatesNothing(t *testing.T) {
	machine := newFakeMachine(t)
	address := machine.stopped(t, "web-a")["web-a"]
	mustWrite(t, machine.reservationFile(address), "web-x\r\neth0")
	created := make(map[string]int)
	machine.onStep = func(step string) { created[step]++ }
	containerdRuntime := machine.newRuntime()
	for range 3 {
		startWaits(t, containerdRuntime, "web-a")
	}
	if created["namespace"]+created[beforeContainer]+created["setup"] != 0 {
		t.Errorf("made %v for an address that is taken", created)
	}
	mustSucceed(t, os.Remove(machine.reservationFile(address)))
	mustStart(t, containerdRuntime, "web-a")
}

// TestUnreadableRecordChangesNothing: a record that cannot be read or understood is neither absent nor
// replaced: the start waits and names it, and the address stays.
func TestUnreadableRecordChangesNothing(t *testing.T) {
	for name, content := range map[string]string{
		"unreadable": "", "damaged": "{half", "names another": `{"instance_id":"web-z","network":"cca-net"}`,
	} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			address := machine.stopped(t, "web-a")["web-a"]
			containerdRuntime := machine.newRuntime()
			path := containerdRuntime.recordPath("web-a")
			saved, readError := os.ReadFile(path) // #nosec G304 -- test file
			mustSucceed(t, readError)
			if name == "unreadable" {
				mustSucceed(t, os.Remove(path))
				mustSucceed(t, os.Mkdir(path, 0o700))
			} else {
				mustWrite(t, path, content)
			}
			if reason := startWaits(t, containerdRuntime, "web-a"); !strings.Contains(reason, path) {
				t.Errorf("reason %q does not name %s", reason, path)
			}
			machine.sweep(containerdRuntime)
			if holder, _, _ := strings.Cut(readText(t, machine.reservationFile(address)), "\r"); holder != "web-a" {
				t.Errorf("the reservation is held by %q", holder)
			}
			if name == "unreadable" {
				mustSucceed(t, os.Remove(path))
			} else if readText(t, path) != content {
				t.Errorf("the record was overwritten with %s", readText(t, path))
			}
			mustWrite(t, path, string(saved))
			machine.advance(networkRetryMaxDelay)
			mustStart(t, containerdRuntime, "web-a")
			if again := machine.addressOf(t, "web-a"); again != address {
				t.Errorf("web-a has %s, had %s", again, address)
			}
		})
	}
	t.Run("damaged and nothing else is reported", func(t *testing.T) {
		machine := newFakeMachine(t)
		containerdRuntime := machine.newRuntime()
		mustWrite(t, containerdRuntime.recordPath("web-a"), "{half")
		leftovers := machine.sweep(containerdRuntime)
		if leftovers.Preserved != 1 || leftovers.Entries[0].Path != containerdRuntime.recordPath("web-a") {
			t.Errorf("leftovers %+v, want the record", leftovers)
		}
		startWaits(t, containerdRuntime, "web-a")
	})
	t.Run("unreadable attachment", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.leftover("web-a")
		path := machine.attachment(fakeNetworkName, "web-a")
		mustSucceed(t, os.Remove(path))
		mustSucceed(t, os.Mkdir(path, 0o700))
		containerdRuntime := machine.newRuntime()
		if reason := startWaits(t, containerdRuntime, "web-a"); strings.Contains(reason, "no record shows") {
			t.Errorf("an unreadable attachment counts as not ours: %q", reason)
		}
		if _, statError := os.Stat(machine.namespace("web-a")); statError != nil {
			t.Error("the namespace was removed")
		}
	})
}

// readText returns the file's content.
func readText(t *testing.T, path string) string {
	t.Helper()
	content, readError := os.ReadFile(path) // #nosec G304 -- test file
	mustSucceed(t, readError)
	return string(content)
}

// TestUnreadableReservationIsNotOverwritten: a reservation that cannot be read is not a destroyed one: nothing
// is restored over it and nothing is started until it is read.
func TestUnreadableReservationIsNotOverwritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	machine := newFakeMachine(t)
	address := machine.stopped(t, "web-a")["web-a"]
	path := machine.reservationFile(address)
	mustWrite(t, path, "web-x\r\neth0")
	mustSucceed(t, os.Chmod(path, 0))
	containerdRuntime := machine.newRuntime()
	startWaits(t, containerdRuntime, "web-a")
	startWaits(t, containerdRuntime, "web-b")
	machine.sweep(containerdRuntime)
	mustSucceed(t, os.Chmod(path, 0o600))
	if content := readText(t, path); content != "web-x\r\neth0" {
		t.Errorf("the reservation was overwritten with %q", content)
	}
}
