// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// defaultMergedEventBuffer is the channel buffer size for the merged watch
// channel used by the event projector. Large enough to absorb burst events
// without blocking individual watch goroutines.
const defaultMergedEventBuffer = 64

// EventProjector watches committed state transitions in the store and emits
// semantic events to the event log. Unlike the previous approach of deriving
// events from controller-proposed changes, the projector observes actual
// committed state, making events authoritative regardless of which component
// caused the change.
type EventProjector struct {
	factStore        store.StateStore
	eventLog         *types.EventLog
	serviceNameCache map[string]string
}

// NewEventProjector creates an EventProjector that watches the given store
// and emits events to the provided event log.
func NewEventProjector(factStore store.StateStore, eventLog *types.EventLog) *EventProjector {
	return &EventProjector{
		factStore:        factStore,
		eventLog:         eventLog,
		serviceNameCache: make(map[string]string),
	}
}

// watchReconnectBackoff is the pause before re-establishing a watch after
// the watch channel closes (e.g. due to etcd compaction).
const watchReconnectBackoff = 2 * time.Second

// Run starts the event projector. It watches observed instance state, node
// state, placements, and effective service counts, emitting events for each
// committed state transition. Each prefix gets its own goroutine with
// automatic reconnect on channel closure. Blocks until ctx is cancelled.
func (eventProjector *EventProjector) Run(ctx context.Context) error {
	watchPrefixes := []string{
		types.PrefixObserved + "/instance/",
		types.PrefixDerived + "/instance/",
		types.PrefixObserved + "/node/",
		types.PrefixPlacement + "/instance/",
		types.PrefixEffective + "/service/",
	}

	mergedChannel := make(chan store.Event, defaultMergedEventBuffer)

	for _, watchPrefix := range watchPrefixes {
		go eventProjector.watchPrefixWithReconnect(ctx, watchPrefix, mergedChannel)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case watchEvent := <-mergedChannel:
			eventProjector.projectEvent(ctx, watchEvent)
		}
	}
}

// watchPrefixWithReconnect watches a single store prefix, forwarding events
// to the merged channel. Each watch has its own context, cancelled once the
// projector stops reading it, so the store releases it (M298 D5). After a
// closed channel it re-watches from the last processed revision; after
// EventCompacted or EventOverflow it resyncs from a scan first. Exits on ctx.
func (eventProjector *EventProjector) watchPrefixWithReconnect(
	ctx context.Context,
	watchPrefix string,
	mergedChannel chan<- store.Event,
) {
	var lastProcessedRevision int64

	for {
		if ctx.Err() != nil {
			return
		}

		watchOptions := store.WatchOption{Prefix: true}
		if lastProcessedRevision > 0 {
			watchOptions.StartRevision = lastProcessedRevision + 1
		}

		watchContext, cancelWatch := context.WithCancel(ctx)
		watchChannel, watchError := eventProjector.factStore.Watch(watchContext, watchPrefix, watchOptions)
		if watchError != nil {
			cancelWatch()
			logging.Default().Error("event projector watch failed",
				"prefix", watchPrefix, "error", watchError.Error())
		} else {
			var resyncRequired bool
			lastProcessedRevision, resyncRequired = eventProjector.forwardWatchUntilBroken(ctx, watchPrefix, watchChannel, mergedChannel, lastProcessedRevision)
			cancelWatch() // the projector no longer reads this watch: release it before the next one
			if resyncRequired {
				lastProcessedRevision = max(lastProcessedRevision, eventProjector.resyncFromScan(ctx, watchPrefix, lastProcessedRevision))
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(watchReconnectBackoff):
		}
	}
}

// forwardWatchUntilBroken forwards watchChannel's events to mergedChannel
// until the channel closes, a missed-events marker arrives (resyncRequired)
// or ctx ends. Returns the last processed revision.
func (eventProjector *EventProjector) forwardWatchUntilBroken(ctx context.Context, watchPrefix string, watchChannel <-chan store.Event,
	mergedChannel chan<- store.Event, lastProcessedRevision int64) (int64, bool) {
	for {
		select {
		case <-ctx.Done():
			return lastProcessedRevision, false
		case watchEvent, channelOpen := <-watchChannel:
			if !channelOpen {
				logging.Default().Warn("event projector watch closed, reconnecting",
					"prefix", watchPrefix,
					"last_revision", fmt.Sprintf("%d", lastProcessedRevision))
				return lastProcessedRevision, false
			}
			if watchEvent.Type == store.EventCompacted || watchEvent.Type == store.EventOverflow {
				logging.Default().Warn("event projector resync required",
					"prefix", watchPrefix,
					"event_type", fmt.Sprintf("%d", watchEvent.Type))
				return lastProcessedRevision, true
			}
			lastProcessedRevision = max(lastProcessedRevision, watchEvent.Fact.Revision)
			select {
			case mergedChannel <- watchEvent:
			case <-ctx.Done():
				return lastProcessedRevision, false
			}
		}
	}
}

// resyncFromScan performs a full prefix scan and returns the store revision
// at which the scan was performed. This establishes a baseline after watch
// compaction or overflow so the next watch can resume without gaps. A gap
// marker event is emitted so consumers know the event history is discontinuous.
func (eventProjector *EventProjector) resyncFromScan(ctx context.Context, prefix string, lastProcessedRevision int64) int64 {
	scanResult, scanError := eventProjector.factStore.ScanWithRevision(ctx, prefix)
	if scanError != nil {
		logging.Default().Error("event projector resync scan failed",
			"prefix", prefix, "error", scanError.Error())
		return 0
	}

	gapDetail := fmt.Sprintf("event history gap for prefix %s: last processed revision %d, resumed at revision %d",
		prefix, lastProcessedRevision, scanResult.Revision)
	if _, emitError := eventProjector.eventLog.Emit(ctx, "projector.resync", "projector/"+prefix,
		gapDetail, "event-projector"); emitError != nil {
		logging.Default().Error("failed to emit gap marker", "error", emitError.Error())
	}

	return scanResult.Revision
}

// projectEvent examines a single watch event and emits a semantic event if
// the change represents a noteworthy state transition.
func (eventProjector *EventProjector) projectEvent(ctx context.Context, watchEvent store.Event) {
	eventKind, eventTarget, eventDetail := classifyWatchEventAsSemanticEvent(watchEvent)
	if eventKind == "" {
		return
	}
	eventTarget, eventDetail = eventProjector.enrichInstanceEventWithServiceName(ctx, eventTarget, eventDetail)
	if _, emitError := eventProjector.eventLog.Emit(ctx, eventKind, eventTarget, eventDetail, "event-projector"); emitError != nil {
		logging.Default().Error("failed to emit event", "error", emitError.Error())
	}
}

// enrichInstanceEventWithServiceName looks up the service name for instance
// events and replaces the bare instance ID with serviceName-instanceID in
// both target and detail. Non-instance events pass through unchanged.
func (eventProjector *EventProjector) enrichInstanceEventWithServiceName(
	ctx context.Context, eventTarget, eventDetail string,
) (string, string) {
	if !strings.HasPrefix(eventTarget, "instance/") {
		return eventTarget, eventDetail
	}
	targetPath := strings.TrimPrefix(eventTarget, "instance/")
	instanceID := strings.SplitN(targetPath, "/", 2)[0]

	serviceName := ""
	serviceKey := types.PrefixObserved + "/instance/" + instanceID + "/service"
	serviceFact, lookupError := eventProjector.factStore.Get(ctx, serviceKey)
	if lookupError == nil && serviceFact != nil {
		serviceName = string(serviceFact.Value)
	}
	if serviceName == "" {
		serviceName = eventProjector.serviceNameCache[instanceID]
	}
	if serviceName == "" {
		return eventTarget, eventDetail
	}
	eventProjector.serviceNameCache[instanceID] = serviceName

	containerName := serviceName + "-" + instanceID
	enrichedTarget := strings.Replace(eventTarget, "instance/"+instanceID, "instance/"+containerName, 1)
	return enrichedTarget, eventDetail
}

// splitInstanceSubPath separates a path like "eb7509a28e/init/step/1" into
// the bare instance ID ("eb7509a28e") and sub-resource path ("init/step/1").
func splitInstanceSubPath(fullPath string) (string, string) {
	if slashIndex := strings.Index(fullPath, "/"); slashIndex >= 0 {
		return fullPath[:slashIndex], fullPath[slashIndex+1:]
	}
	return fullPath, ""
}

// classifyWatchEventAsSemanticEvent examines a committed store watch event and
// returns the event kind, target, and detail if it represents a noteworthy
// state transition. Uses the Prev field to detect actual transitions rather
// than just new values.
func classifyWatchEventAsSemanticEvent(watchEvent store.Event) (string, string, string) {
	factKey := watchEvent.Fact.Key
	factValue := string(watchEvent.Fact.Value)

	var previousValue string
	if watchEvent.Prev != nil {
		previousValue = string(watchEvent.Prev.Value)
	}

	if factValue == previousValue {
		return "", "", ""
	}

	observedInstancePrefix := types.PrefixObserved + "/instance/"
	if instanceID, reason, isPendingReason := splitPendingReason(factKey, factValue); isPendingReason {
		return "instance.pending", "instance/" + instanceID, "is pending: " + reason
	}
	if strings.HasPrefix(factKey, observedInstancePrefix) && strings.HasSuffix(factKey, "/state") {
		fullPath := strings.TrimPrefix(factKey, observedInstancePrefix)
		fullPath = strings.TrimSuffix(fullPath, "/state")
		instanceID, subPath := splitInstanceSubPath(fullPath)

		detailSuffix := ""
		if subPath != "" {
			detailSuffix = " (" + subPath + ")"
		}

		switch factValue {
		case string(types.InstanceRunning):
			return "instance.running", "instance/" + instanceID, "is now running" + detailSuffix
		case string(types.InstanceFailed):
			return "instance.failed", "instance/" + instanceID, "has failed" + detailSuffix
		case string(types.InstancePending):
			if previousValue == "" {
				return "instance.created", "instance/" + instanceID, "created (pending)" + detailSuffix
			}
			return "instance.pending", "instance/" + instanceID, "is now pending" + detailSuffix
		case string(types.InstanceStarting):
			return "instance.starting", "instance/" + instanceID, "is starting" + detailSuffix
		case string(types.InstanceStopped):
			return "instance.stopped", "instance/" + instanceID, "stopped" + detailSuffix
		}
	}

	if strings.HasPrefix(factKey, observedInstancePrefix) && strings.HasSuffix(factKey, "/exit-reason") {
		fullPath := strings.TrimPrefix(factKey, observedInstancePrefix)
		instanceID := strings.TrimSuffix(fullPath, "/exit-reason")
		if factValue != "" && watchEvent.Type == store.EventPut {
			return "instance.exit", "instance/" + instanceID, "exit reason: " + factValue
		}
		return "", "", ""
	}

	if strings.HasPrefix(factKey, observedInstancePrefix) && strings.Contains(factKey, "/probe/") {
		rest := strings.TrimPrefix(factKey, observedInstancePrefix)
		parts := strings.SplitN(rest, "/probe/", 2)
		if len(parts) == 2 {
			instanceID := parts[0]
			probeType := parts[1]
			switch factValue {
			case string(types.StartupProbeFailed):
				return "probe.failed", "instance/" + instanceID, "startup probe failed (threshold exceeded)"
			case string(types.StartupProbeSucceeded):
				return "probe.succeeded", "instance/" + instanceID, "startup probe succeeded"
			case string(types.LivenessProbeUnhealthy):
				return "probe.unhealthy", "instance/" + instanceID, "liveness probe unhealthy"
			case string(types.ReadinessProbeNotReady):
				return "probe.not_ready", "instance/" + instanceID, "readiness probe not ready"
			case string(types.LivenessProbeHealthy):
				if previousValue == string(types.LivenessProbeUnhealthy) {
					return "probe.recovered", "instance/" + instanceID, probeType + " probe recovered"
				}
			case string(types.ReadinessProbeReady):
				if previousValue == string(types.ReadinessProbeNotReady) {
					return "probe.recovered", "instance/" + instanceID, probeType + " probe recovered"
				}
			}
		}
	}

	derivedInstancePrefix := types.PrefixDerived + "/instance/"
	if strings.HasPrefix(factKey, derivedInstancePrefix) {
		rest := strings.TrimPrefix(factKey, derivedInstancePrefix)
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) == 2 {
			instanceID := parts[0]
			switch parts[1] {
			case "node_failure":
				return "instance.failed", "instance/" + instanceID, "marked failed (node unreachable)"
			case "controller_stopped":
				return "instance.stopped", "instance/" + instanceID, "stopped by controller"
			}
		}
	}

	placementPrefix := types.PrefixPlacement + "/instance/"
	if strings.HasPrefix(factKey, placementPrefix) && watchEvent.Type == store.EventPut {
		instanceID := strings.TrimPrefix(factKey, placementPrefix)
		return "instance.placed", "instance/" + instanceID, fmt.Sprintf("placed on %s", factValue)
	}

	observedNodePrefix := types.PrefixObserved + "/node/"
	if strings.HasPrefix(factKey, observedNodePrefix) && strings.HasSuffix(factKey, "/state") {
		nodeID := strings.TrimPrefix(factKey, observedNodePrefix)
		nodeID = strings.TrimSuffix(nodeID, "/state")
		return "node." + factValue, "node/" + nodeID, fmt.Sprintf("node %s is now %s", nodeID, factValue)
	}

	if serviceName, fieldPath, _ := splitServiceFieldKey(factKey, types.ScanEffectiveServices); fieldPath == "instances" {
		return "service.scaled", "service/" + serviceName, fmt.Sprintf("service %s scaled to %s instances", serviceName, factValue)
	}

	return "", "", ""
}

// splitPendingReason returns the instance and reason of a written status reason that says why an agent recorded
// the instance as pending (M379 D10). It comes from the change itself, which a later start may have replaced.
func splitPendingReason(factKey string, factValue string) (string, string, bool) {
	instancePath, isInstanceKey := strings.CutPrefix(factKey, types.ScanObservedInstances)
	instanceID, _ := splitInstanceSubPath(instancePath)
	if !isInstanceKey || factKey != types.KeyObservedInstanceStatusReason(instanceID) || !types.IsPendingReason(factValue) {
		return "", "", false
	}
	return instanceID, factValue, true
}
