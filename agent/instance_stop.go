// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// instance_stop.go is how the agent stops containers (M358 D3, D5): gracefully where an exclusive volume is
// involved, and finished only when the runtime confirms that the container is gone.
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// exclusiveStopGracePeriod is the grace period of a container with an exclusive volume whose service sets none.
	exclusiveStopGracePeriod = 30 * time.Second

	// agentStopGraceLimit is the longest grace period at the agent's own stop. The service manager allows 90 s:
	// 5 s for the loop to end; 10 s for the withdrawal and the network cleanup and, beside them, list, mount
	// report and plan; this limit; 10 s after the kill (M379 D4). An instance whose start is still under way is first
	// waited for, up to 10 s by the runtime (M374), and gets that much less: agentStopTotalLimit ends every stop,
	// with the loop's 5 s at 85 s.
	agentStopGraceLimit = 60 * time.Second

	// agentStopPlanTimeout bounds the reads that decide the grace periods at the agent's own stop.
	agentStopPlanTimeout = 5 * time.Second

	// agentStopTotalLimit bounds the agent's whole stop: with the 5 s for the loop to end it stays below 90 s.
	agentStopTotalLimit = 80 * time.Second

	// agentStopNetworkCleanupLimit is how long the container stops wait for the removal of the node's network
	// rules; one that takes longer goes on beside them.
	agentStopNetworkCleanupLimit = 5 * time.Second
)

// errContainerStillListed is the error of a stop that returned success while the runtime still has the container.
var errContainerStillListed = errors.New("the runtime still has the container after the stop")

// stopReadings is where the decision how to stop takes the mount report and the volume records from.
type stopReadings struct {
	mounts  func(ctx context.Context) ([]runtime.ContainerMounts, error)      // mounts reads the runtime's mount report.
	records func(ctx context.Context) ([]*types.ExclusiveVolumeRecord, error) // records reads every volume record.
}

// currentReadings reads the cycle's mount report and the volume records as they are now.
func (nodeAgent *Agent) currentReadings() stopReadings {
	return stopReadings{mounts: nodeAgent.scanContainerMounts,
		records: func(ctx context.Context) ([]*types.ExclusiveVolumeRecord, error) {
			return types.ReadVolumeRecords(ctx, nodeAgent.store)
		}}
}

// configuredGracePeriod returns the service's termination_grace_period, false when none is set or readable.
func (nodeAgent *Agent) configuredGracePeriod(ctx context.Context, serviceName string) (time.Duration, bool) {
	if serviceName == "" {
		return 0, false
	}
	graceFact, readError := nodeAgent.store.Get(ctx, types.KeyDesiredServiceTerminationGracePeriod(serviceName))
	if readError != nil || len(graceFact.Value) == 0 {
		return 0, false
	}
	gracePeriod, parseError := types.ParseTerminationGracePeriod(string(graceFact.Value))
	if errors.Is(parseError, types.ErrGracePeriodTooLong) {
		nodeAgent.warnInvalidGracePeriod(serviceName, string(graceFact.Value), "termination_grace_period above 24h is cut to 24h", parseError)
		return gracePeriod, true
	}
	if parseError != nil {
		nodeAgent.warnInvalidGracePeriod(serviceName, string(graceFact.Value), "invalid termination_grace_period, the default applies", parseError)
		return 0, false
	}
	return gracePeriod, true
}

// warnInvalidGracePeriod warns once per service and value about a stored period that is not used as it is.
func (nodeAgent *Agent) warnInvalidGracePeriod(serviceName string, value string, message string, parseError error) {
	if previous, warned := nodeAgent.warnedGracePeriods.Swap(serviceName, value); warned && previous == value {
		return
	}
	logging.Default().Warn(message,
		"agent", nodeAgent.nodeID, "service", serviceName, "value", value, "error", parseError.Error())
}

// declaresExclusiveVolume reports whether the service declares a volume that is not shared. What cannot be
// read counts as exclusive.
func (nodeAgent *Agent) declaresExclusiveVolume(ctx context.Context, serviceName string) bool {
	if serviceName == "" {
		return false
	}
	declaredVolumes, readError := nodeAgent.lookupServiceVolumeMountsFromStore(ctx, serviceName)
	if readError != nil {
		return true
	}
	for volumeName := range declaredVolumes {
		if nodeAgent.storageProvider == nil {
			return true
		}
		volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, volumeName)
		if providerError != nil || !volumeProvider.SupportsSharedAttach() {
			return true
		}
	}
	return false
}

// usesExclusiveVolume reports whether the instance's container has an exclusive volume: declared by its
// service, or mounted from the directory of a recorded one. When that cannot be determined it counts as yes.
func (nodeAgent *Agent) usesExclusiveVolume(ctx context.Context, instanceID string, serviceName string, readings stopReadings) bool {
	if nodeAgent.declaresExclusiveVolume(ctx, serviceName) {
		return true
	}
	if nodeAgent.storageProvider == nil {
		return false
	}
	records, readError := readings.records(ctx)
	if readError != nil {
		return true
	}
	records = slices.DeleteFunc(slices.Clone(records), func(record *types.ExclusiveVolumeRecord) bool {
		if record.MountPath() == "" {
			return true
		}
		volumeProvider, providerError := nodeAgent.lookupStorageProvider(ctx, record.VolumeName)
		return providerError == nil && volumeProvider.SupportsSharedAttach()
	})
	if len(records) == 0 {
		return false
	}
	reports, mountError := readings.mounts(ctx)
	if mountError != nil {
		return true
	}
	return slices.ContainsFunc(records, func(record *types.ExclusiveVolumeRecord) bool {
		matched, matchError := nodeAgent.hostPaths.matchDirectory(ctx, reports, record.MountPath())
		return matchError != nil || mayMount(matched, instanceID, record.MountPath())
	})
}

// mayMount reports whether the instance's container has the directory mounted, or a container that may be it
// cannot be read.
func mayMount(reports []runtime.ContainerMounts, instanceID string, volumeDirectory string) bool {
	return slices.ContainsFunc(reports, func(report runtime.ContainerMounts) bool {
		if report.Unreadable {
			return !report.OtherNamespace // it may be this instance's container
		}
		return report.InstanceID == instanceID && mountsPath(report, volumeDirectory)
	})
}

// stopGracePeriod returns how the instance is stopped: with the returned grace period, or, when false, at
// once. The configured period wins; a container with an exclusive volume gets 30 s without one.
func (nodeAgent *Agent) stopGracePeriod(ctx context.Context, instanceID string, serviceName string, readings stopReadings) (time.Duration, bool) {
	if configured, set := nodeAgent.configuredGracePeriod(ctx, serviceName); set {
		return configured, true
	}
	if nodeAgent.usesExclusiveVolume(ctx, instanceID, serviceName, readings) {
		return exclusiveStopGracePeriod, true
	}
	return 0, false
}

// stopContainer asks the runtime to stop the instance, gracefully when graceful and it can.
func stopContainer(ctx context.Context, runtimeAdapter runtime.Runtime, instanceID string, gracePeriod time.Duration, graceful bool) error {
	if gracefulStopper, supportsGrace := runtimeAdapter.(runtime.GracefulStopper); supportsGrace && graceful {
		return gracefulStopper.StopWithGracePeriod(ctx, instanceID, gracePeriod)
	}
	return runtimeAdapter.Stop(ctx, instanceID)
}

// stopInstanceWithGracePeriod stops an instance beside the loop with the grace period it is due and the hook
// given, or takes up the stop begun for it. errStopUnderWay while there is no result (M381 D1, D2). The
// wait here for a single stop outside a cycle's passes is used by tests only, never by production stop handling.
func (nodeAgent *Agent) stopInstanceWithGracePeriod(ctx context.Context, instanceID string, serviceName string, hookCommand string) error {
	stop := nodeAgent.ensureStopBegun(ctx, instanceID, serviceName, hookCommand)
	if !nodeAgent.stopsAwaitedTogether {
		nodeAgent.awaitStops(ctx, stop)
	}
	if !stop.hasEnded() {
		return stop.underWay()
	}
	return nodeAgent.takeUpStop(instanceID, stop)
}

// confirmContainerRemoved looks at the runtime again: only "not found" says the container is gone.
func (nodeAgent *Agent) confirmContainerRemoved(ctx context.Context, instanceID string) error {
	_, statusError := nodeAgent.runtime.Status(ctx, instanceID)
	switch {
	case errors.Is(statusError, runtime.ErrNotFound):
		return nil
	case statusError != nil:
		return fmt.Errorf("confirming the removal of %s: %w", instanceID, statusError)
	default:
		return errContainerStillListed
	}
}

// removalOutcome asks the runtime whether the container is gone, which alone decides: nil when it is, else
// the stop's error or why the removal is not confirmed. The outcome is remembered for the retries.
func (nodeAgent *Agent) removalOutcome(ctx context.Context, instanceID string, stopError error) error {
	outcome := nodeAgent.confirmContainerRemoved(ctx, instanceID)
	if outcome != nil && stopError != nil {
		outcome = stopError
	}
	nodeAgent.noteStopOutcome(instanceID, outcome)
	if outcome == nil && nodeAgent.declaresExclusiveVolume(ctx, nodeAgent.lookupServiceNameForInstance(ctx, instanceID)) {
		nodeAgent.mountPace.allowNow() // what held the volume is gone
	}
	return outcome
}

// stopAndConfirm stops an instance that stays here. Until the removal is confirmed it is remembered, and the
// next cycle stops it again before anything is started or reported about it. While the stop is under way
// nothing is done (M381).
func (nodeAgent *Agent) stopAndConfirm(ctx context.Context, instanceID string, serviceName string) error {
	stopError := nodeAgent.deferredStopError(instanceID) // nil when an attempt is due
	if stopError == nil {
		stopError = nodeAgent.stopInstanceWithGracePeriod(ctx, instanceID, serviceName, "")
		if errors.Is(stopError, errStopUnderWay) {
			return stopError
		}
		stopError = nodeAgent.removalOutcome(ctx, instanceID, stopError)
	}
	if stopError != nil {
		nodeAgent.unconfirmedRemovals[instanceID] = true
		return stopError
	}
	delete(nodeAgent.unconfirmedRemovals, instanceID)
	return nil
}

// removeBeforeRestart stops the container of an instance that stays here. Until it is gone the instance
// waits: it is pending, so that it gets no traffic. Returns whether the container is gone (M358).
func (nodeAgent *Agent) removeBeforeRestart(ctx context.Context, instanceInfo placedInstanceInfo) bool {
	return nodeAgent.removeForRestart(ctx, instanceInfo, "", nil)
}

// removeForRestart is removeBeforeRestart with the hook to run first and onRemoved, which runs if the stop
// begun with it is confirmed, in this cycle or a later one. After a failed attempt it runs only if the call
// that retries passes it again (M381).
func (nodeAgent *Agent) removeForRestart(ctx context.Context, instanceInfo placedInstanceInfo, hookCommand string,
	onRemoved func()) bool {
	var stop *runningStop
	if nodeAgent.deferredStopError(instanceInfo.id) == nil {
		stop = nodeAgent.ensureStopBegun(ctx, instanceInfo.id, instanceInfo.service, hookCommand)
		if onRemoved != nil {
			stop.onRemoved = onRemoved
		}
		nodeAgent.publishBeingStopped(ctx, instanceInfo, stop) // out of service from the beginning (D5)
	}
	stopError := nodeAgent.stopAndConfirm(ctx, instanceInfo.id, instanceInfo.service)
	if stopError == nil {
		if stop != nil && stop.onRemoved != nil {
			stop.onRemoved()
		}
		return true
	}
	if errors.Is(stopError, errStopUnderWay) {
		return false
	}
	logging.Default().Error("the previous container is not removed, nothing is started",
		"agent", nodeAgent.nodeID, "instance", instanceInfo.id, "error", stopError.Error())
	nodeAgent.waitForPreviousContainer(ctx, instanceInfo, stopError.Error())
	return false
}

// waitsForPreviousContainer leaves the instance pending when an earlier container stopped the start. A removal
// is owed only when it failed; a failed look-up is looked up again, and records nothing (M358).
func (nodeAgent *Agent) waitsForPreviousContainer(ctx context.Context, instanceInfo placedInstanceInfo,
	startError *runtime.StartError) bool {
	switch startError.PreviousContainer {
	case runtime.PreviousContainerNotRemoved:
		nodeAgent.waitForPreviousContainer(ctx, instanceInfo, startError.Reason)
	case runtime.StartMustWait:
		nodeAgent.publishRefusalReason(ctx, instanceInfo, startError.Reason)
	case runtime.PreviousContainerNotLookedUp:
		nodeAgent.publishRefusalReason(ctx, instanceInfo, "cannot look up the previous container: "+startError.Reason)
	case runtime.PreviousNetworkNotReleased:
		nodeAgent.waitForContainerNetwork(ctx, instanceInfo, startError)
	default:
		return false
	}
	return true
}

// waitForPreviousContainer leaves the instance pending, without an endpoint, until the removal of its previous
// container is confirmed; a later cycle retries it (M358).
func (nodeAgent *Agent) waitForPreviousContainer(ctx context.Context, instanceInfo placedInstanceInfo, reason string) {
	nodeAgent.unconfirmedRemovals[instanceInfo.id] = true
	nodeAgent.publishRefusalReason(ctx, instanceInfo, "the previous container is not removed: "+reason)
}

// waitForContainerNetwork leaves the instance pending until its network is released (M360) or answers at its
// address (M367); a later cycle starts it again. No removal is owed: the start itself releases.
func (nodeAgent *Agent) waitForContainerNetwork(ctx context.Context, instanceInfo placedInstanceInfo,
	startError *runtime.StartError) {
	reason := startError.Reason
	if startError.UnansweredAddress == "" {
		reason = "the network is not released: " + reason
	}
	change := statusReasonChange(instanceInfo.id, reason)
	stateFact, readError := nodeAgent.store.Get(ctx, types.KeyObservedInstanceState(instanceInfo.id))
	if readError == nil && types.InstanceState(stateFact.Value) != types.InstancePending {
		nodeAgent.publishInstanceStateUnlessStopped(ctx, instanceInfo, types.InstancePending, []store.Op{change})
		return
	}
	nodeAgent.instanceFacts.writeGuarded(ctx, instanceInfo, change)
}

// plannedStop is one container to stop at the agent's own stop.
type plannedStop struct {
	instanceID  string        // instanceID is the container's instance.
	gracePeriod time.Duration // gracePeriod is the time between the stop signal and the kill.
	graceful    bool          // graceful is false for an immediate kill.
}

// planAgentStop decides how every container is stopped: those with an exclusive volume gracefully, a period
// above the service manager's limit cut and logged, all others at once.
func (nodeAgent *Agent) planAgentStop(ctx context.Context, statuses []runtime.Status, mounts func() ([]runtime.ContainerMounts, error)) []plannedStop {
	reports, mountError := mounts() // waited for before the plan's own time starts
	planContext, cancelPlan := context.WithTimeout(ctx, agentStopPlanTimeout)
	defer cancelPlan()
	// Read once for all containers. It decides grace periods only, no ownership (M358).
	records, recordsError := types.ReadVolumeRecords(planContext, nodeAgent.store)
	readOnce := stopReadings{
		mounts:  func(context.Context) ([]runtime.ContainerMounts, error) { return reports, mountError },
		records: func(context.Context) ([]*types.ExclusiveVolumeRecord, error) { return records, recordsError },
	}

	planned := make([]plannedStop, 0, len(statuses))
	for _, status := range statuses {
		serviceName := nodeAgent.lookupServiceNameForInstance(planContext, status.ID)
		stop := plannedStop{instanceID: status.ID}
		if nodeAgent.usesExclusiveVolume(planContext, status.ID, serviceName, readOnce) {
			stop.graceful = true
			stop.gracePeriod = exclusiveStopGracePeriod
			if configured, set := nodeAgent.configuredGracePeriod(planContext, serviceName); set {
				stop.gracePeriod = configured
			}
		}
		if stop.gracePeriod > agentStopGraceLimit {
			logging.Default().Warn("grace period cut at the agent's stop", "agent", nodeAgent.nodeID, "instance", status.ID,
				"configured", stop.gracePeriod.String(), "used", agentStopGraceLimit.String())
			stop.gracePeriod = agentStopGraceLimit
		}
		planned = append(planned, stop)
	}
	return planned
}

// readMountsAhead starts reading the mount report, so that it runs beside the list: a stuck container then
// costs the shutdown one limit and not two. The returned function waits for the report.
func (nodeAgent *Agent) readMountsAhead(ctx context.Context) func() ([]runtime.ContainerMounts, error) {
	var reports []runtime.ContainerMounts
	var readError error
	done := make(chan struct{})
	go func() {
		defer close(done)
		reportContext, cancelReport := context.WithTimeout(ctx, agentStopPlanTimeout)
		defer cancelReport()
		reports, readError = nodeAgent.runtime.ContainerMounts(reportContext)
	}()
	return func() ([]runtime.ContainerMounts, error) {
		<-done
		return reports, readError
	}
}

// KeepHeartbeats writes heartbeats, also after Run's context has ended, until the returned function is called:
// a node that is shutting down is not lost. The loop waits for Run's to end, so there is never a second one.
func (nodeAgent *Agent) KeepHeartbeats() func() {
	heartbeatContext, stopHeartbeats := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		nodeAgent.nodeReporter.WriteHeartbeat(heartbeatContext)
		nodeAgent.heartbeatLoop(heartbeatContext)
	}()
	return func() {
		stopHeartbeats()
		<-ended
	}
}

// StopAllWorkloads ends the node's part when the agent stops: its instances leave service, then its network is
// removed and every container stopped, in parallel, within agentStopTotalLimit; the egress rule goes last. Call
// it after Run has returned.
func (nodeAgent *Agent) StopAllWorkloads(ctx context.Context) {
	ctx, cancelStopAll := context.WithTimeout(ctx, agentStopTotalLimit)
	defer cancelStopAll()
	plannedStops := nodeAgent.planStopsAhead(ctx)
	nodeAgent.withdrawFromService(ctx) // no rule is removed and no container stopped before it has ended
	networkRemoved := nodeAgent.removeNodeNetwork(ctx)
	nodeAgent.stopInParallel(ctx, plannedStops())
	nodeAgent.removeContainerEgress(ctx) // last: a container may still report while it shuts down (M376 D7)
	select {
	case <-networkRemoved:
	case <-ctx.Done():
	}
}

// planStopsAhead lists the containers and plans their stops beside the withdrawal. The returned function waits
// for the plan; it is empty when the containers cannot be listed.
func (nodeAgent *Agent) planStopsAhead(ctx context.Context) func() []plannedStop {
	var planned []plannedStop
	done := make(chan struct{})
	go func() {
		defer close(done)
		mounts := nodeAgent.readMountsAhead(ctx)
		statuses, listError := nodeAgent.runtime.List(ctx)
		if listError != nil {
			logging.Default().Error("cannot list containers to stop", "agent", nodeAgent.nodeID, "error", listError.Error())
			return
		}
		planned = nodeAgent.planAgentStop(ctx, statuses, mounts)
	}()
	return func() []plannedStop {
		<-done
		return planned
	}
}

// removeNodeNetwork removes the data plane rules and the tunnel, waiting at most agentStopNetworkCleanupLimit.
// The returned channel is closed when the removal has ended.
func (nodeAgent *Agent) removeNodeNetwork(ctx context.Context) <-chan struct{} {
	removed := make(chan struct{})
	go func() {
		defer close(removed)
		if dataPlaneProvider := nodeAgent.dataPlaneReconciler.dataPlaneProvider; dataPlaneProvider != nil {
			if cleanupError := dataPlaneProvider.Cleanup(ctx); cleanupError != nil {
				logging.Default().Error("data plane cleanup failed", "error", cleanupError.Error())
			}
		}
		if nodeAgent.vxlanReconciler != nil {
			nodeAgent.vxlanReconciler.Cleanup(ctx)
		}
	}()
	select {
	case <-removed:
	case <-time.After(agentStopNetworkCleanupLimit):
		logging.Default().Warn("the network is not removed yet, stopping the containers beside it", "agent", nodeAgent.nodeID)
	}
	return removed
}

// stopInParallel stops the planned containers, all at once, and returns when every stop has returned.
func (nodeAgent *Agent) stopInParallel(ctx context.Context, planned []plannedStop) {
	var stops sync.WaitGroup
	for _, stop := range planned {
		stops.Add(1)
		go func() {
			defer stops.Done()
			stopError := stopContainer(ctx, nodeAgent.runtime, stop.instanceID, stop.gracePeriod, stop.graceful)
			// A start that did not settle is left to the next agent; the runtime has said so (M374 D1).
			if stopError != nil && !errors.Is(stopError, runtime.ErrStartNotSettled) {
				logging.Default().Error("failed to stop container", "agent", nodeAgent.nodeID, "instance", stop.instanceID, "error", stopError.Error())
			}
		}()
	}
	stops.Wait()
}
