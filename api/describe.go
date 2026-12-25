// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ServiceDescribe is the detailed view of a single service, aggregating all
// related facts: instances, endpoints, networking, health, placement,
// autoscaling, config, secrets, init steps, rollout state, and recent events.
type ServiceDescribe struct {
	Name             string                    `json:"name"`
	Image            string                    `json:"image"`
	Command          string                    `json:"command,omitempty"`
	DesiredInstances int                       `json:"desired_instances"`
	RunningInstances int                       `json:"running_instances"`
	ExposedPorts     []int                     `json:"ports,omitempty"`
	Resources        *DescribeResources        `json:"resources,omitempty"`
	Placement        *DescribePlacement        `json:"placement,omitempty"`
	Health           *DescribeHealthConfig     `json:"health,omitempty"`
	Probes           []DescribeProbe           `json:"probes,omitempty"`
	InitSteps        []DescribeInitStep        `json:"init_steps,omitempty"`
	Autoscaling      *DescribeAutoscaling      `json:"autoscaling,omitempty"`
	UpdateStrategy   *DescribeUpdateStrategy   `json:"update_strategy,omitempty"`
	Rollout          *DescribeRollout          `json:"rollout,omitempty"`
	Networking       *DescribeServiceNetwork   `json:"networking,omitempty"`
	Config           []ConfigStatus            `json:"config,omitempty"`
	Secrets          []DescribeSecretGrant     `json:"secrets,omitempty"`
	Instances        []DescribeInstanceSummary `json:"instances"`
	Endpoints        []string                  `json:"endpoints,omitempty"`
	Events           []DescribeEvent           `json:"events,omitempty"`
}

// NodeDescribe is the detailed view of a single node, aggregating all related
// facts: capacity, utilization, labels, restrictions, placed instances, lease
// state, address, and recent events.
type NodeDescribe struct {
	ID                string                    `json:"id"`
	State             string                    `json:"state"`
	Address           string                    `json:"address,omitempty"`
	Architecture      string                    `json:"architecture,omitempty"`
	Zone              string                    `json:"zone,omitempty"`
	CapacityCPU       int64                     `json:"capacity_cpu"`
	CapacityMemory    int64                     `json:"capacity_memory"`
	AvailableCPU      int64                     `json:"available_cpu"`
	AvailableMemory   int64                     `json:"available_memory"`
	UtilizationCPU    string                    `json:"utilization_cpu,omitempty"`
	UtilizationMemory string                    `json:"utilization_memory,omitempty"`
	WorkloadCount     string                    `json:"workload_count,omitempty"`
	Subnet            string                    `json:"subnet,omitempty"`
	Labels            map[string]string         `json:"labels,omitempty"`
	Restrictions      []string                  `json:"restrictions,omitempty"`
	Instances         []DescribeInstanceSummary `json:"instances"`
	Events            []DescribeEvent           `json:"events,omitempty"`
	NetworkLeftovers  *types.NetworkLeftovers   `json:"network_leftovers,omitempty"` // NetworkLeftovers is what the node could not release or keeps (M360).
}

// InstanceDescribe is the detailed view of a single instance, aggregating all
// related facts: service, node, state, health, probes, init phase, resources,
// networking, and recent events.
type InstanceDescribe struct {
	ID             string            `json:"id"`
	ServiceName    string            `json:"service"`
	NodeID         string            `json:"node"`
	State          string            `json:"state"`
	Image          string            `json:"image,omitempty"`
	IPAddress      string            `json:"ip,omitempty"`
	HostPort       string            `json:"host_port,omitempty"`
	HostPorts      map[string]string `json:"host_ports,omitempty"`
	HealthState    string            `json:"health,omitempty"`
	CPUMillis      string            `json:"cpu,omitempty"`
	MemoryBytes    string            `json:"memory,omitempty"`
	InitPhase      string            `json:"init_phase,omitempty"`
	Restarts       string            `json:"restarts,omitempty"`
	StartupProbe   string            `json:"startup,omitempty"`
	LivenessProbe  string            `json:"liveness,omitempty"`
	ReadinessProbe string            `json:"readiness,omitempty"`
	StatusReason   string            `json:"status_reason,omitempty"`
	InitProgress   string            `json:"init_progress,omitempty"`
	ProbeProgress  string            `json:"probe_progress,omitempty"`
	Endpoint       string            `json:"endpoint,omitempty"`
	Events         []DescribeEvent   `json:"events,omitempty"`
}

// DescribeResources shows a service's CPU and memory resource requirements.
type DescribeResources struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

// DescribePlacement shows a service's placement constraints and preferences.
type DescribePlacement struct {
	Architecture string            `json:"architecture,omitempty"`
	ZonePolicy   string            `json:"zone_policy,omitempty"`
	Require      map[string]string `json:"require,omitempty"`
	Prefer       map[string]string `json:"prefer,omitempty"`
	Accept       []string          `json:"accept,omitempty"`
}

// DescribeHealthConfig shows a service's legacy health check configuration.
type DescribeHealthConfig struct {
	Method   string `json:"method"`
	Path     string `json:"path,omitempty"`
	Interval string `json:"interval,omitempty"`
}

// DescribeProbe shows one probe type's configuration for a service.
type DescribeProbe struct {
	Type             string `json:"type"`
	Method           string `json:"method"`
	Path             string `json:"path,omitempty"`
	Port             string `json:"port,omitempty"`
	Interval         string `json:"interval,omitempty"`
	Timeout          string `json:"timeout,omitempty"`
	FailureThreshold string `json:"failure_threshold,omitempty"`
	SuccessThreshold string `json:"success_threshold,omitempty"`
	InitialDelay     string `json:"initial_delay,omitempty"`
}

// DescribeInitStep shows one init step's configuration for a service.
type DescribeInitStep struct {
	Index   int    `json:"index"`
	Exec    string `json:"exec"`
	Timeout string `json:"timeout,omitempty"`
	Retry   string `json:"retry,omitempty"`
}

// DescribeAutoscaling shows a service's autoscaling configuration.
type DescribeAutoscaling struct {
	Min     int                   `json:"min"`
	Max     int                   `json:"max"`
	Targets []DescribeScaleTarget `json:"targets,omitempty"`
}

// DescribeScaleTarget shows one autoscaling metric target.
type DescribeScaleTarget struct {
	Metric string `json:"metric"`
	Value  int    `json:"value"`
}

// DescribeUpdateStrategy shows rolling update parameters.
type DescribeUpdateStrategy struct {
	MaxUnavailable          string `json:"max_unavailable"`                   // MaxUnavailable is the effective max_unavailable.
	MaxExtra                string `json:"max_extra"`                         // MaxExtra is the effective max_extra.
	MaxUnavailableIsDefault bool   `json:"max_unavailable_default,omitempty"` // MaxUnavailableIsDefault is true when update { max_unavailable } is unset (M241 D12).
	MaxExtraIsDefault       bool   `json:"max_extra_default,omitempty"`       // MaxExtraIsDefault is true when update { max_extra } is unset (M241 D12).
	MaxUnavailableForced    bool   `json:"max_unavailable_forced,omitempty"`  // MaxUnavailableForced is true when max_unavailable was raised to 1 so a rollout can move (D14).
	WorkloadKind            string `json:"workload_kind"`                     // WorkloadKind is stateless, stateful or per-node, which decides the defaults (D14).
	MaxExtraIgnored         bool   `json:"max_extra_ignored,omitempty"`       // MaxExtraIgnored is true when an explicit max_extra is ignored: stateful and per-node services never surge (D14).
	ExclusiveVolume         string `json:"exclusive_volume,omitempty"`        // ExclusiveVolume is a mounted volume that is not shared: the rollout replaces in place (M358).
}

// DescribeRollout shows the current rollout state for a service.
type DescribeRollout struct {
	State          string `json:"state"`                     // State is rolling, complete, rollback, rolled-back or stalled.
	PreviousImage  string `json:"previous_image,omitempty"`  // PreviousImage is the image a rollback goes back to.
	Failures       string `json:"failures,omitempty"`        // Failures counts restarts and failed instances of the new image.
	Reason         string `json:"reason,omitempty"`          // Reason says what a rollout in progress waits for (M241).
	RollbackReason string `json:"rollback_reason,omitempty"` // RollbackReason says why the last rollback happened (M241).
}

// DescribeServiceNetwork shows networking info for a service.
type DescribeServiceNetwork struct {
	VIP  string `json:"vip,omitempty"`
	Port int    `json:"port,omitempty"`
	DNS  string `json:"dns,omitempty"`
}

// DescribeSecretGrant shows a secret grant for a service.
type DescribeSecretGrant struct {
	Name      string `json:"name"`
	MountPath string `json:"mount_path"`
}

// DescribeInstanceSummary is a compact instance view used in service and node describe.
type DescribeInstanceSummary struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	NodeID       string `json:"node,omitempty"`
	Service      string `json:"service,omitempty"`
	IPAddress    string `json:"ip,omitempty"`
	Health       string `json:"health,omitempty"`
	Restarts     string `json:"restarts,omitempty"`
	StatusReason string `json:"status_reason,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
}

// DescribeEvent is a compact event representation for describe output.
type DescribeEvent struct {
	Timestamp string `json:"timestamp"`
	Kind      string `json:"kind"`
	Detail    string `json:"detail"`
	Source    string `json:"source,omitempty"`
}

// buildServiceDescribe aggregates all facts related to a single service.
func buildServiceDescribe(ctx context.Context, factStore store.StateStore, eventLog *types.EventLog, serviceName string) (*ServiceDescribe, error) {
	service, err := types.ReadService(ctx, factStore, serviceName)
	if err != nil {
		return nil, fmt.Errorf("service %q not found", serviceName)
	}

	describe := &ServiceDescribe{
		Name:             service.Name,
		Image:            service.Image,
		Command:          service.Command,
		DesiredInstances: readPerNodeAwareDesiredCount(ctx, factStore, serviceName, service.Instances),
		ExposedPorts:     service.Ports,
	}

	if service.CPU != "" || service.Memory != "" {
		describe.Resources = &DescribeResources{CPU: service.CPU, Memory: service.Memory}
	}

	describe.Placement = buildServicePlacement(ctx, factStore, serviceName)
	describe.Health = buildServiceHealth(ctx, factStore, serviceName)
	describe.Probes = buildServiceProbes(ctx, factStore, serviceName)
	describe.InitSteps = buildServiceInitSteps(ctx, factStore, serviceName)
	describe.Autoscaling = buildServiceAutoscaling(ctx, factStore, serviceName)
	describe.UpdateStrategy = buildServiceUpdateStrategy(ctx, factStore, serviceName)
	describe.Rollout = buildServiceRollout(ctx, factStore, serviceName)
	describe.Networking = buildServiceNetworking(ctx, factStore, serviceName)
	describe.Config = buildServiceConfig(ctx, factStore, serviceName)
	describe.Secrets = buildServiceSecrets(ctx, factStore, serviceName)

	describe.Instances, describe.RunningInstances = collectInstanceSummariesForService(ctx, factStore, serviceName)

	endpointFacts, _ := factStore.Scan(ctx, fmt.Sprintf("%s/service/%s/", types.PrefixEndpoint, serviceName))
	for _, endpointFact := range endpointFacts {
		// The scan also returns nested services' endpoints (M230).
		if endpointServiceName, _, _, isEndpointKey := types.SplitServiceEndpointKey(endpointFact.Key); isEndpointKey && endpointServiceName == serviceName {
			describe.Endpoints = append(describe.Endpoints, string(endpointFact.Value))
		}
	}

	describe.Events = collectRecentEventsForDescribe(ctx, eventLog, serviceName, 10)

	return describe, nil
}

// buildNodeDescribe aggregates all facts related to a single node.
func buildNodeDescribe(ctx context.Context, factStore store.StateStore, eventLog *types.EventLog, nodeID string) (*NodeDescribe, error) {
	node, err := types.ReadNode(ctx, factStore, nodeID)
	if err != nil {
		return nil, fmt.Errorf("node %q not found", nodeID)
	}

	describe := &NodeDescribe{
		ID:              node.ID,
		State:           string(node.State),
		Architecture:    node.Architecture,
		Zone:            node.Zone,
		CapacityCPU:     node.CapacityCPU,
		CapacityMemory:  node.CapacityMemory,
		AvailableCPU:    node.AvailableCPU,
		AvailableMemory: node.AvailableMemory,
	}

	populateNodeObservedTelemetry(ctx, factStore, describe)
	describe.Labels = collectNodeLabelsFromStore(ctx, factStore, nodeID)
	describe.Restrictions = collectNodeRestrictionsFromStore(ctx, factStore, nodeID)
	describe.Instances = collectInstancesPlacedOnNode(ctx, factStore, nodeID)
	describe.Events = collectRecentEventsForDescribe(ctx, eventLog, nodeID, 10)
	describe.NetworkLeftovers = readNodeNetworkLeftovers(ctx, factStore, nodeID)

	return describe, nil
}

// readNodeNetworkLeftovers returns the node's network_leftovers fact, nil without one.
func readNodeNetworkLeftovers(ctx context.Context, factStore store.StateStore, nodeID string) *types.NetworkLeftovers {
	fact, readError := factStore.Get(ctx, types.KeyObservedNodeNetworkLeftovers(nodeID))
	if readError != nil {
		return nil
	}
	leftovers, decoded := types.DecodeNetworkLeftovers(fact.Value)
	if !decoded {
		return nil
	}
	return &leftovers
}

// buildInstanceDescribe aggregates all facts related to a single instance.
func buildInstanceDescribe(ctx context.Context, factStore store.StateStore, eventLog *types.EventLog, instanceID string) (*InstanceDescribe, error) {
	instance, err := types.ReadInstance(ctx, factStore, instanceID)
	if err != nil {
		return nil, fmt.Errorf("instance %q not found", instanceID)
	}

	placedNode := ""
	if placementFact, placementErr := factStore.Get(ctx, types.KeyPlacementInstance(instanceID)); placementErr == nil {
		placedNode = string(placementFact.Value)
	}

	describe := &InstanceDescribe{
		ID:          instance.ID,
		ServiceName: instance.Service,
		NodeID:      placedNode,
		State:       string(instance.State),
		Image:       instance.Image,
		IPAddress:   instance.IP,
		HealthState: string(instance.Health),
	}

	perPortHostPorts := collectPerPortHostPorts(ctx, factStore, instanceID)
	if len(perPortHostPorts) > 0 {
		describe.HostPorts = perPortHostPorts
	}
	if hostPortFact, hostPortErr := factStore.Get(ctx, types.KeyObservedInstanceHostPort(instanceID)); hostPortErr == nil {
		describe.HostPort = string(hostPortFact.Value)
	}
	if cpuFact, cpuErr := factStore.Get(ctx, types.KeyObservedInstanceCPU(instanceID)); cpuErr == nil {
		describe.CPUMillis = string(cpuFact.Value)
	}
	if memFact, memErr := factStore.Get(ctx, types.KeyObservedInstanceMemory(instanceID)); memErr == nil {
		describe.MemoryBytes = string(memFact.Value)
	}
	if initFact, initErr := factStore.Get(ctx, types.KeyDerivedInstanceInitPhase(instanceID)); initErr == nil {
		describe.InitPhase = string(initFact.Value)
	}
	if restartFact, restartErr := factStore.Get(ctx, types.KeyObservedInstanceRestarts(instanceID)); restartErr == nil {
		describe.Restarts = string(restartFact.Value)
	}
	if startupFact, startupErr := factStore.Get(ctx, types.KeyObservedInstanceProbeState(instanceID, types.ProbeStartup)); startupErr == nil {
		describe.StartupProbe = string(startupFact.Value)
	}
	if livenessFact, livenessErr := factStore.Get(ctx, types.KeyObservedInstanceProbeState(instanceID, types.ProbeLiveness)); livenessErr == nil {
		describe.LivenessProbe = string(livenessFact.Value)
	}
	if readinessFact, readinessErr := factStore.Get(ctx, types.KeyObservedInstanceProbeState(instanceID, types.ProbeReadiness)); readinessErr == nil {
		describe.ReadinessProbe = string(readinessFact.Value)
	}
	if reasonFact, reasonErr := factStore.Get(ctx, types.KeyObservedInstanceStatusReason(instanceID)); reasonErr == nil {
		describe.StatusReason = string(reasonFact.Value)
	}
	if initProgressFact, initProgressErr := factStore.Get(ctx, types.KeyObservedInstanceInitProgress(instanceID)); initProgressErr == nil {
		describe.InitProgress = string(initProgressFact.Value)
	}
	if probeProgressFact, probeProgressErr := factStore.Get(ctx, types.KeyObservedInstanceProbeProgress(instanceID)); probeProgressErr == nil {
		describe.ProbeProgress = string(probeProgressFact.Value)
	}

	endpointPrefix := fmt.Sprintf("%s/service/%s/%s/", types.PrefixEndpoint, instance.Service, instanceID)
	if endpointFacts, endpointErr := factStore.Scan(ctx, endpointPrefix); endpointErr == nil && len(endpointFacts) > 0 {
		describe.Endpoint = string(endpointFacts[0].Value)
	}

	describe.Events = collectRecentEventsForDescribe(ctx, eventLog, instanceID, 10)

	return describe, nil
}

// buildServicePlacement reads placement constraints for a service.
func buildServicePlacement(ctx context.Context, factStore store.StateStore, serviceName string) *DescribePlacement {
	placement := &DescribePlacement{}
	hasPlacement := false

	if archFact, err := factStore.Get(ctx, types.KeyDesiredServicePlacementArchitecture(serviceName)); err == nil {
		placement.Architecture = string(archFact.Value)
		hasPlacement = true
	}
	if zoneFact, err := factStore.Get(ctx, types.KeyDesiredServicePlacementZonePolicy(serviceName)); err == nil {
		placement.ZonePolicy = string(zoneFact.Value)
		hasPlacement = true
	}

	requirePrefix := fmt.Sprintf("%s/service/%s/placement/require/", types.PrefixDesired, serviceName)
	requireFacts, _ := factStore.Scan(ctx, requirePrefix)
	if len(requireFacts) > 0 {
		placement.Require = make(map[string]string)
		for _, fact := range requireFacts {
			label := strings.TrimPrefix(fact.Key, requirePrefix)
			placement.Require[label] = string(fact.Value)
		}
		hasPlacement = true
	}

	preferPrefix := fmt.Sprintf("%s/service/%s/placement/prefer/", types.PrefixDesired, serviceName)
	preferFacts, _ := factStore.Scan(ctx, preferPrefix)
	if len(preferFacts) > 0 {
		placement.Prefer = make(map[string]string)
		for _, fact := range preferFacts {
			label := strings.TrimPrefix(fact.Key, preferPrefix)
			placement.Prefer[label] = string(fact.Value)
		}
		hasPlacement = true
	}

	acceptPrefix := fmt.Sprintf("%s/service/%s/placement/accept/", types.PrefixDesired, serviceName)
	acceptFacts, _ := factStore.Scan(ctx, acceptPrefix)
	for _, fact := range acceptFacts {
		label := strings.TrimPrefix(fact.Key, acceptPrefix)
		placement.Accept = append(placement.Accept, label)
		hasPlacement = true
	}

	if !hasPlacement {
		return nil
	}
	return placement
}

// buildServiceHealth reads the legacy health check configuration.
func buildServiceHealth(ctx context.Context, factStore store.StateStore, serviceName string) *DescribeHealthConfig {
	methodFact, err := factStore.Get(ctx, types.KeyDesiredServiceHealthMethod(serviceName))
	if err != nil {
		return nil
	}
	health := &DescribeHealthConfig{Method: string(methodFact.Value)}
	if pathFact, pathErr := factStore.Get(ctx, types.KeyDesiredServiceHealthPath(serviceName)); pathErr == nil {
		health.Path = string(pathFact.Value)
	}
	if intervalFact, intervalErr := factStore.Get(ctx, types.KeyDesiredServiceHealthInterval(serviceName)); intervalErr == nil {
		health.Interval = string(intervalFact.Value)
	}
	return health
}

// buildServiceProbes reads startup, liveness, and readiness probe configurations.
func buildServiceProbes(ctx context.Context, factStore store.StateStore, serviceName string) []DescribeProbe {
	var probes []DescribeProbe
	for _, probeType := range types.AllProbeTypes {
		probeFacts, _ := factStore.Scan(ctx, types.ScanDesiredServiceProbe(serviceName, probeType))
		if len(probeFacts) == 0 {
			continue
		}
		probe := DescribeProbe{Type: string(probeType)}
		for _, fact := range probeFacts {
			field := strings.TrimPrefix(fact.Key, types.ScanDesiredServiceProbe(serviceName, probeType))
			value := string(fact.Value)
			switch field {
			case "method":
				probe.Method = value
			case "path":
				probe.Path = value
			case "port":
				probe.Port = value
			case "interval":
				probe.Interval = value
			case "timeout":
				probe.Timeout = value
			case "failure_threshold":
				probe.FailureThreshold = value
			case "success_threshold":
				probe.SuccessThreshold = value
			case "initial_delay":
				probe.InitialDelay = value
			}
		}
		probes = append(probes, probe)
	}
	return probes
}

// buildServiceInitSteps reads init step configurations for a service.
func buildServiceInitSteps(ctx context.Context, factStore store.StateStore, serviceName string) []DescribeInitStep {
	initFacts, _ := factStore.Scan(ctx, types.ScanDesiredServiceInitSteps(serviceName))
	if len(initFacts) == 0 {
		return nil
	}

	stepMap := make(map[int]*DescribeInitStep)
	for _, fact := range initFacts {
		relative := strings.TrimPrefix(fact.Key, types.ScanDesiredServiceInitSteps(serviceName))
		parts := strings.SplitN(relative, "/", 2)
		stepIndex, indexErr := strconv.Atoi(parts[0])
		if indexErr != nil {
			continue
		}
		if _, exists := stepMap[stepIndex]; !exists {
			stepMap[stepIndex] = &DescribeInitStep{Index: stepIndex}
		}
		if len(parts) == 2 {
			value := string(fact.Value)
			switch parts[1] {
			case "exec":
				stepMap[stepIndex].Exec = value
			case "timeout":
				stepMap[stepIndex].Timeout = value
			case "retry":
				stepMap[stepIndex].Retry = value
			}
		}
	}

	steps := make([]DescribeInitStep, 0, len(stepMap))
	for _, step := range stepMap {
		steps = append(steps, *step)
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].Index < steps[j].Index })
	return steps
}

// buildServiceAutoscaling reads horizontal autoscaling configuration.
func buildServiceAutoscaling(ctx context.Context, factStore store.StateStore, serviceName string) *DescribeAutoscaling {
	scalePolicy, err := types.ReadScalePolicy(ctx, factStore, serviceName)
	if err != nil || scalePolicy == nil {
		return nil
	}
	autoscaling := &DescribeAutoscaling{
		Min: scalePolicy.Min,
		Max: scalePolicy.Max,
	}
	for _, target := range scalePolicy.Targets {
		autoscaling.Targets = append(autoscaling.Targets, DescribeScaleTarget{
			Metric: target.Metric,
			Value:  target.Value,
		})
	}
	return autoscaling
}

// buildServiceUpdateStrategy returns the effective rollout pace: the update
// block's max_unavailable and max_extra, or the defaults of the service's kind
// for the expected instance count, capped by the disruption budget (M241 D12,
// D14), with the forced and ignored values marked.
func buildServiceUpdateStrategy(ctx context.Context, factStore store.StateStore, serviceName string) *DescribeUpdateStrategy {
	desiredCount, _ := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, types.KeyDesiredServiceInstances(serviceName)))
	expectedCount := desiredCount
	if effectiveCount, parseError := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, types.KeyEffectiveServiceInstances(serviceName))); parseError == nil {
		expectedCount = effectiveCount
	}
	budgetMinAvailable, _ := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, types.KeyDesiredServiceDisruptionMinAvailable(serviceName)))
	budgetMaxUnavailable, _ := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, types.KeyDesiredServiceDisruptionMaxUnavailable(serviceName)))
	workloadKind := readServiceWorkloadKind(ctx, factStore, serviceName)
	pacing := types.ResolveRolloutPacing(workloadKind, expectedCount,
		readOptionalIntegerFact(ctx, factStore, types.KeyDesiredServiceUpdateMaxUnavailable(serviceName)),
		readOptionalIntegerFact(ctx, factStore, types.KeyDesiredServiceUpdateMaxExtra(serviceName)),
	).CappedByDisruptionBudget(budgetMinAvailable, budgetMaxUnavailable, expectedCount)
	exclusiveVolume := readFirstExclusiveVolume(ctx, factStore, serviceName)
	if exclusiveVolume != "" {
		pacing = pacing.ReplacedInPlace(readOptionalIntegerFact(ctx, factStore, types.KeyDesiredServiceUpdateMaxUnavailable(serviceName)))
	}
	return &DescribeUpdateStrategy{
		ExclusiveVolume:         exclusiveVolume,
		MaxUnavailable:          strconv.Itoa(pacing.MaxUnavailable),
		MaxExtra:                strconv.Itoa(pacing.MaxExtra),
		MaxUnavailableIsDefault: pacing.MaxUnavailableIsDefault,
		MaxExtraIsDefault:       pacing.MaxExtraIsDefault,
		MaxUnavailableForced:    pacing.MaxUnavailableForced,
		WorkloadKind:            string(workloadKind),
		MaxExtraIgnored:         pacing.MaxExtraIgnored,
	}
}

// readFirstExclusiveVolume returns the first volume the service mounts that is not observed as shared, "" for
// none. An unreadable store shows none, like the other describe fields.
func readFirstExclusiveVolume(ctx context.Context, factStore store.StateStore, serviceName string) string {
	declarations, declarationError := factStore.Scan(ctx, types.ScanDesiredServices+serviceName+"/")
	observedVolumes, volumeError := factStore.Scan(ctx, types.ScanObservedVolumes)
	if declarationError != nil || volumeError != nil {
		return ""
	}
	volumeNames := types.ExclusiveVolumesByService(append(declarations, observedVolumes...))[serviceName]
	if len(volumeNames) == 0 {
		return ""
	}
	return volumeNames[0]
}

// readServiceWorkloadKind returns the service's kind from its effective
// stateful flag and placement mode, the facts the rollout and instance
// controllers read, which decides its rollout defaults (M241 D14, 2e.4).
func readServiceWorkloadKind(ctx context.Context, factStore store.StateStore, serviceName string) types.WorkloadKind {
	placementMode := store.ReadValueOrEmpty(ctx, factStore, types.KeyEffectiveServicePlacementMode(serviceName))
	isStateful := store.ReadValueOrEmpty(ctx, factStore, types.KeyEffectiveServiceStateful(serviceName)) == "true"
	return types.WorkloadKindOf(isStateful, types.PlacementMode(placementMode))
}

// readPerNodeAwareDesiredCount returns the desired instance count describe
// shows: for a per-node service, which declares none, the effective count (one
// per alive node, M241 2g.2); otherwise declaredCount.
func readPerNodeAwareDesiredCount(ctx context.Context, factStore store.StateStore, serviceName string, declaredCount int) int {
	if readServiceWorkloadKind(ctx, factStore, serviceName) != types.WorkloadPerNode {
		return declaredCount
	}
	effectiveCount, parseError := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, types.KeyEffectiveServiceInstances(serviceName)))
	if parseError != nil {
		return declaredCount
	}
	return effectiveCount
}

// readOptionalIntegerFact returns the integer stored at factKey, or nil when it
// is missing or not an integer (the default then applies).
func readOptionalIntegerFact(ctx context.Context, factStore store.StateStore, factKey string) *int {
	parsedValue, parseError := strconv.Atoi(store.ReadValueOrEmpty(ctx, factStore, factKey))
	if parseError != nil {
		return nil
	}
	return &parsedValue
}

// buildServiceRollout reads the current rollout state, previous image, failure
// count, the reason it waits and the reason of the last rollback (M241).
func buildServiceRollout(ctx context.Context, factStore store.StateStore, serviceName string) *DescribeRollout {
	stateFact, stateErr := factStore.Get(ctx, types.KeyDerivedServiceRolloutState(serviceName))
	if stateErr != nil {
		return nil
	}
	return &DescribeRollout{
		State:          string(stateFact.Value),
		PreviousImage:  store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutImage(serviceName)),
		Failures:       store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutFailures(serviceName)),
		Reason:         store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutReason(serviceName)),
		RollbackReason: store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutRollbackReason(serviceName)),
	}
}

// buildServiceNetworking reads VIP, port, and DNS for a service.
func buildServiceNetworking(ctx context.Context, factStore store.StateStore, serviceName string) *DescribeServiceNetwork {
	serviceVIP, err := types.ReadServiceVIP(ctx, factStore, serviceName)
	if err != nil {
		return nil
	}
	serviceNetwork := &DescribeServiceNetwork{
		VIP:  serviceVIP.VIP,
		Port: serviceVIP.Port,
		DNS:  serviceName + "." + network.DefaultDNSDomain,
	}
	return serviceNetwork
}

// buildServiceConfig reads config entries (env vars and files) for a service.
func buildServiceConfig(ctx context.Context, factStore store.StateStore, serviceName string) []ConfigStatus {
	configFacts, _ := factStore.Scan(ctx, types.ScanDesiredServiceConfig(serviceName))
	if len(configFacts) == 0 {
		return nil
	}
	var configs []ConfigStatus
	for _, configFact := range configFacts {
		relativePath := strings.TrimPrefix(configFact.Key, types.ScanDesiredServiceConfig(serviceName))
		configType := "env"
		configKey := relativePath
		if strings.HasPrefix(relativePath, "env/") {
			configKey = strings.TrimPrefix(relativePath, "env/")
		} else if strings.HasPrefix(relativePath, "file/") {
			configType = "file"
			configKey = strings.TrimPrefix(relativePath, "file/")
		}
		configs = append(configs, ConfigStatus{
			Service: serviceName,
			Type:    configType,
			Key:     configKey,
			Value:   redactSensitiveConfigValue(configKey, string(configFact.Value)),
		})
	}
	return configs
}

// buildServiceSecrets reads secret grants for a service.
func buildServiceSecrets(ctx context.Context, factStore store.StateStore, serviceName string) []DescribeSecretGrant {
	secretFacts, _ := factStore.Scan(ctx, types.ScanDesiredServiceSecrets(serviceName))
	if len(secretFacts) == 0 {
		return nil
	}
	var grants []DescribeSecretGrant
	for _, secretFact := range secretFacts {
		secretName := strings.TrimPrefix(secretFact.Key, types.ScanDesiredServiceSecrets(serviceName))
		grants = append(grants, DescribeSecretGrant{
			Name:      secretName,
			MountPath: string(secretFact.Value),
		})
	}
	return grants
}

// collectPerPortHostPorts scans per-port hostport facts for the given instance
// and returns a map from container port (as a string) to host port value.
func collectPerPortHostPorts(ctx context.Context, factStore store.StateStore, instanceID string) map[string]string {
	hostPortPrefix := fmt.Sprintf("%s/instance/%s/hostport/", types.PrefixObserved, instanceID)
	hostPortFacts, scanErr := factStore.Scan(ctx, hostPortPrefix)
	if scanErr != nil || len(hostPortFacts) == 0 {
		return nil
	}
	perPortMap := make(map[string]string, len(hostPortFacts))
	for _, factEntry := range hostPortFacts {
		containerPort := strings.TrimPrefix(factEntry.Key, hostPortPrefix)
		perPortMap[containerPort] = string(factEntry.Value)
	}
	return perPortMap
}

// collectInstanceSummariesForService finds all non-stopped instances for the
// given service and returns sorted instance summaries along with a count of
// running instances.
func collectInstanceSummariesForService(ctx context.Context, factStore store.StateStore, serviceName string) ([]DescribeInstanceSummary, int) {
	allInstances, _ := types.ListInstances(ctx, factStore)
	var summaries []DescribeInstanceSummary
	runningCount := 0
	for _, instance := range allInstances {
		if instance.Service != serviceName || instance.State == types.InstanceStopped {
			continue
		}
		if instance.State == types.InstanceRunning {
			runningCount++
		}
		placedNode := ""
		if placementFact, placementErr := factStore.Get(ctx, types.KeyPlacementInstance(instance.ID)); placementErr == nil {
			placedNode = string(placementFact.Value)
		}
		healthDisplay := string(instance.Health)
		if healthDisplay == "" {
			healthDisplay = "-"
		}
		restartCount := ""
		if restartFact, restartErr := factStore.Get(ctx, types.KeyObservedInstanceRestarts(instance.ID)); restartErr == nil {
			restartCount = string(restartFact.Value)
		}
		ipDisplay := instance.IP
		if ipDisplay == "" {
			ipDisplay = "-"
		}
		statusReason := ""
		if reasonFact, reasonErr := factStore.Get(ctx, types.KeyObservedInstanceStatusReason(instance.ID)); reasonErr == nil {
			statusReason = string(reasonFact.Value)
		}
		createdAtTimestamp := ""
		if createdAtFact, createdAtErr := factStore.Get(ctx, types.KeyObservedInstanceCreatedAt(instance.ID)); createdAtErr == nil {
			createdAtTimestamp = string(createdAtFact.Value)
		}
		summaries = append(summaries, DescribeInstanceSummary{
			ID:           instance.ID,
			State:        string(instance.State),
			NodeID:       placedNode,
			IPAddress:    ipDisplay,
			Health:       healthDisplay,
			Restarts:     restartCount,
			StatusReason: statusReason,
			CreatedAt:    createdAtTimestamp,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].ID < summaries[j].ID
	})
	return summaries, runningCount
}

// collectInstancesPlacedOnNode finds all non-stopped instances placed on the
// given node and returns sorted instance summaries including health and
// restart count.
func collectInstancesPlacedOnNode(ctx context.Context, factStore store.StateStore, nodeID string) []DescribeInstanceSummary {
	allInstances, _ := types.ListInstances(ctx, factStore)
	var summaries []DescribeInstanceSummary
	for _, instance := range allInstances {
		if instance.State == types.InstanceStopped {
			continue
		}
		placedNode := ""
		if placementFact, placementErr := factStore.Get(ctx, types.KeyPlacementInstance(instance.ID)); placementErr == nil {
			placedNode = string(placementFact.Value)
		}
		if placedNode != nodeID {
			continue
		}
		healthDisplay := string(instance.Health)
		if healthDisplay == "" {
			healthDisplay = "-"
		}
		restartCount := ""
		if restartFact, restartErr := factStore.Get(ctx, types.KeyObservedInstanceRestarts(instance.ID)); restartErr == nil {
			restartCount = string(restartFact.Value)
		}
		ipDisplay := instance.IP
		if ipDisplay == "" {
			ipDisplay = "-"
		}
		statusReason := ""
		if reasonFact, reasonErr := factStore.Get(ctx, types.KeyObservedInstanceStatusReason(instance.ID)); reasonErr == nil {
			statusReason = string(reasonFact.Value)
		}
		createdAtTimestamp := ""
		if createdAtFact, createdAtErr := factStore.Get(ctx, types.KeyObservedInstanceCreatedAt(instance.ID)); createdAtErr == nil {
			createdAtTimestamp = string(createdAtFact.Value)
		}
		summaries = append(summaries, DescribeInstanceSummary{
			ID:           instance.ID,
			State:        string(instance.State),
			Service:      instance.Service,
			IPAddress:    ipDisplay,
			Health:       healthDisplay,
			Restarts:     restartCount,
			StatusReason: statusReason,
			CreatedAt:    createdAtTimestamp,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].ID < summaries[j].ID
	})
	return summaries
}

// populateNodeObservedTelemetry reads observed utilization, address, and subnet
// facts for a node and populates the corresponding NodeDescribe fields.
func populateNodeObservedTelemetry(ctx context.Context, factStore store.StateStore, nodeDescribe *NodeDescribe) {
	nodeID := nodeDescribe.ID
	if addressFact, addressErr := factStore.Get(ctx, types.KeyObservedNodeAddress(nodeID)); addressErr == nil {
		nodeDescribe.Address = string(addressFact.Value)
	}
	if cpuUtilFact, cpuErr := factStore.Get(ctx, types.KeyObservedNodeUtilizationCPU(nodeID)); cpuErr == nil {
		nodeDescribe.UtilizationCPU = string(cpuUtilFact.Value)
	}
	if memUtilFact, memErr := factStore.Get(ctx, types.KeyObservedNodeUtilizationMemory(nodeID)); memErr == nil {
		nodeDescribe.UtilizationMemory = string(memUtilFact.Value)
	}
	if workloadFact, workloadErr := factStore.Get(ctx, types.KeyObservedNodeWorkloadCount(nodeID)); workloadErr == nil {
		nodeDescribe.WorkloadCount = string(workloadFact.Value)
	}
	if subnetFact, subnetErr := factStore.Get(ctx, types.KeyNetworkNodeSubnet(nodeID)); subnetErr == nil {
		nodeDescribe.Subnet = string(subnetFact.Value)
	}
}

// collectNodeLabelsFromStore reads all label facts for a node and returns them
// as a map. Returns nil if no labels exist.
func collectNodeLabelsFromStore(ctx context.Context, factStore store.StateStore, nodeID string) map[string]string {
	labelPrefix := fmt.Sprintf("%s/node/%s/label/", types.PrefixObserved, nodeID)
	labelFacts, _ := factStore.Scan(ctx, labelPrefix)
	if len(labelFacts) == 0 {
		return nil
	}
	labels := make(map[string]string, len(labelFacts))
	for _, labelFact := range labelFacts {
		labelName := strings.TrimPrefix(labelFact.Key, labelPrefix)
		labels[labelName] = string(labelFact.Value)
	}
	return labels
}

// collectNodeRestrictionsFromStore reads all restriction facts for a node and
// returns them as a string slice. Returns nil if no restrictions exist.
func collectNodeRestrictionsFromStore(ctx context.Context, factStore store.StateStore, nodeID string) []string {
	restrictPrefix := fmt.Sprintf("%s/node/%s/restrict/", types.PrefixObserved, nodeID)
	restrictFacts, _ := factStore.Scan(ctx, restrictPrefix)
	if len(restrictFacts) == 0 {
		return nil
	}
	restrictions := make([]string, 0, len(restrictFacts))
	for _, restrictFact := range restrictFacts {
		restrictLabel := strings.TrimPrefix(restrictFact.Key, restrictPrefix)
		restrictions = append(restrictions, restrictLabel)
	}
	return restrictions
}

// collectRecentEventsForDescribe reads up to maxEvents recent events for the
// given target from the event log and converts them to DescribeEvent format.
// Returns nil if the event log is nil or no events exist.
func collectRecentEventsForDescribe(ctx context.Context, eventLog *types.EventLog, targetID string, maxEvents int) []DescribeEvent {
	if eventLog == nil {
		return nil
	}
	recentEvents, _ := eventLog.ForTarget(ctx, targetID, maxEvents)
	if len(recentEvents) == 0 {
		return nil
	}
	describeEvents := make([]DescribeEvent, 0, len(recentEvents))
	for _, event := range recentEvents {
		describeEvents = append(describeEvents, DescribeEvent{
			Timestamp: event.Timestamp.Format("2006-01-02 15:04:05"),
			Kind:      event.Kind,
			Detail:    event.Detail,
			Source:    event.Source,
		})
	}
	return describeEvents
}
