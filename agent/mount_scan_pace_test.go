// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// slowScans is the nerdctl runtime whose mount report takes simulated time.
type slowScans struct {
	*runtime.ContainerRuntime
	clock    time.Time     // clock is the simulated time the agent's pace reads.
	duration time.Duration // duration is how long a report takes.
	failure  error         // failure makes every report fail after its duration.
	scans    int           // scans counts the reports.
}

// ContainerMounts advances the clock by the scan's duration and reports.
func (slow *slowScans) ContainerMounts(ctx context.Context) ([]runtime.ContainerMounts, error) {
	slow.scans++
	slow.clock = slow.clock.Add(slow.duration)
	if slow.failure != nil {
		return nil, slow.failure
	}
	return slow.ContainerRuntime.ContainerMounts(ctx)
}

// slowedNode returns a node whose scans take 6 s of simulated time, after db-aaaa ran on it once.
func slowedNode(t *testing.T) (*nerdctlNode, *slowScans) {
	t.Helper()
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	slow := &slowScans{ContainerRuntime: node.runtime, clock: time.Unix(1000, 0), duration: 6 * time.Second}
	node.agent.runtime = slow
	node.agent.mountPace.now = func() time.Time { return slow.clock }
	return node, slow
}

// step lets the simulated time pass and runs one cycle.
func (slow *slowScans) step(t *testing.T, node *nerdctlNode, passed time.Duration) {
	t.Helper()
	slow.clock = slow.clock.Add(passed)
	runVolumeGateCycles(t, node.agent, 1)
}

// holdVolume puts a container of nobody on the volume's directory and returns its ID.
func holdVolume(t *testing.T, node *nerdctlNode) string {
	t.Helper()
	path := node.cluster.value(types.KeyObservedVolumeMountPath(attachRepairVolumeName))
	return node.fake.add(t, fakeContainer{name: "holder", mounts: []string{path}})
}

// TestSlowScansArePaced: while an instance waits, slow scans are spaced by four times their duration; an
// unrelated instance starts at once; nothing is decided or rewritten in between (M358).
func TestSlowScansArePaced(t *testing.T) {
	node, slow := slowedNode(t)
	node.unplace(t, "db-aaaa")
	slow.step(t, node, 0)
	holder := holdVolume(t, node)
	node.place(t, "db-bbbb", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	slow.step(t, node, time.Minute)
	if node.state("web-aaaa") != types.InstanceRunning || node.state("db-bbbb") != types.InstancePending {
		t.Fatalf("first cycle: web %q, db %q", node.state("web-aaaa"), node.state("db-bbbb"))
	}
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb"))
	slow.scans = 0
	for range 40 {
		slow.step(t, node, 3*time.Second) // 120 s in all, a scan at most every 6+24 s
	}
	if slow.scans < 2 || slow.scans > 6 {
		t.Errorf("%d scans in two minutes of cycles", slow.scans)
	}
	if now := node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")); now != reason {
		t.Errorf("the reason changed: %q -> %q", reason, now)
	}
	slow.step(t, node, time.Minute)
	node.fake.remove(t, holder)
	scans := slow.scans
	slow.step(t, node, time.Second)
	if slow.scans != scans || node.state("db-bbbb") != types.InstancePending {
		t.Errorf("before the next look: %d new scans, state %q", slow.scans-scans, node.state("db-bbbb"))
	}
	slow.step(t, node, time.Minute)
	if node.state("db-bbbb") != types.InstanceRunning {
		t.Errorf("at the next look: %q, %q", node.state("db-bbbb"), node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
}

// TestFailedSlowScansArePaced: a scan that fails after a long time is paced like one that answers (M358).
func TestFailedSlowScansArePaced(t *testing.T) {
	node, slow := slowedNode(t)
	node.unplace(t, "db-aaaa")
	slow.step(t, node, time.Minute)
	slow.failure = errors.New("the list failed")
	node.place(t, "db-bbbb", exclusiveService)
	slow.step(t, node, time.Minute)
	slow.scans = 0
	for range 10 {
		slow.step(t, node, time.Second)
	}
	if slow.scans != 0 {
		t.Errorf("%d scans within the pause after a failed one", slow.scans)
	}
}

// TestReplacementNeedsNoWaiting: after the confirmed removal of a container with an exclusive volume the next
// scan is allowed at once, so that its replacement starts without a pause (M358).
func TestReplacementNeedsNoWaiting(t *testing.T) {
	node, slow := slowedNode(t)
	slow.step(t, node, time.Minute)
	node.unplace(t, "db-aaaa")
	node.place(t, "db-bbbb", exclusiveService)
	for range 3 {
		slow.step(t, node, 0)
	}
	if node.state("db-bbbb") != types.InstanceRunning {
		t.Errorf("db-bbbb %q: %q", node.state("db-bbbb"), node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
}

// TestUnrelatedStartsDoNotLiftThePause: starts and stops of instances without an exclusive volume cause no
// scan before it is due, and a waiting instance without a reason gets one that says what it waits for (M358).
func TestUnrelatedStartsDoNotLiftThePause(t *testing.T) {
	node, slow := slowedNode(t)
	node.agent.mountPace.notBefore = slow.clock.Add(time.Hour)
	node.place(t, "db-bbbb", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	slow.scans = 0
	slow.step(t, node, 0)
	if slow.scans != 0 {
		t.Errorf("%d scans after an unrelated start", slow.scans)
	}
	node.unplace(t, "web-aaaa")
	slow.step(t, node, 0) // the stop's grace period is looked up whether a scan is due or not
	stopScans := slow.scans
	slow.step(t, node, 0)
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb"))
	if stopScans > 1 || slow.scans != stopScans || node.state("db-bbbb") != types.InstancePending || reason != volumeWaitReasonPrefix+mountScanWaitReason {
		t.Errorf("%d scans, state %q, reason %q", slow.scans, node.state("db-bbbb"), reason)
	}
}

// TestReleaseStaysPendingUntilTheNextLook: a release that has to look at the mounts waits for a due scan and
// finishes then (M358).
func TestReleaseStaysPendingUntilTheNextLook(t *testing.T) {
	node, slow := slowedNode(t)
	holder := holdVolume(t, node)
	node.unplace(t, "db-aaaa")
	slow.step(t, node, time.Minute)
	slow.step(t, node, time.Second) // the look the removal allowed, the holder still there
	node.fake.remove(t, holder)
	released := func() bool {
		return node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)) == string(types.VolumeAvailable)
	}
	for range 3 {
		slow.step(t, node, time.Second)
	}
	if released() {
		t.Fatal("released without a new look")
	}
	for range 3 {
		slow.step(t, node, time.Minute)
	}
	if !released() {
		t.Errorf("not released at the next look: %q", node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)))
	}
}

// TestGracePeriodIgnoresThePause: whether a container uses an exclusive volume is looked up also while no scan
// is due, so that a plain stop stays plain (M358).
func TestGracePeriodIgnoresThePause(t *testing.T) {
	node, slow := slowedNode(t)
	node.place(t, "web-aaaa", plainService)
	slow.step(t, node, time.Minute)
	node.agent.invalidateContainerMounts()
	node.agent.mountPace.notBefore = slow.clock.Add(time.Hour)
	period, graceful := node.agent.stopGracePeriod(context.Background(), "web-aaaa", plainService, node.agent.currentReadings())
	if graceful || period != 0 {
		t.Errorf("a plain instance gets %s, graceful %t", period, graceful)
	}
}

// TestForeignHolderTakesOneLookPerDueCycle: a claim that finds a holder only after the attach, the record having
// no mount path yet, is undone on the same reading (M358).
func TestForeignHolderTakesOneLookPerDueCycle(t *testing.T) {
	node, slow := slowedNode(t)
	node.unplace(t, "db-aaaa")
	slow.step(t, node, time.Minute)
	slow.step(t, node, time.Minute)
	holdVolume(t, node)
	node.cluster.put(t, types.KeyObservedVolumeMountPath(attachRepairVolumeName), "")
	node.place(t, "db-bbbb", exclusiveService)
	slow.scans = 0
	slow.step(t, node, time.Minute)
	if slow.scans != 1 || node.state("db-bbbb") != types.InstancePending {
		t.Errorf("%d scans, state %q, %q", slow.scans, node.state("db-bbbb"),
			node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
}

// TestFreeVolumeIsLookedAtAgainBeforeARelease: "free" is never taken from the cycle's reading (M358).
func TestFreeVolumeIsLookedAtAgainBeforeARelease(t *testing.T) {
	node, slow := slowedNode(t)
	node.agent.invalidateContainerMounts()
	if _, readError := node.agent.readContainerMounts(context.Background()); readError != nil {
		t.Fatal(readError)
	}
	slow.scans = 0
	free := t.TempDir()
	if node.agent.isStillMounted(context.Background(), attachRepairVolumeName, free) || slow.scans != 1 {
		t.Errorf("%d scans for a free directory", slow.scans)
	}
}

// TestStopsDoNotPutOffTheNextLook: the looks made for the grace periods of unrelated stops leave the next look
// for a waiting instance when it was due (M358).
func TestStopsDoNotPutOffTheNextLook(t *testing.T) {
	node, slow := slowedNode(t)
	node.unplace(t, "db-aaaa")
	slow.step(t, node, time.Minute)
	holder := holdVolume(t, node)
	node.place(t, "db-bbbb", exclusiveService)
	slow.step(t, node, time.Minute)
	node.fake.remove(t, holder)
	due := node.agent.mountPace.notBefore
	for _, instanceID := range []string{"web-aaaa", "web-bbbb", "web-cccc"} {
		node.place(t, instanceID, plainService)
		slow.step(t, node, 0)
		node.unplace(t, instanceID)
		slow.step(t, node, 0)
	}
	if !node.agent.mountPace.notBefore.Equal(due) {
		t.Fatalf("the next look moved from %s to %s", due, node.agent.mountPace.notBefore)
	}
	slow.step(t, node, max(0, due.Sub(slow.clock)))
	if node.state("db-bbbb") != types.InstanceRunning {
		t.Errorf("db-bbbb %q: %q", node.state("db-bbbb"), node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
}
