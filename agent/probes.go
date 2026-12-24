// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// defaultProbeInterval is the time between consecutive probe executions
	// when no explicit interval is configured for the probe or health check.
	defaultProbeInterval = 10 * time.Second

	// defaultProbeTimeout is the maximum duration a single probe execution may
	// take before it is considered failed.
	defaultProbeTimeout = 2 * time.Second

	// defaultProbeFailureThreshold is the number of consecutive probe failures
	// required before the probe state transitions to unhealthy/failed.
	defaultProbeFailureThreshold = 3

	// defaultProbeSuccessThreshold is the number of consecutive probe successes
	// required before the probe state transitions to healthy/ready.
	defaultProbeSuccessThreshold = 1
)

// ProbeScheduler manages health checks and probe execution for all instances
// on a node. It owns the probe state tracking and runs independently of the
// main reconciliation loop so that slow reconciliation does not delay
// liveness/readiness checks.
type ProbeScheduler struct {
	nodeID          string                         // nodeID is the unique identifier for the node this scheduler runs on.
	factStore       store.StateStore               // factStore is the fact store used to read probe config and write probe results.
	instanceFacts   instanceFactWriter             // instanceFacts writes probe results, guarded by placement (M267 R3-S1).
	runtimeAdapter  runtime.Runtime                // runtimeAdapter is the runtime used for exec-type probes.
	probeStates     map[string]*instanceProbeState // probeStates tracks probe execution state per instance ID.
	lastHealthCheck map[string]time.Time           // lastHealthCheck tracks when each instance was last health-checked.
	interval        time.Duration                  // interval is the period between probe scheduling passes.
}

// NewProbeScheduler creates a new ProbeScheduler wired to the given store and
// runtime. The interval controls how frequently the scheduler ticks through
// all instances to execute their configured probes.
func NewProbeScheduler(nodeID string, factStore store.StateStore, runtimeAdapter runtime.Runtime, interval time.Duration) *ProbeScheduler {
	return &ProbeScheduler{
		nodeID:          nodeID,
		factStore:       factStore,
		instanceFacts:   instanceFactWriter{factStore: factStore, nodeID: nodeID},
		runtimeAdapter:  runtimeAdapter,
		probeStates:     make(map[string]*instanceProbeState),
		lastHealthCheck: make(map[string]time.Time),
		interval:        interval,
	}
}

// probeConfig holds the parsed configuration for a single probe type loaded
// from the desired-state section of the fact store.
type probeConfig struct {
	method           string        // "http", "tcp", or "exec"
	path             string        // URL path for HTTP probes or command for exec probes
	port             int           // TCP port to connect to
	interval         time.Duration // time between probe executions
	timeout          time.Duration // max time per probe execution
	failureThreshold int           // consecutive failures before state change
	successThreshold int           // consecutive successes before state change
	initialDelay     time.Duration // delay before first probe
}

// probeTracker holds the runtime state for a single probe on a single instance.
type probeTracker struct {
	lastCheckTime        time.Time // when the probe was last executed
	consecutiveFailures  int       // current streak of consecutive failures
	consecutiveSuccesses int       // current streak of consecutive successes
	started              bool      // true after the initial delay has passed
	startTime            time.Time // when the instance was first observed for this probe
	lastError            string    // human-readable reason for the most recent probe failure
}

// instanceProbeState holds the probe tracking state for all three probe types
// on a single instance.
type instanceProbeState struct {
	startup   *probeTracker
	liveness  *probeTracker
	readiness *probeTracker
	// incarnation is the instance's incarnation these trackers belong to (M339).
	incarnation int64
}

// Run starts the probe scheduling loop. It creates a ticker at the configured
// interval and on each tick calls findInstances to discover placed instances,
// then runs health checks and probes for each instance.
func (probeScheduler *ProbeScheduler) Run(ctx context.Context, findInstances func(context.Context) ([]placedInstanceInfo, error)) {
	probeTicker := time.NewTicker(probeScheduler.interval)
	defer probeTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-probeTicker.C:
			probeScheduler.ExecuteProbePass(ctx, findInstances)
		}
	}
}

// ExecuteProbePass runs health checks and probes for all instances returned by
// findInstances. This is the core scheduling pass invoked on every tick.
func (probeScheduler *ProbeScheduler) ExecuteProbePass(ctx context.Context, findInstances func(context.Context) ([]placedInstanceInfo, error)) {
	instances, err := findInstances(ctx)
	if err != nil {
		logging.Default().Warn("probe pass skipped: failed to find instances", "error", err.Error())
		return
	}

	for _, instanceInfo := range instances {
		// A container waiting to be replaced is not probed for its successor (M339).
		if !probeScheduler.instanceFacts.isObservedOnRecordedIncarnation(ctx, instanceInfo) {
			continue
		}
		probeScheduler.performHealthCheckAndReportResult(ctx, instanceInfo)
		probeScheduler.executeProbesForInstance(ctx, instanceInfo)
	}
}

// executeProbesForInstance runs all configured probes for the given instance,
// respecting their individual intervals and the startup gate. Probe results
// are written to the store as observed facts.
func (probeScheduler *ProbeScheduler) executeProbesForInstance(ctx context.Context, instanceInfo placedInstanceInfo) {
	startupConfig := probeScheduler.loadProbeConfig(ctx, instanceInfo.service, types.ProbeStartup)
	livenessConfig := probeScheduler.loadProbeConfig(ctx, instanceInfo.service, types.ProbeLiveness)
	readinessConfig := probeScheduler.loadProbeConfig(ctx, instanceInfo.service, types.ProbeReadiness)

	if startupConfig == nil && livenessConfig == nil && readinessConfig == nil {
		return
	}

	probeState := probeScheduler.getOrCreateProbeState(instanceInfo.id)
	if probeState.incarnation != instanceInfo.incarnation.number {
		// A new container: its probes start over (M339).
		*probeState = instanceProbeState{incarnation: instanceInfo.incarnation.number}
	}
	now := time.Now()

	ipFact, ipErr := probeScheduler.factStore.Get(ctx, types.KeyObservedInstanceIP(instanceInfo.id))
	if ipErr != nil || len(ipFact.Value) == 0 {
		return
	}
	instanceIP := string(ipFact.Value)

	startupComplete := true
	if startupConfig != nil {
		if probeState.startup == nil {
			probeState.startup = &probeTracker{startTime: now}
		}
		startupComplete = probeScheduler.executeStartupProbe(ctx, instanceInfo, instanceIP, startupConfig, probeState.startup, now)
	}

	if startupComplete && livenessConfig != nil {
		if probeState.liveness == nil {
			probeState.liveness = &probeTracker{startTime: now}
		}
		probeScheduler.executeLivenessProbe(ctx, instanceInfo, instanceIP, livenessConfig, probeState.liveness, now)
	}

	if startupComplete && readinessConfig != nil {
		if probeState.readiness == nil {
			probeState.readiness = &probeTracker{startTime: now}
		}
		probeScheduler.executeReadinessProbe(ctx, instanceInfo, instanceIP, readinessConfig, probeState.readiness, now)
	}

	probeScheduler.publishProbeProgress(ctx, instanceInfo, startupConfig, livenessConfig, readinessConfig, probeState)
	probeScheduler.updateSummaryHealthFromProbes(ctx, instanceInfo, startupComplete)
}

// updateSummaryHealthFromProbes derives the legacy health fact from probe
// results so that status displays show a meaningful health value when probes
// are configured instead of the legacy health check.
func (probeScheduler *ProbeScheduler) updateSummaryHealthFromProbes(ctx context.Context, instanceInfo placedInstanceInfo, startupComplete bool) {
	if !startupComplete {
		return
	}
	instanceID := instanceInfo.id

	livenessState := probeScheduler.readProbeState(ctx, instanceID, types.ProbeLiveness)
	if livenessState == string(types.LivenessProbeUnhealthy) {
		probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceHealth(instanceID), string(types.HealthUnhealthy))
		return
	}

	readinessState := probeScheduler.readProbeState(ctx, instanceID, types.ProbeReadiness)
	if readinessState == string(types.ReadinessProbeNotReady) {
		probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceHealth(instanceID), string(types.HealthUnhealthy))
		return
	}

	if livenessState == string(types.LivenessProbeHealthy) || readinessState == string(types.ReadinessProbeReady) {
		probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceHealth(instanceID), string(types.HealthHealthy))
	}
}

// executeStartupProbe runs a startup probe check if the interval has elapsed.
// Returns true if the startup probe has succeeded (or was never configured).
func (probeScheduler *ProbeScheduler) executeStartupProbe(ctx context.Context, instanceInfo placedInstanceInfo, instanceIP string, config *probeConfig, tracker *probeTracker, now time.Time) bool {
	currentState := probeScheduler.readProbeState(ctx, instanceInfo.id, types.ProbeStartup)
	if currentState == string(types.StartupProbeSucceeded) {
		return true
	}
	if currentState == string(types.StartupProbeFailed) {
		return false
	}

	if !tracker.started {
		if now.Sub(tracker.startTime) < config.initialDelay {
			return false
		}
		tracker.started = true
	}

	if !tracker.lastCheckTime.IsZero() && now.Sub(tracker.lastCheckTime) < config.interval {
		return false
	}

	passed, probeError := probeScheduler.runProbeCheck(ctx, config, instanceInfo.id, instanceIP)
	tracker.lastCheckTime = now

	if passed {
		tracker.consecutiveSuccesses++
		tracker.consecutiveFailures = 0
		tracker.lastError = ""
		if tracker.consecutiveSuccesses >= config.successThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeStartup, string(types.StartupProbeSucceeded))
			logging.Default().Info("startup probe succeeded", "agent", probeScheduler.nodeID, "instance", instanceInfo.id)
			return true
		}
	} else {
		tracker.consecutiveFailures++
		tracker.consecutiveSuccesses = 0
		tracker.lastError = probeError
		logging.Default().Warn("startup probe check failed",
			"agent", probeScheduler.nodeID,
			"instance", instanceInfo.id,
			"service", instanceInfo.service,
			"failures", fmt.Sprintf("%d/%d", tracker.consecutiveFailures, config.failureThreshold),
			"reason", probeError)
		if tracker.consecutiveFailures >= config.failureThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeStartup, string(types.StartupProbeFailed))
			logging.Default().Error("startup probe threshold exceeded, instance will be replaced",
				"agent", probeScheduler.nodeID,
				"instance", instanceInfo.id,
				"service", instanceInfo.service,
				"threshold", fmt.Sprintf("%d", config.failureThreshold))
			return false
		}
	}

	if currentState != string(types.StartupProbePending) {
		probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeStartup, string(types.StartupProbePending))
	}
	return false
}

// executeLivenessProbe runs a liveness probe check if the interval has elapsed.
func (probeScheduler *ProbeScheduler) executeLivenessProbe(ctx context.Context, instanceInfo placedInstanceInfo, instanceIP string, config *probeConfig, tracker *probeTracker, now time.Time) {
	if !tracker.started {
		if now.Sub(tracker.startTime) < config.initialDelay {
			return
		}
		tracker.started = true
	}

	if !tracker.lastCheckTime.IsZero() && now.Sub(tracker.lastCheckTime) < config.interval {
		return
	}

	passed, probeError := probeScheduler.runProbeCheck(ctx, config, instanceInfo.id, instanceIP)
	tracker.lastCheckTime = now

	if passed {
		tracker.consecutiveSuccesses++
		tracker.consecutiveFailures = 0
		tracker.lastError = ""
		if tracker.consecutiveSuccesses >= config.successThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeLiveness, string(types.LivenessProbeHealthy))
		}
	} else {
		tracker.consecutiveFailures++
		tracker.consecutiveSuccesses = 0
		tracker.lastError = probeError
		logging.Default().Warn("liveness probe check failed",
			"agent", probeScheduler.nodeID,
			"instance", instanceInfo.id,
			"service", instanceInfo.service,
			"failures", fmt.Sprintf("%d/%d", tracker.consecutiveFailures, config.failureThreshold),
			"reason", probeError)
		if tracker.consecutiveFailures >= config.failureThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeLiveness, string(types.LivenessProbeUnhealthy))
			logging.Default().Error("liveness probe threshold exceeded, instance will be drained",
				"agent", probeScheduler.nodeID,
				"instance", instanceInfo.id,
				"service", instanceInfo.service,
				"threshold", fmt.Sprintf("%d", config.failureThreshold))
		}
	}
}

// executeReadinessProbe runs a readiness probe check if the interval has elapsed.
func (probeScheduler *ProbeScheduler) executeReadinessProbe(ctx context.Context, instanceInfo placedInstanceInfo, instanceIP string, config *probeConfig, tracker *probeTracker, now time.Time) {
	if !tracker.started {
		if now.Sub(tracker.startTime) < config.initialDelay {
			return
		}
		tracker.started = true
	}

	if !tracker.lastCheckTime.IsZero() && now.Sub(tracker.lastCheckTime) < config.interval {
		return
	}

	passed, probeError := probeScheduler.runProbeCheck(ctx, config, instanceInfo.id, instanceIP)
	tracker.lastCheckTime = now

	if passed {
		tracker.consecutiveSuccesses++
		tracker.consecutiveFailures = 0
		tracker.lastError = ""
		if tracker.consecutiveSuccesses >= config.successThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeReadiness, string(types.ReadinessProbeReady))
		}
	} else {
		tracker.consecutiveFailures++
		tracker.consecutiveSuccesses = 0
		tracker.lastError = probeError
		logging.Default().Warn("readiness probe check failed",
			"agent", probeScheduler.nodeID,
			"instance", instanceInfo.id,
			"service", instanceInfo.service,
			"failures", fmt.Sprintf("%d/%d", tracker.consecutiveFailures, config.failureThreshold),
			"reason", probeError)
		if tracker.consecutiveFailures >= config.failureThreshold {
			probeScheduler.writeProbeState(ctx, instanceInfo, types.ProbeReadiness, string(types.ReadinessProbeNotReady))
			logging.Default().Warn("readiness probe threshold exceeded, instance removed from endpoints",
				"agent", probeScheduler.nodeID,
				"instance", instanceInfo.id,
				"service", instanceInfo.service,
				"threshold", fmt.Sprintf("%d", config.failureThreshold))
		}
	}
}

// runProbeCheck executes a single probe against the target and returns true
// if the check passed. Reuses the existing CheckHealth infrastructure for
// HTTP and TCP probes, and runtime.Exec for exec probes.
func (probeScheduler *ProbeScheduler) runProbeCheck(ctx context.Context, config *probeConfig, instanceID string, instanceIP string) (bool, string) {
	switch config.method {
	case "http":
		passed := CheckHealth(ctx, HealthProbe{
			Type:    ProbeHTTP,
			Path:    config.path,
			Port:    config.port,
			Timeout: config.timeout,
		}, instanceIP)
		if !passed {
			return false, fmt.Sprintf("HTTP GET %s:%d%s failed", instanceIP, config.port, config.path)
		}
		return true, ""
	case "tcp":
		passed := CheckHealth(ctx, HealthProbe{
			Type:    ProbeTCP,
			Port:    config.port,
			Timeout: config.timeout,
		}, instanceIP)
		if !passed {
			return false, fmt.Sprintf("TCP %s:%d connection failed", instanceIP, config.port)
		}
		return true, ""
	case "exec":
		return probeScheduler.runExecProbe(ctx, instanceID, config)
	default:
		return false, "unknown probe method"
	}
}

// maxProbeOutputLogBytes caps how much exec probe output is logged for a
// failed probe, keeping the end where errors usually are.
const maxProbeOutputLogBytes = 512

// runExecProbe runs an exec probe within the probe timeout. When the runtime
// can capture output, a failing probe's output tail is written to the agent
// log only; the returned reason (stored in etcd) never contains output.
func (probeScheduler *ProbeScheduler) runExecProbe(ctx context.Context, instanceID string, config *probeConfig) (bool, string) {
	execCtx, cancelExec := context.WithTimeout(ctx, config.timeout)
	defer cancelExec()
	execSpec := runtime.ExecSpec{Command: config.path}
	execCapturer, supportsCapture := probeScheduler.runtimeAdapter.(runtime.ExecCapturer)
	if !supportsCapture {
		if execErr := probeScheduler.runtimeAdapter.Exec(execCtx, instanceID, execSpec); execErr != nil {
			return false, execErr.Error()
		}
		return true, ""
	}
	probeCapture, execErr := execCapturer.ExecCapture(execCtx, instanceID, execSpec, runtime.KeepTailPolicy(maxProbeOutputLogBytes))
	if execErr != nil {
		if outputTail := probeOutputTail(probeCapture.Output); outputTail != "" {
			logging.Default().Warn("exec probe output", "instance", instanceID, "output", outputTail)
		}
		return false, execErr.Error()
	}
	return true, ""
}

// probeOutputTail returns the last maxProbeOutputLogBytes of trimmed probe
// output, prefixed with "..." when truncated. Empty for empty output.
func probeOutputTail(probeOutput []byte) string {
	trimmedOutput := strings.TrimSpace(string(probeOutput))
	if len(trimmedOutput) > maxProbeOutputLogBytes {
		return "..." + trimmedOutput[len(trimmedOutput)-maxProbeOutputLogBytes:]
	}
	return trimmedOutput
}

// loadProbeConfig reads the probe configuration for a service and probe type
// from the store. Returns nil if no probe is configured.
func (probeScheduler *ProbeScheduler) loadProbeConfig(ctx context.Context, serviceName string, probeType types.ProbeType) *probeConfig {
	methodFact, methodErr := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeMethod(serviceName, probeType))
	if methodErr != nil {
		return nil
	}

	config := &probeConfig{
		method:           string(methodFact.Value),
		interval:         defaultProbeInterval,
		timeout:          defaultProbeTimeout,
		failureThreshold: defaultProbeFailureThreshold,
		successThreshold: defaultProbeSuccessThreshold,
	}

	if pathFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbePath(serviceName, probeType)); err == nil {
		config.path = string(pathFact.Value)
	}
	if portFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbePort(serviceName, probeType)); err == nil {
		if parsedPort, parseErr := strconv.Atoi(string(portFact.Value)); parseErr == nil {
			config.port = parsedPort
		}
	}
	if intervalFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeInterval(serviceName, probeType)); err == nil {
		if parsedInterval, parseErr := time.ParseDuration(string(intervalFact.Value)); parseErr == nil {
			config.interval = parsedInterval
		}
	}
	if timeoutFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeTimeout(serviceName, probeType)); err == nil {
		if parsedTimeout, parseErr := time.ParseDuration(string(timeoutFact.Value)); parseErr == nil {
			config.timeout = parsedTimeout
		}
	}
	if failureFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeFailureThreshold(serviceName, probeType)); err == nil {
		if parsedThreshold, parseErr := strconv.Atoi(string(failureFact.Value)); parseErr == nil {
			config.failureThreshold = parsedThreshold
		}
	}
	if successFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeSuccessThreshold(serviceName, probeType)); err == nil {
		if parsedThreshold, parseErr := strconv.Atoi(string(successFact.Value)); parseErr == nil {
			config.successThreshold = parsedThreshold
		}
	}
	if delayFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeInitialDelay(serviceName, probeType)); err == nil {
		if parsedDelay, parseErr := time.ParseDuration(string(delayFact.Value)); parseErr == nil {
			config.initialDelay = parsedDelay
		}
	}

	if config.port == 0 {
		config.port = probeScheduler.deriveProbePortFromService(ctx, serviceName)
	}

	return config
}

// deriveProbePortFromService reads the first exposed port from the service's
// desired state as a fallback when no explicit probe port is configured.
func (probeScheduler *ProbeScheduler) deriveProbePortFromService(ctx context.Context, serviceName string) int {
	ports := lookupExposedPorts(ctx, probeScheduler.factStore, serviceName)
	if len(ports) > 0 {
		return ports[0]
	}
	return 0
}

// readProbeState reads the current observed probe state for an instance from
// the store. Returns empty string if no state has been recorded yet.
func (probeScheduler *ProbeScheduler) readProbeState(ctx context.Context, instanceID string, probeType types.ProbeType) string {
	stateFact, stateErr := probeScheduler.factStore.Get(ctx, types.KeyObservedInstanceProbeState(instanceID, probeType))
	if stateErr != nil {
		return ""
	}
	return string(stateFact.Value)
}

// getOrCreateProbeState returns the probe tracking state for the given instance,
// creating a new empty state if none exists.
func (probeScheduler *ProbeScheduler) getOrCreateProbeState(instanceID string) *instanceProbeState {
	if probeScheduler.probeStates == nil {
		probeScheduler.probeStates = make(map[string]*instanceProbeState)
	}
	state, exists := probeScheduler.probeStates[instanceID]
	if !exists {
		state = &instanceProbeState{}
		probeScheduler.probeStates[instanceID] = state
	}
	return state
}

// CleanupInstance removes the probe tracking state for an instance that is
// no longer running on this node.
func (probeScheduler *ProbeScheduler) CleanupInstance(instanceID string) {
	delete(probeScheduler.probeStates, instanceID)
}

// HasConfiguredProbes checks whether a service has any probe types configured
// in the store.
func (probeScheduler *ProbeScheduler) HasConfiguredProbes(ctx context.Context, serviceName string) bool {
	for _, probeType := range types.AllProbeTypes {
		if _, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceProbeMethod(serviceName, probeType)); err == nil {
			return true
		}
	}
	return false
}

// performHealthCheckAndReportResult looks up the health probe configuration for
// the service that owns the given instance, executes the probe against the
// instance's IP address, and writes the resulting health status (healthy or
// unhealthy) back to the store. If no health probe is configured for the
// service, this method is a no-op.
func (probeScheduler *ProbeScheduler) performHealthCheckAndReportResult(ctx context.Context, instanceInfo placedInstanceInfo) {
	probe, ok := probeScheduler.buildHealthProbeFromServiceConfig(ctx, instanceInfo.service)
	if !ok {
		return
	}

	healthInterval := probeScheduler.lookupHealthIntervalFromStore(ctx, instanceInfo.service)
	if lastCheck, exists := probeScheduler.lastHealthCheck[instanceInfo.id]; exists {
		if time.Since(lastCheck) < healthInterval {
			return
		}
	}

	ipFact, ipError := probeScheduler.factStore.Get(ctx, types.KeyObservedInstanceIP(instanceInfo.id))
	if ipError != nil || len(ipFact.Value) == 0 {
		return
	}
	instanceIP := string(ipFact.Value)

	healthy := CheckHealth(ctx, probe, instanceIP)
	status := types.HealthUnhealthy
	if healthy {
		status = types.HealthHealthy
	}
	probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceHealth(instanceInfo.id), string(status))
	probeScheduler.lastHealthCheck[instanceInfo.id] = time.Now()
}

// lookupHealthIntervalFromStore reads the configured health check interval
// for the given service from the store. Returns 10s as default if not configured.
func (probeScheduler *ProbeScheduler) lookupHealthIntervalFromStore(ctx context.Context, serviceName string) time.Duration {
	factEntry, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceHealthInterval(serviceName))
	if err != nil {
		return defaultProbeInterval
	}
	parsed, err := time.ParseDuration(string(factEntry.Value))
	if err != nil {
		return defaultProbeInterval
	}
	return parsed
}

// buildHealthProbeFromServiceConfig reads the health check configuration for
// the named service from the store and assembles a HealthProbe. It returns
// false if the service has no health method configured, if the method is
// unrecognized, or if no exposed port can be derived.
func (probeScheduler *ProbeScheduler) buildHealthProbeFromServiceConfig(ctx context.Context, service string) (HealthProbe, bool) {
	methodFact, err := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceHealthMethod(service))
	if err != nil {
		return HealthProbe{}, false
	}
	method := string(methodFact.Value)

	probe := HealthProbe{Timeout: defaultProbeTimeout}
	switch method {
	case "http":
		probe.Type = ProbeHTTP
		if factEntry, pathErr := probeScheduler.factStore.Get(ctx, types.KeyDesiredServiceHealthPath(service)); pathErr == nil {
			probe.Path = string(factEntry.Value)
		} else {
			probe.Path = "/"
		}
	case "tcp":
		probe.Type = ProbeTCP
	default:
		return HealthProbe{}, false
	}

	// Derive port from the first expose port on the service.
	facts, err := probeScheduler.factStore.Scan(ctx, fmt.Sprintf("%s/service/%s/expose/", types.PrefixDesired, service))
	if err == nil && len(facts) > 0 {
		portStr := facts[0].Key[strings.LastIndex(facts[0].Key, "/")+1:]
		if parsedPort, err := strconv.Atoi(portStr); err == nil {
			probe.Port = parsedPort
		}
	}

	if probe.Port == 0 {
		return HealthProbe{}, false
	}

	return probe, true
}

// publishProbeProgress writes a JSON probe progress summary to the store so
// the CLI and API can show probe convergence without parsing agent logs.
func (probeScheduler *ProbeScheduler) publishProbeProgress(ctx context.Context, instanceInfo placedInstanceInfo, startupConfig *probeConfig, livenessConfig *probeConfig, readinessConfig *probeConfig, probeState *instanceProbeState) {
	progress := types.ProbeProgress{}
	hasProgress := false

	if startupConfig != nil && probeState.startup != nil && probeState.startup.consecutiveFailures > 0 {
		progress.StartupFailures = probeState.startup.consecutiveFailures
		progress.StartupThreshold = startupConfig.failureThreshold
		progress.StartupError = probeState.startup.lastError
		hasProgress = true
	}
	if livenessConfig != nil && probeState.liveness != nil && probeState.liveness.consecutiveFailures > 0 {
		progress.LivenessFailures = probeState.liveness.consecutiveFailures
		progress.LivenessThreshold = livenessConfig.failureThreshold
		progress.LivenessError = probeState.liveness.lastError
		hasProgress = true
	}
	if readinessConfig != nil && probeState.readiness != nil && probeState.readiness.consecutiveFailures > 0 {
		progress.ReadinessFailures = probeState.readiness.consecutiveFailures
		progress.ReadinessThreshold = readinessConfig.failureThreshold
		progress.ReadinessError = probeState.readiness.lastError
		hasProgress = true
	}

	if !hasProgress {
		probeScheduler.instanceFacts.writeGuarded(ctx, instanceInfo, store.Op{Type: store.OpDelete, Key: types.KeyObservedInstanceProbeProgress(instanceInfo.id)})
		return
	}

	progressJSON, marshalError := json.Marshal(progress)
	if marshalError != nil {
		return
	}
	probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceProbeProgress(instanceInfo.id), string(progressJSON))
}

// writeProbeState writes observed/instance/{id}/probe/{type} through
// writeInstanceFact: never after the instance moved off this node (R3-S1).
func (probeScheduler *ProbeScheduler) writeProbeState(ctx context.Context, instanceInfo placedInstanceInfo, probeType types.ProbeType, value string) {
	probeScheduler.writeInstanceFact(ctx, instanceInfo, types.KeyObservedInstanceProbeState(instanceInfo.id, probeType), value)
}

// writeInstanceFact writes one probe or health fact of the instance unless it
// is unchanged or the instance moved off this node since the probe pass read
// its placement (instanceFactWriter.writeGuarded, M267 R3-S1).
func (probeScheduler *ProbeScheduler) writeInstanceFact(ctx context.Context, instanceInfo placedInstanceInfo, key string, value string) {
	probeScheduler.instanceFacts.writeGuarded(ctx, instanceInfo, store.Op{Type: store.OpPut, Key: key, Value: []byte(value)})
}

// lookupExposedPorts reads all exposed port declarations for the given service
// from the fact store and returns them as a slice of integers. This is a
// package-level utility used by ProbeScheduler when no explicit probe port
// is configured.
func lookupExposedPorts(ctx context.Context, factStore store.StateStore, serviceName string) []int {
	exposeFacts, err := factStore.Scan(ctx, fmt.Sprintf("%s/service/%s/expose/", types.PrefixDesired, serviceName))
	if err != nil || len(exposeFacts) == 0 {
		return nil
	}

	ports := make([]int, 0, len(exposeFacts))
	for _, fact := range exposeFacts {
		portStr := fact.Key[strings.LastIndex(fact.Key, "/")+1:]
		if parsedPort, err := strconv.Atoi(portStr); err == nil {
			ports = append(ports, parsedPort)
		}
	}
	return ports
}
