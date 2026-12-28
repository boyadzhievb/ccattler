// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_proof_test.go checks the proof that a container never ran, and the order in which releases and
// allocations have their turns (M360 D16, D17).
package runtime

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// TestOnlyANeverRunContainerFreesItsAddress: a start that fails before the task's start is called frees the
// address at once; one that fails at or after that call keeps it, also with no container left.
func TestOnlyANeverRunContainerFreesItsAddress(t *testing.T) {
	for step, freed := range map[string]bool{"container": true, "setup": true, "task": true, "task-start": false} {
		t.Run(step, func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.refuses = map[string]bool{step: true}
			if startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")); startError == nil {
				t.Fatal("the start did not fail")
			}
			want := 1
			if freed {
				want = 0
			}
			if reserved := machine.reservations("web-a"); len(reserved) != want {
				t.Errorf("reserved after the failed start: %v, want %d; holds %v", reserved, want, machine.holds("web-a"))
			}
			if freed {
				assertHolds(t, machine, "web-a")
			}
		})
	}
	t.Run("reclaimed after a crash", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.dies = "task" // allocated, the task never started
		func() {
			defer func() { _ = recover() }()
			_ = machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
		}()
		address := machine.addressOf(t, "web-a")
		machine.removeContainerOf("web-a")
		machine.refuses = map[string]bool{"task": true}
		if startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")); startError == nil {
			t.Fatal("the start did not fail")
		}
		if reserved := machine.reservations("web-a"); !slices.Equal(reserved, []string{address}) {
			t.Errorf("a kept address got the proof again: reserved %v, want %s", reserved, address)
		}
	})
	t.Run("an older reservation", func(t *testing.T) {
		machine := newFakeMachine(t)
		containerdRuntime := machine.newRuntime()
		mustSucceed(t, containerdRuntime.writeNetworkRecord("web-a", recordedAddress{}))
		_, reserveError := machine.reserve(fakeNetworkName, "web-a\r\neth0", "")
		mustSucceed(t, reserveError)
		mustSucceed(t, machine.createNamespace(machine.namespace("web-a")))
		if _, setupError := containerdRuntime.setUpNetwork(context.Background(), context.Background(), "web-a", machine.namespace("web-a")); setupError == nil {
			t.Fatal("the allocator did not refuse a second reservation")
		}
		if record, _, _ := containerdRuntime.readRecord("web-a"); record.NeverRan {
			t.Error("a reservation from before the allocation got the proof")
		}
	})
	t.Run("kept address", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustStart(t, machine.newRuntime(), "web-a")
		address := machine.addressOf(t, "web-a")
		machine.removeContainerOf("web-a")
		machine.refuses = map[string]bool{"task": true}
		if startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")); startError == nil {
			t.Fatal("the start did not fail")
		}
		if reserved := machine.reservations("web-a"); !slices.Equal(reserved, []string{address}) {
			t.Errorf("an instance that had run holds %v after a failed restart, want %s", reserved, address)
		}
	})
}

// TestNoTaskStartsWithoutWithdrawingTheProof: when the record cannot be read or written just before the task's
// start, the task is not started.
func TestNoTaskStartsWithoutWithdrawingTheProof(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, containerdRuntime *ContainerdRuntime){
		"record cannot be read": func(t *testing.T, containerdRuntime *ContainerdRuntime) {
			mustSucceed(t, os.Remove(containerdRuntime.recordPath("web-a")))
			mustSucceed(t, os.Mkdir(containerdRuntime.recordPath("web-a"), 0o700))
		},
		"record cannot be written": func(t *testing.T, containerdRuntime *ContainerdRuntime) {
			mustSucceed(t, os.Chmod(containerdRuntime.host.recordDirectory, 0o500))           // #nosec G302 -- test directory
			t.Cleanup(func() { _ = os.Chmod(containerdRuntime.host.recordDirectory, 0o700) }) // #nosec G302
		},
	} {
		t.Run(name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root writes into any directory")
			}
			machine := newFakeMachine(t)
			containerdRuntime := machine.newRuntime()
			started := false
			machine.onStep = func(step string) {
				switch step {
				case "task":
					spoil(t, containerdRuntime)
				case "task-start":
					started = true
				}
			}
			startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
			if started || startError == nil {
				t.Errorf("task started %v, start error %v", started, startError)
			}
			if left := len(machine.store.containers); left != 0 {
				t.Errorf("%d containers with a created task are left", left)
			}
			if reserved := machine.reservations("web-a"); name == "record cannot be written" && len(reserved) != 0 {
				t.Errorf("never ran, still reserved: %v", reserved)
			}
		})
	}
}

// TestReadingGapCountsFromTheEnd: a second reading 60 s after the start of a slow first one is too early.
func TestReadingGapCountsFromTheEnd(t *testing.T) {
	machine := newFakeMachine(t)
	machine.orphan(t, "web-a")
	containerdRuntime := machine.newRuntime()
	scripted := &judged{judgements: []InstanceJudgement{finished}, before: func(call int) {
		if call == 1 {
			machine.advance(8 * time.Second)
		}
	}}
	containerdRuntime.SweepNetworkLeftovers(context.Background(), scripted.judge)
	machine.sweepAfter(containerdRuntime, 53*time.Second, scripted) // 61 s after the start, 53 after the end
	if len(machine.reservations("web-a")) != 1 {
		t.Errorf("released by readings less than 60 s apart, %d judgements", scripted.calls)
	}
	machine.sweepAfter(containerdRuntime, 8*time.Second, scripted)
	assertHolds(t, machine, "web-a")
}

// TestHangingAllocationsDoNotStarveReleases: with more hanging allocations than the sweep releases per cycle, the
// network of a gone instance is released after each had at most one more turn, and is named as waiting until then.
func TestHangingAllocationsDoNotStarveReleases(t *testing.T) {
	machine := newFakeMachine(t)
	machine.orphan(t, "zz-gone")
	containerdRuntime := machine.newRuntime()
	containerdRuntime.releaseBudget, containerdRuntime.allocationTimeout = 50*time.Millisecond, 60*time.Millisecond
	hanging := make([]string, networkSweepReleaseLimit+3)
	machine.setupHang = map[string]bool{}
	for index := range hanging {
		hanging[index] = "hang-" + strconv.Itoa(index)
		machine.setupHang[hanging[index]] = true
	}
	turnsAtSecondReading := map[string]int{}
	for cycle := range 20 {
		for _, instanceID := range hanging {
			_ = containerdRuntime.Start(context.Background(), networkTestSpec(instanceID))
		}
		leftovers := machine.sweepOnce(containerdRuntime, hanging...)
		if slices.ContainsFunc(leftovers.Entries, func(entry types.NetworkLeftover) bool {
			return strings.HasPrefix(entry.Name, "hang-") && entry.Reason == waitingReason
		}) {
			t.Errorf("cycle %d: a placed instance that waits for its start is a leftover: %+v", cycle, leftovers.Entries)
		}
		if len(machine.holds("zz-gone")) == 0 {
			for _, instanceID := range hanging {
				if extra := machine.setups[instanceID] - turnsAtSecondReading[instanceID]; extra > 1 {
					t.Errorf("%s had %d more turns before the release", instanceID, extra)
				}
			}
			return
		}
		if cycle < 2 { // two readings a minute apart come first
			for _, instanceID := range hanging {
				turnsAtSecondReading[instanceID] = machine.setups[instanceID]
			}
		} else if !slices.ContainsFunc(leftovers.Entries, func(entry types.NetworkLeftover) bool {
			return entry.Name == "zz-gone" && strings.Contains(entry.Reason, "waits")
		}) {
			t.Errorf("cycle %d: zz-gone is not named as waiting: %+v", cycle, leftovers.Entries)
		}
		machine.advance(turnCycle)
	}
	t.Errorf("zz-gone is never released: %v", machine.holds("zz-gone"))
}

// judged answers with these judgements in turn, then with the last one again, and counts the calls.
type judged struct {
	judgements []InstanceJudgement // judgements are the answers to come.
	calls      int                 // calls counts the answers given.
	before     func(call int)      // before runs before a call is answered.
}

// judge answers the next judgement.
func (scripted *judged) judge(context.Context, string) InstanceJudgement {
	scripted.calls++
	if scripted.before != nil {
		scripted.before(scripted.calls)
	}
	return scripted.judgements[min(scripted.calls, len(scripted.judgements))-1]
}

// The judgements of the tests.
var (
	finished = InstanceJudgement{Verdict: InstanceFinished, Incarnation: 1}
	unknown  = InstanceJudgement{}
	mayRun   = InstanceJudgement{Verdict: InstanceMayRun, Incarnation: 1}
	again    = InstanceJudgement{Verdict: InstanceFinished, Incarnation: 2}
)

// sweepAfter runs one sweep after the pause.
func (machine *fakeMachine) sweepAfter(containerdRuntime *ContainerdRuntime, pause time.Duration, scripted *judged) {
	machine.advance(pause)
	containerdRuntime.SweepNetworkLeftovers(context.Background(), scripted.judge)
}

// TestAddressIsKeptUntilStoppedForGood: the address is released only after two readings at least 60 s apart and a
// check just before the release agree that the same incarnation is finished.
func TestAddressIsKeptUntilStoppedForGood(t *testing.T) {
	const minute = time.Minute + time.Second
	for name, sequence := range map[string][]InstanceJudgement{
		"only one reading":                   {finished},
		"unknown in the first reading":       {unknown, finished},
		"unknown in the second reading":      {finished, unknown},
		"unknown in the last check":          {finished, finished, unknown},
		"mark removed before the release":    {finished, finished, mayRun},
		"created again between the readings": {finished, again},
		"created again before the release":   {finished, finished, again},
	} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.orphan(t, "web-a")
			address := machine.addressOf(t, "web-a")
			containerdRuntime := machine.newRuntime()
			scripted := &judged{judgements: sequence}
			readings := 2
			if name == "only one reading" {
				readings = 1
			}
			for range readings {
				machine.sweepAfter(containerdRuntime, minute, scripted)
			}
			if reserved := machine.reservations("web-a"); !slices.Equal(reserved, []string{address}) {
				t.Errorf("reserved %v after %d calls, want %s", reserved, scripted.calls, address)
			}
		})
	}
	t.Run("readings less than 60 s apart", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.orphan(t, "web-a")
		containerdRuntime := machine.newRuntime()
		scripted := &judged{judgements: []InstanceJudgement{finished}}
		machine.sweepAfter(containerdRuntime, minute, scripted)
		machine.sweepAfter(containerdRuntime, 59*time.Second, scripted)
		if len(machine.reservations("web-a")) != 1 || scripted.calls != 1 {
			t.Errorf("released after %d judgements", scripted.calls)
		}
		machine.sweepAfter(containerdRuntime, 2*time.Second, scripted)
		assertHolds(t, machine, "web-a")
		if scripted.calls != 3 {
			t.Errorf("%d judgements, want two readings and the check", scripted.calls)
		}
	})
	t.Run("two new readings after a refused check", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.orphan(t, "web-a")
		containerdRuntime := machine.newRuntime()
		scripted := &judged{judgements: []InstanceJudgement{finished, finished, mayRun, finished}}
		for range 2 {
			machine.sweepAfter(containerdRuntime, minute, scripted)
		}
		machine.sweepAfter(containerdRuntime, minute, scripted) // one new reading only
		if len(machine.reservations("web-a")) != 1 {
			t.Error("released after one reading")
		}
		machine.sweepAfter(containerdRuntime, minute, scripted)
		assertHolds(t, machine, "web-a")
	})
}

// releaseWith runs the two readings and the release, with a step before the last check.
func releaseWith(t *testing.T, machine *fakeMachine, beforeCheck func()) *ContainerdRuntime {
	t.Helper()
	containerdRuntime := machine.newRuntime()
	scripted := &judged{judgements: []InstanceJudgement{finished}, before: func(call int) {
		if call == 3 {
			beforeCheck()
		}
	}}
	for range 2 {
		machine.sweepAfter(containerdRuntime, time.Minute+time.Second, scripted)
	}
	return containerdRuntime
}

// TestStartAgainstAddressRelease: a start of the ID between the last check and the release, or waiting for the
// lock during it, ends with a reservation of its own.
func TestStartAgainstAddressRelease(t *testing.T) {
	machine := newFakeMachine(t)
	machine.orphan(t, "web-a")
	started := make(chan error, 1)
	releaseWith(t, machine, func() {
		go func() { started <- machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")) }()
		select {
		case startError := <-started:
			started <- startError
			t.Errorf("the start did not wait for the release: %v", startError)
		case <-time.After(100 * time.Millisecond):
		}
	})
	mustSucceed(t, <-started)
	assertHolds(t, machine, "web-a", runningHoldings...)
}

// TestAddressReleaseSurvivesAgentDeath: an agent that dies between any two steps leaves the instance's next agent
// able to start it, or to release what it held.
func TestAddressReleaseSurvivesAgentDeath(t *testing.T) {
	for _, step := range []string{beforeContainer, "container", "setup", "task", "task-start", "delete", "remove-namespace"} {
		for _, next := range []string{"starts again", "is finished"} {
			t.Run(step+" then "+next, func(t *testing.T) {
				machine := newFakeMachine(t)
				machine.dies = step
				func() {
					defer func() { _ = recover() }()
					_ = machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
					if machine.dies != "" { // a step of the release
						machine.removeContainerOf("web-a")
						machine.sweep(machine.newRuntime())
					}
				}()
				if machine.dies != "" {
					t.Fatalf("the agent never reached %s", step)
				}
				if next == "starts again" {
					machine.removeContainerOf("web-a")
					mustStart(t, machine.newRuntime(), "web-a")
					assertHolds(t, machine, "web-a", runningHoldings...)
					return
				}
				machine.removeContainerOf("web-a")
				machine.sweep(machine.newRuntime())
				assertHolds(t, machine, "web-a")
			})
		}
	}
}

// TestHangingLastCheckReleasesNothing: a last check that does not answer releases nothing and ends.
func TestHangingLastCheckReleasesNothing(t *testing.T) {
	machine := newFakeMachine(t)
	machine.orphan(t, "web-a")
	containerdRuntime := machine.newRuntime()
	calls := 0
	judge := func(ctx context.Context, _ string) InstanceJudgement {
		if calls++; calls > 2 {
			<-ctx.Done()
		}
		return finished
	}
	for range 2 {
		machine.advance(time.Minute + time.Second)
		containerdRuntime.SweepNetworkLeftovers(context.Background(), judge)
	}
	if len(machine.reservations("web-a")) != 1 {
		t.Error("released without an answer")
	}
}
