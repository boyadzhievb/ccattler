// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// ownerKey is where the node's container owner ID is stored.
const ownerKey = "observed/node/" + volumeGateNodeID + "/container_owner"

// forgingName is a name whose second line looks like a container of its own in a plain list.
var forgingName = "crafted\n" + strings.Repeat("f", 64) + "\tx"

// TestCraftedLabelsNeverTouchAForeignContainer: whatever labels and names a container carries, only the one
// that is completely this agent's is stopped or removed (M358).
func TestCraftedLabelsNeverTouchAForeignContainer(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	owner := node.cluster.value(ownerKey)
	ownLabel := "ccattler.agent.owner=" + owner
	labelled := func(instanceID string, extra ...string) []string {
		return append([]string{"ccattler.instance.id=" + instanceID, "ccattler.service.name=" + plainService}, extra...)
	}
	// crafted is a native inspect with the owner's label and the given ID, instance label and name.
	crafted := func(reportedID string, instanceLabel string, name string) string {
		return fmt.Sprintf(`[{"ID":"%s","Labels":{"ccattler.agent.owner":"%s","ccattler.instance.id":"%s",`+
			`"ccattler.service.name":"web","nerdctl/name":"%s"},"Spec":{"mounts":[]}}]`, reportedID, owner, instanceLabel, name)
	}
	foreign := map[string]fakeContainer{
		"web-web-bbbb":   {labels: labelled("web-bbbb")},
		"web-web-cccc":   {labels: labelled("web-cccc", "ccattler.agent.owner=00000000000000000000000000000000")},
		"web-web-dddd":   {labels: labelled("web-dddd", ownLabel+"0")},
		"other-web-eeee": {labels: labelled("web-eeee", ownLabel)},
		"web-web-ffff2":  {labels: labelled("web-ffff", ownLabel)},
		"web-web-gggg":   {labels: []string{ownLabel}, native: crafted("%s", "web-gggg\\n", "web-web-gggg")},
		"web-web-hhhh":   {labels: []string{ownLabel}, native: crafted("%s", "web-hhhh\\tweb-hhhh", "web-web-hhhh")},
		"web-web-iiii":   {labels: []string{ownLabel}, native: crafted("feed%.0s", "web-iiii", "web-web-iiii")},
		"web-web-jjjj":   {labels: []string{ownLabel}, native: crafted("%s", "web-jjj", "web-web-jjjj")},
		forgingName:      {},
	}
	var containerIDs, names, instanceIDs []string
	for name, container := range foreign {
		container.name = name
		containerIDs = append(containerIDs, node.fake.add(t, container))
		names = append(names, name)
	}
	for _, suffix := range []string{"bbbb", "cccc", "dddd", "eeee", "ffff", "gggg", "hhhh", "iiii", "jjjj"} {
		instanceIDs = append(instanceIDs, "web-"+suffix)
	}
	node.place(t, "web-kkkk", plainService)
	node.cycles(t)
	ownID := node.fake.idOf("web-web-kkkk") // a foreign container named like this makes the reference ambiguous
	containerIDs = append(containerIDs, node.fake.add(t, fakeContainer{name: ownID}))
	names = append(names, ownID)
	node.newProcess(t)
	for _, instanceID := range instanceIDs {
		node.place(t, instanceID, plainService)
	}
	node.cycles(t)
	node.newProcess(t)
	node.unplace(t, append(instanceIDs, "web-aaaa", "web-kkkk")...)
	node.cycles(t)

	node.assertUntouched(t, containerIDs, names...)
	if node.fake.idOf("web-web-aaaa") != "" {
		t.Errorf("the agent's own container was not removed: %v", node.fake.log())
	}
	for _, event := range node.fake.log() {
		if strings.Contains(event, "-by-name") {
			t.Errorf("a container was addressed by its name: %q", event)
		}
	}
	if !node.fake.exists(ownID) {
		t.Errorf("the ambiguous reference was not refused: %v", node.fake.log())
	}
}

// TestAnotherAgentsContainersAreLeftAlone: an agent of another store, with the same node ID and instance,
// neither adopts nor removes the container, and its start says that the name is taken (M358).
func TestAnotherAgentsContainersAreLeftAlone(t *testing.T) {
	first := newNerdctlNode(t)
	first.place(t, "web-aaaa", plainService)
	first.cycles(t)
	second := &nerdctlNode{fake: first.fake, cluster: newExclusiveCluster(t, true, volumeGateNodeID)}
	second.cluster.put(t, types.KeyDesiredServiceImage(plainService), exclusiveImage)
	second.newProcess(t)
	second.place(t, "web-aaaa", plainService)
	containerID := first.fake.idOf("web-web-aaaa")
	second.cycles(t)
	reason := second.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if second.state("web-aaaa") != types.InstanceFailed || !strings.Contains(reason, "web-web-aaaa") {
		t.Errorf("the second agent's instance is %q with reason %q, want failed and the taken name", second.state("web-aaaa"), reason)
	}
	if strings.Contains(reason, "rm -f") {
		t.Errorf("the reason gives a command against another agent's container: %q", reason)
	}
	second.unplace(t, "web-aaaa")
	second.cycles(t)
	second.assertUntouched(t, []string{containerID}, "web-web-aaaa")
}

// TestSecondProcessWithTheSameOwnerActsOnNothing: while one agent process of a node lives, another one with the
// same facts neither stops nor starts a container (M358).
func TestSecondProcessWithTheSameOwnerActsOnNothing(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	before := node.fake.log()
	_, second := node.secondProcess(t)
	node.unplace(t, "web-aaaa")
	for range releaseCycleCount {
		_ = second.executeReconciliationCycle(context.Background())
	}
	if after := node.fake.log(); !slices.Equal(before, after) {
		t.Errorf("the second process acted: %v after %v", after, before)
	}
	node.cycles(t)
	if node.fake.idOf("web-web-aaaa") != "" {
		t.Errorf("the first process no longer manages its container: %v", node.fake.log())
	}
}

// TestContainerReplacedByHandIsNotRemoved: a foreign container that took the name of one the agent started is
// not stopped in its place (M358).
func TestContainerReplacedByHandIsNotRemoved(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	node.fake.remove(t, node.fake.idOf("web-web-aaaa"))
	foreignID := node.fake.add(t, fakeContainer{name: "web-web-aaaa"})
	node.unplace(t, "web-aaaa")
	node.cycles(t)
	node.assertUntouched(t, []string{foreignID}, "web-web-aaaa")
}

// TestContainerThatFailedToStartIsRemoved: a run that created the container and then failed leaves none.
func TestContainerThatFailedToStartIsRemoved(t *testing.T) {
	node := newNerdctlNode(t)
	node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "fail_run"), nil, 0o600))
	node.place(t, "web-aaaa", plainService)
	runVolumeGateCycles(t, node.agent, 1)
	if names := node.fake.names(); len(names) != 0 {
		t.Errorf("containers left: %v", names)
	}
}

// TestNamelessContainersMountKeepsTheVolume: a container without a name counts like any other.
func TestNamelessContainersMountKeepsTheVolume(t *testing.T) {
	node := newNerdctlNode(t)
	node.fake.add(t, fakeContainer{mounts: []string{node.cluster.hostPath()}})
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	if slices.Contains(node.fake.log(), "run "+exclusiveService+"-db-aaaa") {
		t.Errorf("started beside a container with the volume: %v", node.fake.log())
	}
}

// TestUnreadableContainerBlocksOnlyExclusiveVolumes: a container that cannot be inspected blocks the start and
// release of exclusive volumes, naming it, and nothing else; it is no user in a stored conflict (M358).
func TestUnreadableContainerBlocksOnlyExclusiveVolumes(t *testing.T) {
	node := newNerdctlNode(t)
	node.fake.add(t, fakeContainer{name: "stuck", broken: true})
	node.place(t, "db-aaaa", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	log := node.fake.log()
	if !slices.Contains(log, "run web-web-aaaa") || slices.Contains(log, "run "+exclusiveService+"-db-aaaa") {
		t.Errorf("log %v, want only the service without volumes started", log)
	}
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("db-aaaa"))
	if !strings.Contains(reason, "stuck") || node.state("db-aaaa") == types.InstanceRunning {
		t.Errorf("db-aaaa is %q with reason %q, want waiting for the unreadable container", node.state("db-aaaa"), reason)
	}
	node.unplace(t, "web-aaaa")
	node.cycles(t)
	if node.fake.idOf("web-web-aaaa") != "" {
		t.Errorf("the service without volumes was not stopped: %v", node.fake.log())
	}
	if conflict := node.cluster.value(types.KeyObservedNodeVolumeConflict(volumeGateNodeID, attachRepairVolumeName)); conflict != "" {
		t.Errorf("a conflict was stored: %s", conflict)
	}
}

// TestUnreadableContainerKeepsTheVolumeClaimed: a release waits while a container cannot be read, and the
// agent's own unreadable container does not stop its other work (M358).
func TestUnreadableContainerKeepsTheVolumeClaimed(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	stuckID := node.fake.add(t, fakeContainer{name: "stuck"})
	node.fake.breakContainer(t, stuckID)
	node.unplace(t, "db-aaaa")
	node.cycles(t)
	if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state == string(types.VolumeAvailable) {
		t.Errorf("the volume was released beside an unreadable container")
	}
	node.fake.breakContainer(t, node.fake.idOf("web-web-aaaa"))
	node.place(t, "web-bbbb", plainService)
	node.cycles(t)
	if !slices.Contains(node.fake.log(), "run web-web-bbbb") {
		t.Errorf("another instance did not start beside an unreadable own container: %v", node.fake.log())
	}
	node.fake.remove(t, stuckID)
	node.fake.remove(t, node.fake.idOf("web-web-aaaa"))
	node.cycles(t)
	if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state != string(types.VolumeAvailable) {
		t.Errorf("the volume is %q after the container is gone, want available", state)
	}
}

// TestCorruptContainerBlocksOnlyExclusiveVolumes: a container that breaks the list of all containers stops no
// other work: only the exclusive volumes wait, and are not released, until it is gone (M358).
func TestCorruptContainerBlocksOnlyExclusiveVolumes(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	corruptID := node.fake.add(t, fakeContainer{name: "corrupt", corrupt: true})
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	if node.state("web-aaaa") != types.InstanceRunning {
		t.Fatalf("an instance without volumes is %q, want running", node.state("web-aaaa"))
	}
	node.unplace(t, "web-aaaa", "db-aaaa")
	node.cycles(t)
	if node.fake.idOf("web-web-aaaa") != "" || len(node.agent.failedStops) != 0 {
		t.Errorf("the removal is not confirmed: %v", node.fake.log())
	}
	if _, listError := node.runtime.List(context.Background()); listError != nil {
		t.Errorf("list: %v", listError)
	}
	if state := node.cluster.value(types.KeyObservedVolumeState(attachRepairVolumeName)); state == string(types.VolumeAvailable) {
		t.Errorf("the volume was released although the containers cannot be listed")
	}
	node.place(t, "db-bbbb", exclusiveService)
	node.cycles(t)
	node.assertWaiting(t, "db-bbbb", "cannot list the containers")
	node.fake.remove(t, corruptID)
	node.cycles(t)
	if node.state("db-bbbb") != types.InstanceRunning {
		t.Errorf("after the corrupt container is gone db-bbbb is %q (%q)", node.state("db-bbbb"),
			node.cluster.value(types.KeyObservedInstanceStatusReason("db-bbbb")))
	}
}

// TestRecoveryNeedsNerdctl240: an older or unrecognised nerdctl takes up nothing: the own container stays, its
// instance waits with that reason and the node's other work goes on. 2.4.0 and newer recover (M358).
func TestRecoveryNeedsNerdctl240(t *testing.T) {
	for version, recovers := range map[string]bool{
		"v1.7.7": false, "v2.1.6": false, "v2.3.9": false, "v2.4.0-rc.1": false, "unknown": false,
		"v2.4.0": true, "v2.4.5": true, "v2.10.0": true, "v3.0.0": true,
	} {
		t.Run(version, func(t *testing.T) {
			node := newNerdctlNode(t)
			node.fake.setVersion(t, version)
			node.place(t, "web-aaaa", plainService)
			node.cycles(t)
			containerID := node.fake.idOf("web-web-aaaa")
			node.newProcess(t)
			if recovers {
				node.unplace(t, "web-aaaa")
				node.cycles(t)
				if node.fake.exists(containerID) {
					t.Errorf("the orphan was not removed: %v", node.fake.log())
				}
				return
			}
			node.place(t, "web-bbbb", plainService)
			node.cycles(t)
			node.assertUntouched(t, []string{containerID}, "web-web-aaaa")
			node.assertWaiting(t, "web-aaaa", "older than 2.4.0", "web-web-aaaa")
			if node.fake.idOf("web-web-bbbb") == "" {
				t.Errorf("the other instance does not run: %v", node.fake.log())
			}
		})
	}
}

// TestTwoClaimantsKeepTheInstanceWaiting: with two containers of this agent for one instance neither is taken
// up, and the instance waits instead of being replaced (M358).
func TestTwoClaimantsKeepTheInstanceWaiting(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	second := node.fake.add(t, fakeContainer{name: "other-web-aaaa", labels: []string{
		"ccattler.agent.owner=" + node.cluster.value(ownerKey), "ccattler.instance.id=web-aaaa", "ccattler.service.name=other"}})
	first := node.fake.idOf("web-web-aaaa")
	node.newProcess(t)
	node.cycles(t)
	node.assertUntouched(t, []string{first, second}, "web-web-aaaa", "other-web-aaaa")
	node.assertWaiting(t, "web-aaaa", "claim instance web-aaaa")
}

// TestUnremovablePreviousContainerKeepsTheInstanceWaiting: a start that cannot remove the stopped container of
// the instance leaves it pending and is retried (M358).
func TestUnremovablePreviousContainerKeepsTheInstanceWaiting(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	node.fake.exit(t, node.fake.idOf("web-web-aaaa"))
	node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "refuse_rm"), nil, 0o600))
	node.newProcess(t)
	node.agent.crashLoopBaseDelay, node.agent.crashLoopMaxDelay = 0, 0
	node.cycles(t)
	node.assertWaiting(t, "web-aaaa", "the previous container is not removed")
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "refuse_rm")))
	node.cycles(t)
	if runs := slices.DeleteFunc(node.fake.log(), func(event string) bool { return event != "run web-web-aaaa" }); len(runs) != 2 {
		t.Errorf("want the instance started again, log %v", node.fake.log())
	}
}

// remainingContainerRuntime refuses every start because the previous container is not removed, as containerd and
// nerdctl do.
type remainingContainerRuntime struct {
	runtime.Runtime              // Runtime serves everything else.
	refuse          *atomic.Bool // refuse makes Start fail.
}

// Start fails with the mark while refuse is set.
func (remaining remainingContainerRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	if remaining.refuse.Load() {
		return &runtime.StartError{ID: spec.ID, Reason: "remove the previous container: stuck", PreviousContainerRemains: true}
	}
	return remaining.Runtime.Start(ctx, spec)
}

// TestMarkedStartErrorMakesTheInstanceWait: whichever runtime marks it, the instance is pending, not failed,
// and starts once the previous container is gone (M358).
func TestMarkedStartErrorMakesTheInstanceWait(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	refuse := &atomic.Bool{}
	refuse.Store(true)
	simulator := runtime.NewSimulatorRuntime()
	nodeAgent := New(volumeGateNodeID, cluster.store, remainingContainerRuntime{Runtime: simulator, refuse: refuse})
	nodeAgent.stopRetryBaseDelay = 0
	placePlainInstance(t, cluster, "web-aaaa")
	runVolumeGateCycles(t, nodeAgent, releaseCycleCount)
	state := cluster.value(types.KeyObservedInstanceState("web-aaaa"))
	reason := cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if state != string(types.InstancePending) || !strings.Contains(reason, "the previous container is not removed") {
		t.Errorf("state %q, reason %q; want pending and waiting for the removal", state, reason)
	}
	refuse.Store(false)
	runVolumeGateCycles(t, nodeAgent, releaseCycleCount)
	if state := cluster.value(types.KeyObservedInstanceState("web-aaaa")); state != string(types.InstanceRunning) {
		t.Errorf("after the removal the instance is %q, want running", state)
	}
}

// TestNameWithALineBreakForgesNoContainer: a name set by an image cannot add a line to the container list.
func TestNameWithALineBreakForgesNoContainer(t *testing.T) {
	node := newNerdctlNode(t)
	node.fake.add(t, fakeContainer{name: forgingName})
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	if !slices.Contains(node.fake.log(), "run "+exclusiveService+"-db-aaaa") {
		t.Errorf("a forged list line blocks the volume: %q", node.cluster.value(types.KeyObservedInstanceStatusReason("db-aaaa")))
	}
}

// TestUnreadableContainerIsWarnedOnce: one warning per container until it can be read again.
func TestUnreadableContainerIsWarnedOnce(t *testing.T) {
	logged := captureVolumeGateLog(t)
	node := newNerdctlNode(t)
	containerID := node.fake.add(t, fakeContainer{name: "stuck", broken: true})
	report := func() {
		if _, reportError := node.runtime.ContainerMounts(context.Background()); reportError != nil {
			t.Fatalf("mount report: %v", reportError)
		}
	}
	warnings := func() int { return strings.Count(logged.String(), "it may have any volume mounted") }
	report()
	report()
	if got := warnings(); got != 1 {
		t.Errorf("%d warnings while unreadable, want 1", got)
	}
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "c", containerID, "broken")))
	report()
	node.fake.breakContainer(t, containerID)
	report()
	if got := warnings(); got != 2 {
		t.Errorf("%d warnings after it broke again, want 2", got)
	}
}

// TestNerdctlGracePeriodArguments: a fraction of a second is rounded up, and a stored period above 24 h is cut.
func TestNerdctlGracePeriodArguments(t *testing.T) {
	for stored, wantSeconds := range map[string]string{
		"500ms": "1", "1ns": "1", "0s": "0", "24h": "86400", "24h0m0.000000001s": "86400", "9223372036854775807ns": "86400",
	} {
		t.Run(stored, func(t *testing.T) {
			node := newNerdctlNode(t)
			node.cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(plainService), stored)
			node.place(t, "web-aaaa", plainService)
			node.cycles(t)
			node.unplace(t, "web-aaaa")
			node.cycles(t)
			if got := node.fake.gracePeriods(); !slices.Equal(got, []string{wantSeconds}) {
				t.Errorf("stop -t values %v, want %s", got, wantSeconds)
			}
		})
	}
}
