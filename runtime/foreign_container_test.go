// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime_test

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
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
	"github.com/boyadzhievb/ccattler/types/volumetest"
)

// The facts every foreign container case uses.
const (
	foreignNodeID     = "node-1" // foreignNodeID is the agent's node.
	foreignService    = "db"     // foreignService declares the exclusive volume.
	foreignPlain      = "web"    // foreignPlain declares no volume.
	foreignVolume     = "data"   // foreignVolume is the exclusive volume.
	foreignCycleCount = 8        // foreignCycleCount is how many cycles a change gets to take effect.
)

// runtimeFixture is one runtime with its fake, and what anyone on the machine can do to it.
type runtimeFixture interface {
	// adapter is the runtime a new agent gets.
	adapter() runtime.Runtime
	// put adds a running container with the name (containerd: ID), labels and mounted host path to a
	// namespace, "" being the runtime's own.
	put(t *testing.T, namespace string, name string, labels map[string]string, hostPath string)
	// ownNamespace is the namespace the runtime acts in.
	ownNamespace() string
	// vanishIn removes the container with the name from a namespace.
	vanishIn(t *testing.T, namespace string, name string)
	// breakContainer makes a container of a namespace unreadable.
	breakContainer(t *testing.T, namespace string, name string)
	// foreignWrites lists the writes made outside the own namespace.
	foreignWrites() []string
	// breakView makes the view of the machine's containers incomplete in one way, or whole again.
	breakView(t *testing.T, how string, broken bool)
	// vanish removes the container with the name.
	vanish(t *testing.T, name string)
	// running counts the running containers that mount the host path.
	running(t *testing.T, hostPath string) int
}

// containerdFixture is the real ContainerdRuntime on the fake store. Only Start is played: it adds the
// container that the real one would create.
type containerdFixture struct {
	*runtime.ContainerdRuntime                         // ContainerdRuntime answers every question and stops.
	fake                       *runtime.FakeContainerd // fake is its store.
}

// Start adds the instance's container under the ID containerd's Start gives it.
func (fixture containerdFixture) Start(ctx context.Context, spec runtime.Spec) error {
	status, statusError := fixture.Status(ctx, spec.ID)
	if statusError == nil && status.Running {
		return nil
	}
	hostPath := ""
	for path := range spec.VolumeMounts {
		hostPath = path
	}
	fixture.fake.Put(spec.ServiceName+"-"+spec.ID,
		map[string]string{"ccattler.instance.id": spec.ID, "ccattler.service.name": spec.ServiceName}, hostPath)
	return nil
}

// PullImage does nothing: every image is present.
func (fixture containerdFixture) PullImage(context.Context, string, string) error { return nil }

// IsImageCached reports every image as present.
func (fixture containerdFixture) IsImageCached(context.Context, string) bool { return true }

// Stats reports nothing.
func (fixture containerdFixture) Stats(context.Context, string) (runtime.ResourceStats, error) {
	return runtime.ResourceStats{}, nil
}

func (fixture containerdFixture) adapter() runtime.Runtime { return fixture }

func (fixture containerdFixture) put(_ *testing.T, namespace string, name string, labels map[string]string, hostPath string) {
	if namespace == "" {
		namespace = fixture.ownNamespace()
	}
	fixture.fake.PutIn(namespace, name, labels, hostPath)
}

func (fixture containerdFixture) ownNamespace() string { return "ccattler" }

func (fixture containerdFixture) vanishIn(_ *testing.T, namespace string, name string) {
	fixture.fake.RemoveIn(namespace, name)
}

func (fixture containerdFixture) breakContainer(_ *testing.T, namespace string, name string) {
	fixture.fake.BreakIn(namespace, name)
}

func (fixture containerdFixture) foreignWrites() []string { return fixture.fake.Writes() }

func (fixture containerdFixture) breakView(_ *testing.T, how string, broken bool) {
	if how == "the namespace list fails" {
		fixture.fake.FailNamespaces(broken)
		return
	}
	fixture.fake.FailListOf("k8s.io", broken)
}

func (fixture containerdFixture) vanish(_ *testing.T, name string) { fixture.fake.Remove(name) }

func (fixture containerdFixture) running(_ *testing.T, hostPath string) int {
	return fixture.fake.Running(hostPath)
}

// nerdctlFixture is the real ContainerRuntime on the fake nerdctl of testdata.
type nerdctlFixture struct {
	state string // state is the fake's directory.
	locks string // locks is the directory of the owner lock files.
	added int    // added numbers the foreign containers.
}

// newNerdctlFixture puts the fake nerdctl on the PATH.
func newNerdctlFixture(t *testing.T) *nerdctlFixture {
	t.Helper()
	binary, absoluteError := filepath.Abs("testdata/nerdctl")
	mustForeign(t, absoluteError)
	fixture := &nerdctlFixture{state: t.TempDir(), locks: filepath.Join(t.TempDir(), "locks")}
	mustForeign(t, os.Mkdir(filepath.Join(fixture.state, "c"), 0o700))
	mustForeign(t, os.WriteFile(filepath.Join(fixture.state, "version"), []byte("v2.4.5\n"), 0o600))
	t.Setenv("CCA_FAKE_NERDCTL_STATE", fixture.state)
	t.Setenv("PATH", filepath.Dir(binary)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return fixture
}

func (fixture *nerdctlFixture) adapter() runtime.Runtime {
	containerRuntime := runtime.NewContainerRuntime()
	containerRuntime.OwnerLockDirectory = fixture.locks
	return containerRuntime
}

func (fixture *nerdctlFixture) ownNamespace() string { return "default" }

func (fixture *nerdctlFixture) breakContainer(t *testing.T, _ string, name string) {
	t.Helper()
	for _, directory := range fixture.directories("name", name) {
		mustForeign(t, os.WriteFile(filepath.Join(directory, "broken"), nil, 0o600))
	}
}

// foreignWrites returns the writing calls that named a namespace.
func (fixture *nerdctlFixture) foreignWrites() []string {
	read, _ := os.ReadFile(filepath.Join(fixture.state, "log")) //nolint:gosec // the fake's own file
	var writes []string
	for _, event := range strings.Split(string(read), "\n") {
		if strings.HasPrefix(event, "foreign-write") {
			writes = append(writes, event)
		}
	}
	return writes
}

func (fixture *nerdctlFixture) breakView(t *testing.T, how string, broken bool) {
	t.Helper()
	switchFile := filepath.Join(fixture.state, "fail_ps_k8s.io")
	switch how {
	case "the namespace list fails":
		switchFile = filepath.Join(fixture.state, "fail_namespaces")
	case "a namespace name is refused":
		switchFile = filepath.Join(fixture.state, "extra_namespaces")
	}
	if !broken {
		mustForeign(t, os.Remove(switchFile))
		return
	}
	mustForeign(t, os.WriteFile(switchFile, []byte("-rf\n"), 0o600))
	if how != "a namespace name is refused" {
		fixture.put(t, "k8s.io", "bystander", nil, "/elsewhere")
	}
}

func (fixture *nerdctlFixture) put(t *testing.T, namespace string, name string, labels map[string]string, hostPath string) {
	t.Helper()
	fixture.added++
	directory := filepath.Join(fixture.state, "c", fmt.Sprintf("%064x", fixture.added))
	mustForeign(t, os.Mkdir(directory, 0o700))
	labelLines := ""
	for key, value := range labels {
		labelLines += key + "=" + value + "\n"
	}
	files := map[string]string{"name": name, "labels": labelLines, "mounts": hostPath + "\n",
		"running": "true\n", "status": "running\n"}
	if namespace != "" {
		files["namespace"] = namespace + "\n"
	}
	for file, content := range files {
		mustForeign(t, os.WriteFile(filepath.Join(directory, file), []byte(content), 0o600))
	}
}

// directories returns the containers whose file has the content.
func (fixture *nerdctlFixture) directories(file string, content string) []string {
	var found []string
	all, _ := filepath.Glob(filepath.Join(fixture.state, "c", "*"))
	for _, directory := range all {
		read, readError := os.ReadFile(filepath.Join(directory, file)) //nolint:gosec // the fake's own files
		if readError == nil && strings.TrimSpace(string(read)) == content {
			found = append(found, directory)
		}
	}
	return found
}

func (fixture *nerdctlFixture) vanish(t *testing.T, name string) {
	t.Helper()
	fixture.vanishIn(t, fixture.ownNamespace(), name)
}

func (fixture *nerdctlFixture) vanishIn(t *testing.T, namespace string, name string) {
	t.Helper()
	for _, directory := range fixture.directories("name", name) {
		in, readError := os.ReadFile(filepath.Join(directory, "namespace")) //nolint:gosec // the fake's own file
		if strings.TrimSpace(string(in)) == namespace || (readError != nil && namespace == fixture.ownNamespace()) {
			mustForeign(t, os.RemoveAll(directory))
		}
	}
}

func (fixture *nerdctlFixture) running(_ *testing.T, hostPath string) int {
	count := 0
	for _, directory := range fixture.directories("mounts", hostPath) {
		read, _ := os.ReadFile(filepath.Join(directory, "running")) //nolint:gosec // the fake's own files
		if strings.TrimSpace(string(read)) == "true" {
			count++
		}
	}
	return count
}

// mustForeign fails the test on an error of the setup.
func mustForeign(t *testing.T, setupError error) {
	t.Helper()
	if setupError != nil {
		t.Fatal(setupError)
	}
}

// steppedRuntime lets the test run the agent's loop cycle by cycle: each cycle lists once.
type steppedRuntime struct {
	runtime.Runtime               // Runtime is the runtime under test.
	listed          chan struct{} // listed reports that a cycle begins.
	proceed         chan struct{} // proceed lets it go on.
}

// List waits for the test before the cycle goes on.
func (stepped steppedRuntime) List(ctx context.Context) ([]runtime.Status, error) {
	select {
	case stepped.listed <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-stepped.proceed:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return stepped.Runtime.List(ctx)
}

// steppedContainerd keeps the optional interfaces of the containerd fixture.
type steppedContainerd struct {
	containerdFixture                // containerdFixture is the runtime.
	stepped           steppedRuntime // stepped holds its List.
}

// List steps the agent.
func (wrapper steppedContainerd) List(ctx context.Context) ([]runtime.Status, error) {
	return wrapper.stepped.List(ctx)
}

// steppedNerdctl keeps the optional interfaces of the nerdctl runtime.
type steppedNerdctl struct {
	*runtime.ContainerRuntime                // ContainerRuntime is the runtime.
	stepped                   steppedRuntime // stepped holds its List.
}

// List steps the agent.
func (wrapper steppedNerdctl) List(ctx context.Context) ([]runtime.Status, error) {
	return wrapper.stepped.List(ctx)
}

// IsImageCached reports every image as present.
func (wrapper steppedNerdctl) IsImageCached(context.Context, string) bool { return true }

// Stats reports nothing.
func (wrapper steppedNerdctl) Stats(context.Context, string) (runtime.ResourceStats, error) {
	return runtime.ResourceStats{}, nil
}

// stepRuntime returns the runtime the agent gets.
func stepRuntime(stepped steppedRuntime) runtime.Runtime {
	if containerRuntime, isNerdctl := stepped.Runtime.(*runtime.ContainerRuntime); isNerdctl {
		return steppedNerdctl{ContainerRuntime: containerRuntime, stepped: stepped}
	}
	return steppedContainerd{containerdFixture: stepped.Runtime.(containerdFixture), stepped: stepped}
}

// foreignCluster is one node's agent with a local-path exclusive volume.
type foreignCluster struct {
	store    *store.MemoryStore // store holds the facts.
	fixture  runtimeFixture     // fixture is the runtime.
	stepped  steppedRuntime     // stepped steps the agent.
	hostPath string             // hostPath is the volume's directory.
	base     string             // base is the local-path root.
	stop     func()             // stop ends the current agent process.
}

// newForeignCluster seeds the services and volume and runs the agent, stopped before its first cycle.
func newForeignCluster(t *testing.T, fixture runtimeFixture) *foreignCluster {
	t.Helper()
	baseDirectory := t.TempDir()
	cluster := &foreignCluster{store: store.NewMemoryStore(), fixture: fixture, hostPath: filepath.Join(baseDirectory, foreignVolume),
		base: baseDirectory}
	ctx := context.Background()
	for key, value := range map[string]string{
		types.KeyDesiredServiceImage(foreignService):                 "postgres:16",
		types.KeyDesiredServiceImage(foreignPlain):                   "nginx:1.27",
		types.KeyDesiredServiceVolume(foreignService, foreignVolume): "/data/data",
	} {
		cluster.put(t, key, value)
	}
	mustForeign(t, types.WriteDesiredVolume(ctx, cluster.store, foreignVolume, "1Gi", true))
	mustForeign(t, volumetest.WriteObservedVolume(ctx, cluster.store,
		types.Volume{Name: foreignVolume, Size: "1Gi", State: types.VolumeAvailable}))
	cluster.startAgent(t)
	t.Cleanup(func() {
		cluster.stop()
		_ = cluster.store.Close()
	})
	return cluster
}

// startAgent runs a new agent process, stopped before its first cycle.
func (cluster *foreignCluster) startAgent(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	provider, providerError := storage.NewLocalPathStorageProvider(cluster.base)
	mustForeign(t, providerError)
	cluster.stepped = steppedRuntime{Runtime: cluster.fixture.adapter(), listed: make(chan struct{}), proceed: make(chan struct{})}
	stepped := cluster.stepped
	nodeAgent := agent.New(foreignNodeID, cluster.store, stepRuntime(cluster.stepped))
	nodeAgent.SetStorageProvider(provider)
	nodeAgent.SetInterval(time.Millisecond)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = nodeAgent.Run(ctx)
	}()
	cluster.stop = func() {
		cancel()
		<-finished
		if closer, closes := stepped.Runtime.(*runtime.ContainerRuntime); closes {
			_ = closer.Close()
		}
	}
	cluster.awaitCycle(t)
}

// awaitCycle waits until the agent begins a cycle.
func (cluster *foreignCluster) awaitCycle(t *testing.T) {
	t.Helper()
	select {
	case <-cluster.stepped.listed:
	case <-time.After(30 * time.Second):
		t.Fatal("the agent's loop does not go on")
	}
}

// cycles runs whole cycles.
func (cluster *foreignCluster) cycles(t *testing.T) {
	t.Helper()
	for range foreignCycleCount {
		cluster.stepped.proceed <- struct{}{}
		cluster.awaitCycle(t)
	}
}

// put writes one fact.
func (cluster *foreignCluster) put(t *testing.T, key string, value string) {
	t.Helper()
	_, putError := cluster.store.Put(context.Background(), key, []byte(value))
	mustForeign(t, putError)
}

// value reads one fact, "" without it.
func (cluster *foreignCluster) value(key string) string {
	fact, readError := cluster.store.Get(context.Background(), key)
	if readError != nil {
		return ""
	}
	return string(fact.Value)
}

// place puts a new instance of the service on the node.
func (cluster *foreignCluster) place(t *testing.T, service string, instanceID string) {
	t.Helper()
	ctx := context.Background()
	mustForeign(t, types.WriteInstance(ctx, cluster.store, types.Instance{ID: instanceID, Service: service, State: types.InstancePending}))
	_, writeError := types.WritePlacement(ctx, cluster.store, types.Placement{InstanceID: instanceID, NodeID: foreignNodeID})
	mustForeign(t, writeError)
}

// unplace removes the instance from the node.
func (cluster *foreignCluster) unplace(t *testing.T, instanceID string) {
	t.Helper()
	mustForeign(t, types.DeletePlacement(context.Background(), cluster.store, foreignNodeID, instanceID))
}

// assertWaits fails unless the instance is pending, names the foreign container and at most one container runs
// on the volume.
func (cluster *foreignCluster) assertWaits(t *testing.T, instanceID string, foreignName string) {
	t.Helper()
	state := cluster.value(types.KeyObservedInstanceState(instanceID))
	reason := cluster.value(types.KeyObservedInstanceStatusReason(instanceID))
	if state != string(types.InstancePending) || !strings.Contains(reason, "container/"+foreignName) {
		t.Errorf("%s is %q with reason %q, want pending and naming container/%s", instanceID, state, reason, foreignName)
	}
	if running := cluster.fixture.running(t, cluster.hostPath); running > 1 {
		t.Errorf("%d containers run on the volume", running)
	}
}

// foreignCase is one kind of container that only looks like the instance's.
type foreignCase struct {
	namespace string                                    // namespace holds the container, "" being the runtime's own.
	name      func(instanceID string) string            // name is the container's name (containerd: ID).
	labels    func(instanceID string) map[string]string // labels are its labels.
}

// shownAs is how the container is named in a reason: namespace and name.
func (variant foreignCase) shownAs(cluster *foreignCluster, instanceID string) string {
	namespace := variant.namespace
	if namespace == "" {
		namespace = cluster.fixture.ownNamespace()
	}
	return namespace + "/" + variant.name(instanceID)
}

// casesIn returns every kind of container in every namespace to try: the runtime's own, the other runtime's and
// an unknown one. Outside the own namespace even a full copy is foreign.
func casesIn(otherRuntime string) map[string]foreignCase {
	cases := make(map[string]foreignCase)
	for variantName, variant := range foreignCases {
		cases[variantName] = variant
		for _, namespace := range []string{otherRuntime, "k8s.io"} {
			variant.namespace = namespace
			cases[variantName+" in "+namespace] = variant
		}
	}
	for _, namespace := range []string{otherRuntime, "k8s.io"} {
		cases["full copy in "+namespace] = foreignCase{namespace: namespace,
			name: func(instanceID string) string { return foreignService + "-" + instanceID },
			labels: func(instanceID string) map[string]string {
				return map[string]string{"ccattler.instance.id": instanceID, "ccattler.service.name": foreignService}
			}}
	}
	return cases
}

// foreignCases lists what a container can copy of the instance's own.
var foreignCases = map[string]foreignCase{
	"named like the instance": {name: func(instanceID string) string { return instanceID },
		labels: func(string) map[string]string { return nil }},
	"named like the container": {name: func(instanceID string) string { return foreignService + "-" + instanceID },
		labels: func(string) map[string]string { return nil }},
	"copied instance label": {name: func(string) string { return "debug" },
		labels: func(instanceID string) map[string]string {
			return map[string]string{"ccattler.instance.id": instanceID}
		}},
	"copied instance and service labels": {name: func(string) string { return "debug" },
		labels: func(instanceID string) map[string]string {
			return map[string]string{"ccattler.instance.id": instanceID, "ccattler.service.name": foreignService}
		}},
}

// TestForeignContainerIsNeverTheInstancesOwn: a container that copies the name or labels of an instance counts
// as another user of the volume, on both runtimes, at every point where ownership is decided (M358).
func TestForeignContainerIsNeverTheInstancesOwn(t *testing.T) {
	fixtures := map[string]func(t *testing.T) runtimeFixture{
		"containerd": func(*testing.T) runtimeFixture {
			fake, containerdRuntime := runtime.NewFakeContainerd()
			return containerdFixture{ContainerdRuntime: containerdRuntime, fake: fake}
		},
		"nerdctl": func(t *testing.T) runtimeFixture { return newNerdctlFixture(t) },
	}
	stages := map[string]func(t *testing.T, cluster *foreignCluster, variant foreignCase, first string, second string){
		"before the first start": func(t *testing.T, cluster *foreignCluster, variant foreignCase, first string, _ string) {
			cluster.fixture.put(t, variant.namespace, variant.name(first), variant.labels(first), cluster.hostPath)
			cluster.place(t, foreignService, first)
			cluster.cycles(t)
			cluster.assertWaits(t, first, variant.shownAs(cluster, first))
		},
		"at a start under the same ID": func(t *testing.T, cluster *foreignCluster, variant foreignCase, first string, _ string) {
			cluster.place(t, foreignService, first)
			cluster.cycles(t)
			cluster.stop() // the agent restarts after its container is gone
			cluster.fixture.vanish(t, foreignService+"-"+first)
			cluster.fixture.put(t, variant.namespace, variant.name(first), variant.labels(first), cluster.hostPath)
			cluster.startAgent(t)
			cluster.cycles(t)
			cluster.assertWaits(t, first, variant.shownAs(cluster, first))
		},
		"at release": func(t *testing.T, cluster *foreignCluster, variant foreignCase, first string, _ string) {
			if variant.namespace == "" && variant.name(first) == foreignService+"-"+first {
				t.Skip("the name is the running container's own")
			}
			cluster.place(t, foreignService, first)
			cluster.cycles(t)
			cluster.fixture.put(t, variant.namespace, variant.name(first), variant.labels(first), cluster.hostPath)
			cluster.unplace(t, first)
			cluster.cycles(t)
			if state := cluster.value(types.KeyObservedVolumeState(foreignVolume)); state == string(types.VolumeAvailable) {
				t.Errorf("the volume was released while %s has it", variant.name(first))
			}
		},
		"at hand-over": func(t *testing.T, cluster *foreignCluster, variant foreignCase, first string, second string) {
			cluster.place(t, foreignService, first)
			cluster.cycles(t)
			cluster.fixture.put(t, variant.namespace, variant.name(second), variant.labels(second), cluster.hostPath)
			cluster.unplace(t, first)
			cluster.place(t, foreignService, second)
			cluster.cycles(t)
			cluster.assertWaits(t, second, variant.shownAs(cluster, second))
		},
	}
	otherRuntimes := map[string]string{"containerd": "default", "nerdctl": "ccattler"}
	identities := map[string][2]string{"stateful": {"db-0", "db-1"}, "random": {"1776feda7b", "4b6abf7586"}}
	for runtimeName, newFixture := range fixtures {
		for stageName, stage := range stages {
			for variantName, variant := range casesIn(otherRuntimes[runtimeName]) {
				for identityName, identity := range identities {
					if variant.namespace != "" && identityName != "stateful" {
						continue // the namespace has nothing to do with the form of the ID
					}
					t.Run(runtimeName+"/"+stageName+"/"+variantName+"/"+identityName, func(t *testing.T) {
						cluster := newForeignCluster(t, newFixture(t))
						cluster.place(t, foreignPlain, "web-aaaa")
						stage(t, cluster, variant, identity[0], identity[1])
						if state := cluster.value(types.KeyObservedInstanceState("web-aaaa")); state != string(types.InstanceRunning) {
							t.Errorf("the instance without volumes is %q, want running", state)
						}
						if writes := cluster.fixture.foreignWrites(); len(writes) > 0 {
							t.Errorf("written outside the own namespace: %v", writes)
						}
					})
				}
			}
		}
	}
}

// TestContainerdUnknownStateGivesAReason: a container whose task cannot be read leaves the recorded state and
// says why, once; the reason goes when it is read again (M358).
func TestContainerdUnknownStateGivesAReason(t *testing.T) {
	fake, containerdRuntime := runtime.NewFakeContainerd()
	cluster := newForeignCluster(t, containerdFixture{ContainerdRuntime: containerdRuntime, fake: fake})
	cluster.place(t, foreignPlain, "web-aaaa")
	cluster.cycles(t)
	reasonKey := types.KeyObservedInstanceStatusReason("web-aaaa")
	fake.FailTaskLookup(true)
	cluster.cycles(t)
	first, readError := cluster.store.Get(context.Background(), reasonKey)
	mustForeign(t, readError)
	cluster.cycles(t)
	later, readError := cluster.store.Get(context.Background(), reasonKey)
	mustForeign(t, readError)
	state := cluster.value(types.KeyObservedInstanceState("web-aaaa"))
	if !strings.HasPrefix(string(later.Value), "its container cannot be read: ") || later.Revision != first.Revision ||
		state != string(types.InstanceRunning) {
		t.Errorf("state %q, reason %q (revision %d, then %d)", state, later.Value, first.Revision, later.Revision)
	}
	fake.FailTaskLookup(false)
	cluster.cycles(t)
	if reason := cluster.value(reasonKey); reason != "running" {
		t.Errorf("reason %q once readable, want running", reason)
	}
}

// TestContainerdFullCopyNeverRunsBesideAnother: a container with both labels and exactly the ID that belongs to
// them, also with another service label, counts as the instance's own; telling such a copy apart needs the owner
// check of M362. Asserted here is only that the agent never adds a second running container to the volume.
func TestContainerdFullCopyNeverRunsBesideAnother(t *testing.T) {
	for _, service := range []string{foreignService, "other"} {
		for _, stage := range []string{"before the first start", "at a start under the same ID", "at hand-over"} {
			t.Run(service+"/"+stage, func(t *testing.T) {
				fake, containerdRuntime := runtime.NewFakeContainerd()
				cluster := newForeignCluster(t, containerdFixture{ContainerdRuntime: containerdRuntime, fake: fake})
				target := "db-0"
				if stage != "before the first start" {
					cluster.place(t, foreignService, "db-0")
					cluster.cycles(t)
				}
				if stage == "at a start under the same ID" {
					cluster.stop()
					fake.Remove(foreignService + "-db-0")
				}
				if stage == "at hand-over" {
					target = "db-1"
				}
				fake.Put(service+"-"+target,
					map[string]string{"ccattler.instance.id": target, "ccattler.service.name": service}, cluster.hostPath)
				if stage == "at a start under the same ID" {
					cluster.startAgent(t)
				}
				if stage == "at hand-over" {
					cluster.unplace(t, "db-0")
				}
				if stage != "at a start under the same ID" {
					cluster.place(t, foreignService, target)
				}
				cluster.cycles(t)
				if running := fake.Running(cluster.hostPath); running > 1 {
					t.Errorf("%d containers run on the volume", running)
				}
			})
		}
	}
}

// namespaceFixtures returns a fresh fixture per runtime, with the namespace the other runtime uses.
func namespaceFixtures() map[string]func(t *testing.T) (runtimeFixture, string) {
	return map[string]func(t *testing.T) (runtimeFixture, string){
		"containerd": func(*testing.T) (runtimeFixture, string) {
			fake, containerdRuntime := runtime.NewFakeContainerd()
			return containerdFixture{ContainerdRuntime: containerdRuntime, fake: fake}, "default"
		},
		"nerdctl": func(t *testing.T) (runtimeFixture, string) { return newNerdctlFixture(t), "ccattler" },
	}
}

// TestSwitchedRuntimeKeepsTheVolumeClosed: a container that the other runtime started still runs after the
// switch; its instance waits until it is removed (M358).
func TestSwitchedRuntimeKeepsTheVolumeClosed(t *testing.T) {
	for runtimeName, newFixture := range namespaceFixtures() {
		t.Run("to "+runtimeName, func(t *testing.T) {
			fixture, other := newFixture(t)
			cluster := newForeignCluster(t, fixture)
			name := foreignService + "-db-0"
			fixture.put(t, other, name,
				map[string]string{"ccattler.instance.id": "db-0", "ccattler.service.name": foreignService}, cluster.hostPath)
			cluster.place(t, foreignService, "db-0")
			cluster.cycles(t)
			cluster.assertWaits(t, "db-0", other+"/"+name)
			fixture.vanishIn(t, other, name)
			cluster.cycles(t)
			if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstanceRunning) {
				t.Errorf("after the old container is gone db-0 is %q (%q), want running", state,
					cluster.value(types.KeyObservedInstanceStatusReason("db-0")))
			}
			if running := fixture.running(t, cluster.hostPath); running != 1 {
				t.Errorf("%d containers run on the volume, want 1", running)
			}
		})
	}
}

// TestIncompleteViewKeepsTheVolumeClosed: when not every container of the machine can be listed, the instance
// with the exclusive volume waits, others run, and it goes on once the view is whole (M358).
func TestIncompleteViewKeepsTheVolumeClosed(t *testing.T) {
	ways := []string{"the namespace list fails", "the list of one namespace fails"}
	for runtimeName, newFixture := range namespaceFixtures() {
		for _, how := range append(ways, "a namespace name is refused") {
			if runtimeName == "containerd" && how == "a namespace name is refused" {
				continue // containerd itself refuses such a name
			}
			t.Run(runtimeName+"/"+how, func(t *testing.T) {
				fixture, _ := newFixture(t)
				cluster := newForeignCluster(t, fixture)
				if runtimeName == "containerd" {
					fixture.put(t, "k8s.io", "bystander", nil, "/elsewhere")
				}
				fixture.breakView(t, how, true)
				cluster.place(t, foreignPlain, "web-aaaa")
				cluster.place(t, foreignService, "db-0")
				cluster.cycles(t)
				state := cluster.value(types.KeyObservedInstanceState("db-0"))
				if state != string(types.InstancePending) || fixture.running(t, cluster.hostPath) != 0 {
					t.Errorf("db-0 is %q with %d containers on the volume, want waiting", state, fixture.running(t, cluster.hostPath))
				}
				if state := cluster.value(types.KeyObservedInstanceState("web-aaaa")); state != string(types.InstanceRunning) {
					t.Errorf("the instance without volumes is %q, want running", state)
				}
				fixture.breakView(t, how, false)
				cluster.cycles(t)
				if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstanceRunning) {
					t.Errorf("db-0 is %q (%q) once the view is whole", state, cluster.value(types.KeyObservedInstanceStatusReason("db-0")))
				}
			})
		}
	}
}

// TestUnreadableForeignContainerIsReportedAlone: one in another namespace does not fail the report; it is
// reported as unreadable and foreign, and keeps the volume closed until it is gone (M358).
func TestUnreadableForeignContainerIsReportedAlone(t *testing.T) {
	for runtimeName, newFixture := range namespaceFixtures() {
		t.Run(runtimeName, func(t *testing.T) {
			fixture, _ := newFixture(t)
			cluster := newForeignCluster(t, fixture)
			fixture.put(t, "k8s.io", "bystander", nil, "/elsewhere")
			fixture.breakContainer(t, "k8s.io", "bystander")
			reports, reportError := fixture.adapter().ContainerMounts(context.Background())
			if reportError != nil || len(reports) != 1 || !reports[0].Unreadable || !reports[0].OtherNamespace ||
				reports[0].Namespace != "k8s.io" {
				t.Fatalf("report %+v, error %v", reports, reportError)
			}
			cluster.place(t, foreignPlain, "web-aaaa")
			cluster.place(t, foreignService, "db-0")
			cluster.cycles(t)
			if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstancePending) {
				t.Errorf("db-0 is %q, want pending", state)
			}
			if state := cluster.value(types.KeyObservedInstanceState("web-aaaa")); state != string(types.InstanceRunning) {
				t.Errorf("the instance without volumes is %q, want running", state)
			}
			fixture.vanishIn(t, "k8s.io", "bystander")
			cluster.cycles(t)
			if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstanceRunning) {
				t.Errorf("db-0 is %q once the container is gone", state)
			}
		})
	}
}

// TestSameIDInTwoNamespacesIsNeverMerged: a container ID that a second namespace holds too is reported twice,
// and neither entry is taken as the instance's own (M358).
func TestSameIDInTwoNamespacesIsNeverMerged(t *testing.T) {
	fixture := newNerdctlFixture(t)
	containerRuntime := fixture.adapter()
	hostPath := t.TempDir()
	claiming, ok := containerRuntime.(*runtime.ContainerRuntime)
	if !ok {
		t.Fatalf("the adapter is %T", containerRuntime)
	}
	mustForeign(t, claiming.ClaimOwner(strings.Repeat("a", 32)))
	if startError := containerRuntime.Start(context.Background(),
		runtime.Spec{ID: "db-0", ServiceName: foreignService, Image: "img",
			VolumeMounts: map[string]string{hostPath: "/data"}}); startError != nil {
		t.Fatal(startError)
	}
	instances := func() []string {
		reports, reportError := containerRuntime.ContainerMounts(context.Background())
		mustForeign(t, reportError)
		var found []string
		for _, report := range reports {
			found = append(found, report.Namespace+"="+report.InstanceID)
		}
		return found
	}
	if found := instances(); !slices.Equal(found, []string{"default=db-0"}) {
		t.Fatalf("own container: %v", found)
	}
	original := fixture.directories("name", foreignService+"-db-0")[0]
	copied := original + "@k8s.io"
	mustForeign(t, os.CopyFS(copied, os.DirFS(original)))
	mustForeign(t, os.WriteFile(filepath.Join(copied, "namespace"), []byte("k8s.io\n"), 0o600))
	if found := instances(); !slices.Equal(found, []string{"default=", "k8s.io="}) {
		t.Errorf("two containers of one ID: %v", found)
	}
}

// TestNerdctlUnknownStatusIsNotAnExit: a container whose status nerdctl reports as unknown is not taken as
// exited: its state is unknown, and a start over it removes nothing (M358).
func TestNerdctlUnknownStatusIsNotAnExit(t *testing.T) {
	fixture := newNerdctlFixture(t)
	containerRuntime, ok := fixture.adapter().(*runtime.ContainerRuntime)
	if !ok {
		t.Fatal("not the nerdctl runtime")
	}
	mustForeign(t, containerRuntime.ClaimOwner(strings.Repeat("a", 32)))
	spec := runtime.Spec{ID: "db-0", ServiceName: foreignService, Image: "img"}
	mustForeign(t, containerRuntime.Start(context.Background(), spec))
	directory := fixture.directories("name", foreignService+"-db-0")[0]
	mustForeign(t, os.WriteFile(filepath.Join(directory, "running"), []byte("false\n"), 0o600))
	mustForeign(t, os.WriteFile(filepath.Join(directory, "status"), []byte("unknown\n"), 0o600))
	status, statusError := containerRuntime.Status(context.Background(), "db-0")
	if statusError != nil || !status.StateUnknown {
		t.Errorf("status %+v, error %v; want state unknown", status, statusError)
	}
	startError := containerRuntime.Start(context.Background(), spec)
	var marked *runtime.StartError
	if !errors.As(startError, &marked) || marked.PreviousContainer != runtime.PreviousContainerNotLookedUp {
		t.Errorf("start error %v, want the previous container not looked up", startError)
	}
	if _, goneError := os.Stat(directory); goneError != nil {
		t.Errorf("the container was removed: %v", goneError)
	}
}

// TestSameDirectoryUnderAnotherPathIsInUse: a container that mounts the volume's directory, or its parent,
// through a symlink uses the volume; one that mounts an unrelated link does not (M358).
func TestSameDirectoryUnderAnotherPathIsInUse(t *testing.T) {
	cases := map[string]struct {
		target func(volumeDirectory string) string // target is what the link points to.
		waits  bool                                // waits is true when the instance must not start.
	}{
		"link to the volume":   {func(volume string) string { return volume }, true},
		"link to its parent":   {filepath.Dir, true},
		"link to an unrelated": {func(string) string { return os.TempDir() + "/nothing-here" }, false},
	}
	for runtimeName, newFixture := range namespaceFixtures() {
		for caseName, testCase := range cases {
			t.Run(runtimeName+"/"+caseName, func(t *testing.T) {
				fixture, _ := newFixture(t)
				cluster := newForeignCluster(t, fixture)
				mustForeign(t, os.MkdirAll(cluster.hostPath, 0o700))
				link := filepath.Join(t.TempDir(), "link")
				mustForeign(t, os.Symlink(testCase.target(cluster.hostPath), link))
				fixture.put(t, "k8s.io", "bystander", nil, link)
				cluster.place(t, foreignService, "db-0")
				cluster.cycles(t)
				if testCase.waits {
					cluster.assertWaits(t, "db-0", "k8s.io/bystander")
				} else if state := cluster.value(types.KeyObservedInstanceState("db-0")); state != string(types.InstanceRunning) {
					t.Errorf("db-0 is %q, want running", state)
				}
			})
		}
	}
}

// TestOwnContainerStaysInTheReport: a list of namespaces that lacks the runtime's own drops none of its
// containers from the mount report (M358).
func TestOwnContainerStaysInTheReport(t *testing.T) {
	fixture := newNerdctlFixture(t)
	fixture.put(t, "", "own", nil, "/volumes/data")
	fixture.put(t, "k8s.io", "bystander", nil, "/elsewhere")
	mustForeign(t, os.WriteFile(filepath.Join(fixture.state, "only_namespaces"), []byte("k8s.io\n"), 0o600))
	reports, reportError := fixture.adapter().ContainerMounts(context.Background())
	mustForeign(t, reportError)
	var names []string
	for _, report := range reports {
		names = append(names, report.ContainerName)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"bystander", "own"}) {
		t.Errorf("reported %v, want the own container too", names)
	}
}

// hundreds is how many containers the batch tests put into two namespaces.
const hundreds = 200

// TestMountReportInspectsANamespaceInOneCall: 200 containers in two namespaces take one inspection each (M358).
func TestMountReportInspectsANamespaceInOneCall(t *testing.T) {
	fixture := newNerdctlFixture(t)
	for number := range hundreds {
		namespace := []string{"", "k8s.io"}[number%2]
		fixture.put(t, namespace, fmt.Sprintf("c%03d", number), nil, fmt.Sprintf("/volumes/%d", number))
	}
	containerRuntime := fixture.adapter()
	calls := countNerdctlCalls(t)
	reports, reportError := containerRuntime.ContainerMounts(context.Background())
	mustForeign(t, reportError)
	if len(reports) != hundreds || slices.ContainsFunc(reports, func(report runtime.ContainerMounts) bool { return report.Unreadable }) {
		t.Fatalf("%d reports, or an unreadable one", len(reports))
	}
	if made := calls(); made["inspect"] != 2 || made["all"] != 6 {
		t.Errorf("calls %v, want 6 with 2 inspections", made)
	}
}

// countNerdctlCalls puts a logging wrapper in front of the fake and returns the number of calls so far, all of
// them and the inspections.
func countNerdctlCalls(t *testing.T) func() map[string]int {
	t.Helper()
	binary, absoluteError := filepath.Abs("testdata/nerdctl")
	mustForeign(t, absoluteError)
	wrapper := t.TempDir()
	calls := filepath.Join(wrapper, "calls")
	script := "#!/bin/sh\necho \"$*\" | head -n 1 >> " + calls + "\nexec " + binary + " \"$@\"\n"
	mustForeign(t, os.WriteFile(filepath.Join(wrapper, "nerdctl"), []byte(script), 0o700)) //nolint:gosec // the test's own script
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() map[string]int {
		logged, readError := os.ReadFile(calls) //nolint:gosec // the test's own file
		mustForeign(t, readError)
		return map[string]int{"all": strings.Count(string(logged), "\n"), "inspect": strings.Count(string(logged), "container inspect")}
	}
}

// TestBatchInspectionNeverShortensTheReportWithoutProof: a container removed after the list is left out, the
// others are read; one that cannot be read is alone unreadable, also when the new list fails (M358).
func TestBatchInspectionNeverShortensTheReportWithoutProof(t *testing.T) {
	for name, testCase := range map[string]struct {
		files map[string]string // files are written into the second container's directory.
		gone  bool              // gone removes it between the list and the inspection.
		want  []string          // want are the reported names with an asterisk when unreadable.
	}{
		"removed after the list":  {gone: true, want: []string{"first", "third"}},
		"unreadable":              {files: map[string]string{"broken": ""}, want: []string{"first", "second*", "third"}},
		"and then the list fails": {files: map[string]string{"broken": "", "then_list_fails": ""}, want: []string{"first", "second*", "third"}},
		"nothing wrong":           {want: []string{"first", "second", "third"}},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newNerdctlFixture(t)
			for _, container := range []string{"first", "second", "third"} {
				fixture.put(t, "", container, nil, "/volumes/"+container)
			}
			second := fixture.directories("name", "second")[0]
			for file, content := range testCase.files {
				mustForeign(t, os.WriteFile(filepath.Join(second, file), []byte(content), 0o600))
			}
			if testCase.gone {
				mustForeign(t, os.WriteFile(filepath.Join(fixture.state, "vanishes"), []byte(filepath.Base(second)+"\n"), 0o600))
			}
			reports, reportError := fixture.adapter().ContainerMounts(context.Background())
			mustForeign(t, reportError)
			var got []string
			for _, report := range reports {
				if report.Unreadable {
					got = append(got, report.ContainerName+"*")
				} else {
					got = append(got, report.ContainerName)
				}
			}
			if !slices.Equal(got, testCase.want) {
				t.Errorf("reported %v, want %v", got, testCase.want)
			}
		})
	}
}

// TestBatchInspectionKeepsPrefixIDsApart: nerdctl answers about every ID a reference begins, so one batch gets
// duplicates; each container is reported once, with its own mounts (M358).
func TestBatchInspectionKeepsPrefixIDsApart(t *testing.T) {
	fixture := newNerdctlFixture(t)
	for _, containerID := range []string{"etcd", "etcd-backup"} {
		directory := filepath.Join(fixture.state, "c", containerID)
		mustForeign(t, os.MkdirAll(directory, 0o750))
		for file, content := range map[string]string{"name": containerID, "labels": "", "mounts": "/volumes/" + containerID + "\n",
			"running": "true", "status": "running"} {
			mustForeign(t, os.WriteFile(filepath.Join(directory, file), []byte(content), 0o600))
		}
	}
	reports, reportError := fixture.adapter().ContainerMounts(context.Background())
	mustForeign(t, reportError)
	got := map[string]string{}
	for _, report := range reports {
		got[report.ContainerName] = strings.Join(report.HostPaths, ",")
	}
	want := map[string]string{"etcd": "/volumes/etcd", "etcd-backup": "/volumes/etcd-backup"}
	if len(reports) != 2 || !maps.Equal(got, want) {
		t.Errorf("reported %v (%d entries), want %v", got, len(reports), want)
	}
}
