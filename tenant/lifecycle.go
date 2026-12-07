// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"fmt"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TenantState represents the lifecycle state of a tenant.
type TenantState string

const (
	// TenantActive indicates the tenant is operational.
	TenantActive TenantState = "active"

	// TenantDeleting indicates the tenant is being garbage collected.
	TenantDeleting TenantState = "deleting"
)

// TenantLifecycle manages tenant creation and deletion, including provisioning
// boundaries on create and ownership-driven garbage collection on delete.
type TenantLifecycle struct {
	factStore store.StateStore
	registry  *TenantRegistry
}

// NewTenantLifecycle creates a lifecycle manager backed by the given store.
func NewTenantLifecycle(factStore store.StateStore, registry *TenantRegistry) *TenantLifecycle {
	return &TenantLifecycle{
		factStore: factStore,
		registry:  registry,
	}
}

// ProvisionedTenant describes what was created when a tenant was provisioned.
type ProvisionedTenant struct {
	Name             string // tenant identifier
	State            TenantState
	QuotaProvisioned bool // whether quota facts were written
	NetworkBoundary  bool // whether network isolation boundary was created
	SecretSpace      bool // whether secret namespace was reserved
	AuditStream      bool // whether audit stream marker was created
}

// CreateTenant provisions a new tenant with all required boundaries:
// identity scope, quota, network boundary, secret space, audit stream.
func (lifecycle *TenantLifecycle) CreateTenant(ctx context.Context, tenantName string, quota *Quota, weight int) (*ProvisionedTenant, error) {
	existing, _ := lifecycle.factStore.Get(ctx, types.KeyDesiredTenant(tenantName))
	if existing != nil {
		return nil, fmt.Errorf("tenant %q already exists", tenantName)
	}

	result := &ProvisionedTenant{Name: tenantName, State: TenantActive}

	if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenant(tenantName), []byte("")); putError != nil {
		return nil, fmt.Errorf("creating tenant marker: %w", putError)
	}
	if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantState(tenantName), []byte(string(TenantActive))); putError != nil {
		return nil, fmt.Errorf("setting tenant state: %w", putError)
	}

	if quota != nil {
		if quota.CPU > 0 {
			if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantQuotaCPU(tenantName), fmt.Appendf(nil, "%d", quota.CPU)); putError != nil {
				return nil, fmt.Errorf("setting tenant CPU quota: %w", putError)
			}
		}
		if quota.Memory != "" {
			if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantQuotaMemory(tenantName), []byte(quota.Memory)); putError != nil {
				return nil, fmt.Errorf("setting tenant memory quota: %w", putError)
			}
		}
		if quota.Instances > 0 {
			if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantQuotaInstances(tenantName), fmt.Appendf(nil, "%d", quota.Instances)); putError != nil {
				return nil, fmt.Errorf("setting tenant instances quota: %w", putError)
			}
		}
		if quota.Volumes > 0 {
			if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantQuotaVolumes(tenantName), fmt.Appendf(nil, "%d", quota.Volumes)); putError != nil {
				return nil, fmt.Errorf("setting tenant volumes quota: %w", putError)
			}
		}
		if quota.Storage != "" {
			if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantQuotaStorage(tenantName), []byte(quota.Storage)); putError != nil {
				return nil, fmt.Errorf("setting tenant storage quota: %w", putError)
			}
		}
		result.QuotaProvisioned = true
	}

	if weight > 0 {
		if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantWeight(tenantName), fmt.Appendf(nil, "%d", weight)); putError != nil {
			return nil, fmt.Errorf("setting tenant weight: %w", putError)
		}
	}

	networkBoundaryKey := fmt.Sprintf("tenant/%s/network/boundary", tenantName)
	if _, putError := lifecycle.factStore.Put(ctx, networkBoundaryKey, []byte("isolated")); putError != nil {
		return nil, fmt.Errorf("setting network boundary: %w", putError)
	}
	result.NetworkBoundary = true

	secretSpaceKey := fmt.Sprintf("tenant/%s/secrets/namespace", tenantName)
	if _, putError := lifecycle.factStore.Put(ctx, secretSpaceKey, []byte("reserved")); putError != nil {
		return nil, fmt.Errorf("reserving secret space: %w", putError)
	}
	result.SecretSpace = true

	auditStreamKey := fmt.Sprintf("tenant/%s/audit/stream", tenantName)
	if _, putError := lifecycle.factStore.Put(ctx, auditStreamKey, []byte("active")); putError != nil {
		return nil, fmt.Errorf("creating audit stream: %w", putError)
	}
	result.AuditStream = true

	return result, nil
}

// DeleteTenant marks a tenant for deletion and garbage collects all owned
// resources: services, volumes, secrets, network policies, exports, imports,
// and usage facts.
func (lifecycle *TenantLifecycle) DeleteTenant(ctx context.Context, tenantName string) (*DeletionResult, error) {
	_, err := lifecycle.factStore.Get(ctx, types.KeyDesiredTenant(tenantName))
	if err != nil {
		return nil, fmt.Errorf("tenant %q not found", tenantName)
	}

	// Mark as deleting.
	if _, putError := lifecycle.factStore.Put(ctx, types.KeyDesiredTenantState(tenantName), []byte(string(TenantDeleting))); putError != nil {
		logging.Default().Error("failed to mark tenant as deleting", "tenant", tenantName, "error", putError.Error())
	}

	result := &DeletionResult{TenantName: tenantName}

	// Delete exports first: they are found by the exported service's owner
	// fact, which deleting the services removes.
	result.ExportsDeleted = lifecycle.deleteExports(ctx, tenantName)

	// Delete owned services (services whose owner fact names the tenant, D11).
	result.ServicesDeleted = lifecycle.deleteOwnedServices(ctx, tenantName)

	// Delete owned volumes.
	result.VolumesDeleted = lifecycle.deleteOwnedVolumes(ctx, tenantName)

	// Delete tenant infrastructure facts.
	lifecycle.deleteTenantInfraFacts(ctx, tenantName)

	// Delete tenant desired facts (quota, weight, state, marker).
	lifecycle.deleteTenantDesiredFacts(ctx, tenantName)

	// Delete observed usage facts.
	lifecycle.deleteObservedUsageFacts(ctx, tenantName)

	return result, nil
}

// DeletionResult describes what was removed when a tenant was deleted.
type DeletionResult struct {
	TenantName      string
	ServicesDeleted int
	VolumesDeleted  int
	ExportsDeleted  int
}

// GetTenantState returns the lifecycle state of a tenant.
func (lifecycle *TenantLifecycle) GetTenantState(ctx context.Context, tenantName string) (TenantState, error) {
	stateFact, err := lifecycle.factStore.Get(ctx, types.KeyDesiredTenantState(tenantName))
	if err != nil {
		return "", fmt.Errorf("tenant %q not found", tenantName)
	}
	return TenantState(stateFact.Value), nil
}

// deleteOwnedServices removes all service facts for services owned by the tenant.
func (lifecycle *TenantLifecycle) deleteOwnedServices(ctx context.Context, tenantName string) int {
	serviceFacts, err := lifecycle.factStore.Scan(ctx, types.ScanDesiredServices)
	if err != nil {
		return 0
	}

	// Find all keys belonging to services owned by this tenant.
	keysToDelete := make([]string, 0)
	serviceNames := make(map[string]bool)
	for _, fact := range serviceFacts {
		serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices)
		if !isServiceKey {
			continue
		}
		owner, err := lifecycle.registry.ResolveTenantForService(ctx, serviceName)
		if err != nil || owner == "" || owner != tenantName {
			continue // unreadable owner: kept; platform-owned: never the tenant's (D11)
		}
		keysToDelete = append(keysToDelete, fact.Key)
		serviceNames[serviceName] = true // its effective and intent facts go too
	}

	count := len(serviceNames)
	for _, key := range keysToDelete {
		if deleteError := lifecycle.factStore.Delete(ctx, key); deleteError != nil {
			logging.Default().Error("failed to delete service fact", "key", key, "error", deleteError.Error())
		}
	}

	// Clean up effective and intent facts.
	for serviceName := range serviceNames {
		if deleteError := lifecycle.factStore.Delete(ctx, types.KeyEffectiveServiceInstances(serviceName)); deleteError != nil {
			logging.Default().Error("failed to delete effective service instances", "service", serviceName, "error", deleteError.Error())
		}
		if deleteError := lifecycle.factStore.Delete(ctx, types.KeyIntentUserServiceInstances(serviceName)); deleteError != nil {
			logging.Default().Error("failed to delete user intent service instances", "service", serviceName, "error", deleteError.Error())
		}
		if deleteError := lifecycle.factStore.Delete(ctx, types.KeyIntentAutoscalerServiceInstances(serviceName)); deleteError != nil {
			logging.Default().Error("failed to delete autoscaler intent service instances", "service", serviceName, "error", deleteError.Error())
		}
	}

	return count
}

// deleteOwnedVolumes removes volume facts for volumes with hierarchical names
// under this tenant.
func (lifecycle *TenantLifecycle) deleteOwnedVolumes(ctx context.Context, tenantName string) int {
	volumeFacts, err := lifecycle.factStore.Scan(ctx, types.ScanDesiredVolumes)
	if err != nil {
		return 0
	}

	keysToDelete := make([]string, 0)
	volumeNames := make(map[string]bool)
	for _, fact := range volumeFacts {
		relativePath := strings.TrimPrefix(fact.Key, types.ScanDesiredVolumes)
		// For hierarchical volume names, check if the first segment is the tenant.
		if idx := strings.Index(relativePath, "/"); idx > 0 {
			possibleTenant := relativePath[:idx]
			if possibleTenant == tenantName {
				keysToDelete = append(keysToDelete, fact.Key)
				volumeName := relativePath
				if fieldIdx := strings.Index(relativePath[idx+1:], "/"); fieldIdx >= 0 {
					volumeName = relativePath[:idx+1+fieldIdx]
				}
				volumeNames[volumeName] = true
			}
		}
	}

	for _, key := range keysToDelete {
		if deleteError := lifecycle.factStore.Delete(ctx, key); deleteError != nil {
			logging.Default().Error("failed to delete volume fact", "key", key, "error", deleteError.Error())
		}
	}

	return len(volumeNames)
}

// deleteExports removes all export facts where the exported service's owner
// fact names this tenant. A platform-owned service's exports are never
// removed; an owner that cannot be read keeps the export (D11).
func (lifecycle *TenantLifecycle) deleteExports(ctx context.Context, tenantName string) int {
	exportFacts, err := lifecycle.factStore.Scan(ctx, types.PrefixExport)
	if err != nil {
		return 0
	}

	count := 0
	for _, fact := range exportFacts {
		if string(fact.Value) == tenantName {
			count++
		}
		serviceName, _, _ := types.SplitServiceKeyAtSubKey(fact.Key, types.PrefixExport)
		owner, resolveError := lifecycle.registry.ResolveTenantForService(ctx, serviceName)
		if resolveError != nil {
			logging.Default().Error("export kept: owner of exported service not read", "key", fact.Key, "error", resolveError.Error())
			continue
		}
		if owner != "" && owner == tenantName {
			if deleteError := lifecycle.factStore.Delete(ctx, fact.Key); deleteError != nil {
				logging.Default().Error("failed to delete export fact", "key", fact.Key, "error", deleteError.Error())
			}
		}
	}

	return count
}

// deleteTenantInfraFacts removes tenant infrastructure facts (network boundary,
// secret namespace, audit stream).
func (lifecycle *TenantLifecycle) deleteTenantInfraFacts(ctx context.Context, tenantName string) {
	infraPrefix := fmt.Sprintf("tenant/%s/", tenantName)
	infraFacts, err := lifecycle.factStore.Scan(ctx, infraPrefix)
	if err != nil {
		logging.Default().Error("failed to scan tenant infra facts for cleanup", "tenant", tenantName, "error", err.Error())
		return
	}
	for _, fact := range infraFacts {
		if deleteError := lifecycle.factStore.Delete(ctx, fact.Key); deleteError != nil {
			logging.Default().Error("failed to delete tenant infrastructure fact", "key", fact.Key, "error", deleteError.Error())
		}
	}
}

// deleteTenantDesiredFacts removes all desired tenant facts.
func (lifecycle *TenantLifecycle) deleteTenantDesiredFacts(ctx context.Context, tenantName string) {
	tenantPrefix := types.PrefixDesiredTenant + tenantName
	tenantFacts, err := lifecycle.factStore.Scan(ctx, tenantPrefix)
	if err != nil {
		logging.Default().Error("failed to scan tenant desired facts for cleanup", "tenant", tenantName, "error", err.Error())
		return
	}
	for _, fact := range tenantFacts {
		if deleteError := lifecycle.factStore.Delete(ctx, fact.Key); deleteError != nil {
			logging.Default().Error("failed to delete tenant desired fact", "key", fact.Key, "error", deleteError.Error())
		}
	}
	if deleteError := lifecycle.factStore.Delete(ctx, types.KeyDesiredTenant(tenantName)); deleteError != nil {
		logging.Default().Error("failed to delete tenant marker", "tenant", tenantName, "error", deleteError.Error())
	}
}

// deleteObservedUsageFacts removes observed tenant usage metrics.
func (lifecycle *TenantLifecycle) deleteObservedUsageFacts(ctx context.Context, tenantName string) {
	if deleteError := lifecycle.factStore.Delete(ctx, types.KeyObservedTenantUsageCPU(tenantName)); deleteError != nil {
		logging.Default().Error("failed to delete observed CPU usage", "tenant", tenantName, "error", deleteError.Error())
	}
	if deleteError := lifecycle.factStore.Delete(ctx, types.KeyObservedTenantUsageMemory(tenantName)); deleteError != nil {
		logging.Default().Error("failed to delete observed memory usage", "tenant", tenantName, "error", deleteError.Error())
	}
	if deleteError := lifecycle.factStore.Delete(ctx, types.KeyObservedTenantUsageInstances(tenantName)); deleteError != nil {
		logging.Default().Error("failed to delete observed instances usage", "tenant", tenantName, "error", deleteError.Error())
	}
	if deleteError := lifecycle.factStore.Delete(ctx, types.KeyObservedTenantUsageVolumes(tenantName)); deleteError != nil {
		logging.Default().Error("failed to delete observed volumes usage", "tenant", tenantName, "error", deleteError.Error())
	}
}
