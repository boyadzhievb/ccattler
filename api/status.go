// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// ClusterStatus is the structured representation of the full cluster state.
type ClusterStatus struct {
	Services        []ServiceStatus       `json:"services"`
	Instances       []InstanceStatus      `json:"instances"`
	Nodes           []NodeStatus          `json:"nodes"`
	Networking      []NetworkStatus       `json:"networking,omitempty"`
	Volumes         []VolumeStatus        `json:"volumes,omitempty"`
	Secrets         []SecretStatus        `json:"secrets,omitempty"`
	Config          []ConfigStatus        `json:"config,omitempty"`
	CloudIdentities []CloudIdentityStatus `json:"cloud_identities,omitempty"`
	Endpoints       []EndpointStatus      `json:"endpoints,omitempty"`
	Gates           []GateStatus          `json:"gates,omitempty"`
}

// ServiceStatus represents one service in the cluster status.
type ServiceStatus struct {
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	DesiredCount   int               `json:"desired"`
	RunningCount   int               `json:"running"`
	ExposedPorts   []int             `json:"ports,omitempty"`
	Tags           map[string]string `json:"tags,omitempty"`
	CrashLoopCount int               `json:"crash_loop_count,omitempty"`
	CircuitBroken  bool              `json:"circuit_broken,omitempty"`

	RolloutState          string `json:"rollout_state,omitempty"`           // RolloutState is derived/service/{svc}/rollout/state (M241 D8).
	RolloutReason         string `json:"rollout_reason,omitempty"`          // RolloutReason says what a rollout in progress waits for.
	RolloutRollbackReason string `json:"rollout_rollback_reason,omitempty"` // RolloutRollbackReason says why the last rollback happened.

	InvalidResourceRequest string `json:"invalid_resource_request,omitempty"` // InvalidResourceRequest is the "{key}={value}" of a stored request the scheduler cannot read (M243 D5).
}

// InstanceStatus represents one instance in the cluster status.
type InstanceStatus struct {
	ID            string `json:"id"`
	ServiceName   string `json:"service"`
	State         string `json:"state"`
	NodeID        string `json:"node"`
	IPAddress     string `json:"ip"`
	HealthState   string `json:"health"`
	CPUMillis     string `json:"cpu,omitempty"`
	MemoryBytes   string `json:"memory,omitempty"`
	InitPhase     string `json:"init_phase,omitempty"`
	Restarts      string `json:"restarts,omitempty"`
	Startup       string `json:"startup,omitempty"`
	Liveness      string `json:"liveness,omitempty"`
	Readiness     string `json:"readiness,omitempty"`
	StatusReason  string `json:"status_reason,omitempty"`
	ExitReason    string `json:"exit_reason,omitempty"`
	InitProgress  string `json:"init_progress,omitempty"`
	ProbeProgress string `json:"probe_progress,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`

	// WaitingForNode is the unreachable node a stateful instance waits for (M356).
	WaitingForNode string `json:"waiting_for_node,omitempty"`
}

// NodeStatus represents one node in the cluster status.
type NodeStatus struct {
	ID    string `json:"id"`
	State string `json:"state"` // State is what the node reports: alive or unreachable.
	// AdministrativeState is disabled or draining, empty for an available node (M370).
	AdministrativeState string `json:"administrative_state,omitempty"`
	PlacedInstances     int    `json:"instances"`
	AvailableCPU        int64  `json:"available_cpu"`
	CapacityCPU         int64  `json:"capacity_cpu"`
	AvailableMemory     int64  `json:"available_memory"`
	CapacityMemory      int64  `json:"capacity_memory"`
	UtilizationCPU      string `json:"utilization_cpu,omitempty"`
	UtilizationMemory   string `json:"utilization_memory,omitempty"`
}

// NetworkStatus represents a service's networking configuration.
type NetworkStatus struct {
	ServiceName string `json:"service"`
	VIP         string `json:"vip"`
	Port        int    `json:"port"`
	DNS         string `json:"dns"`
	Reason      string `json:"reason,omitempty"` // Reason says why the service has no address (M213).
}

// VolumeStatus represents one persistent volume in the cluster status.
type VolumeStatus struct {
	Name          string                   `json:"name"`
	Size          string                   `json:"size"`
	State         string                   `json:"state"`
	Node          string                   `json:"node,omitempty"`
	Instance      string                   `json:"instance,omitempty"`
	MountPath     string                   `json:"mount_path,omitempty"`
	UsedBytes     int64                    `json:"used_bytes,omitempty"`
	CapacityBytes int64                    `json:"capacity_bytes,omitempty"`
	Access        string                   `json:"access"`                // Access is "shared" (many nodes) or "exclusive" (one node).
	Nodes         []string                 `json:"nodes,omitempty"`       // Nodes lists every node the volume is attached on, sorted.
	Instances     []string                 `json:"instances,omitempty"`   // Instances lists every instance the volume is mounted into, sorted.
	Attachments   []types.VolumeAttachment `json:"attachments,omitempty"` // Attachments lists each shared attachment with its node, instance and mount path.
	Conflict      []string                 `json:"conflict,omitempty"`    // Conflict names the containers of a recorded conflict; nobody owns the volume then (M358).
	Contenders    []string                 `json:"contenders,omitempty"`  // Contenders names the instances that want one exclusive volume, when several do.
}

// SecretStatus represents one secret in the cluster status. Only the name and
// list of services with grants are exposed — never the secret value.
type SecretStatus struct {
	Name      string   `json:"name"`       // secret name
	GrantedTo []string `json:"granted_to"` // services authorized to access this secret
}

// ConfigStatus represents one config entry (env var or file) for a service.
type ConfigStatus struct {
	Service string `json:"service"` // owning service name
	Type    string `json:"type"`    // "env" or "file"
	Key     string `json:"key"`     // env var name or file path
	Value   string `json:"value"`   // config value (redacted for sensitive keys)
}

// sensitiveConfigKeyPatterns lists substrings that indicate a config key holds
// a credential or secret. Matching is case-insensitive.
var sensitiveConfigKeyPatterns = []string{
	"PASSWORD",
	"PASSWD",
	"SECRET",
	"TOKEN",
	"API_KEY",
	"APIKEY",
	"PRIVATE_KEY",
	"ACCESS_KEY",
	"CREDENTIAL",
	"AUTH",
	"CONN_CMD",
}

// redactedConfigValuePlaceholder is the replacement shown for sensitive values.
const redactedConfigValuePlaceholder = "[REDACTED]"

// redactSensitiveConfigValue returns "[REDACTED]" if the config key name
// matches any known sensitive pattern, otherwise returns the original value.
func redactSensitiveConfigValue(configKey string, configValue string) string {
	upperKey := strings.ToUpper(configKey)
	for _, pattern := range sensitiveConfigKeyPatterns {
		if strings.Contains(upperKey, pattern) {
			return redactedConfigValuePlaceholder
		}
	}
	return configValue
}

// CloudIdentityStatus represents a cloud identity declaration with its
// provider, bound services, and per-instance credential state.
type CloudIdentityStatus struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Services []string `json:"services,omitempty"`
}

// EndpointStatus represents one service endpoint mapping an instance port to
// network addresses. Endpoints are derived facts produced by the endpoint
// controller and consumed by the data plane for VIP DNAT programming.
type EndpointStatus struct {
	Service         string `json:"service"`
	InstanceID      string `json:"instance_id"`
	Port            int    `json:"port"`
	Address         string `json:"address"`
	Hostname        string `json:"hostname,omitempty"`
	InternalAddress string `json:"internal_address,omitempty"`
	ExternalAddress string `json:"external_address,omitempty"`
}

// buildStatusFromStore assembles the ClusterStatus from a fixed set of store
// scans (loadStatusFactSnapshot). Team visibility keeps only those teams'
// services, their service instances and gates (instances attributed through
// the snapshot, M296 D6, single checks on attributionStore); nil or cluster
// scope sees all (Flow 25). A failed scan or lookup is an error.
func buildStatusFromStore(ctx context.Context, factStore store.StateStore, attributionStore store.StateStore, visibility *workloadVisibility,
	includeAllInstances bool) (ClusterStatus, error) {
	snapshot, loadError := loadStatusFactSnapshot(ctx, factStore)
	if loadError != nil {
		return ClusterStatus{}, fmt.Errorf("load status facts: %w", loadError)
	}
	allInstances := listSortedInstancesFromSnapshot(snapshot)
	sortedServiceNames := discoverSortedServiceNames(snapshot.factsUnder(types.ScanDesiredServices))
	gateStatusList := buildGateStatusList(
		groupGateFactAttributes(types.ScanDesiredRoutes, snapshot.factsUnder(types.ScanDesiredRoutes)),
		groupGateFactAttributes(types.ScanDerivedRoutes, snapshot.factsUnder(types.ScanDerivedRoutes)))

	isTeamView := visibility != nil && !visibility.allTeams
	if isTeamView {
		sortedServiceNames = tenant.FilterServiceNamesByTeams(sortedServiceNames, visibility.teams, collectServiceOwners(snapshot, sortedServiceNames))
		var attributionError error
		if allInstances, attributionError = filterOwnedServiceInstances(ctx, snapshot, attributionStore, allInstances, sortedServiceNames); attributionError != nil {
			return ClusterStatus{}, fmt.Errorf("attribute instances: %w", attributionError)
		}
		gateStatusList = filterGatesByServiceNames(gateStatusList, sortedServiceNames)
	}

	clusterStatus := ClusterStatus{
		Services:        collectServiceStatus(snapshot, sortedServiceNames, allInstances),
		Instances:       collectInstanceStatus(snapshot, allInstances, includeAllInstances),
		Nodes:           collectNodeStatus(snapshot, allInstances),
		Networking:      collectNetworkingStatus(snapshot),
		Volumes:         collectVolumeStatus(snapshot, allInstances),
		Secrets:         collectSecretStatus(snapshot, sortedServiceNames),
		Config:          collectConfigStatus(snapshot, sortedServiceNames),
		CloudIdentities: collectCloudIdentityStatus(snapshot),
		Endpoints:       collectEndpointStatus(snapshot),
		Gates:           gateStatusList,
	}
	if isTeamView {
		restrictStatusToTeamServices(&clusterStatus, sortedServiceNames)
	}
	return clusterStatus, nil
}

// listSortedInstancesFromSnapshot builds every instance from its observed and
// derived facts (derived markers such as controller_stopped override the
// observed state, as in types.ListInstances), sorted by ID.
func listSortedInstancesFromSnapshot(snapshot *statusFactSnapshot) []types.Instance {
	groupedFields := types.GroupFactFieldsByID(types.ScanObservedInstances, snapshot.factsUnder(types.ScanObservedInstances), nil)
	groupedFields = types.GroupFactFieldsByID(types.ScanDerivedInstances, snapshot.factsUnder(types.ScanDerivedInstances), groupedFields)
	allInstances := types.InstancesFromFields(groupedFields)
	sort.Slice(allInstances, func(i, j int) bool { return allInstances[i].ID < allInstances[j].ID })
	return allInstances
}

// collectServiceOwners returns service name → explicit owner for services
// that have a non-empty owner fact, for team visibility filtering.
func collectServiceOwners(snapshot *statusFactSnapshot, serviceNames []string) map[string]string {
	ownerByService := make(map[string]string)
	for _, serviceName := range serviceNames {
		if owner, exists := snapshot.value(types.KeyDesiredServiceOwner(serviceName)); exists && owner != "" {
			ownerByService[serviceName] = owner
		}
	}
	return ownerByService
}

// filterOwnedServiceInstances keeps the service instances of the visible
// services: each instance is attributed from the snapshot's D3 table (markers
// read first, at markerScanRevision) or by the D2 check on attributionStore,
// so a job instance named like a service is dropped (M296 D6).
func filterOwnedServiceInstances(ctx context.Context, snapshot *statusFactSnapshot, attributionStore store.StateStore,
	allInstances []types.Instance, visibleServiceNames []string) ([]types.Instance, error) {
	instanceMemo := tenant.NewInstanceAttributionMemoFromSnapshot(attributionStore, snapshot.markerScanRevision,
		snapshot.factsUnder(types.ScanDerivedInstances), snapshot.factsUnder(types.ScanObservedInstances))
	visibleServiceSet := stringSet(visibleServiceNames)
	var visibleInstances []types.Instance
	for _, instance := range allInstances {
		serviceName, isServiceInstance, lookupError := instanceMemo.ServiceOf(ctx, instance.ID)
		if lookupError != nil {
			return nil, lookupError
		}
		if isServiceInstance && visibleServiceSet[serviceName] {
			visibleInstances = append(visibleInstances, instance)
		}
	}
	return visibleInstances, nil
}

// restrictStatusToTeamServices keeps a team reader's networking, endpoint and
// secret entries for its visible services and drops volumes and cloud
// identities (M296 D6). Node entries hold aggregate health only, counted
// from the already filtered instances.
func restrictStatusToTeamServices(clusterStatus *ClusterStatus, visibleServiceNames []string) {
	visibleServiceSet := stringSet(visibleServiceNames)
	clusterStatus.Networking = slices.DeleteFunc(clusterStatus.Networking, func(networkEntry NetworkStatus) bool {
		return !visibleServiceSet[networkEntry.ServiceName]
	})
	clusterStatus.Endpoints = slices.DeleteFunc(clusterStatus.Endpoints, func(endpointEntry EndpointStatus) bool {
		return !visibleServiceSet[endpointEntry.Service]
	})
	// Grantees are already only visible services: a secret granted to none is
	// another team's or the platform's and is dropped (M296 D6).
	clusterStatus.Secrets = slices.DeleteFunc(clusterStatus.Secrets, func(secretEntry SecretStatus) bool {
		return len(secretEntry.GrantedTo) == 0
	})
	clusterStatus.Volumes = nil
	clusterStatus.CloudIdentities = nil
}

// stringSet returns the values as a set for O(1) membership checks.
func stringSet(values []string) map[string]bool {
	valueSet := make(map[string]bool, len(values))
	for _, value := range values {
		valueSet[value] = true
	}
	return valueSet
}

// discoverSortedServiceNames returns the deduplicated, alphabetically sorted
// service names among desired-service facts. Only declaration markers
// (types.SplitServiceFactKey finds no field, empty value) are collected, so
// hierarchical names like "payments/checkout" work (M230 D4).
func discoverSortedServiceNames(desiredServiceFacts []store.Fact) []string {
	var serviceNames []string
	for _, fact := range desiredServiceFacts {
		serviceName, fieldPath, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices)
		if isServiceKey && fieldPath == "" && len(fact.Value) == 0 {
			serviceNames = append(serviceNames, serviceName)
		}
	}
	sort.Strings(serviceNames)
	return serviceNames
}

// collectServiceStatus builds each service definition from its desired facts
// and counts running instances to produce the service status list. A
// service with a corrupt definition is skipped, as before.
func collectServiceStatus(snapshot *statusFactSnapshot, sortedServiceNames []string, allInstances []types.Instance) []ServiceStatus {
	crashLoopCounters := readCrashLoopCounters(snapshot)
	runningCountByService := make(map[string]int)
	for _, instance := range allInstances {
		if instance.State == types.InstanceRunning {
			runningCountByService[instance.Service]++
		}
	}
	var serviceStatusList []ServiceStatus
	for _, serviceName := range sortedServiceNames {
		service, buildError := types.ServiceFromFacts(serviceName, snapshot.factsUnder(types.KeyDesiredService(serviceName)+"/"))
		if buildError != nil {
			continue
		}
		serviceStatus := ServiceStatus{
			Name: service.Name, Image: service.Image, DesiredCount: service.Instances,
			RunningCount: runningCountByService[serviceName], ExposedPorts: service.Ports,
			Tags:                  collectServiceTags(snapshot, serviceName),
			RolloutState:          snapshot.valueOrEmpty(types.KeyDerivedServiceRolloutState(serviceName)),
			RolloutReason:         snapshot.valueOrEmpty(types.KeyDerivedServiceRolloutReason(serviceName)),
			RolloutRollbackReason: snapshot.valueOrEmpty(types.KeyDerivedServiceRolloutRollbackReason(serviceName)),

			InvalidResourceRequest: snapshot.valueOrEmpty(types.KeyDerivedSchedulerInvalidResourceRequest(serviceName)),
		}
		if counter, hasCounter := crashLoopCounters[serviceName]; hasCounter {
			serviceStatus.CrashLoopCount = counter.count
			serviceStatus.CircuitBroken = counter.count >= defaultCircuitBreakerDisplayThreshold
		}
		serviceStatusList = append(serviceStatusList, serviceStatus)
	}
	return serviceStatusList
}

// defaultCircuitBreakerDisplayThreshold matches the controller's default
// CircuitBreakerThreshold for display purposes.
const defaultCircuitBreakerDisplayThreshold = 10

// crashLoopInfo is the parsed crash-loop counter of one service.
type crashLoopInfo struct {
	count int // count is the number of consecutive crash-loop restarts
}

// readCrashLoopCounters parses all crash-loop counter facts by service name.
func readCrashLoopCounters(snapshot *statusFactSnapshot) map[string]*crashLoopInfo {
	counters := make(map[string]*crashLoopInfo)
	for _, fact := range snapshot.factsUnder(types.ScanDerivedCrashLoops) {
		serviceName := strings.TrimPrefix(fact.Key, types.ScanDerivedCrashLoops)
		var parsed struct {
			Count int `json:"count"`
		}
		if json.Unmarshal(fact.Value, &parsed) == nil {
			counters[serviceName] = &crashLoopInfo{count: parsed.Count}
		}
	}
	return counters
}

// collectServiceTags returns a service's tag facts as a key-value map, or
// nil if the service has no tags.
func collectServiceTags(snapshot *statusFactSnapshot, serviceName string) map[string]string {
	tagPrefix := types.KeyDesiredServiceTagPrefix(serviceName)
	tagFacts := snapshot.factsUnder(tagPrefix)
	if len(tagFacts) == 0 {
		return nil
	}
	tags := make(map[string]string, len(tagFacts))
	for _, tagFact := range tagFacts {
		tagKey := strings.TrimPrefix(tagFact.Key, tagPrefix)
		if tagKey != "" {
			tags[tagKey] = string(tagFact.Value)
		}
	}
	return tags
}

// collectInstanceStatus builds an InstanceStatus for every instance,
// enriching it with placement, health, resource usage, init phase, restart
// count, and probe states. When includeAll is false, stopped instances are
// excluded from the result.
func collectInstanceStatus(snapshot *statusFactSnapshot, allInstances []types.Instance, includeAll bool) []InstanceStatus {
	var instanceStatusList []InstanceStatus
	for _, instance := range allInstances {
		if !includeAll && instance.State == types.InstanceStopped {
			continue
		}
		instanceStatusList = append(instanceStatusList, buildInstanceStatus(snapshot, instance))
	}
	return instanceStatusList
}

// buildInstanceStatus assembles one InstanceStatus from the instance and its
// placement, telemetry, probe and progress facts. Missing facts stay blank.
func buildInstanceStatus(snapshot *statusFactSnapshot, instance types.Instance) InstanceStatus {
	statusReason, waitingForNode := instanceStatusReason(snapshot.value, instance)
	healthDisplay := string(instance.Health)
	if healthDisplay == "" {
		healthDisplay = "-"
	}
	instanceIPAddress := instance.IP
	if instanceIPAddress == "" {
		instanceIPAddress = "-"
	}
	instanceID := instance.ID
	return InstanceStatus{
		ID: instanceID, ServiceName: instance.Service, State: string(instance.State),
		NodeID:        snapshot.valueOrEmpty(types.KeyPlacementInstance(instanceID)),
		IPAddress:     instanceIPAddress,
		HealthState:   healthDisplay,
		CPUMillis:     snapshot.valueOrEmpty(types.KeyObservedInstanceCPU(instanceID)),
		MemoryBytes:   snapshot.valueOrEmpty(types.KeyObservedInstanceMemory(instanceID)),
		InitPhase:     snapshot.valueOrEmpty(types.KeyDerivedInstanceInitPhase(instanceID)),
		Restarts:      snapshot.valueOrEmpty(types.KeyObservedInstanceRestarts(instanceID)),
		Startup:       snapshot.valueOrEmpty(types.KeyObservedInstanceProbeState(instanceID, types.ProbeStartup)),
		Liveness:      snapshot.valueOrEmpty(types.KeyObservedInstanceProbeState(instanceID, types.ProbeLiveness)),
		Readiness:     snapshot.valueOrEmpty(types.KeyObservedInstanceProbeState(instanceID, types.ProbeReadiness)),
		StatusReason:  statusReason,
		ExitReason:    snapshot.valueOrEmpty(types.KeyObservedInstanceExitReason(instanceID)),
		InitProgress:  snapshot.valueOrEmpty(types.KeyObservedInstanceInitProgress(instanceID)),
		ProbeProgress: snapshot.valueOrEmpty(types.KeyObservedInstanceProbeProgress(instanceID)),
		CreatedAt:     snapshot.valueOrEmpty(types.KeyObservedInstanceCreatedAt(instanceID)),

		WaitingForNode: waitingForNode,
	}
}

// collectNetworkingStatus reads VIP assignments and the reasons of services
// without one, and assembles a sorted list of per-service entries.
func collectNetworkingStatus(snapshot *statusFactSnapshot) []NetworkStatus {
	vipByService := make(map[string]string)
	vipPortByService := make(map[string]int)
	for _, vipFact := range snapshot.factsUnder(types.ScanNetworkVIPs) {
		serviceName, isPortKey, isVIPKey := types.SplitServiceVIPKey(vipFact.Key)
		switch {
		case !isVIPKey:
		case isPortKey:
			portValue := 0
			if _, scanErr := fmt.Sscanf(string(vipFact.Value), "%d", &portValue); scanErr != nil {
				logging.Default().Warn("corrupt VIP port fact", "service", serviceName, "value", string(vipFact.Value))
			}
			vipPortByService[serviceName] = portValue
		default:
			vipByService[serviceName] = string(vipFact.Value)
		}
	}
	var networkingStatusList []NetworkStatus
	for serviceName, vipAddress := range vipByService {
		networkingStatusList = append(networkingStatusList, NetworkStatus{
			ServiceName: serviceName,
			VIP:         vipAddress,
			Port:        vipPortByService[serviceName],
			DNS:         serviceName + "." + network.DefaultDNSDomain,
		})
	}
	for _, reasonFact := range snapshot.factsUnder(types.ScanNetworkVIPUnassigned) {
		serviceName, isReasonKey := types.SplitServiceVIPUnassignedKey(reasonFact.Key)
		if _, hasAddress := vipByService[serviceName]; isReasonKey && !hasAddress {
			networkingStatusList = append(networkingStatusList, NetworkStatus{ServiceName: serviceName, Reason: string(reasonFact.Value)})
		}
	}
	sort.Slice(networkingStatusList, func(i, j int) bool {
		return networkingStatusList[i].ServiceName < networkingStatusList[j].ServiceName
	})
	return networkingStatusList
}

// collectVolumeStatus builds observed volumes and returns a sorted list of
// volume status entries.
func collectVolumeStatus(snapshot *statusFactSnapshot, allInstances []types.Instance) []VolumeStatus {
	allVolumes := types.VolumesFromFields(types.GroupFactFieldsByID(types.ScanObservedVolumes, snapshot.factsUnder(types.ScanObservedVolumes), nil))
	sort.Slice(allVolumes, func(i, j int) bool { return allVolumes[i].Name < allVolumes[j].Name })
	var volumeStatusList []VolumeStatus
	conflictsByVolume := collectVolumeConflicts(snapshot)
	for _, volume := range allVolumes {
		attachedNodeIDs, attachedInstanceIDs, attachedMountPaths := volume.AttachmentSummary()
		volumeStatusList = append(volumeStatusList, VolumeStatus{
			Name:          volume.Name,
			Size:          volume.Size,
			State:         string(volume.State),
			Node:          volume.Node,
			Instance:      volume.Instance,
			MountPath:     strings.Join(attachedMountPaths, ","),
			UsedBytes:     volume.UsedBytes,
			CapacityBytes: volume.CapacityBytes,
			Access:        string(volume.Access),
			Nodes:         attachedNodeIDs,
			Instances:     attachedInstanceIDs,
			Attachments:   volume.Attachments,
		})
		describeVolumeContention(snapshot, &volumeStatusList[len(volumeStatusList)-1], allInstances, conflictsByVolume[volume.Name])
	}
	return volumeStatusList
}

// collectSecretStatus lists user secret names (never values) with the services
// granted each one, sorted by name. System-owned route/ keys are left out.
// Empty when secrets/ was not readable.
func collectSecretStatus(snapshot *statusFactSnapshot, sortedServiceNames []string) []SecretStatus {
	secretFacts := snapshot.factsUnder(security.SecretStorePrefix)
	if len(secretFacts) == 0 {
		return nil
	}
	var secretStatusList []SecretStatus
	for _, secretFact := range secretFacts {
		secretName := strings.TrimPrefix(secretFact.Key, security.SecretStorePrefix)
		if types.IsSystemOwnedSecretName(secretName) {
			continue // gate TLS keys are system-owned, hidden like in GET /api/secret
		}
		var grantedServiceNames []string
		for _, serviceName := range sortedServiceNames {
			if _, granted := snapshot.value(types.KeyDesiredServiceSecret(serviceName, secretName)); granted {
				grantedServiceNames = append(grantedServiceNames, serviceName)
			}
		}
		secretStatusList = append(secretStatusList, SecretStatus{
			Name:      secretName,
			GrantedTo: grantedServiceNames,
		})
	}
	sort.Slice(secretStatusList, func(i, j int) bool {
		return secretStatusList[i].Name < secretStatusList[j].Name
	})
	return secretStatusList
}

// collectConfigStatus collects every service's environment variable and file
// config entries, with sensitive values redacted.
func collectConfigStatus(snapshot *statusFactSnapshot, sortedServiceNames []string) []ConfigStatus {
	var configStatusList []ConfigStatus
	for _, serviceName := range sortedServiceNames {
		configPrefix := types.ScanDesiredServiceConfig(serviceName)
		for _, configFact := range snapshot.factsUnder(configPrefix) {
			relativePath := strings.TrimPrefix(configFact.Key, configPrefix)
			configType := "env"
			configKey := relativePath
			if strings.HasPrefix(relativePath, "env/") {
				configKey = strings.TrimPrefix(relativePath, "env/")
			} else if strings.HasPrefix(relativePath, "file/") {
				configType = "file"
				configKey = strings.TrimPrefix(relativePath, "file/")
			}
			configStatusList = append(configStatusList, ConfigStatus{
				Service: serviceName,
				Type:    configType,
				Key:     configKey,
				Value:   redactSensitiveConfigValue(configKey, string(configFact.Value)),
			})
		}
	}
	return configStatusList
}

// collectNodeStatus builds every registered node, counts the non-stopped
// instances placed on it, and adds CPU and memory utilization.
func collectNodeStatus(snapshot *statusFactSnapshot, allInstances []types.Instance) []NodeStatus {
	allNodes := types.NodesFromFields(types.GroupFactFieldsByID(types.ScanObservedNodes, snapshot.factsUnder(types.ScanObservedNodes), nil))
	sort.Slice(allNodes, func(i, j int) bool { return allNodes[i].ID < allNodes[j].ID })
	placedCountByNode := make(map[string]int)
	for _, instance := range allInstances {
		if instance.State == types.InstanceStopped {
			continue
		}
		if placedNodeID, placed := snapshot.value(types.KeyPlacementInstance(instance.ID)); placed {
			placedCountByNode[placedNodeID]++
		}
	}
	var nodeStatusList []NodeStatus
	for _, node := range allNodes {
		nodeStatusList = append(nodeStatusList, NodeStatus{
			ID: node.ID, State: string(node.State), PlacedInstances: placedCountByNode[node.ID],
			AdministrativeState: snapshot.valueOrEmpty(types.KeyDesiredNodeAdministrativeState(node.ID)),
			AvailableCPU:        node.AvailableCPU, CapacityCPU: node.CapacityCPU,
			AvailableMemory: node.AvailableMemory, CapacityMemory: node.CapacityMemory,
			UtilizationCPU:    snapshot.valueOrEmpty(types.KeyObservedNodeUtilizationCPU(node.ID)),
			UtilizationMemory: snapshot.valueOrEmpty(types.KeyObservedNodeUtilizationMemory(node.ID)),
		})
	}
	return nodeStatusList
}

// collectCloudIdentityStatus lists cloud identity declarations with the
// services bound to each identity, sorted by name.
func collectCloudIdentityStatus(snapshot *statusFactSnapshot) []CloudIdentityStatus {
	identityMap := make(map[string]*CloudIdentityStatus)
	for _, fact := range snapshot.factsUnder(types.ScanDesiredCloudIdentities) {
		remainder := strings.TrimPrefix(fact.Key, types.ScanDesiredCloudIdentities)
		parts := strings.SplitN(remainder, "/", 2)
		identityName := parts[0]
		if _, exists := identityMap[identityName]; !exists {
			identityMap[identityName] = &CloudIdentityStatus{Name: identityName}
		}
		if len(parts) == 2 && parts[1] == "provider" {
			identityMap[identityName].Provider = string(fact.Value)
		}
	}
	for _, fact := range snapshot.factsUnder(types.ScanDesiredServices) {
		serviceName, fieldPath, _ := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices)
		identityPart, isCloudIdentity := strings.CutPrefix(fieldPath, "cloud_identity/")
		if !isCloudIdentity || strings.Contains(identityPart, "/") {
			continue
		}
		if identityStatus, exists := identityMap[identityPart]; exists {
			identityStatus.Services = appendUniqueString(identityStatus.Services, serviceName)
		}
	}
	var cloudIdentityStatusList []CloudIdentityStatus
	for _, identityStatus := range identityMap {
		cloudIdentityStatusList = append(cloudIdentityStatusList, *identityStatus)
	}
	sort.Slice(cloudIdentityStatusList, func(i, j int) bool {
		return cloudIdentityStatusList[i].Name < cloudIdentityStatusList[j].Name
	})
	return cloudIdentityStatusList
}

// collectEndpointStatus assembles a sorted list of endpoint status entries
// for display via `cca get endpoints`.
func collectEndpointStatus(snapshot *statusFactSnapshot) []EndpointStatus {
	var endpointStatusList []EndpointStatus
	for _, endpointFact := range snapshot.factsUnder(types.ScanEndpoints) {
		serviceName, instanceID, portText, isEndpointKey := types.SplitServiceEndpointKey(endpointFact.Key)
		if !isEndpointKey {
			continue
		}
		portNumber := 0
		if _, parseError := fmt.Sscanf(portText, "%d", &portNumber); parseError != nil {
			continue
		}
		endpointAddress := string(endpointFact.Value)
		overlayIP := snapshot.valueOrEmpty(types.KeyObservedInstanceIP(instanceID))
		placedNodeID := snapshot.valueOrEmpty(types.KeyPlacementInstance(instanceID))
		nodeAddress := ""
		if placedNodeID != "" {
			nodeAddress = snapshot.valueOrEmpty(types.KeyObservedNodeAddress(placedNodeID))
		}
		endpointStatusList = append(endpointStatusList, EndpointStatus{
			Service:         serviceName,
			InstanceID:      instanceID,
			Port:            portNumber,
			Address:         endpointAddress,
			Hostname:        serviceName + "." + network.DefaultDNSDomain,
			InternalAddress: buildInternalAddress(overlayIP, portNumber),
			ExternalAddress: buildExternalAddress(overlayIP, nodeAddress, endpointAddress),
		})
	}
	sort.Slice(endpointStatusList, func(i, j int) bool {
		if endpointStatusList[i].Service != endpointStatusList[j].Service {
			return endpointStatusList[i].Service < endpointStatusList[j].Service
		}
		if endpointStatusList[i].InstanceID != endpointStatusList[j].InstanceID {
			return endpointStatusList[i].InstanceID < endpointStatusList[j].InstanceID
		}
		return endpointStatusList[i].Port < endpointStatusList[j].Port
	})
	return endpointStatusList
}

// buildInternalAddress formats the overlay IP:port string for an instance.
func buildInternalAddress(overlayIP string, port int) string {
	if overlayIP == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", overlayIP, port)
}

// buildExternalAddress determines the external (node IP:host-port) address for
// an endpoint. Returns empty when the endpoint already uses the overlay IP
// (no host port mapping) or when the node address is unknown.
func buildExternalAddress(overlayIP string, nodeAddress string, endpointAddress string) string {
	if overlayIP != "" && strings.HasPrefix(endpointAddress, overlayIP+":") {
		return ""
	}
	if nodeAddress != "" && strings.HasPrefix(endpointAddress, nodeAddress+":") {
		return endpointAddress
	}
	return ""
}

// appendUniqueString appends value to slice unless it is already present.
func appendUniqueString(slice []string, value string) []string {
	for _, existing := range slice {
		if existing == value {
			return slice
		}
	}
	return append(slice, value)
}
