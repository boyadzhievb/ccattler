// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/infra"
	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// simulatedGraceTestPeriod is the scheduler's grace period in the test.
	simulatedGraceTestPeriod = time.Second

	// simulatedGraceTestTimeout bounds the wait for every instance to run.
	simulatedGraceTestTimeout = 30 * time.Second

	// simulatedGraceTestPollInterval is how often the test counts running instances.
	simulatedGraceTestPollInterval = 20 * time.Millisecond

	// simulatedGraceTestConfig applies four instances that fit the three nodes.
	simulatedGraceTestConfig = `service web {
    image nginx:1.28
    instances 4
    resources {
        cpu 500m
        memory 512Mi
    }
}`
)

// countRunningWebInstances returns how many instances of web are running.
func countRunningWebInstances(ctx context.Context, factStore store.StateStore) int {
	instances, listError := types.ListInstances(ctx, factStore)
	if listError != nil {
		return 0
	}
	runningCount := 0
	for _, instance := range instances {
		if instance.Service == "web" && instance.State == types.InstanceRunning {
			runningCount++
		}
	}
	return runningCount
}

// TestSimulatedClusterAddsNoNodesDuringGracePeriod: spec initial-placement, "A
// simulated cluster gets no extra nodes from a hold". It runs the controller
// set the local demos use, with the simulator provider for cluster scaling,
// three nodes with agents, and a 1 s grace period.
func TestSimulatedClusterAddsNoNodesDuringGracePeriod(t *testing.T) {
	factStore := store.NewMemoryStore()
	defer func() { _ = factStore.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var nodeFactsMutex sync.Mutex
	var autoNodeKeys []string // autoNodeKeys are the observed/node/auto-node-* keys ever written.
	nodeEvents, watchError := factStore.Watch(ctx, types.ScanObservedNodes, store.WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	go func() {
		for nodeEvent := range nodeEvents {
			if nodeEvent.Type == store.EventPut && strings.HasPrefix(strings.TrimPrefix(nodeEvent.Fact.Key, types.ScanObservedNodes), "auto-node-") {
				nodeFactsMutex.Lock()
				autoNodeKeys = append(autoNodeKeys, nodeEvent.Fact.Key)
				nodeFactsMutex.Unlock()
			}
		}
	}()

	nodeIDs := []string{"node-1", "node-2", "node-3"}
	registerSimulatedNodes(ctx, factStore, nodeIDs)
	controllerList := append(coreControllers(),
		controllers.NewClusterAutoscaleController(infra.NewSimulatorInfraProvider(factStore), factStore))
	for _, controller := range controllerList {
		if placementScheduler, isScheduler := controller.(*scheduler.Scheduler); isScheduler {
			placementScheduler.SetPlacementGracePeriod(simulatedGraceTestPeriod)
		}
	}
	controllerRunner := controllers.NewRunner(factStore, controllerList...)
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		_ = controllerRunner.Run(ctx)
	}()
	defer func() {
		cancel()
		<-runnerDone
	}()
	for _, nodeID := range nodeIDs {
		nodeAgent := agent.New(nodeID, factStore, runtime.NewSimulatorRuntime())
		go func() { _ = nodeAgent.Run(ctx) }()
	}

	if applyError := lang.Apply(ctx, factStore, simulatedGraceTestConfig); applyError != nil {
		t.Fatal(applyError)
	}

	deadline := time.NewTimer(simulatedGraceTestTimeout)
	defer deadline.Stop()
	pollTicker := time.NewTicker(simulatedGraceTestPollInterval)
	defer pollTicker.Stop()
	for countRunningWebInstances(ctx, factStore) < 4 {
		nodeFactsMutex.Lock()
		writtenAutoNodes := append([]string(nil), autoNodeKeys...)
		nodeFactsMutex.Unlock()
		if len(writtenAutoNodes) > 0 {
			t.Fatalf("auto-node facts were written during the hold, before every instance ran: %d keys, first %s",
				len(writtenAutoNodes), writtenAutoNodes[0])
		}
		select {
		case <-deadline.C:
			t.Fatalf("only %d of 4 instances running after %v", countRunningWebInstances(ctx, factStore), simulatedGraceTestTimeout)
		case <-pollTicker.C:
		}
	}

	nodeFacts, scanError := factStore.Scan(ctx, types.ScanObservedNodes+"auto-node-")
	if scanError != nil {
		t.Fatal(scanError)
	}
	nodeFactsMutex.Lock()
	defer nodeFactsMutex.Unlock()
	if len(nodeFacts) > 0 || len(autoNodeKeys) > 0 {
		t.Errorf("auto-nodes were added during the hold: %d stored facts, %d written keys", len(nodeFacts), len(autoNodeKeys))
	}
}
