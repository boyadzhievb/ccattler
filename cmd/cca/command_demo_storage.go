// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// command_demo_storage.go contains the demo-storage command: a three-node
// simulated cluster with a persistent volume whose node is killed to show the
// volume following the postgres instance to another node.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync/atomic"
	"time"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// storageDemoDiscoveryDeadline is how long the demo waits for postgres to
	// run: 10 s scheduler placement grace period + 30 s runner resync that acts
	// on its end + 20 s margin for the placement, the volume attach and the
	// start = 60 s.
	storageDemoDiscoveryDeadline = 60 * time.Second

	// storageDemoFailoverDeadline is how long the demo waits, after the kill,
	// for the failover: 30 s node lease timeout + 30 s runner resync that
	// acts on the rescheduling + 30 s margin for the volume move and the start
	// = 90 s.
	storageDemoFailoverDeadline = 90 * time.Second

	// storageDemoKillDelay is the pause between announcing the kill and
	// stopping the node's agent, so a reader can see the announcement.
	storageDemoKillDelay = 5 * time.Second

	// storageDemoPollInterval is how often the demo reads the facts it waits on.
	storageDemoPollInterval = time.Second

	// storageDemoFailureExitCode is the process exit status when the demo did
	// not show the failover.
	storageDemoFailureExitCode = 1

	// storageDemoVolumeName is the persistent volume the demo fails over.
	storageDemoVolumeName = "pgdata"

	// storageDemoServiceName is the service whose node the demo kills.
	storageDemoServiceName = "postgres"

	// storageDemoConfig is the configuration the demo applies: postgres with a
	// persistent volume, and a web service without one.
	storageDemoConfig = `volume pgdata {
    size 50Gi
    persistent true
}

service postgres {
    image postgres:16
    instances 1
    expose 5432
    resources {
        cpu 1000m
        memory 2048Mi
    }
    volume pgdata /var/lib/postgresql/data
}

service web {
    image nginx:1.28
    instances 3
    expose 8080
    resources {
        cpu 500m
        memory 512Mi
    }
}`
)

// storageDemoTimings holds the waits of the storage demo and the few knobs a
// test needs. A zero value for the optional fields keeps the product default.
type storageDemoTimings struct {
	// discoveryDeadline is how long to wait for postgres to run.
	discoveryDeadline time.Duration
	// failoverDeadline is how long to wait for the failover after the kill.
	failoverDeadline time.Duration
	// killDelay is the pause between the announcement and the kill.
	killDelay time.Duration
	// pollInterval is how often the observed facts are read.
	pollInterval time.Duration
	// placementGracePeriod overrides the scheduler's grace period when non-zero.
	placementGracePeriod time.Duration
	// nodeLeaseTimeout overrides the node-failure controller's lease when non-zero.
	nodeLeaseTimeout time.Duration
	// agentHeartbeatInterval overrides the agents' heartbeat when non-zero.
	agentHeartbeatInterval time.Duration
	// runnerResyncInterval overrides the controller runner's resync when non-zero.
	runnerResyncInterval time.Duration
	// nodeCapacityCPU overrides the registered nodes' CPU (millicores) when non-zero; only tests set it.
	nodeCapacityCPU int64
	// statusAPIListenAddress is where the status API listens; empty starts none.
	statusAPIListenAddress string
	// factStore is the store the demo cluster runs on; the caller creates and closes it.
	factStore store.StateStore
}

// writeStorageDemoOutput writes text to the demo's output; a failed write to
// a terminal or buffer has no recovery, so it is ignored.
func writeStorageDemoOutput(output io.Writer, text string) {
	_, _ = io.WriteString(output, text)
}

// writeStorageDemoOutputf formats and writes text to the demo's output.
func writeStorageDemoOutputf(output io.Writer, format string, arguments ...any) {
	writeStorageDemoOutput(output, fmt.Sprintf(format, arguments...))
}

// storageDemoOutcome says what the scenario showed.
type storageDemoOutcome struct {
	// failedNodeID is the node whose agent the demo killed.
	failedNodeID string
	// replacementNodeID is the node the new postgres instance runs on with pgdata attached.
	replacementNodeID string
}

// defaultStorageDemoTimings returns the timings the shipped command uses.
func defaultStorageDemoTimings() storageDemoTimings {
	return storageDemoTimings{
		discoveryDeadline:      storageDemoDiscoveryDeadline,
		failoverDeadline:       storageDemoFailoverDeadline,
		killDelay:              storageDemoKillDelay,
		pollInterval:           storageDemoPollInterval,
		statusAPIListenAddress: statusAPIListenAddress,
	}
}

// executeStorageDemoCommand runs the storage demo until Ctrl+C or failure and
// returns the process exit status.
func executeStorageDemoCommand() int {
	timings := defaultStorageDemoTimings()
	timings.factStore = store.NewMemoryStore()
	defer func() { _ = timings.factStore.Close() }()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	return runStorageDemoCommand(ctx, timings, os.Stdout)
}

// runStorageDemoCommand runs the scenario on timings.factStore, then the
// status loop, and returns the exit status: 1 when the failover was not shown,
// 0 after an interrupt or a normal end.
func runStorageDemoCommand(ctx context.Context, timings storageDemoTimings, output io.Writer) int {
	_, scenarioError := runStorageDemoScenario(ctx, timings, output)
	if ctx.Err() != nil {
		return 0
	}
	if scenarioError != nil {
		var stepError *storageDemoStepError
		if errors.As(scenarioError, &stepError) {
			writeStorageDemoOutput(output, "\n"+scenarioError.Error()+"\n")
		} else {
			fmt.Fprintf(os.Stderr, "%v\n", scenarioError)
		}
		return storageDemoFailureExitCode
	}
	runDemoStatusLoop(ctx, timings.factStore, types.DefaultStatusPrintInterval)
	return 0
}

// applyStorageDemoControllerTimings sets the scheduler's grace period and the
// node-failure lease on the controllers when the timings ask for it.
func applyStorageDemoControllerTimings(controllerList []controllers.Controller, timings storageDemoTimings) {
	for _, controller := range controllerList {
		switch typedController := controller.(type) {
		case *scheduler.Scheduler:
			if timings.placementGracePeriod > 0 {
				typedController.SetPlacementGracePeriod(timings.placementGracePeriod)
			}
		case *controllers.NodeFailureController:
			if timings.nodeLeaseTimeout > 0 {
				typedController.LeaseTimeout = timings.nodeLeaseTimeout
			}
		}
	}
}

// registerStorageDemoNodes registers the demo nodes, with the test capacity
// override when the timings carry one.
func registerStorageDemoNodes(ctx context.Context, factStore store.StateStore, nodeIDs []string, timings storageDemoTimings) {
	if timings.nodeCapacityCPU == 0 {
		registerSimulatedNodes(ctx, factStore, nodeIDs)
		return
	}
	for _, nodeID := range nodeIDs {
		if writeError := types.WriteNode(ctx, factStore, types.Node{
			ID: nodeID, State: types.NodeAlive,
			CapacityCPU: timings.nodeCapacityCPU, CapacityMemory: types.DefaultSimulatedNodeMemory,
			AvailableCPU: timings.nodeCapacityCPU, AvailableMemory: types.DefaultSimulatedNodeMemory,
		}); writeError != nil {
			logging.Default().Error("failed to write node", "node", nodeID, "error", writeError.Error())
		}
	}
}

// runStorageDemoScenario starts the cluster, applies the config, finds the
// node running postgres, kills it and returns what it did. The cluster keeps
// running on ctx after it returns.
func runStorageDemoScenario(ctx context.Context, timings storageDemoTimings, output io.Writer) (storageDemoOutcome, error) {
	factStore := timings.factStore
	simulatorStorageProvider := storage.NewSimulatorStorageProvider()
	if createVolumeError := simulatorStorageProvider.CreateVolume(ctx, storageDemoVolumeName, simulatorVolumeSizeBytes); createVolumeError != nil {
		logging.Default().Error("failed to create volume", "volume", storageDemoVolumeName, "error", createVolumeError.Error())
	}

	nodeIDs := storageDemoNodeIDs
	registerStorageDemoNodes(ctx, factStore, nodeIDs, timings)
	writeStorageDemoOutput(output, "Registered 3 simulated nodes: node-1, node-2, node-3\n")

	// The demo stops the node's agent itself, so it can say which machine is off, as an administrator would.
	var stoppedNodeID atomic.Value
	storageVolumeController := controllers.NewStorageController(factStore)
	storageVolumeController.SetNodeLossConfirmation(func(nodeID string) bool { return stoppedNodeID.Load() == nodeID })
	controllerList := append(coreControllers(),
		controllers.NewNodeFailureController(),
		controllers.NewDrainController(),
		storageVolumeController)
	applyStorageDemoControllerTimings(controllerList, timings)
	eventLog := startControllerRunnerWithResync(ctx, factStore, controllerList, timings.runnerResyncInterval)

	nodeAgentContexts := startStorageDemoAgentsWithNodeContexts(ctx, factStore, nodeIDs, simulatorStorageProvider, timings.agentHeartbeatInterval)

	writeStorageDemoOutput(output, "\nApplying config:\n")
	writeStorageDemoOutput(output, storageDemoConfig+"\n")

	if timings.statusAPIListenAddress != "" {
		statusAPIServer := launchStatusAPIServer(factStore, nil, timings.statusAPIListenAddress, nil, false)
		statusAPIServer.SetEventLog(eventLog)
	}

	if applyError := lang.Apply(ctx, factStore, storageDemoConfig); applyError != nil {
		return storageDemoOutcome{}, fmt.Errorf("apply error: %w", applyError)
	}

	return watchStorageDemoFailover(ctx, simulatorStorageProvider, nodeAgentContexts, &stoppedNodeID, timings, output)
}

// watchStorageDemoFailover waits for postgres to run, kills its node, waits
// for the failover and prints the completion line. It returns a step error
// when a step was not observed before its deadline.
func watchStorageDemoFailover(ctx context.Context, storageProvider *storage.SimulatorStorageProvider, nodeAgentContexts map[string]context.CancelFunc, stoppedNodeID *atomic.Value, timings storageDemoTimings, output io.Writer) (storageDemoOutcome, error) {
	factStore := timings.factStore
	var firstInstance storageDemoPostgresInstance
	discoveryError := pollStorageDemoUntil(ctx, timings.pollInterval, timings.discoveryDeadline, storageDemoStepPostgresNotRunning,
		func(pollContext context.Context) (*storageDemoStepError, error) {
			observation, readError := observeStorageDemoState(pollContext, factStore)
			if readError != nil {
				return nil, readError
			}
			var stepError *storageDemoStepError
			firstInstance, stepError = checkStorageDemoDiscovery(observation)
			return stepError, nil
		})
	if discoveryError != nil {
		return storageDemoOutcome{}, discoveryError
	}
	writeStorageDemoOutput(output, "\n")
	writeStorageDemoOutput(output, buildStatusTextOutput(ctx, factStore))

	failedNodeID := firstInstance.placementNodeID
	if killError := killStorageDemoNode(ctx, storageProvider, nodeAgentContexts, failedNodeID, timings.killDelay, output); killError != nil {
		return storageDemoOutcome{}, killError
	}
	stoppedNodeID.Store(failedNodeID)
	writeStorageDemoOutputf(output, "Confirmed lost: %s is off (the demo stopped it), so its volume may move\n\n", failedNodeID)

	var replacement storageDemoPostgresInstance
	failoverError := pollStorageDemoUntil(ctx, timings.pollInterval, timings.failoverDeadline, storageDemoStepNodeNotUnreachable,
		func(pollContext context.Context) (*storageDemoStepError, error) {
			observation, readError := observeStorageDemoState(pollContext, factStore)
			if readError != nil {
				return nil, readError
			}
			var stepError *storageDemoStepError
			replacement, stepError = checkStorageDemoFailover(observation, firstInstance)
			return stepError, nil
		})
	if failoverError != nil {
		return storageDemoOutcome{failedNodeID: failedNodeID}, failoverError
	}
	writeStorageDemoOutputf(output, "Failover complete: volume %s moved from %s to %s (postgres instance %s running there)\n",
		storageDemoVolumeName, failedNodeID, replacement.placementNodeID, replacement.id)
	return storageDemoOutcome{failedNodeID: failedNodeID, replacementNodeID: replacement.placementNodeID}, nil
}

// killStorageDemoNode announces the kill, waits the kill delay, stops the
// node's agent and force-detaches pgdata. It returns ctx's error when ctx ends first.
func killStorageDemoNode(ctx context.Context, storageProvider *storage.SimulatorStorageProvider, nodeAgentContexts map[string]context.CancelFunc, failedNodeID string, killDelay time.Duration, output io.Writer) error {
	writeStorageDemoOutputf(output, "\n--- Killing %s (running postgres) in %d seconds to demonstrate volume migration ---\n", failedNodeID, int(killDelay.Seconds()))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(killDelay):
	}
	if killFunc, exists := nodeAgentContexts[failedNodeID]; exists {
		killFunc()
	}
	if forceDetachError := storageProvider.ForceDetach(ctx, storageDemoVolumeName); forceDetachError != nil {
		logging.Default().Error("failed to force-detach volume", "volume", storageDemoVolumeName, "error", forceDetachError.Error())
	}
	writeStorageDemoOutputf(output, "%s agent killed. Waiting for failure detection, volume force-detach, and rescheduling...\n\n", failedNodeID)
	return nil
}
