// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The agent keeps the node's egress rule (M376), with the real tools in private network namespaces.

package agent

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/runtime/egresstest"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	egressTestNode     = "node-1"              // egressTestNode is the node of the agent under test.
	egressTestInterval = 50 * time.Millisecond // egressTestInterval is the time between two passes.
	egressTestWait     = 20 * time.Second      // egressTestWait bounds every wait, a pass's own limit included.
	egressTestOutage   = 2 * time.Second       // egressTestOutage is how long the store stays away during a failure.
	egressTestRestore  = 10 * time.Second      // egressTestRestore is what "within seconds" allows a restoration.
)

// egressRuntime is a simulator whose containers reach outside through the node's egress rule.
type egressRuntime struct {
	*runtime.SimulatorRuntime                       // SimulatorRuntime runs the workloads.
	keeper                    *runtime.EgressKeeper // keeper keeps the rule.
}

// ContainerEgress returns the keeper.
func (simulated *egressRuntime) ContainerEgress() *runtime.EgressKeeper { return simulated.keeper }

// egressAgent is an agent on a test node.
type egressAgent struct {
	nodeAgent *Agent             // nodeAgent is the agent.
	store     *mutedStore        // store is its fact store.
	cancel    context.CancelFunc // cancel kills the agent: nothing is cleaned up.
	ended     chan struct{}      // ended is closed when Run has returned.
}

// mutedStore is a memory store that can stop answering.
type mutedStore struct {
	store.StateStore             // StateStore holds the facts.
	hang             atomic.Bool // hang makes every request wait until its context ends.
}

// wait holds a request while the store does not answer.
func (muted *mutedStore) wait(ctx context.Context) error {
	for muted.hang.Load() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(egressTestInterval):
		}
	}
	return ctx.Err()
}

// Get waits, then reads.
func (muted *mutedStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if waitError := muted.wait(ctx); waitError != nil {
		return nil, waitError
	}
	return muted.StateStore.Get(ctx, key)
}

// Scan waits, then reads.
func (muted *mutedStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if waitError := muted.wait(ctx); waitError != nil {
		return nil, waitError
	}
	return muted.StateStore.Scan(ctx, prefix)
}

// Put waits, then writes.
func (muted *mutedStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	if waitError := muted.wait(ctx); waitError != nil {
		return 0, waitError
	}
	return muted.StateStore.Put(ctx, key, value)
}

// Delete waits, then deletes.
func (muted *mutedStore) Delete(ctx context.Context, key string) error {
	if waitError := muted.wait(ctx); waitError != nil {
		return waitError
	}
	return muted.StateStore.Delete(ctx, key)
}

// newEgressAgent returns an agent that is not running, with the rule of the test subnet and the data plane.
func newEgressAgent(t *testing.T, tools *egresstest.Tools, facts store.StateStore, plane network.DataPlaneProvider) *egressAgent {
	t.Helper()
	muted := &mutedStore{StateStore: facts}
	nodeAgent := New(egressTestNode, muted, &egressRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(),
		keeper: runtime.NewEgressKeeper("cca-net", tools.LegacyTables, egresstest.Subnet)})
	if plane != nil {
		nodeAgent.SetDataPlaneProvider(plane)
	}
	nodeAgent.SetInterval(egressTestInterval)
	nodeAgent.networkPassInterval = egressTestInterval
	nodeAgent.egressCheckInterval = egressTestInterval
	return &egressAgent{nodeAgent: nodeAgent, store: muted}
}

// run starts the agent's loops; kill or the test's end stops them.
func (egress *egressAgent) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	egress.cancel, egress.ended = cancel, make(chan struct{})
	go func() {
		defer close(egress.ended)
		_ = egress.nodeAgent.Run(ctx)
	}()
	t.Cleanup(egress.kill)
}

// kill ends the agent without its orderly stop.
func (egress *egressAgent) kill() {
	egress.cancel()
	<-egress.ended
}

// reportedEgress returns the stored problem's reason, "" without one.
func reportedEgress(t *testing.T, facts store.StateStore) string {
	t.Helper()
	fact, readError := facts.Get(context.Background(), types.KeyObservedNodeContainerEgress(egressTestNode))
	if readError != nil {
		return ""
	}
	problem, decoded := types.DecodeContainerEgressProblem(fact.Value)
	if !decoded || problem.Since.IsZero() {
		t.Fatalf("the fact cannot be read: %s", fact.Value)
	}
	return problem.Reason
}

// reachesOutside waits until the container reaches the outside machine, which sees the node's address.
func reachesOutside(t *testing.T, node *egresstest.Node) {
	t.Helper()
	waitFor(t, egressTestWait, "the container to reach the outside machine", func() bool {
		return node.Seen(t, egresstest.Container, egresstest.Outside) == egresstest.NodeAddress
	})
}

// natRules is the node's nat table, or its whole nftables ruleset without iptables.
func natRules(t *testing.T, variant egresstest.Variant) string {
	t.Helper()
	if variant == egresstest.Nftables {
		return egresstest.Run(t, "nft list ruleset")
	}
	return egresstest.Run(t, "iptables -t nat -S")
}

// onEgressNode runs the body on a test node with the firewall of each variant.
func onEgressNode(t *testing.T, variants []egresstest.Variant, body func(*testing.T, *egresstest.Node, *egresstest.Tools)) {
	t.Helper()
	for _, variant := range variants {
		t.Run(string(variant), func(t *testing.T) {
			if egresstest.RunInPrivateNetwork(t, egresstest.EgressProbe) {
				tools := egresstest.UseFirewall(t, variant)
				body(t, egresstest.StartNode(t), tools)
			}
		})
	}
}

// dataPlaneFor is the node's rule-based data plane.
func dataPlaneFor(variant egresstest.Variant) network.DataPlaneProvider {
	if variant == egresstest.Nftables {
		return network.NewNftablesDataPlane()
	}
	return network.NewIptablesDataPlane()
}

// TestEgressComesBackAfterFlush: spec "Everything flushed".
func TestEgressComesBackAfterFlush(t *testing.T) {
	onEgressNode(t, egresstest.Variants, func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
		newEgressAgent(t, tools, store.NewMemoryStore(), dataPlaneFor(tools.Variant)).run(t)
		reachesOutside(t, node)
		tools.Flush(t)
		reachesOutside(t, node)
	})
}

// TestEgressComesBackWithNewAgent: spec "Flushed while the agent is dead".
func TestEgressComesBackWithNewAgent(t *testing.T) {
	onEgressNode(t, egresstest.Variants, func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
		facts := store.NewMemoryStore()
		first := newEgressAgent(t, tools, facts, dataPlaneFor(tools.Variant))
		first.run(t)
		reachesOutside(t, node)
		first.kill()
		tools.Flush(t)
		if seen := node.Seen(t, egresstest.Container, egresstest.Outside); seen != egresstest.NoAnswer {
			t.Fatalf("without an agent the flushed node still has a way out: %q", seen)
		}
		newEgressAgent(t, tools, facts, dataPlaneFor(tools.Variant)).run(t)
		reachesOutside(t, node)
	})
}

// TestEgressIsKeptWithEveryDataPlane: spec "Every data plane". eBPF needs privileges a test does not have; it
// is checked on the test cluster.
func TestEgressIsKeptWithEveryDataPlane(t *testing.T) {
	planes := map[string]func() network.DataPlaneProvider{
		"nftables": func() network.DataPlaneProvider { return network.NewNftablesDataPlane() },
		"iptables": func() network.DataPlaneProvider { return network.NewIptablesDataPlane() },
		"none":     func() network.DataPlaneProvider { return nil },
	}
	for name, newPlane := range planes {
		t.Run(name, func(t *testing.T) {
			onEgressNode(t, []egresstest.Variant{egresstest.IptablesNft},
				func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
					newEgressAgent(t, tools, store.NewMemoryStore(), newPlane()).run(t)
					reachesOutside(t, node)
					tools.Flush(t)
					reachesOutside(t, node)
					if !strings.Contains(natRules(t, tools.Variant), "-A CCA_EGRESS") {
						t.Error("the rule is not where the containers' rules belong")
					}
				})
		})
	}
	t.Run("ebpf", func(t *testing.T) {
		t.Skip("loading eBPF programs needs privileges; checked on the test cluster (tasks 3.2)")
	})
}

// passes runs egress checks by hand.
func (egress *egressAgent) passes(count int) {
	for range count {
		egress.nodeAgent.keepContainerEgress(context.Background(), egress.nodeAgent.containerEgressKeeper())
	}
}

// captureWarnings collects the log until the test ends.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	logged := &bytes.Buffer{}
	previous := logging.Default()
	var mutex sync.Mutex
	logging.SetDefault(logging.New(&lockedWriter{mutex: &mutex, buffer: logged}, logging.LevelInfo, logging.FormatHuman))
	t.Cleanup(func() { logging.SetDefault(previous) })
	return logged
}

// lockedWriter lets several goroutines log into one buffer.
type lockedWriter struct {
	mutex  *sync.Mutex   // mutex guards buffer.
	buffer *bytes.Buffer // buffer collects the log.
}

// Write appends to the buffer.
func (writer *lockedWriter) Write(content []byte) (int, error) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.buffer.Write(content)
}

// failureCases make the rule fail: each returns how the cause goes away again.
var failureCases = map[string]struct {
	variant egresstest.Variant                         // variant is the node's firewall.
	reason  string                                     // reason is what the report must name.
	cause   func(*testing.T, *egresstest.Tools) func() // cause starts the failure and returns its end.
}{
	"reading": {egresstest.IptablesLegacy, "iptables cannot read its rules", func(t *testing.T, _ *egresstest.Tools) func() {
		lock, openError := os.OpenFile(os.Getenv("XTABLES_LOCKFILE"), os.O_CREATE|os.O_RDWR, 0o600)
		if openError != nil {
			t.Fatal(openError)
		}
		if lockError := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); lockError != nil {
			t.Fatal(lockError)
		}
		return func() { _ = lock.Close() }
	}},
	"writing": {egresstest.IptablesNft, "the table is full", func(t *testing.T, tools *egresstest.Tools) func() {
		tools.Fail(t, "iptables-restore", "the table is full")
		return func() { tools.Heal(t, "iptables-restore") }
	}},
	"not_there_after_writing": {egresstest.IptablesNft, "not there after it was written",
		func(t *testing.T, tools *egresstest.Tools) func() {
			tools.Ignore(t, "iptables-restore")
			return func() { tools.Heal(t, "iptables-restore") }
		}},
}

// TestEgressFailureIsReported: spec "The reading fails" and "The writing fails".
func TestEgressFailureIsReported(t *testing.T) {
	for name, failure := range failureCases {
		t.Run(name, func(t *testing.T) {
			onEgressNode(t, []egresstest.Variant{failure.variant},
				func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
					facts := store.NewMemoryStore()
					egress := newEgressAgent(t, tools, facts, nil)
					logged := captureWarnings(t)
					end := failure.cause(t, tools)
					tools.Commands(t)
					egress.passes(3)
					if reason := reportedEgress(t, facts); !strings.Contains(reason, failure.reason) {
						t.Fatalf("reported %q, want %q", reason, failure.reason)
					}
					if name == "reading" {
						if writes := egresstest.Writes(tools.Commands(t)); len(writes) > 0 {
							t.Errorf("after a failed reading the pass wrote: %q", writes)
						}
					}
					if count := strings.Count(logged.String(), "containers may have no way out"); count != 1 {
						t.Errorf("the reason was logged %d times:\n%s", count, logged)
					}
					end()
					if strings.Contains(natRules(t, tools.Variant), "CCA_EGRESS") {
						t.Error("a rule was added while it failed")
					}
					egress.passes(1)
					if reason := reportedEgress(t, facts); reason != "" {
						t.Errorf("still reported: %q", reason)
					}
					if !strings.Contains(logged.String(), "is right again") {
						t.Errorf("the end was not logged:\n%s", logged)
					}
					reachesOutside(t, node)
				})
		})
	}
}

// TestEgressDoesNotNeedTheStore: spec "The store cannot be reached".
func TestEgressDoesNotNeedTheStore(t *testing.T) {
	onEgressNode(t, []egresstest.Variant{egresstest.IptablesNft},
		func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
			facts := store.NewMemoryStore()
			egress := newEgressAgent(t, tools, facts, network.NewIptablesDataPlane())
			egress.run(t)
			reachesOutside(t, node)

			egress.store.hang.Store(true)
			tools.Flush(t)
			reachesOutside(t, node)

			tools.Fail(t, "iptables-restore", "the table is full")
			tools.Flush(t)
			time.Sleep(egressTestOutage) //nolint:forbidigo // a check with the failure has to happen while the store hangs
			egress.store.hang.Store(false)
			waitFor(t, egressTestWait, "the report to be stored", func() bool {
				return strings.Contains(reportedEgress(t, facts), "the table is full")
			})
			tools.Heal(t, "iptables-restore")
			waitFor(t, egressTestWait, "the report to go", func() bool { return reportedEgress(t, facts) == "" })
			reachesOutside(t, node)
		})
}

// TestEgressFailureDoesNotHoldStarts: spec "Containers start all the same". A node that cannot write its rule
// still runs an instance with a setup step.
func TestEgressFailureDoesNotHoldStarts(t *testing.T) {
	fixture := newStartFixture(t, startLongWait)
	fixture.nodeAgent.runtime = &heldEgressRuntime{heldInitRuntime: fixture.runtime,
		keeper: runtime.NewEgressKeeper("cca-net", runtime.LegacyTablesFile, "fd00::/64")}
	fixture.placeInstance(t, "app-1", "app", "migrate")
	fixture.run(t)
	waitFor(t, startTestLimit, "the instance to run", func() bool { return fixture.isRunning("app-1") })
	waitFor(t, startTestLimit, "the problem to be reported", func() bool {
		return fixture.read(types.KeyObservedNodeContainerEgress(startNodeID)) != ""
	})
}

// heldEgressRuntime is heldInitRuntime with an egress keeper.
type heldEgressRuntime struct {
	*heldInitRuntime                       // heldInitRuntime runs the workloads.
	keeper           *runtime.EgressKeeper // keeper cannot keep its rule.
}

// ContainerEgress returns the keeper.
func (held *heldEgressRuntime) ContainerEgress() *runtime.EgressKeeper { return held.keeper }

// reportingRuntime has one container, which reports to the outside machine while it is stopped.
type reportingRuntime struct {
	*egressRuntime                  // egressRuntime keeps the rule.
	node           *egresstest.Node // node is where the container is.
	stuck          bool             // stuck keeps the container running.
	mutex          sync.Mutex       // mutex guards the fields below.
	stopped        bool             // stopped is set once the container is gone.
	report         string           // report is what the outside machine saw of the last report.
	t              *testing.T       // t ends the test when the container cannot connect.
}

// List returns the container while it is there.
func (reporting *reportingRuntime) List(context.Context) ([]runtime.Status, error) {
	reporting.mutex.Lock()
	defer reporting.mutex.Unlock()
	if reporting.stopped {
		return nil, nil
	}
	return []runtime.Status{{ID: "app-1", Running: true}}, nil
}

// Stop reports and then ends the container, unless it is stuck.
func (reporting *reportingRuntime) Stop(context.Context, string) error {
	seen := reporting.node.Seen(reporting.t, egresstest.Container, egresstest.Outside)
	reporting.mutex.Lock()
	defer reporting.mutex.Unlock()
	reporting.report = seen
	if reporting.stuck {
		return context.DeadlineExceeded
	}
	reporting.stopped = true
	return nil
}

// TestStoppingAgentRemovesEgressLast: spec "Orderly stop" and "A container is still running".
func TestStoppingAgentRemovesEgressLast(t *testing.T) {
	for name, stuck := range map[string]bool{"orderly": false, "container_left": true} {
		t.Run(name, func(t *testing.T) {
			onEgressNode(t, []egresstest.Variant{egresstest.IptablesNft, egresstest.Nftables},
				func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
					egress := newEgressAgent(t, tools, store.NewMemoryStore(), dataPlaneFor(tools.Variant))
					reporting := &reportingRuntime{egressRuntime: egress.nodeAgent.runtime.(*egressRuntime),
						node: node, stuck: stuck, t: t}
					egress.nodeAgent.runtime = reporting
					egress.passes(1)
					reachesOutside(t, node)

					egress.nodeAgent.StopAllWorkloads(context.Background())

					if reporting.report != egresstest.NodeAddress {
						t.Errorf("the report while stopping arrived from %q, want %s", reporting.report, egresstest.NodeAddress)
					}
					kept := strings.Contains(natRules(t, tools.Variant), "cca_egress") ||
						strings.Contains(natRules(t, tools.Variant), "CCA_EGRESS")
					if kept != stuck {
						t.Errorf("the rule is kept: %v, want %v", kept, stuck)
					}
				})
		})
	}
}

// hangingPlane is a data plane whose pass does not end until it is cut off.
type hangingPlane struct {
	entered chan struct{} // entered is closed when the first pass has begun.
	once    sync.Once     // once closes entered one time.
	cutOff  atomic.Bool   // cutOff is set when a pass's context ended.
}

// ReconcileVIPDataPlane waits until its context ends.
func (hanging *hangingPlane) ReconcileVIPDataPlane(ctx context.Context, _ []network.ServiceVIPConfig) error {
	hanging.once.Do(func() { close(hanging.entered) })
	<-ctx.Done()
	hanging.cutOff.Store(true)
	return ctx.Err()
}

// ReconcileRouteDataPlane does nothing.
func (hanging *hangingPlane) ReconcileRouteDataPlane(context.Context, []network.RouteDataPlaneConfig) error {
	return nil
}

// Cleanup does nothing.
func (hanging *hangingPlane) Cleanup(context.Context) error { return nil }

// TestEgressDoesNotWaitForTheDataPlane: spec "The data plane hangs".
func TestEgressDoesNotWaitForTheDataPlane(t *testing.T) {
	onEgressNode(t, []egresstest.Variant{egresstest.IptablesNft},
		func(t *testing.T, node *egresstest.Node, tools *egresstest.Tools) {
			hanging := &hangingPlane{entered: make(chan struct{})}
			egress := newEgressAgent(t, tools, store.NewMemoryStore(), hanging)
			egress.run(t)
			<-hanging.entered
			reachesOutside(t, node)

			tools.Flush(t)
			flushed := time.Now()
			reachesOutside(t, node)

			if took := time.Since(flushed); took > egressTestRestore {
				t.Errorf("the rule was restored after %s, want within %s", took, egressTestRestore)
			}
			if hanging.cutOff.Load() {
				t.Error("the data plane pass was cut off")
			}
		})
}
