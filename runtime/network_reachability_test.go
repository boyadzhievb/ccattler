// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_reachability_test.go checks that an instance keeps its hardware address with its IP address, and that
// after a reclaim no process starts until the container's network answered (M367).
package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// recordOf is the instance's network record.
func (machine *fakeMachine) recordOf(t *testing.T, instanceID string) networkRecord {
	t.Helper()
	record, recorded, readError := machine.newRuntime().readRecord(instanceID)
	if !recorded || readError != nil {
		t.Fatalf("record of %s: recorded %v, %v", instanceID, recorded, readError)
	}
	return record
}

// restart ends the instance's process and starts it again, which must succeed.
func (machine *fakeMachine) restart(t *testing.T, containerdRuntime *ContainerdRuntime, instanceID string) {
	t.Helper()
	machine.exit(instanceID)
	mustStart(t, containerdRuntime, instanceID)
}

// assertIdentity fails unless the instance's interface and record have the address and the MAC.
func (machine *fakeMachine) assertIdentity(t *testing.T, instanceID string, address string, hardwareAddress string) {
	t.Helper()
	record := machine.recordOf(t, instanceID)
	if got := machine.addressOf(t, instanceID); got != address || record.Address != address {
		t.Errorf("%s has %s, record %s, want %s", instanceID, got, record.Address, address)
	}
	if got := machine.hardwareOf(instanceID); got != hardwareAddress || record.HardwareAddress != hardwareAddress {
		t.Errorf("%s has MAC %s, record %q, want %s", instanceID, got, record.HardwareAddress, hardwareAddress)
	}
}

// captureWarnings collects the warnings logged until the test ends.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	warnings := &bytes.Buffer{}
	earlierLogger := logging.Default()
	logging.SetDefault(logging.New(warnings, logging.LevelWarn, logging.FormatJSON))
	t.Cleanup(func() { logging.SetDefault(earlierLogger) })
	return warnings
}

// editRecord changes the record's file as text.
func (machine *fakeMachine) editRecord(t *testing.T, instanceID string, old string, replacement string) {
	t.Helper()
	path := machine.newRuntime().recordPath(instanceID)
	content, readError := os.ReadFile(path) // #nosec G304 — the test's own directory
	mustSucceed(t, readError)
	if !strings.Contains(string(content), old) {
		t.Fatalf("record %s has no %s", content, old)
	}
	mustWrite(t, path, strings.Replace(string(content), old, replacement, 1))
}

// TestInstanceKeepsHardwareAddress: spec container-network, "An instance keeps its hardware address with its
// IP address" (M367).
func TestInstanceKeepsHardwareAddress(t *testing.T) {
	started := func(t *testing.T) (*fakeMachine, *ContainerdRuntime, string, string) {
		t.Helper()
		machine := newFakeMachine(t)
		containerdRuntime := machine.newRuntime()
		mustStart(t, containerdRuntime, "web-a")
		address, hardwareAddress := machine.addressOf(t, "web-a"), machine.hardwareOf("web-a")
		machine.assertIdentity(t, "web-a", address, hardwareAddress)
		return machine, containerdRuntime, address, hardwareAddress
	}
	t.Run("restart", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := started(t)
		for range 2 {
			machine.restart(t, containerdRuntime, "web-a")
			machine.assertIdentity(t, "web-a", address, hardwareAddress)
		}
	})
	t.Run("other_agent_process", func(t *testing.T) {
		machine, _, address, hardwareAddress := started(t)
		machine.removeContainerOf("web-a")
		mustStart(t, machine.newRuntime(), "web-a")
		machine.assertIdentity(t, "web-a", address, hardwareAddress)
		machine.powerOff()
		afterReboot := machine.newRuntime()
		_, listError := afterReboot.List(context.Background()) // as the agent does, which finds the old container
		mustSucceed(t, listError)
		mustStart(t, afterReboot, "web-a")
		machine.assertIdentity(t, "web-a", address, hardwareAddress)
	})
	t.Run("earlier_record", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := started(t)
		machine.editRecord(t, "web-a", `,"hardware_address":"`+hardwareAddress+`"`, "")
		machine.restart(t, containerdRuntime, "web-a")
		assigned := machine.hardwareOf("web-a")
		if assigned == hardwareAddress {
			t.Fatalf("the record had no MAC and %s was asked for", assigned)
		}
		machine.assertIdentity(t, "web-a", address, assigned)
		machine.restart(t, containerdRuntime, "web-a")
		machine.assertIdentity(t, "web-a", address, assigned)
	})
	t.Run("unusable_record", func(t *testing.T) {
		for _, unusable := range []string{"nonsense", "01:00:5e:00:00:01", "02:00:00:00:00:00:00:09"} {
			machine, containerdRuntime, address, hardwareAddress := started(t)
			machine.editRecord(t, "web-a", hardwareAddress, unusable)
			machine.restart(t, containerdRuntime, "web-a")
			if requested := machine.requested[len(machine.requested)-1]; requested != "" {
				t.Errorf("%s: %q was asked for", unusable, requested)
			}
			machine.assertIdentity(t, "web-a", address, machine.hardwareOf("web-a"))
		}
	})
	t.Run("plugin_ignores_it", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := started(t)
		machine.ignoresMAC = true
		warnings := captureWarnings(t)
		machine.restart(t, containerdRuntime, "web-a")
		assigned := machine.hardwareOf("web-a")
		machine.assertIdentity(t, "web-a", address, assigned)
		lines := strings.Count(warnings.String(), "\n")
		if lines != 1 || !strings.Contains(warnings.String(), hardwareAddress) || !strings.Contains(warnings.String(), assigned) {
			t.Errorf("want one warning naming %s and %s, got %q", hardwareAddress, assigned, warnings.String())
		}
	})
	t.Run("new_address", func(t *testing.T) {
		machine, _, previous, hardwareAddress := started(t)
		machine.removeContainerOf("web-a")
		containerdRuntime := machine.changeRange("10.100.2.")
		mustStart(t, containerdRuntime, "web-a")
		if requested := machine.requested[len(machine.requested)-1]; requested != "" {
			t.Errorf("%q was asked for with a new address", requested)
		}
		assigned := machine.hardwareOf("web-a")
		if address := machine.addressOf(t, "web-a"); address == previous || assigned == hardwareAddress {
			t.Fatalf("address %s, MAC %s: not new", address, assigned)
		}
		machine.assertIdentity(t, "web-a", machine.addressOf(t, "web-a"), assigned)
		if len(machine.dials) != 0 {
			t.Errorf("a new address was checked: %v", machine.dials)
		}
	})
}

// waitsUnanswered starts the instance and fails unless it waits because its address does not answer.
func (machine *fakeMachine) waitsUnanswered(t *testing.T, ctx context.Context, containerdRuntime *ContainerdRuntime,
	instanceID string, address string) {
	t.Helper()
	tasks := machine.countSteps("task")
	var startError *StartError
	startFailure := containerdRuntime.Start(ctx, networkTestSpec(instanceID))
	if !errors.As(startFailure, &startError) || startError.PreviousContainer != PreviousNetworkNotReleased ||
		startError.ProcessFailed || startError.UnansweredAddress != address || !strings.Contains(startError.Reason, address) ||
		!strings.Contains(startError.Reason, "does not answer") || strings.Contains(startError.Reason, "not released") {
		t.Fatalf("start error %+v, want waiting because %s does not answer", startError, address)
	}
	if made := tasks(); made != 0 {
		t.Errorf("%d process(es) were made", made)
	}
	assertHolds(t, machine, instanceID, keptAddress...)
}

// countSteps counts the runs of a step from now; it replaces the machine's step hook.
func (machine *fakeMachine) countSteps(name string) func() int {
	count := 0
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.onStep = func(step string) {
		if step == name {
			count++
		}
	}
	return func() int { return count }
}

// TestStartNeedsReachableAddress: spec container-network, "Recovery needs proof that the container can be
// reached" (M367).
func TestStartNeedsReachableAddress(t *testing.T) {
	exited := func(t *testing.T) (*fakeMachine, *ContainerdRuntime, string, string) {
		t.Helper()
		machine := newFakeMachine(t)
		containerdRuntime := machine.newRuntime()
		mustStart(t, containerdRuntime, "web-a")
		if len(machine.dials) != 0 {
			t.Fatalf("a first start was checked: %v", machine.dials)
		}
		address, hardwareAddress := machine.addressOf(t, "web-a"), machine.hardwareOf("web-a")
		machine.exit("web-a")
		return machine, containerdRuntime, address, hardwareAddress
	}
	t.Run("answers", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := exited(t)
		lockFree := false
		machine.onDial = func() {
			limited, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if unlock, lockError := containerdRuntime.lockAddresses(limited); lockError == nil {
				lockFree = true
				unlock()
			}
		}
		for _, answer := range []error{nil, syscall.ECONNREFUSED} {
			machine.dialError = answer
			mustStart(t, containerdRuntime, "web-a")
			machine.exit("web-a")
		}
		machine.dialError = nil
		mustStart(t, containerdRuntime, "web-a")
		assertHolds(t, machine, "web-a", runningHoldings...)
		machine.assertIdentity(t, "web-a", address, hardwareAddress)
		if !slices.Contains(machine.dials, address) || !lockFree {
			t.Errorf("dials %v, address lock free during the check: %v", machine.dials, lockFree)
		}
	})
	t.Run("no_answer", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := exited(t)
		machine.setDialError(context.DeadlineExceeded)
		began := time.Now()
		machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
		if taken := time.Since(began); taken > fakeReachabilityTimeout+2*time.Second {
			t.Errorf("the check took %v", taken)
		}
		if record := machine.recordOf(t, "web-a"); record.HardwareAddress != hardwareAddress || record.NeverRan {
			t.Errorf("record %+v", record.recordedAddress)
		}
		adds := machine.Adds("web-a")
		machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
		if machine.Adds("web-a") != adds {
			t.Error("tried again within the pause")
		}
		mustStart(t, containerdRuntime, "web-b") // the waiting instance holds up no other
		for range 6 {
			machine.advance(networkRetryMaxDelay)
			machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
			adds++
			if machine.Adds("web-a") != adds {
				t.Fatalf("%d attempts, want %d: not tried after the pause", machine.Adds("web-a"), adds)
			}
		}
	})
	t.Run("charges_the_cycle", func(t *testing.T) {
		machine, containerdRuntime, address, _ := exited(t)
		machine.setDialError(context.DeadlineExceeded)
		containerdRuntime.releaseBudget = fakeReachabilityTimeout
		machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
		var startError *StartError
		if !errors.As(containerdRuntime.Start(context.Background(), networkTestSpec("web-b")), &startError) ||
			startError.Reason != errNetworkBudgetSpent.Error() {
			t.Fatalf("start error %+v, want the cycle's time used up", startError)
		}
		containerdRuntime.SweepNetworkLeftovers(context.Background(), nil) // the cycle ends
		mustStart(t, containerdRuntime, "web-b")
	})
	t.Run("inconclusive", func(t *testing.T) {
		for name, failure := range map[string]error{
			"no route": syscall.EHOSTUNREACH, "no network": syscall.ENETUNREACH, "other": errors.New("socket: too many open files"),
		} {
			t.Run(name, func(t *testing.T) {
				machine, containerdRuntime, address, _ := exited(t)
				machine.setDialError(failure)
				machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
			})
		}
		t.Run("cancelled", func(t *testing.T) {
			machine, containerdRuntime, address, _ := exited(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			machine.onDial = cancel
			containerdRuntime.reachabilityTimeout = time.Minute
			began := time.Now()
			var startError *StartError
			if !errors.As(containerdRuntime.Start(ctx, networkTestSpec("web-a")), &startError) ||
				startError.UnansweredAddress != address || startError.ProcessFailed {
				t.Fatalf("start error %+v, want waiting", startError)
			}
			if taken := time.Since(began); taken > 5*time.Second {
				t.Errorf("a cancelled check took %v", taken)
			}
		})
	})
	t.Run("answers_later", func(t *testing.T) {
		machine, containerdRuntime, address, hardwareAddress := exited(t)
		machine.setDialError(context.DeadlineExceeded)
		machine.waitsUnanswered(t, context.Background(), containerdRuntime, "web-a", address)
		machine.onStep = nil
		machine.setDialError(nil)
		machine.advance(networkRetryMaxDelay)
		mustStart(t, containerdRuntime, "web-a")
		machine.assertIdentity(t, "web-a", address, hardwareAddress)
		if state := containerdRuntime.sweeper.allocations["web-a"]; state != nil {
			t.Errorf("a success left the pause: %+v", state)
		}
	})
}

// TestStaleNeighbourEntryIsRemoved: the node has another MAC for the address; the entry of exactly this address
// goes, and the check reaches the new container (M367 D4).
func TestStaleNeighbourEntryIsRemoved(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	address := machine.addressOf(t, "web-a")
	machine.neighbours[address] = "02:ff:ff:ff:ff:ff"
	machine.neighbours["10.100.1.200"] = fakeVethMAC
	machine.restart(t, containerdRuntime, "web-a")
	if !slices.Contains(machine.log, "neighbour-del "+address) || machine.neighbours[address] != machine.hardwareOf("web-a") {
		t.Errorf("entry %s, log %v", machine.neighbours[address], machine.log)
	}
	if machine.neighbours["10.100.1.200"] != fakeVethMAC {
		t.Error("another address's entry is gone")
	}
}
