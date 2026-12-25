// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// failInspections makes the container's next native inspections fail.
func (node *nerdctlNode) failInspections(t *testing.T, containerID string, count int) {
	t.Helper()
	node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "c", containerID, "flaky"), []byte(fmt.Sprint(count)), 0o600))
}

// runs counts the starts of a container name.
func (node *nerdctlNode) runs(name string) int {
	return len(slices.DeleteFunc(node.fake.log(), func(event string) bool { return event != "run "+name }))
}

// restartedOverContainer starts an instance, then restarts the agent over its running container.
func restartedOverContainer(t *testing.T, service string, instanceID string) (*nerdctlNode, string) {
	t.Helper()
	node := newNerdctlNode(t)
	node.place(t, instanceID, service)
	node.cluster.put(t, types.KeyDerivedInstanceIncarnation(instanceID), "1")
	node.cycles(t)
	containerID := node.fake.idOf(service + "-" + instanceID)
	node.newProcess(t)
	return node, containerID
}

// TestFailedLookupNeverRemovesOrReplaces: after an agent restart a container that cannot be inspected for a few
// calls is left as it is, nothing is set up or recorded, and everything goes on once it is readable (M358).
func TestFailedLookupNeverRemovesOrReplaces(t *testing.T) {
	for _, service := range []string{plainService, exclusiveService} {
		for failures := 1; failures <= 6; failures++ {
			t.Run(fmt.Sprintf("%s/%d", service, failures), func(t *testing.T) {
				node, containerID := restartedOverContainer(t, service, "db-aaaa")
				node.failInspections(t, containerID, failures)
				node.cycles(t)
				node.cycles(t)
				node.assertUntouched(t, []string{containerID}, service+"-db-aaaa")
				if node.runs(service+"-db-aaaa") != 1 || node.agent.unconfirmedRemovals["db-aaaa"] {
					t.Errorf("want one start and no removal owed: %v", node.fake.log())
				}
				if node.state("db-aaaa") != types.InstanceRunning {
					t.Errorf("state %q once readable, want running", node.state("db-aaaa"))
				}
				node.fake.exit(t, containerID)
				runVolumeGateCycles(t, node.agent, 2)
				if restarts := node.cluster.value(types.KeyObservedInstanceRestarts("db-aaaa")); restarts != "1" {
					t.Errorf("the next exit counts %q restarts, want 1", restarts)
				}
			})
		}
	}
}

// TestIncarnationReplacedOnceReadable: an ID created again while the agent was down is not recorded as the new
// incarnation while its container cannot be read; the old container is replaced afterwards (M358).
func TestIncarnationReplacedOnceReadable(t *testing.T) {
	node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
	node.cluster.put(t, types.KeyDerivedInstanceIncarnation("web-aaaa"), "2")
	node.fake.breakContainer(t, containerID)
	node.cycles(t)
	if observed := node.cluster.value(types.KeyObservedInstanceIncarnation("web-aaaa")); observed != "1" {
		t.Errorf("incarnation %s is recorded although its container was not looked up", observed)
	}
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "c", containerID, "broken")))
	node.cycles(t)
	if node.fake.exists(containerID) || node.runs("web-web-aaaa") != 2 {
		t.Errorf("the container of incarnation 1 is not replaced: %v", node.fake.log())
	}
}

// TestUnwantedUnreadableContainerIsNotStopped: an instance that left the node is stopped only once its container
// is established as its own (M358).
func TestUnwantedUnreadableContainerIsNotStopped(t *testing.T) {
	node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
	node.fake.breakContainer(t, containerID)
	node.unplace(t, "web-aaaa")
	node.cycles(t)
	node.assertUntouched(t, []string{containerID}, "web-web-aaaa")
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "c", containerID, "broken")))
	node.cycles(t)
	if node.fake.exists(containerID) {
		t.Errorf("the container is not removed once readable: %v", node.fake.log())
	}
}

// TestInspectionsPerCycle: a container that stays unreadable is asked about a bounded number of times per
// question and cycle (the list and the mount report): in two calls for its whole namespace, then alone (M358).
func TestInspectionsPerCycle(t *testing.T) {
	const inspectionsPerQuestion = 3 // the batch, the batch after the new list, and the container alone
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.place(t, "web-aaaa", plainService)
	node.cycles(t)
	containerID := node.fake.idOf("web-web-aaaa")
	node.newProcess(t)
	node.fake.breakContainer(t, containerID)
	inspections := func() int {
		read, _ := os.ReadFile(filepath.Join(node.fake.state, "brokeninspects")) //nolint:gosec // the fake's own file
		return len(strings.Fields(string(read)))
	}
	for cycle := range 5 {
		before := inspections()
		runVolumeGateCycles(t, node.agent, 1)
		if count := inspections() - before; count > 2*inspectionsPerQuestion {
			t.Errorf("cycle %d: %d inspections", cycle, count)
		} else {
			t.Logf("cycle %d: %d inspections", cycle, count)
		}
	}
}

// TestStartLookupFailureOwesNoRemoval: a start whose look-up fails leaves the instance pending, with nothing
// recorded and no removal owed (M358).
func TestStartLookupFailureOwesNoRemoval(t *testing.T) {
	cluster := newExclusiveCluster(t, true, volumeGateNodeID)
	simulator := runtime.NewSimulatorRuntime()
	nodeAgent := New(volumeGateNodeID, cluster.store, unreadablePreviousRuntime{Runtime: simulator})
	placePlainInstance(t, cluster, "web-aaaa")
	cluster.put(t, types.KeyDerivedInstanceIncarnation("web-aaaa"), "1")
	runVolumeGateCycles(t, nodeAgent, releaseCycleCount)
	state := cluster.value(types.KeyObservedInstanceState("web-aaaa"))
	reason := cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if state != string(types.InstancePending) || !strings.Contains(reason, "cannot look up the previous container") {
		t.Errorf("state %q, reason %q", state, reason)
	}
	if nodeAgent.unconfirmedRemovals["web-aaaa"] || cluster.value(types.KeyObservedInstanceIncarnation("web-aaaa")) != "" {
		t.Errorf("a removal is owed or a start recorded without a look-up")
	}
}

// unreadablePreviousRuntime refuses every start because the previous container cannot be looked up.
type unreadablePreviousRuntime struct {
	runtime.Runtime // Runtime serves everything else.
}

// Start fails with the mark.
func (unreadablePreviousRuntime) Start(_ context.Context, spec runtime.Spec) error {
	return &runtime.StartError{ID: spec.ID, Reason: "no answer", PreviousContainer: runtime.PreviousContainerNotLookedUp}
}

// TestNerdctlStartMarksAFailedLookup: the runtime's own start says that it could not look up, not that a removal
// failed.
func TestNerdctlStartMarksAFailedLookup(t *testing.T) {
	node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
	node.fake.breakContainer(t, containerID)
	if claimError := node.agent.ClaimContainerOwner(context.Background()); claimError != nil {
		t.Fatal(claimError)
	}
	startError := node.runtime.Start(context.Background(), runtime.Spec{ID: "web-aaaa", ServiceName: plainService, Image: exclusiveImage})
	var marked *runtime.StartError
	if !errors.As(startError, &marked) || marked.PreviousContainer != runtime.PreviousContainerNotLookedUp {
		t.Errorf("start error %v, want one that could not look up", startError)
	}
	node.assertUntouched(t, []string{containerID}, "web-web-aaaa")
}

// TestStoredConflictOfAnEarlierVersionEnds: a conflict that names a container without the prefix ends as any
// other once at most one container uses the volume.
func TestStoredConflictOfAnEarlierVersionEnds(t *testing.T) {
	node := newNerdctlNode(t)
	node.place(t, "db-aaaa", exclusiveService)
	node.cycles(t)
	key := types.KeyObservedNodeVolumeConflict(volumeGateNodeID, attachRepairVolumeName)
	node.cluster.put(t, key, string(types.VolumeConflict{Instances: []string{"db-aaaa", "debug"}}.Encode()))
	node.newProcess(t)
	node.cycles(t)
	if stored := node.cluster.value(key); stored != "" {
		t.Errorf("the conflict is still stored: %s", stored)
	}
}

// instanceFacts returns every observed fact of the instance but its reason.
func (node *nerdctlNode) instanceFacts(t *testing.T, instanceID string) map[string]string {
	t.Helper()
	facts, scanError := node.cluster.store.Scan(context.Background(), "observed/instance/"+instanceID+"/")
	node.fake.must(t, scanError)
	found := make(map[string]string, len(facts))
	for _, fact := range facts {
		if fact.Key != types.KeyObservedInstanceStatusReason(instanceID) {
			found[fact.Key] = string(fact.Value)
		}
	}
	return found
}

// TestUnreadableContainerGivesAReason: while its container cannot be read the instance says why, written once,
// with its recorded state and endpoint unchanged; the reason goes when the container is read again (M358).
func TestUnreadableContainerGivesAReason(t *testing.T) {
	node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
	recorded := node.instanceFacts(t, "web-aaaa")
	node.fake.breakContainer(t, containerID)
	runVolumeGateCycles(t, node.agent, 1)
	first, readError := node.cluster.store.Get(context.Background(), types.KeyObservedInstanceStatusReason("web-aaaa"))
	node.fake.must(t, readError)
	if !strings.HasPrefix(string(first.Value), "its container cannot be read: ") {
		t.Fatalf("reason %q", first.Value)
	}
	node.cycles(t)
	later, readError := node.cluster.store.Get(context.Background(), types.KeyObservedInstanceStatusReason("web-aaaa"))
	node.fake.must(t, readError)
	if later.Revision != first.Revision {
		t.Errorf("the reason was written again")
	}
	if now := node.instanceFacts(t, "web-aaaa"); !maps.Equal(now, recorded) {
		t.Errorf("recorded facts changed: %v, before %v", now, recorded)
	}
	node.fake.must(t, os.Remove(filepath.Join(node.fake.state, "c", containerID, "broken")))
	node.cycles(t)
	if reason := node.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa")); reason != "running" {
		t.Errorf("reason %q once readable, want running", reason)
	}
}

// TestUnreadableContainerWithoutStateIsPending: with no recorded state the instance is pending with the reason.
func TestUnreadableContainerWithoutStateIsPending(t *testing.T) {
	node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
	node.fake.must(t, node.cluster.store.Delete(context.Background(), types.KeyObservedInstanceState("web-aaaa")))
	node.fake.breakContainer(t, containerID)
	node.cycles(t)
	reason := node.cluster.value(types.KeyObservedInstanceStatusReason("web-aaaa"))
	if node.state("web-aaaa") != types.InstancePending || !strings.HasPrefix(reason, "its container cannot be read: ") {
		t.Errorf("state %q, reason %q", node.state("web-aaaa"), reason)
	}
}

// TestContainerIDThatIsAPrefixOfAnother: an inspection of an ID answers about every container whose ID starts
// with it; the one with the exact ID is read, whatever the order, and nothing is unreadable (M358).
func TestContainerIDThatIsAPrefixOfAnother(t *testing.T) {
	for _, reversed := range []bool{false, true} {
		node := newNerdctlNode(t)
		for containerID, source := range map[string]string{"etcd": "/srv/etcd", "etcd-backup": "/srv/backup"} {
			directory := filepath.Join(node.fake.state, "c", containerID)
			node.fake.must(t, os.Mkdir(directory, 0o700))
			for file, content := range map[string]string{"name": "", "labels": "", "mounts": source + "\n",
				"running": "true\n", "status": "running\n", "namespace": "tools\n"} {
				node.fake.must(t, os.WriteFile(filepath.Join(directory, file), []byte(content), 0o600))
			}
		}
		if reversed {
			node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "reverse_matches"), nil, 0o600))
		}
		node.place(t, "db-aaaa", exclusiveService)
		node.cycles(t)
		if node.state("db-aaaa") != types.InstanceRunning {
			t.Errorf("reversed=%t: db-aaaa %q: %q", reversed, node.state("db-aaaa"),
				node.cluster.value(types.KeyObservedInstanceStatusReason("db-aaaa")))
		}
	}
}

// TestActingOnAnIDNeverReachesALongerOne: with a container whose ID starts with the own one, the own is read
// exactly, nerdctl refuses to act while both exist, and once the own is gone nothing acts on the longer (M358).
func TestActingOnAnIDNeverReachesALongerOne(t *testing.T) {
	for _, reversed := range []bool{false, true} {
		node, containerID := restartedOverContainer(t, plainService, "web-aaaa")
		node.cycles(t) // the new process recovers its container
		longer := containerID + "-backup"
		directory := filepath.Join(node.fake.state, "c", longer)
		node.fake.must(t, os.CopyFS(directory, os.DirFS(filepath.Join(node.fake.state, "c", containerID))))
		node.fake.must(t, os.WriteFile(filepath.Join(directory, "name"), []byte("other"), 0o600))
		node.fake.must(t, os.WriteFile(filepath.Join(directory, "labels"), nil, 0o600))
		if reversed {
			node.fake.must(t, os.WriteFile(filepath.Join(node.fake.state, "reverse_matches"), nil, 0o600))
		}
		status, statusError := node.runtime.Status(context.Background(), "web-aaaa")
		if statusError != nil || !status.Running || status.StateUnknown {
			t.Errorf("reversed=%t: own status %+v, %v", reversed, status, statusError)
		}
		if stopError := node.runtime.Stop(context.Background(), "web-aaaa"); stopError == nil {
			t.Error("nerdctl cannot act on a prefix of two: the stop must fail")
		}
		node.fake.remove(t, containerID)
		execError := node.runtime.Exec(context.Background(), "web-aaaa", runtime.ExecSpec{Command: "true"})
		_, captureError := node.runtime.ExecCapture(context.Background(), "web-aaaa",
			runtime.ExecSpec{Command: "true"}, runtime.ExecCapturePolicy{})
		if execError == nil || captureError == nil {
			t.Errorf("exec without the own container: %v, %v", execError, captureError)
		}
		if stopError := node.runtime.Stop(context.Background(), "web-aaaa"); stopError != nil {
			t.Errorf("the own container is gone, the stop succeeds: %v", stopError)
		}
		for _, event := range node.fake.log() {
			if strings.HasSuffix(event, " other") {
				t.Errorf("the longer container was acted on: %v", node.fake.log())
			}
		}
		if !node.fake.exists(longer) {
			t.Error("the longer container is gone")
		}
	}
}
