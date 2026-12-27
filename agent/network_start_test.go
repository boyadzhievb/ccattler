// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// startHeldInit runs an agent whose one instance has an init step that does not end.
func startHeldInit(t *testing.T) *startFixture {
	t.Helper()
	fixture := newStartFixture(t, startLongWait)
	fixture.runtime.release = make(chan struct{})
	fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)
	return fixture
}

// TestServiceAddressesWhileInitStepIsHeld: spec node-network, "Init step held in the first cycle".
func TestServiceAddressesWhileInitStepIsHeld(t *testing.T) {
	fixture := startHeldInit(t)
	waitFor(t, startTestLimit, "the init step to run", func() bool { return fixture.events.position("init:migrate") >= 0 })

	waitFor(t, startTestLimit, "the service address to be programmed while the init step runs", func() bool {
		return slices.Equal(fixture.programmedBackends(), []string{startRemoteIP})
	})
	if fixture.isRunning("app-1") {
		t.Fatal("setup: the init step was not held")
	}
}

// TestServiceAddressesFollowChangesWhileInitStepIsHeld: spec node-network, "Backend changes meanwhile".
func TestServiceAddressesFollowChangesWhileInitStepIsHeld(t *testing.T) {
	cases := map[string]struct {
		change func(*testing.T, *startFixture) // change alters the backends of the service.
		want   []string                        // want are the backends afterwards.
	}{
		"another backend": {func(t *testing.T, fixture *startFixture) {
			fixture.addRemoteBackend(t, "web-other", startOtherIP)
		}, []string{startRemoteIP, startOtherIP}},
		"a node with a backend falls silent": {func(t *testing.T, fixture *startFixture) {
			fixture.put(t, types.KeyLeaseNode(startPeerID), strconv.FormatInt(time.Now().Add(-time.Hour).UnixMilli(), 10))
		}, nil},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := startHeldInit(t)
			waitFor(t, startTestLimit, "the first programming", func() bool {
				return fixture.events.position("init:migrate") >= 0 && slices.Equal(fixture.programmedBackends(), []string{startRemoteIP})
			})
			testCase.change(t, fixture)
			waitFor(t, startTestLimit, "the programmed backends to follow", func() bool {
				return slices.Equal(fixture.programmedBackends(), testCase.want)
			})
		})
	}
}

// TestInitStepWaitsForNetworkSetup: spec node-network, "Order".
func TestInitStepWaitsForNetworkSetup(t *testing.T) {
	fixture := newStartFixture(t, startLongWait)
	fixture.plane.fail(errNetworkBroken)
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)
	waitFor(t, startTestLimit, "several failed passes", func() bool {
		begun, _, _ := fixture.plane.state()
		return begun >= 3 || fixture.events.position("init:migrate") >= 0
	})
	fixture.plane.fail(nil)

	waitFor(t, startTestLimit, "the instance to run", func() bool { return fixture.isRunning("app-1") })
	passed, initialized := fixture.events.position("pass-ok"), fixture.events.position("init:migrate")
	if passed < 0 || initialized < passed {
		t.Fatalf("the init step began before the network was set up: pass at %d, init at %d", passed, initialized)
	}
}

// TestSlowNetworkHoldsOnlyInitSteps: spec node-network, "Setup takes longer than 10 seconds". The end of the
// wait permits no init step.
func TestSlowNetworkHoldsOnlyInitSteps(t *testing.T) {
	cases := map[string]struct {
		held          bool                // held means the first pass does not end, else every pass fails.
		recordedState types.InstanceState // recordedState is the instance's state at the start.
		reasonNames   string              // reasonNames is part of the reason.
		leftStepState types.InitStepState // leftStepState is what the agent before recorded of the step.
	}{
		"setup held":                    {true, types.InstancePending, "has not finished", types.InitStepRunning},
		"setup fails":                   {false, types.InstancePending, errNetworkBroken.Error(), types.InitStepRunning},
		"setup fails, recorded running": {false, types.InstanceRunning, errNetworkBroken.Error(), types.InitStepRunning},
		"setup fails, earlier attempt":  {false, types.InstancePending, errNetworkBroken.Error(), types.InitStepFailed},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := newStartFixture(t, startShortWait)
			if testCase.held {
				fixture.plane.hold = make(chan struct{})
			} else {
				fixture.plane.fail(errNetworkBroken)
			}
			fixture.placeInstance(t, "app-1", "app", "migrate")
			fixture.put(t, types.KeyObservedInstanceState("app-1"), string(testCase.recordedState))
			fixture.put(t, types.KeyObservedInstanceInitStepState("app-1", 0), string(testCase.leftStepState))
			fixture.put(t, types.KeyObservedInstanceInitStepReason("app-1", 0), "the earlier attempt's error")
			fixture.put(t, types.KeyObservedInstanceInitProgress("app-1"), `{"step":0,"total_steps":1,"step_label":"migrate"}`)
			fixture.placeInstance(t, "plain-1", "plain", "")
			fixture.run(t)
			if hold := fixture.plane.hold; hold != nil {
				t.Cleanup(func() { // Run returns only once the held pass has ended
					fixture.cancel()
					close(hold)
				})
			}

			waitFor(t, startTestLimit, "the instance without init steps to run", func() bool { return fixture.isRunning("plain-1") })
			waitFor(t, startTestLimit, "the other to say why it waits", func() bool { return fixture.waitsForNetwork("app-1") })
			fixture.cycles()
			assertNothingUsed(t, fixture, "app-1")
			assertNoFurtherWrites(t, fixture, "app-1")
			waitFor(t, startTestLimit, "the reason to contain "+testCase.reasonNames, func() bool {
				return strings.Contains(fixture.read(types.KeyObservedInstanceStatusReason("app-1")), testCase.reasonNames)
			})
			begun, _, _ := fixture.plane.state()
			if testCase.held {
				return // one pass at a time: no other begins until it ends
			}
			waitFor(t, startTestLimit, "the setup to be tried again", func() bool {
				later, _, _ := fixture.plane.state()
				return later > begun
			})
		})
	}
}

// assertNothingUsed fails when an init step ran, used a retry or was recorded as running anew.
func assertNothingUsed(t *testing.T, fixture *startFixture, instanceID string) {
	t.Helper()
	if runs := fixture.events.count("init:migrate"); runs != 0 {
		t.Errorf("the init step ran %d times without a network", runs)
	}
	var retries int
	fixture.nodeAgent.RunInAgentLoop(func() { retries = len(fixture.nodeAgent.initStepBackoffs) })
	if retries != 0 {
		t.Errorf("%d retry entries, want none", retries)
	}
	// cca get instances shows init progress before the status reason: nothing of the earlier agent may stay.
	if state := fixture.read(types.KeyObservedInstanceInitStepState(instanceID, 0)); state != string(types.InitStepPending) {
		t.Errorf("the step is recorded %q, want pending", state)
	}
	if reason := fixture.read(types.KeyObservedInstanceInitStepReason(instanceID, 0)); reason != "" {
		t.Errorf("the step still has a reason: %q", reason)
	}
	if progress := fixture.read(types.KeyObservedInstanceInitProgress(instanceID)); progress != "" {
		t.Errorf("init progress is still there: %q", progress)
	}
	if fixture.isRunning(instanceID) {
		t.Error("the instance runs")
	}
}

// assertNoFurtherWrites fails when later cycles write any fact of the waiting instance again.
func assertNoFurtherWrites(t *testing.T, fixture *startFixture, instanceID string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writes, watchError := fixture.store.Watch(ctx, "observed/instance/"+instanceID+"/", store.WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	fixture.cycles()
	fixture.cycles()
	select {
	case event := <-writes:
		t.Errorf("a waiting instance was written again: %s", event.Fact.Key)
	default:
	}
}

// TestInitStepRunsOnceNetworkIsReady: spec node-network, "Setup succeeds later".
func TestInitStepRunsOnceNetworkIsReady(t *testing.T) {
	fixture := newStartFixture(t, startShortWait)
	fixture.plane.fail(errNetworkBroken)
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)
	waitFor(t, startTestLimit, "the instance to wait", func() bool { return fixture.waitsForNetwork("app-1") })

	fixture.plane.fail(nil)
	waitFor(t, startTestLimit, "the same instance to run", func() bool { return fixture.isRunning("app-1") })
	fixture.cycles()
	if runs := fixture.events.count("init:migrate"); runs != 1 {
		t.Errorf("the init step ran %d times, want once", runs)
	}
}

// TestFinishedInitStepsNeedNoNetwork: spec node-network, "Init steps already done". The first cycle waits for
// the setup, but not longer than the limit.
func TestFinishedInitStepsNeedNoNetwork(t *testing.T) {
	const limit = 300 * time.Millisecond
	fixture := newStartFixture(t, limit)
	fixture.plane.fail(errNetworkBroken)
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.put(t, types.KeyObservedInstanceInitStepState("app-1", 0), string(types.InitStepSucceeded))
	started := time.Now()
	fixture.run(t)

	waitFor(t, startTestLimit, "the instance to run", func() bool { return fixture.isRunning("app-1") })
	if waited := time.Since(started); waited < limit {
		t.Errorf("started after %s, the first cycle did not wait for the network", waited)
	}
	if runs := fixture.events.count("init:migrate"); runs != 0 {
		t.Errorf("a finished init step ran %d times", runs)
	}
}

// TestUnusablePeerDoesNotHoldInitSteps: spec node-network, "One known node cannot be used".
func TestUnusablePeerDoesNotHoldInitSteps(t *testing.T) {
	cases := map[string]func(*testing.T, *startFixture){
		"the node does not answer": func(t *testing.T, fixture *startFixture) {
			fixture.put(t, types.KeyLeaseNode(startPeerID), strconv.FormatInt(time.Now().Add(-time.Hour).UnixMilli(), 10))
		},
		"the node's address cannot be used": func(t *testing.T, fixture *startFixture) {
			fixture.put(t, types.KeyObservedInstanceIP("web-remote"), "")
			fixture.put(t, types.KeyObservedNodeAddress(startPeerID), "not an address")
		},
		"the port of a service cannot be read": func(t *testing.T, fixture *startFixture) {
			fixture.put(t, types.KeyNetworkVIPServicePort("web"), "eighty")
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := newStartFixture(t, startLongWait)
			fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
			spoil(t, fixture)
			fixture.placeInstance(t, "app-1", "app", "migrate")
			fixture.run(t)

			waitFor(t, startTestLimit, "the instance to run", func() bool { return fixture.isRunning("app-1") })
			if passed, initialized := fixture.events.position("pass-ok"), fixture.events.position("init:migrate"); passed < 0 ||
				initialized < passed {
				t.Errorf("pass at %d, init at %d: want the init step after a successful setup", passed, initialized)
			}
		})
	}
}

// TestLaterNetworkFailureHoldsNothing: spec node-network, "Later failure".
func TestLaterNetworkFailureHoldsNothing(t *testing.T) {
	fixture := newStartFixture(t, startLongWait)
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)
	waitFor(t, startTestLimit, "the first instance to run", func() bool { return fixture.isRunning("app-1") })
	if passed, initialized := fixture.events.position("pass-ok"), fixture.events.position("init:migrate"); passed < 0 ||
		initialized < passed {
		t.Fatalf("pass at %d, init at %d: want the init step after a successful setup", passed, initialized)
	}

	fixture.plane.fail(errNetworkBroken)
	begun, _, _ := fixture.plane.state()
	waitFor(t, startTestLimit, "failed passes", func() bool {
		later, _, _ := fixture.plane.state()
		return later > begun+2
	})
	fixture.placeInstance(t, "app-2", "second", "seed")
	waitFor(t, startTestLimit, "the later instance to run", func() bool { return fixture.isRunning("app-2") })
}

// TestNetworkPassesNeverOverlap: spec node-network, "Passes do not overlap". Passes never overlapped before
// M372 either: it guards the one network loop, which now also runs while the first cycle is held.
func TestNetworkPassesNeverOverlap(t *testing.T) {
	fixture := startHeldInit(t)
	waitFor(t, startTestLimit, "the init step and several passes", func() bool {
		begun, _, _ := fixture.plane.state()
		return fixture.events.position("init:migrate") >= 0 && begun >= 4
	})
	close(fixture.runtime.release)
	waitFor(t, startTestLimit, "the instance to run", func() bool { return fixture.isRunning("app-1") })
	begun, _, _ := fixture.plane.state()
	waitFor(t, startTestLimit, "more passes after the first cycle", func() bool {
		later, _, _ := fixture.plane.state()
		return later >= begun+4
	})
	if _, _, overlaps := fixture.plane.state(); overlaps != 0 {
		t.Errorf("%d passes began while another ran", overlaps)
	}
}

// TestNetworkPassWritesNoFacts: spec node-network, "Nothing is written". The behaviour holds before M372 too.
func TestNetworkPassWritesNoFacts(t *testing.T) {
	fixture := newStartFixture(t, startLongWait)
	fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
	fixture.addRemoteBackend(t, "web-other", startOtherIP)
	before, scanError := fixture.store.ScanWithRevision(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		fixture.nodeAgent.dataPlaneLoop(ctx)
	}()
	waitFor(t, startTestLimit, "several passes", func() bool {
		begun, _, _ := fixture.plane.state()
		return begun >= 3
	})
	cancel()
	<-stopped

	after, scanError := fixture.store.ScanWithRevision(context.Background(), "")
	if scanError != nil {
		t.Fatal(scanError)
	}
	if after.Revision != before.Revision {
		t.Errorf("the store went from revision %d to %d through network passes", before.Revision, after.Revision)
	}
}

// TestNoNetworkPassAfterStop: spec node-network, "Stop during the first cycle".
func TestNoNetworkPassAfterStop(t *testing.T) {
	t.Run("an init step is held", func(t *testing.T) {
		fixture := startHeldInit(t)
		waitFor(t, startTestLimit, "the init step and a pass", func() bool {
			begun, _, _ := fixture.plane.state()
			return fixture.events.position("init:migrate") >= 0 && begun >= 2
		})
		fixture.cancel()
		<-fixture.stopped
		assertNoLaterPass(t, fixture)
	})
	t.Run("a pass runs", func(t *testing.T) {
		fixture := newStartFixture(t, startShortWait)
		release := make(chan struct{})
		fixture.plane.hold = release
		fixture.run(t)
		waitFor(t, startTestLimit, "a pass to run", func() bool {
			_, inPass, _ := fixture.plane.state()
			return inPass
		})
		fixture.cancel()
		select {
		case <-fixture.stopped:
			t.Error("Run returned while a pass was running")
		case <-time.After(500 * time.Millisecond):
		}
		close(release)
		<-fixture.stopped
		assertNoLaterPass(t, fixture)
	})
}

// assertNoLaterPass fails when a pass runs, or one begins within several intervals.
func assertNoLaterPass(t *testing.T, fixture *startFixture) {
	t.Helper()
	begun, inPass, _ := fixture.plane.state()
	if inPass {
		t.Error("a pass is running after Run returned")
	}

	<-time.After(20 * startPassInterval)
	if later, _, _ := fixture.plane.state(); later != begun {
		t.Errorf("%d passes began after Run returned", later-begun)
	}
}

// TestEarlyNetworkKeepsVolumeOwnership: spec node-network, "Volume claimed elsewhere". M358's safeguard holds
// before M372 too: the early network setup must not weaken it.
func TestEarlyNetworkKeepsVolumeOwnership(t *testing.T) {
	cluster, node := runningOldInstance(t)
	cluster.put(t, types.KeyDesiredServiceInitStep(exclusiveService, 0), "")
	cluster.put(t, types.KeyDesiredServiceInitStepExec(exclusiveService, 0), "migrate")
	cluster.place(t, waitNewID, exclusiveService)
	events := &startEvents{}
	plane := &startDataPlane{SimulatorDataPlane: network.NewSimulatorDataPlane(), events: events}
	node.nodeAgent.SetDataPlaneProvider(plane)
	node.nodeAgent.SetInterval(startPassInterval)

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = node.nodeAgent.Run(ctx)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	waitFor(t, startTestLimit, "the network set up and the instance waiting for its volume", func() bool {
		reason, readError := cluster.store.Get(ctx, types.KeyObservedInstanceStatusReason(waitNewID))
		return events.position("pass-ok") >= 0 && readError == nil && strings.HasPrefix(string(reason.Value), volumeWaitReasonPrefix)
	})
	cancel()
	<-stopped
	if starts, runs := node.runtime.startCount(waitNewID), len(node.runtime.ExecInitCalls); starts != 0 || runs != 0 {
		t.Errorf("the waiting instance was started %d times and ran %d init steps, want neither", starts, runs)
	}
	assertRecordIs(t, cluster.store, types.VolumeAttached, volumeGateNodeID, waitOldID, cluster.hostPath())
}

// fakeNetworkCommands puts an ip, bridge and sysctl on the PATH that end with exitCode, and returns the file
// that lists what was run. No test needs root or touches the machine's network.
func fakeNetworkCommands(t *testing.T, exitCode int) string {
	t.Helper()
	binaries := t.TempDir()
	commandLog := filepath.Join(binaries, "commands.log")
	for _, name := range []string{"ip", "bridge", "sysctl"} {
		script := fmt.Sprintf("#!/bin/sh\necho \"%s $*\" >>'%s'\nexit %d\n", name, commandLog, exitCode)
		writeError := os.WriteFile(filepath.Join(binaries, name), []byte(script), 0o700) //nolint:gosec // an executable stand-in
		if writeError != nil {
			t.Fatal(writeError)
		}
	}
	t.Setenv("PATH", binaries+string(os.PathListSeparator)+os.Getenv("PATH"))
	return commandLog
}

// TestNoNetworkPassAfterStopKeepsTheRemoval: a pass cut off by the stop does not conclude that the VXLAN
// interface is missing, and the clean-up still removes it (spec node-network, "Stop during the first cycle").
func TestNoNetworkPassAfterStopKeepsTheRemoval(t *testing.T) {
	cases := map[string]bool{"after an earlier pass": true, "during the first pass": false}
	for name, initialized := range cases {
		t.Run(name, func(t *testing.T) {
			commandLog := fakeNetworkCommands(t, 0)
			fixture := newStartFixture(t, startShortWait)
			vxlanReconciler := NewVXLANReconciler(startNodeID, fixture.store, "127.0.0.1", "10.100.0.0/16")
			vxlanReconciler.initialized = initialized
			cutOff, cancel := context.WithCancel(context.Background())
			cancel()

			vxlanReconciler.Reconcile(cutOff)
			vxlanReconciler.Cleanup(context.Background())

			commands, readError := os.ReadFile(commandLog) //nolint:gosec // the test's own file
			if readError != nil || !strings.Contains(string(commands), "ip link del "+vxlanInterfaceName) {
				t.Errorf("the interface was not removed (%v); commands run:\n%s", readError, commands)
			}
		})
	}
}

// TestFirewallFailureIsFailedSetup: spec node-network, "A firewall operation fails", with the real providers:
// the instance waits with the reason, and runs under its ID once the firewall works again.
func TestFirewallFailureIsFailedSetup(t *testing.T) {
	providers := map[string]func() network.DataPlaneProvider{
		"iptables": func() network.DataPlaneProvider { return network.NewIptablesDataPlane() },
		"nftables": func() network.DataPlaneProvider { return network.NewNftablesDataPlane() },
	}
	for name, newProvider := range providers {
		t.Run(name, func(t *testing.T) {
			broken := breakableFirewall(t)
			fixture := newStartFixture(t, startShortWait)
			fixture.nodeAgent.SetDataPlaneProvider(newProvider())
			fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
			fixture.placeInstance(t, "app-1", "app", "migrate")
			fixture.run(t)

			waitFor(t, startTestLimit, "the instance to wait and name the failure", func() bool {
				reason := fixture.read(types.KeyObservedInstanceStatusReason("app-1"))
				return fixture.waitsForNetwork("app-1") && strings.Contains(reason, "Operation not permitted")
			})
			fixture.cycles()
			var retries int
			fixture.nodeAgent.RunInAgentLoop(func() { retries = len(fixture.nodeAgent.initStepBackoffs) })
			if runs := fixture.events.count("init:migrate"); runs != 0 || retries != 0 {
				t.Errorf("%d init steps ran and %d retry entries exist, want none", runs, retries)
			}

			if removeError := os.Remove(broken); removeError != nil {
				t.Fatal(removeError)
			}
			waitFor(t, startTestLimit, "the same instance to run", func() bool { return fixture.isRunning("app-1") })
		})
	}
}

// breakableFirewall puts stand-ins for ip, nft, iptables and iptables-restore on the PATH. The firewall commands fail while the
// returned file exists.
func breakableFirewall(t *testing.T) string {
	t.Helper()
	binaries := t.TempDir()
	broken := filepath.Join(binaries, "broken")
	for _, name := range []string{"ip", "nft", "iptables", "iptables-restore"} {
		script := "#!/bin/sh\n"
		if name != "ip" {
			script += "if [ -f '" + broken + "' ]; then echo 'Operation not permitted' >&2; exit 1; fi\n"
		}
		writeError := os.WriteFile(filepath.Join(binaries, name), []byte(script), 0o700) //nolint:gosec // an executable stand-in
		if writeError != nil {
			t.Fatal(writeError)
		}
	}
	if writeError := os.WriteFile(broken, nil, 0o600); writeError != nil {
		t.Fatal(writeError)
	}
	t.Setenv("PATH", binaries+string(os.PathListSeparator)+os.Getenv("PATH"))
	return broken
}
