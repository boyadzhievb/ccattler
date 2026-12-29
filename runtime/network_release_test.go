// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_release_test.go tests what a container holds in the network and when it is released (M360), on a
// fake machine whose plugins answer as the real ones do.
package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// networkTestSpec is the spec of an instance of the service "web".
func networkTestSpec(instanceID string) Spec {
	return Spec{ID: instanceID, ServiceName: "web", Image: "nginx"}
}

// mustStart starts the instance.
func mustStart(t *testing.T, containerdRuntime *ContainerdRuntime, instanceID string) {
	t.Helper()
	if startError := containerdRuntime.Start(context.Background(), networkTestSpec(instanceID)); startError != nil {
		t.Fatalf("start %s: %v", instanceID, startError)
	}
}

// assertHolds fails unless the machine holds exactly these resources of the ID.
func assertHolds(t *testing.T, machine *fakeMachine, instanceID string, want ...string) {
	t.Helper()
	if held := machine.holds(instanceID); !slices.Equal(held, want) {
		t.Errorf("%s holds %v, want %v", instanceID, held, want)
	}
}

// removeContainerOf takes the instance's container and its snapshot away, as if it had never been created.
func (machine *fakeMachine) removeContainerOf(instanceID string) {
	machine.store.mutex.Lock()
	var snapshotKeys []string
	for name, container := range machine.store.containers {
		if container.instanceID == instanceID {
			snapshotKeys = append(snapshotKeys, container.snapshotKey)
			delete(machine.store.containers, name)
		}
	}
	machine.store.mutex.Unlock()
	for _, key := range snapshotKeys {
		machine.dropSnapshot(key)
	}
}

// orphan leaves what an agent of this version leaves of a container that is gone: everything, record included.
func (machine *fakeMachine) orphan(t *testing.T, instanceID string) {
	t.Helper()
	mustStart(t, machine.newRuntime(), instanceID)
	machine.removeContainerOf(instanceID)
}

// placedOnly judges these instances as ones that may run here, and every other as finished.
func placedOnly(placed ...string) InstanceJudge {
	placedInstances := map[string]bool{}
	for _, instanceID := range placed {
		placedInstances[instanceID] = true
	}
	return func(_ context.Context, instanceID string) InstanceJudgement {
		if placedInstances[instanceID] {
			return InstanceJudgement{Verdict: InstanceMayRun}
		}
		return InstanceJudgement{Verdict: InstanceFinished}
	}
}

// sweepOnce runs one sweep of the agent process, with only these instances placed here.
func (machine *fakeMachine) sweepOnce(containerdRuntime *ContainerdRuntime, placed ...string) types.NetworkLeftovers {
	leftovers, _ := containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly(placed...))
	return leftovers
}

// sweep runs the sweep of one agent process until a second reading and every release has had its turn.
func (machine *fakeMachine) sweep(containerdRuntime *ContainerdRuntime, placed ...string) types.NetworkLeftovers {
	var leftovers types.NetworkLeftovers
	for range 12 {
		leftovers = machine.sweepOnce(containerdRuntime, placed...)
		machine.advance(time.Minute + time.Second)
	}
	return leftovers
}

// deletes counts the plugin's delete calls for the ID.
func (machine *fakeMachine) deletes(instanceID string) int {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	count := 0
	for _, entry := range machine.log {
		if entry == "del "+instanceID {
			count++
		}
	}
	return count
}

// breakPlugin makes the delete of one ID misbehave; "" makes it work again.
func (machine *fakeMachine) breakPlugin(instanceID string, mode string) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.plugin[instanceID] = mode
}

// TestStartReleasesLeftovers: whatever one of the resources is left of an ID without a container, its start
// succeeds at the first attempt.
func TestStartReleasesLeftovers(t *testing.T) {
	cases := map[string]func(t *testing.T, machine *fakeMachine){
		"only a namespace": func(t *testing.T, machine *fakeMachine) {
			machine.dies = "container" // after the record and the namespace
			killedStart(t, machine, "web-a")
		},
		"only a reservation": func(_ *testing.T, machine *fakeMachine) {
			machine.leftover("web-a")
			machine.powerOff()
		},
		"both":          func(_ *testing.T, machine *fakeMachine) { machine.leftover("web-a") },
		"with a record": func(t *testing.T, machine *fakeMachine) { machine.orphan(t, "web-a") },
		"reservation without eth0": func(t *testing.T, machine *fakeMachine) {
			machine.orphan(t, "web-a")
			machine.powerOff()
			for _, address := range machine.reservations("web-a") {
				mustWrite(t, filepath.Join(machine.root, "networks", fakeNetworkName, address), "web-a")
			}
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			arrange(t, machine)
			containerdRuntime := machine.newRuntime()
			mustStart(t, containerdRuntime, "web-a")
			assertHolds(t, machine, "web-a", runningHoldings...)
			if reserved := machine.reservations("web-a"); len(reserved) != 1 || machine.rulesOf("web-a") != 2 {
				t.Errorf("reservations %v, rules %d; want one address with one rule and chain", reserved, machine.rulesOf("web-a"))
			}
		})
	}
}

// mustWrite writes a file of the fake machine.
func mustWrite(t *testing.T, path string, content string) {
	t.Helper()
	if makeError := os.MkdirAll(filepath.Dir(path), 0o700); makeError != nil {
		t.Fatal(makeError)
	}
	if writeError := os.WriteFile(path, []byte(content), 0o600); writeError != nil { //nolint:gosec // test path
		t.Fatal(writeError)
	}
}

// killedStart runs a start whose agent process is killed at the step the machine names.
func killedStart(t *testing.T, machine *fakeMachine, instanceID string) {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != agentKilled {
			t.Fatalf("the start did not reach the step: %v", recovered)
		}
	}()
	_ = machine.newRuntime().Start(context.Background(), networkTestSpec(instanceID))
}

// keptAddress is what a released instance holds while it stays placed on the node (D12).
var keptAddress = []string{"reservation", "record"}

// TestStopReleasesNetworkOfEarlierAgent: the removal of a container releases its network, whichever agent
// process started it, also without the record an earlier version did not write.
func TestStopReleasesNetworkOfEarlierAgent(t *testing.T) {
	for name, withoutRecord := range map[string]bool{"recorded": false, "of an earlier version": true} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			mustStart(t, machine.newRuntime(), "web-a")
			mustStart(t, machine.newRuntime(), "web-b")
			if withoutRecord {
				_ = os.Remove(filepath.Join(machine.root, "records", "web-a.json"))
			}
			if stopError := machine.newRuntime().Stop(context.Background(), "web-a"); stopError != nil {
				t.Fatal(stopError)
			}
			assertHolds(t, machine, "web-a", keptAddress...)
			assertHolds(t, machine, "web-b", runningHoldings...)
			machine.sweep(machine.newRuntime(), "web-b")
			assertHolds(t, machine, "web-a")
		})
	}
}

// TestReleaseIsJudgedByWhatIsLeft: success with the reservation left is not released and is retried; an error
// after releasing everything is released.
func TestReleaseIsJudgedByWhatIsLeft(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-keeps")
	mustStart(t, containerdRuntime, "web-errors")
	machine.breakPlugin("web-keeps", pluginKeepsReservation)
	machine.breakPlugin("web-errors", pluginErrorsAfter)
	for _, instanceID := range []string{"web-keeps", "web-errors"} {
		if stopError := containerdRuntime.Stop(context.Background(), instanceID); stopError != nil {
			t.Fatalf("a failed release is not a failed stop: %v", stopError)
		}
	}
	assertHolds(t, machine, "web-errors", keptAddress...)
	assertHolds(t, machine, "web-keeps", keptAddress...)
	leftovers := machine.sweep(containerdRuntime) // neither ID is placed here any more
	if leftovers.Failed != 1 || len(leftovers.Entries) != 1 || leftovers.Entries[0].Name != "web-keeps" {
		t.Errorf("leftovers %+v, want the one failed release", leftovers)
	}
	machine.breakPlugin("web-keeps", "")
	if leftovers = machine.sweep(containerdRuntime); !leftovers.Empty() {
		t.Errorf("leftovers %+v after the retry", leftovers)
	}
	assertHolds(t, machine, "web-keeps")
}

// foreignRules adds rules of another container and of another network, and returns how to check them.
func foreignRules(machine *fakeMachine) func(t *testing.T) {
	foreign := [][]string{
		{"POSTROUTING", "-s", "10.4.0.2/32", "-m", "comment", "--comment", `name: "other" id: "web-a"`, "-j", "CNI-foreign"},
		{"POSTROUTING", "-s", "10.4.0.3/32", "-m", "comment", "--comment", `name: "cca-net" id: "web-a"`, "-j", "CNI-foreign"},
		{"POSTROUTING", "-s", "10.4.0.4/32", "-j", "MASQUERADE"},
		{"CNI-foreign", "-j", "ACCEPT"},
	}
	machine.chains["CNI-foreign"] = true
	machine.rules = append(machine.rules, foreign...)
	return func(t *testing.T) {
		t.Helper()
		for _, rule := range foreign {
			if !slices.ContainsFunc(machine.rules, func(kept []string) bool { return slices.Equal(kept, rule) }) {
				t.Errorf("foreign rule %v is gone", rule)
			}
		}
	}
}

// TestReleaseRemovesSurvivingNATRules: the plugin leaves the rules of an ID whose interface is gone; exactly
// those and their chain are removed, and the ID starts again.
func TestReleaseRemovesSurvivingNATRules(t *testing.T) {
	machine := newFakeMachine(t)
	machine.orphan(t, "web-a")
	mustStart(t, machine.newRuntime(), "web-b")
	assertForeign := foreignRules(machine)
	_ = machine.removeNamespace(machine.namespace("web-a"))
	containerdRuntime := machine.newRuntime()
	if leftovers := machine.sweep(containerdRuntime); !leftovers.Empty() {
		t.Errorf("leftovers %+v", leftovers)
	}
	assertHolds(t, machine, "web-a")
	assertHolds(t, machine, "web-b", runningHoldings...)
	assertForeign(t)
	mustStart(t, containerdRuntime, "web-a")
	assertHolds(t, machine, "web-a", runningHoldings...)

	machine.natError = errors.New("iptables: permission denied")
	_ = containerdRuntime.Stop(context.Background(), "web-a")
	if held := machine.holds("web-a"); !slices.Contains(held, "record") {
		t.Errorf("rules that cannot be read count as not released, holds %v", held)
	}
}

// TestPartialReleaseKeepsItsProof: a release that fails after the stored attachment is gone still has its
// proof, for the next cycle and for the next agent process.
func TestPartialReleaseKeepsItsProof(t *testing.T) {
	machine := newFakeMachine(t)
	machine.leftover("web-a")
	machine.breakPlugin("web-a", pluginStopsHalfway)
	machine.natError = errors.New("iptables is busy")
	machine.sweep(machine.newRuntime())
	if held := machine.holds("web-a"); slices.Contains(held, "attachment") || !slices.Contains(held, "record") {
		t.Fatalf("after the halfway release the machine holds %v", held)
	}
	machine.natError = nil
	machine.breakPlugin("web-a", "")
	if leftovers := machine.sweep(machine.newRuntime()); !leftovers.Empty() {
		t.Errorf("leftovers %+v", leftovers)
	}
	assertHolds(t, machine, "web-a")
}

// TestSweepKeepsResourcesWithoutRecord: what no record of CCattler names stays and is reported.
func TestSweepKeepsResourcesWithoutRecord(t *testing.T) {
	t.Run("resources of others", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustWrite(t, machine.namespace("foo"), "")
		_, _ = machine.reserve("podman", "foo\r\neth0", "")
		machine.writeAttachment(fakeNetworkName, "web-x", "/var/run/netns/other", "10.100.1.9")
		leftovers := machine.sweep(machine.newRuntime())
		if leftovers.Preserved != 3 || leftovers.Failed != 0 || len(leftovers.Entries) != 3 {
			t.Errorf("leftovers %+v, want three preserved", leftovers)
		}
		assertKept(t, machine.namespace("foo"), machine.attachment(fakeNetworkName, "web-x"))
		if entries, _ := os.ReadDir(filepath.Join(machine.root, "networks", "podman")); len(entries) != 2 {
			t.Errorf("the other network's reservation is gone: %v", entries)
		}
	})
	t.Run("damaged record", func(t *testing.T) {
		for _, content := range []string{"", "{", `{"instance_id":"web-other","network":"cca-net"}`} {
			machine := newFakeMachine(t)
			mustWrite(t, machine.namespace("web-a"), "")
			mustWrite(t, filepath.Join(machine.root, "records", "web-a.json"), content)
			mustWrite(t, machine.attachment(fakeNetworkName, "web-a"), content)
			leftovers := machine.sweep(machine.newRuntime())
			if leftovers.Preserved == 0 || machine.deletes("web-a") != 0 {
				t.Errorf("record %q: leftovers %+v, deletes %d", content, leftovers, machine.deletes("web-a"))
			}
			assertKept(t, machine.namespace("web-a"), machine.attachment(fakeNetworkName, "web-a"))
		}
	})
	t.Run("record of another path", func(t *testing.T) {
		machine := newFakeMachine(t)
		mustWrite(t, machine.namespace("web-a"), "")
		mustWrite(t, filepath.Join(machine.root, "records", "web-a.json"),
			`{"instance_id":"web-a","network":"cca-net","namespace_path":"/var/run/netns/cca-web-b"}`)
		if leftovers := machine.sweep(machine.newRuntime()); leftovers.Preserved == 0 {
			t.Errorf("leftovers %+v", leftovers)
		}
		assertKept(t, machine.namespace("web-a"))
	})
	t.Run("rules alone", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.addRule("10.100.1.7", "web-gone")
		leftovers := machine.sweep(machine.newRuntime())
		if leftovers.Preserved != 1 || machine.rulesOf("web-gone") != 2 {
			t.Errorf("leftovers %+v, rules %d", leftovers, machine.rulesOf("web-gone"))
		}
	})
}

// assertKept fails unless every file still exists.
func assertKept(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, statError := os.Stat(path); statError != nil {
			t.Errorf("%s is gone: %v", path, statError)
		}
	}
}

// TestSweepReleasesLeftoversOfEarlierVersion: leftovers with only the library's stored attachment go, a few per
// cycle and after a second reading, while the running containers keep their addresses.
func TestSweepReleasesLeftoversOfEarlierVersion(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.leftover("web-a")
		if leftovers := machine.sweep(machine.newRuntime()); !leftovers.Empty() {
			t.Errorf("leftovers %+v", leftovers)
		}
		assertHolds(t, machine, "web-a")
	})
	t.Run("with running containers", func(t *testing.T) {
		machine := newFakeMachine(t)
		running := []string{"web-r1", "web-r2", "web-r3", "web-r4", "web-r5", "web-r6", "web-r7"}
		addresses := map[string]string{}
		for _, instanceID := range running {
			mustStart(t, machine.newRuntime(), instanceID)
			_ = os.Remove(filepath.Join(machine.root, "records", instanceID+".json"))
			addresses[instanceID] = strings.Join(machine.reservations(instanceID), ",")
		}
		for index := range 29 {
			machine.leftover("old-" + strconv.Itoa(index))
		}
		cycles := sweepInCycles(t, machine, 29)
		if cycles < 6 {
			t.Errorf("29 leftovers were released in %d cycles, want at most 5 each", cycles)
		}
		for _, instanceID := range running {
			if held := strings.Join(machine.reservations(instanceID), ","); held != addresses[instanceID] || machine.deletes(instanceID) != 0 {
				t.Errorf("%s: address %s, was %s", instanceID, held, addresses[instanceID])
			}
		}
	})
}

// sweepInCycles runs the sweep over the leftovers "old-*", starting a new instance meanwhile, and returns how
// many cycles released something.
func sweepInCycles(t *testing.T, machine *fakeMachine, leftoverCount int) int {
	t.Helper()
	containerdRuntime := machine.newRuntime()
	released := func() int {
		count := 0
		for index := range leftoverCount {
			count += machine.deletes("old-" + strconv.Itoa(index))
		}
		return count
	}
	containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly())
	machine.advance(59 * time.Second)
	containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly())
	if released() != 0 {
		t.Errorf("%d released before the second reading", released())
	}
	machine.advance(2 * time.Second)
	cycles := 0
	for range 20 {
		before := released()
		containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly())
		if step := released() - before; step > 5 {
			t.Errorf("%d released in one cycle", step)
		} else if step > 0 {
			cycles++
			if cycles == 1 {
				mustStart(t, containerdRuntime, "web-new")
			}
		}
	}
	if released() != leftoverCount {
		t.Errorf("%d released, want %d", released(), leftoverCount)
	}
	assertHolds(t, machine, "web-new", runningHoldings...)
	return cycles
}

// TestSweepKeepsNetworkOfExistingContainers: a container that runs, has exited, or uses the namespace from
// another containerd namespace is never absent; nor is one that appears between the readings.
func TestSweepKeepsNetworkOfExistingContainers(t *testing.T) {
	t.Run("existing", func(t *testing.T) {
		machine := newFakeMachine(t)
		for _, instanceID := range []string{"web-run", "web-exit", "web-other"} {
			mustStart(t, machine.newRuntime(), instanceID)
		}
		machine.exit("web-exit")
		machine.removeContainerOf("web-other")
		machine.store.PutIn("k8s.io", "bystander", nil)
		machine.store.containers["k8s.io/bystander"].netnsPath = machine.namespace("web-other")
		machine.sweep(machine.newRuntime())
		for _, instanceID := range []string{"web-run", "web-exit", "web-other"} {
			assertHolds(t, machine, instanceID, runningHoldings...)
		}
	})
	t.Run("appears late", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.leftover("web-a")
		containerdRuntime := machine.newRuntime()
		containerdRuntime.SweepNetworkLeftovers(context.Background(), placedOnly())
		machine.store.Put("web-web-a", map[string]string{containerLabelInstanceID: "web-a"})
		machine.sweep(containerdRuntime)
		assertHolds(t, machine, "web-a", "namespace", "reservation", "rules", "attachment")
		if machine.deletes("web-a") != 0 {
			t.Error("the plugin's delete ran for a container that exists")
		}
	})
}

// TestSweepKeepsNamespaceWithProcess: a namespace in which a process lives stays until the process is gone, and
// so does one whose processes cannot be read.
func TestSweepKeepsNamespaceWithProcess(t *testing.T) {
	for name, arrange := range map[string]func(machine *fakeMachine, on bool){
		"a process": func(machine *fakeMachine, on bool) { machine.processes[machine.namespace("web-a")] = on },
		"processes cannot be read": func(machine *fakeMachine, on bool) {
			machine.procError = nil
			if on {
				machine.procError = errors.New("permission denied")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.orphan(t, "web-a")
			arrange(machine, true)
			containerdRuntime := machine.newRuntime()
			if leftovers := machine.sweep(containerdRuntime); leftovers.Failed != 1 || machine.deletes("web-a") != 0 {
				t.Errorf("leftovers %+v, deletes %d", leftovers, machine.deletes("web-a"))
			}
			assertHolds(t, machine, "web-a", runningHoldings...)
			arrange(machine, false)
			machine.sweep(containerdRuntime)
			assertHolds(t, machine, "web-a")
		})
	}
}

// TestSweepDuringConcurrentStart: a release by another CCattler process never takes what a start is creating,
// and a leftover's network is released once, its kept address at most once, in whatever order the two run.
func TestSweepDuringConcurrentStart(t *testing.T) {
	steps := []string{"namespace", "container", "setup", "task", "task-start"}
	for _, step := range steps {
		t.Run("another process at "+step, func(t *testing.T) {
			machine := newFakeMachine(t)
			sweeper := machine.newRuntime() // both its readings fall between the steps of the start
			sweeping := atStep(machine, step, func() { machine.sweep(sweeper) })
			mustStart(t, machine.newRuntime(), "web-a")
			sweeping.Wait()
			assertHolds(t, machine, "web-a", runningHoldings...)
			if machine.deletes("web-a") != 0 {
				t.Errorf("%d deletes during a start", machine.deletes("web-a"))
			}
		})
	}
	t.Run("same id", func(t *testing.T) {
		for _, step := range []string{"", "delete", "remove-namespace", betweenReleaseAndCreation, "namespace", "container"} {
			t.Run("other side at "+step, func(t *testing.T) { startAgainstSweep(t, step) })
		}
	})
}

// atStep runs the action beside the machine's first pass through the step, and goes on when the action is
// done or waits. The returned group is waited for after the step has been passed.
func atStep(machine *fakeMachine, step string, action func()) *sync.WaitGroup {
	var running sync.WaitGroup
	var once sync.Once
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.onStep = func(current string) {
		if current != step {
			return
		}
		once.Do(func() {
			done := make(chan struct{})
			running.Add(1)
			go func() {
				defer running.Done()
				defer close(done)
				action()
			}()
			select {
			case <-done:
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
	return &running
}

// betweenReleaseAndCreation is the moment at which a start has released the leftover, its address kept, and has
// created nothing yet: it holds no lock of the network.
const betweenReleaseAndCreation = "between release and creation"

// startAgainstSweep lets a start under a stale ID and its cleanup meet at the step; "" runs them at once.
func startAgainstSweep(t *testing.T, step string) {
	t.Helper()
	machine := newFakeMachine(t)
	machine.orphan(t, "web-a")
	sweeper, starter := machine.newRuntime(), machine.newRuntime()
	sweeper.SweepNetworkLeftovers(context.Background(), placedOnly())
	machine.advance(2 * time.Minute)
	start := func() { _ = starter.Start(context.Background(), networkTestSpec("web-a")) }
	sweep := func() { sweeper.SweepNetworkLeftovers(context.Background(), placedOnly()) }
	switch step {
	case "delete", "remove-namespace": // the cleanup is first, the start comes at its step
		other := atStep(machine, step, start)
		sweep()
		other.Wait()
	case "":
		var both sync.WaitGroup
		both.Add(2)
		go func() { defer both.Done(); start() }()
		go func() { defer both.Done(); sweep() }()
		both.Wait()
	case betweenReleaseAndCreation:
		lock := starter.host.lockStart
		var once sync.Once
		starter.host.lockStart = func(ctx context.Context, directory string, name string, exclusive bool) (func(), error) {
			once.Do(sweep)
			return lock(ctx, directory, name, exclusive)
		}
		start()
		if released := machine.releasesOf("web-a"); !slices.Equal(released, []string{foundNetwork, foundAddress}) {
			t.Errorf("released %v, want the network and then its kept address", released)
		}
	default: // the start is first: it releases the leftover itself, the cleanup comes while it creates
		other := atStep(machine, step, sweep)
		machine.mutex.Lock()
		hook, past := machine.onStep, false
		machine.onStep = func(current string) {
			past = past || current == "delete"
			if past {
				hook(current)
			}
		}
		machine.mutex.Unlock()
		start()
		other.Wait()
	}
	mustStart(t, starter, "web-a")
	machine.sweep(sweeper)
	assertHolds(t, machine, "web-a", runningHoldings...)
	released := machine.releasesOf("web-a")
	if len(released) == 0 || released[0] != foundNetwork || len(released) > 2 || len(released) == 2 && released[1] != foundAddress {
		t.Errorf("released %v, want the network once and its kept address at most once", released)
	}
	if machine.deletes("web-a") != len(released) {
		t.Errorf("%d deletes, %d of them before the new network: the started container's was released",
			machine.deletes("web-a"), len(released))
	}
}

// releasesOf returns what each delete of the leftover found: those after its own creation and before the next.
func (machine *fakeMachine) releasesOf(instanceID string) []string {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	var released []string
	creations := 0
	for _, entry := range machine.log {
		found, named := strings.CutSuffix(entry, " "+instanceID)
		switch {
		case !named:
		case found == "add":
			creations++
		case creations == 1 && (found == foundNetwork || found == foundAddress || found == foundNothing):
			released = append(released, found)
		}
	}
	return released
}

// TestFailedStartsLeaveNoNetwork: starts that fail at every step, many times, leave nothing behind.
func TestFailedStartsLeaveNoNetwork(t *testing.T) {
	for _, step := range []string{"namespace", "container", "setup", "task", "task-start"} {
		t.Run(step, func(t *testing.T) {
			machine := newFakeMachine(t)
			containerdRuntime := machine.newRuntime()
			machine.refuses[step] = true
			for range 50 {
				if startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a")); startError == nil {
					t.Fatal("the start did not fail")
				}
			}
			// Once the task's start was called, the address stays while the instance may run (D16).
			if step == "task-start" {
				assertHolds(t, machine, "web-a", keptAddress...)
				machine.sweep(containerdRuntime)
			}
			assertHolds(t, machine, "web-a")
			if len(machine.chains) != 0 || len(machine.addresses) != 0 {
				t.Errorf("chains %v, interfaces %v", machine.chains, machine.addresses)
			}
		})
	}
}

// TestAgentDeathDuringStartLeavesNoNetwork: an agent killed at any step of a start leaves nothing that the next
// one cannot release, and the instance starts under its ID.
func TestAgentDeathDuringStartLeavesNoNetwork(t *testing.T) {
	steps := []string{"namespace", "container", "setup", "task", "task-start", "after-setup"}
	for _, step := range steps {
		t.Run(step, func(t *testing.T) {
			machine := newFakeMachine(t)
			if step == "after-setup" {
				machine.dies = "task"
			} else {
				machine.dies = step
			}
			killedStart(t, machine, "web-a")
			containerdRuntime := machine.newRuntime()
			if _, listError := containerdRuntime.List(context.Background()); listError != nil {
				t.Fatal(listError)
			}
			mustStart(t, containerdRuntime, "web-a")
			assertHolds(t, machine, "web-a", runningHoldings...)
			if reserved := machine.reservations("web-a"); len(reserved) != 1 || machine.rulesOf("web-a") != 2 {
				t.Errorf("reservations %v, rules %d", reserved, machine.rulesOf("web-a"))
			}
			if stopError := containerdRuntime.Stop(context.Background(), "web-a"); stopError != nil {
				t.Fatal(stopError)
			}
			assertHolds(t, machine, "web-a", keptAddress...)
			machine.sweep(containerdRuntime) // not placed any more
			assertHolds(t, machine, "web-a")
		})
	}
}

// TestNATChainNameIsThePlugins: the chain's name is the one the plugin computes (a rule seen on cca-iso).
func TestNATChainNameIsThePlugins(t *testing.T) {
	if chain := natChainName("cca-net", "34358a9fd5"); chain != "CNI-33793a34ea4f2294ff071a18" {
		t.Errorf("chain %s", chain)
	}
}

// TestRuntimeWithoutCycleStartsAndStops: with nothing calling the sweep, failing releases use up their time;
// starts without leftovers and stops still work, and the time is there again a minute later.
func TestRuntimeWithoutCycleStartsAndStops(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	for _, instanceID := range []string{"web-a", "web-b"} {
		machine.leftover(instanceID)
		machine.BreakPlugin(instanceID, true)
	}
	mustStart(t, containerdRuntime, "web-c")
	for _, instanceID := range []string{"web-a", "web-b"} {
		if startError := containerdRuntime.Start(context.Background(), networkTestSpec(instanceID)); startError == nil {
			t.Fatalf("%s started over its leftover", instanceID)
		}
	}
	machine.BreakPlugin("web-c", true)
	if stopError := containerdRuntime.Stop(context.Background(), "web-c"); stopError != nil {
		t.Fatal(stopError)
	}
	if calls := machine.deletes("web-a") + machine.deletes("web-b") + machine.deletes("web-c"); calls != 1 {
		t.Errorf("%d plugin deletes, want 1: the time is used up after the first", calls)
	}
	machine.advance(time.Minute + time.Second)
	_ = containerdRuntime.Start(context.Background(), networkTestSpec("web-b"))
	if machine.deletes("web-b") != 1 {
		t.Errorf("web-b was not tried a minute later: %d deletes", machine.deletes("web-b"))
	}
	machine.BreakPlugin("web-c", false)
	machine.sweep(containerdRuntime)
	assertHolds(t, machine, "web-c")
}
