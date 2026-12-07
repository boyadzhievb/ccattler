// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// Tenant represents a tenant with its quotas and scheduling weight.
type Tenant struct {
	Name   string // unique tenant identifier
	Quota  Quota  // resource limits for this tenant
	Weight int    // scheduling weight for fair scheduling (higher = more resources)
}

// Quota defines resource limits for a tenant. Zero values mean unlimited.
type Quota struct {
	CPU       int    // maximum CPU in millicores
	Memory    string // maximum memory (e.g. "256Gi")
	Instances int    // maximum instance count
	Volumes   int    // maximum volume count
	Storage   string // maximum storage (e.g. "10Ti")
}

// Usage tracks current resource consumption for a tenant.
type Usage struct {
	CPU       int // current CPU usage in millicores
	Memory    int // current memory usage in bytes
	Instances int // current instance count
	Volumes   int // current volume count
}

// TenantRegistry manages tenants and resolves a service's tenant from its
// owner fact, the only source of service ownership (M230 D11).
type TenantRegistry struct {
	factStore store.StateStore // factStore holds the tenant and owner facts
}

// NewTenantRegistry creates a registry backed by the given store.
func NewTenantRegistry(factStore store.StateStore) *TenantRegistry {
	return &TenantRegistry{factStore: factStore}
}

// ResolveTenantForService returns the tenant named by the service's owner
// fact, desired/service/{name}/owner. A missing or empty fact means the
// service is platform-owned: "" and no error. Any other read error is returned
// and must never be taken as platform-owned (spec service-ownership, D11).
func (registry *TenantRegistry) ResolveTenantForService(ctx context.Context, serviceName string) (string, error) {
	ownerFact, getError := registry.factStore.Get(ctx, types.KeyDesiredServiceOwner(serviceName))
	if errors.Is(getError, store.ErrKeyNotFound) {
		return "", nil
	}
	if getError != nil {
		return "", fmt.Errorf("reading the owner of service %q: %w", serviceName, getError)
	}
	return string(ownerFact.Value), nil
}

// ExtractTenantFromScopedName returns the tenant prefix of a secret or volume
// name ("payments/db-password" → "payments"; "" for a flat name). Never for
// services: a service's tenant comes only from its owner fact (D11).
func ExtractTenantFromScopedName(secretOrVolumeName string) string {
	if slashIndex := strings.IndexByte(secretOrVolumeName, '/'); slashIndex > 0 {
		return secretOrVolumeName[:slashIndex]
	}
	return ""
}

// ListTenants returns all registered tenants by scanning the fact store.
func (registry *TenantRegistry) ListTenants(ctx context.Context) ([]Tenant, error) {
	facts, err := registry.factStore.Scan(ctx, types.ScanDesiredTenants)
	if err != nil {
		return nil, err
	}

	tenantNames := make(map[string]bool)
	for _, fact := range facts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDesiredTenants)
		tenantName := strings.SplitN(relativePath, "/", 2)[0]
		tenantNames[tenantName] = true
	}

	tenants := make([]Tenant, 0, len(tenantNames))
	for tenantName := range tenantNames {
		tenant, loadErr := registry.GetTenant(ctx, tenantName)
		if loadErr != nil {
			continue
		}
		tenants = append(tenants, *tenant)
	}
	return tenants, nil
}

// GetTenant loads a single tenant's configuration from the fact store.
func (registry *TenantRegistry) GetTenant(ctx context.Context, tenantName string) (*Tenant, error) {
	_, err := registry.factStore.Get(ctx, types.KeyDesiredTenant(tenantName))
	if err != nil {
		return nil, fmt.Errorf("tenant %q not found", tenantName)
	}

	tenant := &Tenant{Name: tenantName}

	if cpuFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantQuotaCPU(tenantName)); getErr == nil {
		parsedCPU, parseError := parseQuotaInt(string(cpuFact.Value))
		if parseError != nil {
			return nil, fmt.Errorf("tenant %s: corrupt quota CPU value %q: %w", tenantName, string(cpuFact.Value), parseError)
		}
		tenant.Quota.CPU = parsedCPU
	}
	if memFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantQuotaMemory(tenantName)); getErr == nil {
		tenant.Quota.Memory = string(memFact.Value)
	}
	if instFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantQuotaInstances(tenantName)); getErr == nil {
		parsedInstances, parseError := parseQuotaInt(string(instFact.Value))
		if parseError != nil {
			return nil, fmt.Errorf("tenant %s: corrupt quota instances value %q: %w", tenantName, string(instFact.Value), parseError)
		}
		tenant.Quota.Instances = parsedInstances
	}
	if volFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantQuotaVolumes(tenantName)); getErr == nil {
		parsedVolumes, parseError := parseQuotaInt(string(volFact.Value))
		if parseError != nil {
			return nil, fmt.Errorf("tenant %s: corrupt quota volumes value %q: %w", tenantName, string(volFact.Value), parseError)
		}
		tenant.Quota.Volumes = parsedVolumes
	}
	if storageFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantQuotaStorage(tenantName)); getErr == nil {
		tenant.Quota.Storage = string(storageFact.Value)
	}
	if weightFact, getErr := registry.factStore.Get(ctx, types.KeyDesiredTenantWeight(tenantName)); getErr == nil {
		parsedWeight, parseError := parseQuotaInt(string(weightFact.Value))
		if parseError != nil {
			return nil, fmt.Errorf("tenant %s: corrupt weight value %q: %w", tenantName, string(weightFact.Value), parseError)
		}
		tenant.Weight = parsedWeight
	}

	return tenant, nil
}

// maxQuotaValue is the upper bound for tenant quota integers (10 million).
const maxQuotaValue = 10_000_000

// parseQuotaInt parses a quota string as an integer with range validation.
func parseQuotaInt(rawValue string) (int, error) {
	parsedValue, parseError := strconv.ParseInt(rawValue, 10, 32)
	if parseError != nil {
		return 0, parseError
	}
	if parsedValue < 0 || parsedValue > maxQuotaValue {
		return 0, fmt.Errorf("value %d out of range [0, %d]", parsedValue, maxQuotaValue)
	}
	return int(parsedValue), nil
}

// ListServicesForTenant returns, sorted, the services whose owner fact names
// the tenant. A failed owner read returns the error, so a caller never acts
// on a partial list (network isolation denies, D11).
func (registry *TenantRegistry) ListServicesForTenant(ctx context.Context, tenantName string) ([]string, error) {
	allServiceFacts, err := registry.factStore.Scan(ctx, types.ScanDesiredServices)
	if err != nil {
		return nil, err
	}

	serviceNames := make(map[string]bool)
	for _, fact := range allServiceFacts {
		if serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey {
			serviceNames[serviceName] = true
		}
	}

	var ownedServices []string
	for _, serviceName := range slices.Sorted(maps.Keys(serviceNames)) {
		owner, resolveError := registry.ResolveTenantForService(ctx, serviceName)
		if resolveError != nil {
			return nil, resolveError
		}
		if owner != "" && owner == tenantName {
			ownedServices = append(ownedServices, serviceName)
		}
	}
	return ownedServices, nil
}
