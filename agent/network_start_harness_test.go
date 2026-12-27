// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	startNodeID       = "node-a"              // startNodeID is the node of the agent under test.
	startPeerID       = "node-b"              // startPeerID is the node with the remote backends.
	startPassInterval = 10 * time.Millisecond // startPassInterval is the time between network passes and cycles.
	startShortWait    = 50 * time.Millisecond // startShortWait is a first-cycle wait the tests let run out.
	startLongWait     = 10 * time.Second      // startLongWait is a first-cycle wait the tests never reach.
	startTestLimit    = 5 * time.Second       // startTestLimit bounds every wait of these tests.
	startRemoteIP     = "10.100.2.2"          // startRemoteIP is the first remote backend of the service.
	startOtherIP      = "10.100.2.3"          // startOtherIP is the second remote backend of the service.
)

// errNetworkBroken is what a failing network pass of these tests reports.
var errNetworkBroken = errors.New("kernel module nft_chain_nat is missing")

// startEvents records what happened, in order.
type startEvents struct {
	mutex   sync.Mutex // mutex guards entries.
	entries []string   // entries lists "pass-ok", "init:<command>" and "start:<instance>".
}

// add appends an entry.
func (events *startEvents) add(entry string) {
	events.mutex.Lock()
	defer events.mutex.Unlock()
	events.entries = append(events.entries, entry)
}

// position returns the index of the first such entry, -1 without one.
func (events *startEvents) position(entry string) int {
	events.mutex.Lock()
	defer events.mutex.Unlock()
	return slices.Index(events.entries, entry)
}

// count returns how often the entry was added.
func (events *startEvents) count(entry string) int {
	events.mutex.Lock()
	defer events.mutex.Unlock()
	total := 0
	for _, existing := range events.entries {
		if existing == entry {
			total++
		}
	}
	return total
}

// heldInitRuntime is a simulator whose init steps end only when the test says so.
type heldInitRuntime struct {
	*runtime.SimulatorRuntime               // SimulatorRuntime runs the workloads.
	events                    *startEvents  // events records inits and starts.
	release                   chan struct{} // release, when set, holds every init step until it is closed.
}

// ExecInit records the step and waits for the release or the end of the context.
func (held *heldInitRuntime) ExecInit(ctx context.Context, image string, execSpec runtime.ExecSpec) error {
	held.events.add("init:" + execSpec.Command)
	if held.release != nil {
		select {
		case <-held.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return held.SimulatorRuntime.ExecInit(ctx, image, execSpec)
}

// Start records the start.
func (held *heldInitRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	held.events.add("start:" + spec.ID)
	return held.SimulatorRuntime.Start(ctx, spec)
}

// startDataPlane is a simulator data plane whose passes the test can fail or hold. A pass begins with the
// VIPs and ends with the routes.
type startDataPlane struct {
	*network.SimulatorDataPlane               // SimulatorDataPlane records what was programmed.
	events                      *startEvents  // events records successful passes.
	mutex                       sync.Mutex    // mutex guards the fields below.
	failure                     error         // failure, when set, is returned by every pass.
	hold                        chan struct{} // hold, when set, holds every pass until it is closed.
	inPass                      bool          // inPass is set between a pass's VIPs and its routes.
	begun                       int           // begun counts the passes.
	overlaps                    int           // overlaps counts passes that began inside another.
}

// ReconcileVIPDataPlane begins a pass.
func (plane *startDataPlane) ReconcileVIPDataPlane(ctx context.Context, serviceConfigs []network.ServiceVIPConfig) error {
	plane.mutex.Lock()
	plane.begun++
	if plane.inPass {
		plane.overlaps++
	}
	plane.inPass = true
	hold := plane.hold
	plane.mutex.Unlock()
	if hold != nil {
		<-hold // like a command that does not watch the context
	}
	select {
	case <-time.After(time.Millisecond): // a pass takes a moment, so that two at once would meet
	case <-ctx.Done():
	}
	if failure := plane.currentFailure(); failure != nil {
		return failure
	}
	return plane.SimulatorDataPlane.ReconcileVIPDataPlane(ctx, serviceConfigs)
}

// ReconcileRouteDataPlane ends a pass.
func (plane *startDataPlane) ReconcileRouteDataPlane(ctx context.Context, routeConfigs []network.RouteDataPlaneConfig) error {
	plane.mutex.Lock()
	plane.inPass = false
	failure := plane.failure
	plane.mutex.Unlock()
	if failure != nil {
		return failure
	}
	plane.events.add("pass-ok")
	return plane.SimulatorDataPlane.ReconcileRouteDataPlane(ctx, routeConfigs)
}

// currentFailure returns what passes report now.
func (plane *startDataPlane) currentFailure() error {
	plane.mutex.Lock()
	defer plane.mutex.Unlock()
	return plane.failure
}

// fail makes every later pass report failure; nil repairs.
func (plane *startDataPlane) fail(failure error) {
	plane.mutex.Lock()
	defer plane.mutex.Unlock()
	plane.failure = failure
}

// state returns how many passes began, whether one runs and how many overlapped.
func (plane *startDataPlane) state() (int, bool, int) {
	plane.mutex.Lock()
	defer plane.mutex.Unlock()
	return plane.begun, plane.inPass, plane.overlaps
}

// startFixture is one agent with a data plane on a memory store.
type startFixture struct {
	store     *store.MemoryStore // store is the agent's fact store.
	runtime   *heldInitRuntime   // runtime keeps the containers.
	plane     *startDataPlane    // plane is the data plane.
	events    *startEvents       // events records the order.
	nodeAgent *Agent             // nodeAgent is the agent under test.
	cancel    context.CancelFunc // cancel stops the agent, nil before run.
	stopped   chan struct{}      // stopped is closed when Run has returned.
}

// newStartFixture returns an agent that is not running yet, with short intervals and the given first wait.
func newStartFixture(t *testing.T, firstWait time.Duration) *startFixture {
	t.Helper()
	events := &startEvents{}
	fixture := &startFixture{
		store:   store.NewMemoryStore(),
		runtime: &heldInitRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(), events: events},
		plane:   &startDataPlane{SimulatorDataPlane: network.NewSimulatorDataPlane(), events: events},
		events:  events,
		stopped: make(chan struct{}),
	}
	t.Cleanup(func() { _ = fixture.store.Close() })
	fixture.nodeAgent = New(startNodeID, fixture.store, fixture.runtime)
	fixture.nodeAgent.SetDataPlaneProvider(fixture.plane)
	fixture.nodeAgent.SetInterval(startPassInterval)
	fixture.nodeAgent.firstNetworkWait = firstWait
	fixture.nodeAgent.networkPassInterval = startPassInterval
	fixture.nodeAgent.EnableTestHooks()
	return fixture
}

// run starts the agent; the test's end releases what is held and waits for it.
func (fixture *startFixture) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	fixture.cancel = cancel
	go func() {
		defer close(fixture.stopped)
		_ = fixture.nodeAgent.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-fixture.stopped
	})
}

// cycles returns after at least one full reconciliation cycle.
func (fixture *startFixture) cycles() {
	fixture.nodeAgent.RunInAgentLoop(func() {})
	fixture.nodeAgent.RunInAgentLoop(func() {})
}

// put writes one fact.
func (fixture *startFixture) put(t *testing.T, key string, value string) {
	t.Helper()
	if _, putError := fixture.store.Put(context.Background(), key, []byte(value)); putError != nil {
		t.Fatal(putError)
	}
}

// read returns a fact's value, empty without one.
func (fixture *startFixture) read(key string) string {
	fact, getError := fixture.store.Get(context.Background(), key)
	if getError != nil {
		return ""
	}
	return string(fact.Value)
}

// placeInstance places a pending instance; with initCommand its service has that init step.
func (fixture *startFixture) placeInstance(t *testing.T, instanceID string, serviceName string, initCommand string) {
	t.Helper()
	fixture.put(t, types.KeyDesiredServiceImage(serviceName), "image:"+serviceName)
	if initCommand != "" {
		fixture.put(t, types.KeyDesiredServiceInitStep(serviceName, 0), "")
		fixture.put(t, types.KeyDesiredServiceInitStepExec(serviceName, 0), initCommand)
	}
	fixture.put(t, types.KeyObservedInstanceService(instanceID), serviceName)
	fixture.put(t, types.KeyObservedInstanceState(instanceID), string(types.InstancePending))
	fixture.put(t, types.KeyPlacementNodeInstance(startNodeID, instanceID), "")
}

// addRemoteBackend gives the service web an instance on the peer node, which has a fresh heartbeat.
func (fixture *startFixture) addRemoteBackend(t *testing.T, instanceID string, address string) {
	t.Helper()
	if _, writeError := types.WriteServiceVIP(context.Background(), fixture.store,
		types.ServiceVIP{Service: "web", VIP: "10.200.0.1", Port: 80}); writeError != nil {
		t.Fatal(writeError)
	}
	fixture.put(t, types.KeyLeaseNode(startPeerID), strconv.FormatInt(time.Now().UnixMilli(), 10))
	fixture.put(t, types.KeyObservedInstanceNode(instanceID), startPeerID)
	fixture.put(t, types.KeyObservedInstanceIP(instanceID), address)
	fixture.put(t, types.KeyEndpoint("web", instanceID, 80), address+":80")
}

// programmedBackends returns the backend addresses of the last programmed services, sorted.
func (fixture *startFixture) programmedBackends() []string {
	var addresses []string
	for _, config := range fixture.plane.LastReconciled() {
		for _, backend := range config.Backends {
			addresses = append(addresses, backend.Address)
		}
	}
	slices.Sort(addresses)
	return addresses
}

// waitsForNetwork reports whether the instance is pending with a reason that names the network.
func (fixture *startFixture) waitsForNetwork(instanceID string) bool {
	return fixture.read(types.KeyObservedInstanceState(instanceID)) == string(types.InstancePending) &&
		strings.HasPrefix(fixture.read(types.KeyObservedInstanceStatusReason(instanceID)), "waiting for the node's network")
}

// isRunning reports whether the instance's container runs.
func (fixture *startFixture) isRunning(instanceID string) bool {
	status, statusError := fixture.runtime.Status(context.Background(), instanceID)
	return statusError == nil && status.Running
}
