// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// startLogRuntime is a simulator runtime that logs the instance of every start
// and can hold one instance's next start.
type startLogRuntime struct {
	*runtime.SimulatorRuntime               // SimulatorRuntime holds the workloads.
	mutex                     sync.Mutex    // mutex guards the fields below.
	started                   []string      // started is the instance ID of every start, in order.
	heldInstanceID            string        // heldInstanceID is the instance whose next start waits.
	held                      chan struct{} // held is closed when that start is reached.
	release                   chan struct{} // release lets the held start run.
}

// Start logs the start and waits when the instance's start is held.
func (startLog *startLogRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	startLog.mutex.Lock()
	startLog.started = append(startLog.started, spec.ID)
	held, release := startLog.held, startLog.release
	isHeld := spec.ID == startLog.heldInstanceID
	if isHeld {
		startLog.heldInstanceID = ""
	}
	startLog.mutex.Unlock()
	if isHeld {
		close(held)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	return startLog.SimulatorRuntime.Start(ctx, spec)
}

// holdNextStart makes the next start of instanceID wait; the returned channels
// report that it is waiting and release it.
func (startLog *startLogRuntime) holdNextStart(instanceID string) (<-chan struct{}, chan<- struct{}) {
	startLog.mutex.Lock()
	defer startLog.mutex.Unlock()
	startLog.heldInstanceID, startLog.held, startLog.release = instanceID, make(chan struct{}), make(chan struct{})
	return startLog.held, startLog.release
}

// startedInstances returns the instance IDs of every start so far.
func (startLog *startLogRuntime) startedInstances() []string {
	startLog.mutex.Lock()
	defer startLog.mutex.Unlock()
	return slices.Clone(startLog.started)
}

// statefulRestartCluster is real controllers, scheduler, one agent and the API
// on one store, running the stateful service db.
type statefulRestartCluster struct {
	t         *testing.T         // t is the running test.
	ctx       context.Context    // ctx is the cluster's context.
	factStore *store.MemoryStore // factStore is the shared store.
	startLog  *startLogRuntime   // startLog is node-1's runtime.
	nodeAgent *agent.Agent       // nodeAgent is node-1's agent.
	apiServer *api.Server        // apiServer serves the restart calls.
}

// newStatefulRestartCluster deploys db with instanceCount instances and waits
// until all of them run.
func newStatefulRestartCluster(t *testing.T, instanceCount int) *statefulRestartCluster {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	factStore := store.NewMemoryStore()
	registerTestNodes(ctx, factStore, 1)
	controllerRunner := controllers.NewRunner(factStore, controllers.NewInstanceController(), newTestScheduler())
	controllerRunner.SetDebounce(10 * time.Millisecond)
	controllerRunner.SetResyncInterval(200 * time.Millisecond)
	startRunner(t, factStore, ctx, cancel, controllerRunner)

	cluster := &statefulRestartCluster{t: t, ctx: ctx, factStore: factStore,
		startLog: &startLogRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime()}}
	cluster.nodeAgent = agent.New("node-1", factStore, cluster.startLog)
	cluster.nodeAgent.SetInterval(20 * time.Millisecond)
	cluster.nodeAgent.EnableTestHooks()
	agentDone := make(chan struct{})
	go func() {
		defer close(agentDone)
		cluster.nodeAgent.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-agentDone
	})

	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:admin", security.CapabilityClusterAdmin, security.ScopeCluster)
	cluster.apiServer = api.NewServer(factStore)
	cluster.apiServer.SetAPIAuthorizer(apiAuthorizer)

	// Stateful first: the running controller must never see db as stateless.
	factStore.Put(ctx, types.KeyEffectiveServiceStateful("db"), []byte("true"))
	factStore.Put(ctx, types.KeyDesiredService("db"), []byte(""))
	factStore.Put(ctx, types.KeyDesiredServiceImage("db"), []byte("redis:7"))
	factStore.Put(ctx, types.KeyDesiredServiceInstances("db"), []byte(strconv.Itoa(instanceCount)))
	factStore.Put(ctx, types.KeyEffectiveServiceInstances("db"), []byte(strconv.Itoa(instanceCount)))
	waitFor(t, 10*time.Second, "all instances running", func() bool {
		return countRunningInstancesForService(ctx, factStore, "db") == instanceCount
	})
	return cluster
}

// state returns the observed state of an instance.
func (cluster *statefulRestartCluster) state(instanceID string) types.InstanceState {
	fact, getError := cluster.factStore.Get(cluster.ctx, types.KeyObservedInstanceState(instanceID))
	if getError != nil {
		return ""
	}
	return types.InstanceState(fact.Value)
}

// restartUnseen calls path while the agent is between two cycles and keeps it
// there until the controller re-created db-0, so the agent never sees stopped.
func (cluster *statefulRestartCluster) restartUnseen(path string, body string) {
	cluster.t.Helper()
	status, recreated := 0, false
	cluster.nodeAgent.RunInAgentLoop(func() {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		requestContext := security.WithPrincipal(request.Context(), "user:admin")
		requestContext = security.WithPrincipalStruct(requestContext, security.Principal{Kind: security.PrincipalKindUser, Name: "admin"})
		recorder := httptest.NewRecorder()
		cluster.apiServer.Handler().ServeHTTP(recorder, request.WithContext(requestContext))
		status = recorder.Code
		for deadline := time.Now().Add(scaleDuration(5 * time.Second)); !recreated && time.Now().Before(deadline); {
			recreated = cluster.state("db-0") == types.InstancePending
			if !recreated {
				<-time.After(time.Millisecond)
			}
		}
	})
	if status != http.StatusOK || !recreated {
		cluster.t.Fatalf("POST %s: status %d, db-0 re-created: %v", path, status, recreated)
	}
}

// TestStatefulRestartRecreatesContainerOnSameImage: M339, both restart calls
// lead to exactly one new container start under the ID db-0.
func TestStatefulRestartRecreatesContainerOnSameImage(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		path string // path is the API call.
		body string // body is its request.
	}{
		"restart":         {path: "/api/restart", body: `{"instance_id":"db-0"}`},
		"rollout restart": {path: "/api/rollout/restart", body: `{"service":"db"}`},
	}
	for name, restartCase := range cases {
		t.Run(name, func(t *testing.T) {
			cluster := newStatefulRestartCluster(t, 1)
			cluster.restartUnseen(restartCase.path, restartCase.body)
			waitFor(t, 10*time.Second, "db-0 started again and running", func() bool {
				return len(cluster.startLog.startedInstances()) == 2 && cluster.state("db-0") == types.InstanceRunning
			})
			for range 3 { // two full cycles more at least
				cluster.nodeAgent.RunInAgentLoop(func() {})
			}
			if started := cluster.startLog.startedInstances(); !slices.Equal(started, []string{"db-0", "db-0"}) {
				t.Errorf("starts = %v, want db-0 twice", started)
			}
		})
	}
}

// TestStatefulRolloutRestartWaitsForNewContainer: M339, after a rollout restart
// db-1 is re-created only once db-0's new container runs.
func TestStatefulRolloutRestartWaitsForNewContainer(t *testing.T) {
	t.Parallel()
	cluster := newStatefulRestartCluster(t, 2)
	held, release := cluster.startLog.holdNextStart("db-0")
	cluster.restartUnseen("/api/rollout/restart", `{"service":"db"}`)
	waitFor(t, 10*time.Second, "db-0's new container starting", func() bool {
		select {
		case <-held:
			return true
		default:
			return false
		}
	})
	if state := cluster.state("db-1"); state != types.InstanceStopped {
		t.Errorf("db-1 = %q while db-0's new container starts, want stopped", state)
	}
	close(release)
	waitFor(t, 10*time.Second, "both instances started again and running", func() bool {
		return len(cluster.startLog.startedInstances()) == 4 && countRunningInstancesForService(cluster.ctx, cluster.factStore, "db") == 2
	})
	if started := cluster.startLog.startedInstances(); !slices.Equal(started, []string{"db-0", "db-1", "db-0", "db-1"}) {
		t.Errorf("starts = %v, want db-0 before db-1 both times", started)
	}
}
