// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// TestAgentStopIsGracefulForExclusiveVolumes: spec instance-stop, "The agent service is stopped": three
// containers with an exclusive volume that each need 5 s, and ten without.
func TestAgentStopIsGracefulForExclusiveVolumes(t *testing.T) {
	cluster := newExclusiveCluster(t, false, volumeGateNodeID)
	node := cluster.nodes[volumeGateNodeID]
	var withVolume, without []string
	for index := range 3 {
		service, instanceID, volume := fmt.Sprintf("pg-%d", index), fmt.Sprintf("pg-%d-a", index), fmt.Sprintf("vol-%d", index)
		cluster.put(t, types.KeyDesiredServiceVolume(service, volume), "/data/"+volume)
		cluster.put(t, types.KeyObservedInstanceService(instanceID), service)
		node.startContainerDirectly(t, instanceID, "/mnt/volumes/"+volume)
		node.runtime.shutdownNeeds[instanceID] = 5 * time.Second
		withVolume = append(withVolume, instanceID)
	}
	for index := range 10 {
		instanceID := fmt.Sprintf("plain-%d", index)
		node.startContainerDirectly(t, instanceID, "/mnt/scratch/"+instanceID)
		without = append(without, instanceID)
	}

	began := time.Now()
	node.nodeAgent.StopAllWorkloads(context.Background())
	elapsed := time.Since(began)

	if elapsed >= 10*time.Second {
		t.Errorf("the agent's stop took %s, want less than 10 s", elapsed)
	}
	if len(node.runtime.killed) != 0 {
		t.Errorf("killed %v, want none of the containers with a volume killed", node.runtime.killed)
	}
	for _, instanceID := range slices.Concat(withVolume, without) {
		if node.runtime.isRunning(instanceID) {
			t.Errorf("%s still runs", instanceID)
		}
	}
	for _, instanceID := range without {
		if gracePeriods, plainStops := node.runtime.stopsOf(instanceID); len(gracePeriods) != 0 || plainStops != 1 {
			t.Errorf("%s without a volume: graceful %v, immediate %d, want one immediate stop", instanceID, gracePeriods, plainStops)
		}
	}
}

// TestAgentStopPlanCutsLongPeriodsAndAssumesAVolume: a period above the service manager's limit is cut and
// logged, and a container whose volumes cannot be determined is stopped gracefully.
func TestAgentStopPlanCutsLongPeriodsAndAssumesAVolume(t *testing.T) {
	cluster, node := runningOldInstance(t)
	logged := captureAgentLog(t)
	cluster.put(t, types.KeyDesiredServiceTerminationGracePeriod(exclusiveService), "10m")
	node.startContainerDirectly(t, "stranger-1", "/mnt/elsewhere")
	node.runtime.setMountsError(errors.New("runtime does not answer"))
	statuses, listError := node.runtime.List(context.Background())
	if listError != nil {
		t.Fatal(listError)
	}

	planned := make(map[string]plannedStop, len(statuses))
	for _, stop := range node.nodeAgent.planAgentStop(context.Background(), statuses, node.nodeAgent.readMountsAhead(context.Background())) {
		planned[stop.instanceID] = stop
	}

	if got := planned[waitOldID]; !got.graceful || got.gracePeriod != agentStopGraceLimit {
		t.Errorf("plan for the long period = %+v, want graceful with %s", got, agentStopGraceLimit)
	}
	if got := planned["stranger-1"]; !got.graceful || got.gracePeriod != exclusiveStopGracePeriod {
		t.Errorf("plan for unreadable mounts = %+v, want graceful with %s", got, exclusiveStopGracePeriod)
	}
	if !bytes.Contains(logged.Bytes(), []byte("grace period cut")) {
		t.Error("the cut period is not logged")
	}
}
