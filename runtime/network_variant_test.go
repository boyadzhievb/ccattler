// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The release of a network and the iptables variant the node does not use (M376, design decision 10): a fake
// machine with iptables on nf_tables in use and rules left in iptables-legacy.

package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

// The ways the variant not in use can fail.
const (
	otherReadFails   = "read"   // otherReadFails refuses the listing.
	otherDeleteFails = "delete" // otherDeleteFails refuses every removal.
	otherHangs       = "hang"   // otherHangs never answers.
	// otherRemovalHangs lists and never answers a removal.
	otherRemovalHangs = "hanging removal"
)

// otherVariantBound is well above the limit of the cleanup and well below what a release may take.
const otherVariantBound = 5 * time.Second

// twoVariantMachine is a fake machine that also has iptables-legacy, which it does not use.
type twoVariantMachine struct {
	*fakeMachine
	legacy  *fakeMachine // legacy holds the rules and chains of iptables-legacy.
	tables  string       // tables stands for /proc/net/ip_tables_names.
	mutex   sync.Mutex
	fault   string   // fault is how iptables-legacy misbehaves, "" not at all.
	missing bool     // missing means iptables-legacy is not installed.
	asked   []string // asked are the commands it was given.
}

// newTwoVariantMachine returns an empty machine whose legacy nat table is there.
func newTwoVariantMachine(t *testing.T) *twoVariantMachine {
	t.Helper()
	machine := &twoVariantMachine{fakeMachine: newFakeMachine(t), legacy: newFakeMachine(t),
		tables: filepath.Join(t.TempDir(), "ip_tables_names")}
	mustWrite(t, machine.tables, "nat\n")
	return machine
}

// runtime returns the runtime of a new agent process that sees both variants.
func (machine *twoVariantMachine) runtime() *ContainerdRuntime {
	containerdRuntime := machine.newRuntime()
	containerdRuntime.host.runFirewall = machine.runBoth
	containerdRuntime.host.legacyTablesFile = machine.tables
	return containerdRuntime
}

// runBoth answers for both variants: "iptables" is the one on nf_tables.
func (machine *twoVariantMachine) runBoth(ctx context.Context, tool firewallTool, args ...string) (string, error) {
	if tool == iptablesTool && args[0] == "--version" {
		return "iptables v1.8.11 (nf_tables)\n", nil
	}
	if tool != iptablesLegacyTool {
		return machine.runFirewall(ctx, tool, args...)
	}
	machine.mutex.Lock()
	fault, missing := machine.fault, machine.missing
	machine.asked = append(machine.asked, strings.Join(args, " "))
	machine.mutex.Unlock()
	switch {
	case missing:
		return "", &exec.Error{Name: string(tool), Err: exec.ErrNotFound}
	case fault == otherHangs, fault == otherRemovalHangs && args[0] != "-S":
		<-ctx.Done()
		return "", ctx.Err()
	case fault == otherReadFails && args[0] == "-S", fault == otherDeleteFails && args[0] != "-S":
		return "", errors.New("legacy says no")
	}
	machine.legacy.mutex.Lock()
	defer machine.legacy.mutex.Unlock()
	return machine.legacy.runNAT(args)
}

// leaveRules leaves the instance's rules in iptables-legacy, as a switch of the variant does.
func (machine *twoVariantMachine) leaveRules(instanceID string) {
	machine.legacy.mutex.Lock()
	defer machine.legacy.mutex.Unlock()
	machine.legacy.addChainRules("10.100.1.9", fakeNetworkName, instanceID)
}

// assertLeft fails unless iptables-legacy holds this many rules and chains of the instance.
func (machine *twoVariantMachine) assertLeft(t *testing.T, instanceID string, want int) {
	t.Helper()
	if left := machine.legacy.rulesOf(instanceID); left != want {
		t.Errorf("iptables-legacy holds %d rules and chains of %s, want %d", left, instanceID, want)
	}
}

// timedStep runs the step, which must succeed within the limit of the cleanup.
func timedStep(t *testing.T, name string, step func() error) {
	t.Helper()
	started := time.Now()
	if stepError := step(); stepError != nil {
		t.Fatalf("%s: %v", name, stepError)
	}
	if took := time.Since(started); took > otherVariantBound {
		t.Errorf("%s took %s", name, took)
	}
}

// releaseOnce starts and stops the instance, which leaves the record of its address.
func releaseOnce(t *testing.T, machine *fakeMachine, instanceID string) {
	t.Helper()
	mustStart(t, machine.newRuntime(), instanceID)
	if stopError := machine.newRuntime().Stop(context.Background(), instanceID); stopError != nil {
		t.Fatal(stopError)
	}
}

// TestStartClearsOtherIptablesVariant: spec "Left by an earlier version or a failed removal". The rules are
// gone before the container is created when a record names the instance; without a record they stay.
func TestStartClearsOtherIptablesVariant(t *testing.T) {
	cases := map[string]struct {
		released bool // released says whether the instance ran and was released before.
		want     int  // want is how many of the two rules and chains are left.
	}{"released earlier": {true, 0}, "no record": {false, 2}}
	for name, expected := range cases {
		t.Run(name, func(t *testing.T) {
			machine := newTwoVariantMachine(t)
			if expected.released {
				releaseOnce(t, machine.fakeMachine, "web-a")
			}
			machine.leaveRules("web-a")
			leftAtCreation := -1
			machine.onStep = func(step string) {
				if step == "container" {
					leftAtCreation = machine.legacy.rulesOf("web-a")
				}
			}
			mustStart(t, machine.runtime(), "web-a")
			if leftAtCreation != expected.want {
				t.Errorf("when the container was created, %d rules and chains were left, want %d",
					leftAtCreation, expected.want)
			}
			assertHolds(t, machine.fakeMachine, "web-a", runningHoldings...)
			if !expected.released && len(machine.asked) > 0 {
				t.Errorf("without a record, iptables-legacy was run: %q", machine.asked)
			}
		})
	}
}

// TestOtherVariantMissing: spec "The other variant is not there": nothing is asked without a legacy nat table,
// a program that is not installed is silent, and both releases complete.
func TestOtherVariantMissing(t *testing.T) {
	cases := map[string]struct {
		arrange func(t *testing.T, machine *twoVariantMachine) // arrange takes something away.
		asked   bool                                           // asked says whether iptables-legacy may be run.
	}{
		"not installed": {func(_ *testing.T, machine *twoVariantMachine) { machine.missing = true }, true},
		"no nat table": {func(t *testing.T, machine *twoVariantMachine) {
			mustWrite(t, machine.tables, "filter\n")
		}, false},
	}
	for name, expected := range cases {
		t.Run(name, func(t *testing.T) {
			machine := newTwoVariantMachine(t)
			expected.arrange(t, machine)
			warnings := captureWarnings(t)
			mustStart(t, machine.runtime(), "web-a")
			timedStep(t, "stop", func() error { return machine.runtime().Stop(context.Background(), "web-a") })
			assertHolds(t, machine.fakeMachine, "web-a", keptAddress...)
			if asked := len(machine.asked) > 0; asked != expected.asked {
				t.Errorf("iptables-legacy was run: %q", machine.asked)
			}
			if warnings.Len() > 0 {
				t.Errorf("reported: %s", warnings)
			}
		})
	}
}

// TestOtherVariantFailureBlocksNothing: spec "The other variant fails": release and start succeed, the log
// names variant, instance, chain and cause, and the next release or start looks again.
func TestOtherVariantFailureBlocksNothing(t *testing.T) {
	causes := map[string]string{otherReadFails: "legacy says no", otherDeleteFails: "legacy says no",
		otherHangs: context.DeadlineExceeded.Error()}
	for fault, cause := range causes {
		for _, retry := range []string{"release", "start"} {
			t.Run(fault+"/retried by a "+retry, func(t *testing.T) {
				machine := newTwoVariantMachine(t)
				mustStart(t, machine.runtime(), "web-a")
				machine.leaveRules("web-a")
				machine.fault = fault
				warnings := captureWarnings(t)
				stop := func() error { return machine.runtime().Stop(context.Background(), "web-a") }
				start := func() error { return machine.runtime().Start(context.Background(), networkTestSpec("web-a")) }
				timedStep(t, "stop", stop)
				assertHolds(t, machine.fakeMachine, "web-a", keptAddress...)
				for _, named := range []string{"iptables-legacy", "web-a", natChainName(fakeNetworkName, "web-a"), cause} {
					if !strings.Contains(warnings.String(), named) {
						t.Errorf("the log does not name %q: %s", named, warnings)
					}
				}
				timedStep(t, "start", start)
				machine.assertLeft(t, "web-a", 2)
				if retry == "release" {
					machine.fault = ""
					timedStep(t, "stop", stop)
				} else {
					timedStep(t, "stop", stop)
					machine.fault = ""
					timedStep(t, "start", start)
				}
				machine.assertLeft(t, "web-a", 0)
			})
		}
	}
}

// TestOtherVariantNeedsProofOfAbsence: spec "Not proven to be gone": while a container of the instance exists,
// or whether one does cannot be established, nothing is removed, by a release or by a check before a start.
func TestOtherVariantNeedsProofOfAbsence(t *testing.T) {
	started := func(t *testing.T, machine *twoVariantMachine) { mustStart(t, machine.newRuntime(), "web-a") }
	released := func(t *testing.T, machine *twoVariantMachine) { releaseOnce(t, machine.fakeMachine, "web-a") }
	unreadable := func(machine *twoVariantMachine) { machine.store.add("web-other").noSpec = true }
	cases := map[string]func(t *testing.T, machine *twoVariantMachine){
		"running with its network": started,
		"a container and no network": func(t *testing.T, machine *twoVariantMachine) {
			released(t, machine)
			machine.store.add("web-a")
		},
		"no list": func(t *testing.T, machine *twoVariantMachine) {
			started(t, machine)
			machine.store.fail(failList, true)
		},
		"no list after a release": func(t *testing.T, machine *twoVariantMachine) {
			released(t, machine)
			machine.store.fail(failList, true)
		},
		"unreadable container": func(t *testing.T, machine *twoVariantMachine) {
			started(t, machine)
			unreadable(machine)
		},
		"unreadable container after a release": func(t *testing.T, machine *twoVariantMachine) {
			released(t, machine)
			unreadable(machine)
		},
		"a process in the namespace": func(t *testing.T, machine *twoVariantMachine) {
			machine.orphan(t, "web-a")
			machine.processes[machine.namespace("web-a")] = true
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			machine := newTwoVariantMachine(t)
			arrange(t, machine)
			inventory, readError := machine.runtime().readNetworkResources()
			if readError != nil || !inventory.of("web-a").owned() {
				t.Fatalf("no record names the instance (%v): the case would not test the proof of absence", readError)
			}
			machine.leaveRules("web-a")
			_ = machine.runtime().releaseNetwork(context.Background(), "web-a") // some of these are refused
			machine.assertLeft(t, "web-a", 2)
		})
	}
}

// parallelInstances is how many instances stop at once, more than one release's limit holds in a row.
const parallelInstances = 12

// stopThenStart stops all instances at once and then starts them one after another with a new agent process,
// with the production limits. It returns how long the stops and the starts took and what was not released.
func stopThenStart(t *testing.T, fault string) (time.Duration, time.Duration, int) {
	t.Helper()
	machine := newTwoVariantMachine(t)
	production := func() *ContainerdRuntime {
		containerdRuntime := machine.runtime()
		containerdRuntime.releaseTimeout = networkReleaseTimeout
		containerdRuntime.allocationTimeout = networkAllocationTimeout
		containerdRuntime.releaseBudget = networkSweepCycleBudget
		return containerdRuntime
	}
	agent := production()
	instances := make([]string, parallelInstances)
	for index := range instances {
		instances[index] = fmt.Sprintf("web-%02d", index)
		mustStart(t, agent, instances[index])
		machine.leaveRules(instances[index])
	}
	machine.fault = fault
	began := time.Now()
	var stops sync.WaitGroup
	for _, instanceID := range instances {
		stops.Add(1)
		go func() {
			defer stops.Done()
			if stopError := agent.Stop(context.Background(), instanceID); stopError != nil {
				t.Errorf("stop %s: %v", instanceID, stopError)
			}
		}()
	}
	stops.Wait()
	stopping, kept := time.Since(began), 0
	for _, instanceID := range instances {
		if _, statError := os.Stat(machine.namespace(instanceID)); statError == nil {
			kept++
		}
	}
	next := production()
	began = time.Now()
	for _, instanceID := range instances {
		if startError := next.Start(context.Background(), networkTestSpec(instanceID)); startError != nil {
			t.Errorf("start %s: %v", instanceID, startError)
		}
	}
	return stopping, time.Since(began), kept
}

// TestHangingOtherVariantHoldsUpNoParallelStop: spec "The other variant hangs while many instances stop".
func TestHangingOtherVariantHoldsUpNoParallelStop(t *testing.T) {
	_, healthyStarts, _ := stopThenStart(t, "")
	for _, fault := range []string{otherHangs, otherRemovalHangs} {
		t.Run(fault, func(t *testing.T) {
			stopping, starts, kept := stopThenStart(t, fault)
			t.Logf("stops %s, starts %s (healthy %s), not released %d", stopping, starts, healthyStarts, kept)
			if kept > 0 || stopping > networkReleaseTimeout {
				t.Errorf("%d of %d networks not released, the stops took %s", kept, parallelInstances, stopping)
			}
			if bound := healthyStarts + otherVariantCallLimit*3/2; starts > bound { // one reading, room for noise
				t.Errorf("%d starts took %s, want at most %s", parallelInstances, starts, bound)
			}
		})
	}
}

// captureLog returns what is logged from the level "info" on until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	logged := &bytes.Buffer{}
	earlierLogger := logging.Default()
	logging.SetDefault(logging.New(logged, logging.LevelInfo, logging.FormatJSON))
	t.Cleanup(func() { logging.SetDefault(earlierLogger) })
	return logged
}

// TestOtherVariantIsAskedAgainAfterAMinute: spec "Skipped for a minute". Only a variant that did not answer in
// time is skipped, for every instance, and asked again afterwards.
func TestOtherVariantIsAskedAgainAfterAMinute(t *testing.T) {
	stopped := func(t *testing.T, agent *ContainerdRuntime, instanceID string) {
		t.Helper()
		timedStep(t, "stop "+instanceID, func() error { return agent.Stop(context.Background(), instanceID) })
	}
	arrange := func(t *testing.T) (*twoVariantMachine, *ContainerdRuntime) {
		machine := newTwoVariantMachine(t)
		agent := machine.runtime()
		agent.releaseTimeout = networkReleaseTimeout // the variant's limit ends first, as in production
		for _, instanceID := range []string{"web-a", "web-b"} {
			mustStart(t, agent, instanceID)
			machine.leaveRules(instanceID)
		}
		return machine, agent
	}
	for _, fault := range []string{otherHangs, otherRemovalHangs} {
		t.Run(fault, func(t *testing.T) {
			machine, agent := arrange(t)
			logged := captureLog(t)
			machine.fault = fault
			stopped(t, agent, "web-a")
			for _, named := range []string{"does not answer", "iptables-legacy", "web-a",
				natChainName(fakeNetworkName, "web-a"), otherVariantCooldown.String()} {
				if !strings.Contains(logged.String(), named) {
					t.Errorf("the log does not name %q: %s", named, logged)
				}
			}
			machine.fault, machine.asked = "", nil // it answers again, within the minute
			logged.Reset()
			machine.advance(otherVariantCooldown - time.Second)
			stopped(t, agent, "web-b")
			mustStart(t, agent, "web-a")
			if len(machine.asked) > 0 {
				t.Errorf("asked during the minute: %q", machine.asked)
			}
			for _, named := range []string{"is skipped", "iptables-legacy", "web-b",
				natChainName(fakeNetworkName, "web-b")} {
				if !strings.Contains(logged.String(), named) {
					t.Errorf("the log does not name %q: %s", named, logged)
				}
			}
			machine.assertLeft(t, "web-b", 2)
			machine.advance(2 * time.Second)
			stopped(t, agent, "web-a")
			mustStart(t, agent, "web-b")
			machine.assertLeft(t, "web-a", 0)
			machine.assertLeft(t, "web-b", 0)
		})
	}
	t.Run("an ordinary failure", func(t *testing.T) {
		machine, agent := arrange(t)
		machine.fault = otherReadFails
		stopped(t, agent, "web-a")
		machine.fault = ""
		stopped(t, agent, "web-b")
		machine.assertLeft(t, "web-b", 0)
	})
	t.Run("the caller gave up", func(t *testing.T) {
		machine, agent := arrange(t)
		stopped(t, machine.newRuntime(), "web-a")
		machine.fault = otherHangs
		ctx, cancel := context.WithTimeout(context.Background(), otherVariantCallLimit/4)
		defer cancel()
		_ = agent.releaseNetwork(ctx, "web-a")
		machine.fault = ""
		stopped(t, agent, "web-b")
		machine.assertLeft(t, "web-b", 0)
	})
}

// TestReleaseProofBothCallers: the release and the cleanup of the variant not in use refuse the same states
// with the same errors, through one helper.
func TestReleaseProofBothCallers(t *testing.T) {
	releaseErrorOf := func(containerdRuntime *ContainerdRuntime) error {
		return containerdRuntime.releaseUnderLock(context.Background(), "web-a", releaseNetworkOnly, true)
	}
	cleanupErrorOf := func(containerdRuntime *ContainerdRuntime) error {
		return containerdRuntime.clearReleasedUnderLock(context.Background(), "web-a")
	}
	var damaged *damagedRecordError
	var unproven *unprovenNetworkError
	cases := map[string]struct {
		arrange func(t *testing.T, machine *twoVariantMachine) // arrange makes the state from a running instance.
		refused func(error) bool                               // refused says whether this is the expected answer.
	}{
		"damaged record": {func(t *testing.T, machine *twoVariantMachine) {
			machine.editRecord(t, "web-a", "{", "nonsense")
		}, func(err error) bool { return errors.As(err, &damaged) }},
		"nothing at all": {func(t *testing.T, machine *twoVariantMachine) {
			if removeError := os.Remove(machine.newRuntime().recordPath("web-a")); removeError != nil {
				t.Fatal(removeError)
			}
			machine.removeContainerOf("web-a")
			machine.powerOff()
			for _, directory := range []string{"networks/" + fakeNetworkName, "results"} {
				if removeError := os.RemoveAll(filepath.Join(machine.root, directory)); removeError != nil {
					t.Fatal(removeError)
				}
			}
		}, func(err error) bool { return err == nil }},
		"no record": {func(t *testing.T, machine *twoVariantMachine) {
			machine.removeContainerOf("web-a")
			if removeError := os.Remove(machine.newRuntime().recordPath("web-a")); removeError != nil {
				t.Fatal(removeError)
			}
			if removeError := os.RemoveAll(filepath.Join(machine.root, "results")); removeError != nil {
				t.Fatal(removeError)
			}
		}, func(err error) bool { return errors.As(err, &unproven) }},
		"container exists": {func(*testing.T, *twoVariantMachine) {},
			func(err error) bool { return errors.Is(err, errContainerExists) }},
		"unknown state": {func(_ *testing.T, machine *twoVariantMachine) { machine.store.fail(failList, true) },
			func(err error) bool { return err != nil && strings.Contains(err.Error(), "is unknown") }},
	}
	callers := map[string]func(*ContainerdRuntime) error{"release": releaseErrorOf, "cleanup": cleanupErrorOf}
	for name, expected := range cases {
		for caller, call := range callers {
			t.Run(name+"/"+caller, func(t *testing.T) {
				machine := newTwoVariantMachine(t)
				mustStart(t, machine.runtime(), "web-a")
				machine.leaveRules("web-a")
				expected.arrange(t, machine)
				if refusal := call(machine.runtime()); !expected.refused(refusal) {
					t.Errorf("answered %v", refusal)
				}
				machine.assertLeft(t, "web-a", 2)
			})
		}
	}
}

// TestOtherVariantCleanupDoesNotWaitForTheLock: spec "The other variant fails": while another start holds the
// network lock, a start loses at most the limit of one reading; the rules stay, nothing is skipped afterwards.
func TestOtherVariantCleanupDoesNotWaitForTheLock(t *testing.T) {
	machine := newTwoVariantMachine(t)
	releaseOnce(t, machine.fakeMachine, "web-a")
	machine.leaveRules("web-a")
	agent := machine.runtime()
	agent.releaseTimeout = networkReleaseTimeout
	unlock, lockError := lockNetwork(context.Background(), agent.host.lockDirectory, false) // another start
	if lockError != nil {
		t.Fatal(lockError)
	}
	defer unlock()
	warnings := captureWarnings(t)
	began := time.Now()
	mustStart(t, agent, "web-a")
	if took := time.Since(began); took > otherVariantCallLimit*2 {
		t.Errorf("the start took %s", took)
	}
	machine.assertLeft(t, "web-a", 2)
	for _, named := range []string{"looked for again", "iptables-legacy", "web-a",
		natChainName(fakeNetworkName, "web-a"), "is held"} {
		if !strings.Contains(warnings.String(), named) {
			t.Errorf("the log does not name %q: %s", named, warnings)
		}
	}
	if _, skipped := agent.otherPause.running(machine.now()); skipped {
		t.Error("a held lock made the variant skipped")
	}
	unlock()
	machine.restart(t, agent, "web-a")
	machine.assertLeft(t, "web-a", 0)
}
