// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// QuotaAdmission checks whether a resource change would exceed a tenant's quota.
// It implements the arithmetic: usage + request <= quota → ALLOW, else → DENY.
type QuotaAdmission struct {
	factStore store.StateStore
	registry  *TenantRegistry
}

// NewQuotaAdmission creates a quota admission controller backed by the given store.
func NewQuotaAdmission(factStore store.StateStore, registry *TenantRegistry) *QuotaAdmission {
	return &QuotaAdmission{
		factStore: factStore,
		registry:  registry,
	}
}

// AdmissionResult contains the outcome of a quota admission check.
type AdmissionResult struct {
	Allowed    bool   // whether the request is within quota
	Reason     string // human-readable explanation when denied
	TenantName string // resolved tenant name
	Usage      int    // current usage of the checked resource
	Quota      int    // configured quota for the checked resource
}

// CheckInstanceAdmission verifies that creating additionalInstances more
// instances for a service owned by tenantName would not exceed the tenant's
// instance quota. "" is platform scope: no quota (D11). An owner read error
// while counting usage is returned, never taken as within quota.
func (admission *QuotaAdmission) CheckInstanceAdmission(ctx context.Context, tenantName string, additionalInstances int) (*AdmissionResult, error) {
	if tenantName == "" {
		return &AdmissionResult{Allowed: true, Reason: "platform-owned service, no tenant quota"}, nil
	}

	tenant, err := admission.registry.GetTenant(ctx, tenantName)
	if err != nil {
		return &AdmissionResult{Allowed: true, Reason: "tenant not found, quota not enforced"}, nil
	}

	if tenant.Quota.Instances == 0 {
		return &AdmissionResult{Allowed: true, TenantName: tenantName, Reason: "no instance quota set"}, nil
	}

	currentUsage, countError := countActiveTenantInstances(ctx, admission.factStore, admission.registry, tenantName)
	if countError != nil {
		return nil, countError
	}
	newTotal := currentUsage + additionalInstances

	result := &AdmissionResult{
		TenantName: tenantName,
		Usage:      currentUsage,
		Quota:      tenant.Quota.Instances,
	}

	if newTotal > tenant.Quota.Instances {
		result.Allowed = false
		result.Reason = fmt.Sprintf("instance quota exceeded: %d + %d = %d > %d",
			currentUsage, additionalInstances, newTotal, tenant.Quota.Instances)
	} else {
		result.Allowed = true
		result.Reason = fmt.Sprintf("within quota: %d + %d = %d <= %d",
			currentUsage, additionalInstances, newTotal, tenant.Quota.Instances)
	}

	return result, nil
}

// CheckVolumeAdmission verifies that creating one more volume for the given
// tenant would not exceed the tenant's volume quota.
func (admission *QuotaAdmission) CheckVolumeAdmission(ctx context.Context, tenantName string) (*AdmissionResult, error) {
	tenant, err := admission.registry.GetTenant(ctx, tenantName)
	if err != nil {
		return &AdmissionResult{Allowed: true, Reason: "tenant not found, quota not enforced"}, nil
	}

	if tenant.Quota.Volumes == 0 {
		return &AdmissionResult{Allowed: true, TenantName: tenantName, Reason: "no volume quota set"}, nil
	}

	currentUsage := admission.countTenantVolumes(ctx, tenantName)
	newTotal := currentUsage + 1

	result := &AdmissionResult{
		TenantName: tenantName,
		Usage:      currentUsage,
		Quota:      tenant.Quota.Volumes,
	}

	if newTotal > tenant.Quota.Volumes {
		result.Allowed = false
		result.Reason = fmt.Sprintf("volume quota exceeded: %d + 1 = %d > %d",
			currentUsage, newTotal, tenant.Quota.Volumes)
	} else {
		result.Allowed = true
		result.Reason = fmt.Sprintf("within quota: %d + 1 = %d <= %d",
			currentUsage, newTotal, tenant.Quota.Volumes)
	}

	return result, nil
}

// UpdateUsageFacts computes the current resource usage for a tenant and writes
// the observed usage facts to the store.
func (admission *QuotaAdmission) UpdateUsageFacts(ctx context.Context, tenantName string) error {
	instanceCount, countError := countActiveTenantInstances(ctx, admission.factStore, admission.registry, tenantName)
	if countError != nil {
		return countError
	}
	volumeCount := admission.countTenantVolumes(ctx, tenantName)
	cpuUsage, cpuError := admission.computeTenantCPUUsage(ctx, tenantName)
	if cpuError != nil {
		return cpuError
	}

	if _, putError := admission.factStore.Put(ctx, types.KeyObservedTenantUsageInstances(tenantName),
		[]byte(strconv.Itoa(instanceCount))); putError != nil {
		return fmt.Errorf("updating instance usage for tenant %s: %w", tenantName, putError)
	}
	if _, putError := admission.factStore.Put(ctx, types.KeyObservedTenantUsageVolumes(tenantName),
		[]byte(strconv.Itoa(volumeCount))); putError != nil {
		return fmt.Errorf("updating volume usage for tenant %s: %w", tenantName, putError)
	}
	if _, putError := admission.factStore.Put(ctx, types.KeyObservedTenantUsageCPU(tenantName),
		[]byte(strconv.Itoa(cpuUsage))); putError != nil {
		return fmt.Errorf("updating CPU usage for tenant %s: %w", tenantName, putError)
	}

	return nil
}

// countActiveTenantInstances counts active (non-stopped) instances of services
// owned by the tenant (owners read once, scanServiceOwners), for quota and
// fair share. A scan or owner read error is
// returned: a usage that cannot be read is never counted as zero (D11).
func countActiveTenantInstances(ctx context.Context, factStore store.StateStore, registry *TenantRegistry, tenantName string) (int, error) {
	instanceFacts, err := factStore.Scan(ctx, types.ScanObservedInstances)
	if err != nil {
		return 0, fmt.Errorf("counting instances of tenant %s: %w", tenantName, err)
	}

	instanceServices := make(map[string]string)
	instanceStates := make(map[string]string)
	for _, fact := range instanceFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanObservedInstances)
		parts := strings.SplitN(relativePath, "/", 2)
		if len(parts) != 2 {
			continue
		}
		instanceID := parts[0]
		fieldName := parts[1]
		switch fieldName {
		case "service":
			instanceServices[instanceID] = string(fact.Value)
		case "state":
			instanceStates[instanceID] = string(fact.Value)
		}
	}

	owners, ownerReadError := registry.scanServiceOwners(ctx)
	if ownerReadError != nil {
		return 0, ownerReadError
	}
	count := 0
	for instanceID, serviceName := range instanceServices {
		if instanceStates[instanceID] != string(types.InstanceStopped) && owners.isOwnedBy(serviceName, tenantName) {
			count++
		}
	}
	return count, nil
}

// countTenantVolumes counts volumes owned by the given tenant. Volumes use
// hierarchical naming just like services: "payments/db" belongs to "payments".
func (admission *QuotaAdmission) countTenantVolumes(ctx context.Context, tenantName string) int {
	volumeFacts, err := admission.factStore.Scan(ctx, types.ScanDesiredVolumes)
	if err != nil {
		return 0
	}

	// Collect volume root keys (those whose relative path after the volume
	// prefix has no further sub-fields beyond the name segments).
	volumeNames := make(map[string]bool)
	for _, fact := range volumeFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDesiredVolumes)
		// Volume keys: {name}, {name}/size, {name}/persistent, or
		// {tenant}/{name}, {tenant}/{name}/size, etc.
		// A root key stores "" as value and has no field suffix.
		if string(fact.Value) == "" && !strings.HasSuffix(relativePath, "/size") &&
			!strings.HasSuffix(relativePath, "/persistent") {
			volumeNames[relativePath] = true
		}
	}

	count := 0
	for volumeName := range volumeNames {
		volumeTenant := ExtractTenantFromScopedName(volumeName)
		if volumeTenant == tenantName {
			count++
		}
	}
	return count
}

// tenantUnreadableCPUConsequence is logged with a CPU request the tenant code
// cannot parse: it is left out of usage sums, so it never blocks admission.
const tenantUnreadableCPUConsequence = "left out of the tenant's CPU usage and fair share"

// parseServiceCPUMillicores reads a desired/service/{name}/resources/cpu fact
// in millicores with the shared parser (M243 D6). An unreadable value returns
// false and is logged once; it cannot be refused at this point.
func parseServiceCPUMillicores(fact store.Fact) (int, bool) {
	cpuMillicores, parseError := types.ParseCPUMillicores(string(fact.Value))
	if parseError != nil {
		types.WarnUnreadableResourceOnce("tenant", fact.Key, string(fact.Value), parseError, tenantUnreadableCPUConsequence)
		return 0, false
	}
	return int(cpuMillicores), true
}

// computeTenantCPUUsage sums the CPU requirements of all services owned by
// the given tenant, multiplied by their effective instance counts. A scan or
// owner read error is returned, never summed as zero.
func (admission *QuotaAdmission) computeTenantCPUUsage(ctx context.Context, tenantName string) (int, error) {
	serviceFacts, err := admission.factStore.Scan(ctx, types.ScanDesiredServices)
	if err != nil {
		return 0, fmt.Errorf("summing CPU of tenant %s: %w", tenantName, err)
	}

	serviceImages := make(map[string]bool)
	serviceCPU := make(map[string]int)
	serviceInstances := make(map[string]int)

	for _, fact := range serviceFacts {
		serviceName, fieldName, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices)
		if !isServiceKey || fieldName == "" {
			continue
		}

		switch fieldName {
		case "image":
			serviceImages[serviceName] = true
		case "resources/cpu":
			if cpuMillicores, readable := parseServiceCPUMillicores(fact); readable {
				serviceCPU[serviceName] = cpuMillicores
			}
		case "instances":
			parsed, _ := strconv.Atoi(string(fact.Value))
			serviceInstances[serviceName] = parsed
		}
	}

	totalCPU := 0
	for serviceName := range serviceImages {
		owner, resolveError := admission.registry.ResolveTenantForService(ctx, serviceName)
		if resolveError != nil {
			return 0, resolveError
		}
		if owner == "" || owner != tenantName {
			continue
		}
		cpuPerInstance := serviceCPU[serviceName]
		instanceCount := serviceInstances[serviceName]
		totalCPU += cpuPerInstance * instanceCount
	}
	return totalCPU, nil
}
