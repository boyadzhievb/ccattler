// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// scannedServiceOwners holds the owner and the desired fact keys of every
// declared service, read with one scan of desired/service/, so deletion and
// accounting need no owner read per fact or instance (M230 task 11.5).
type scannedServiceOwners struct {
	ownerByService           map[string]string   // ownerByService maps each declared service to its owner ("" = platform-owned)
	desiredFactKeysByService map[string][]string // desiredFactKeysByService maps each declared service to its desired/service/ keys
	desiredServiceFacts      []store.Fact        // desiredServiceFacts is the scan result, for sums over other fields
}

// scanServiceOwners reads every service's owner with one scan. A read error
// is returned: callers must then delete or count nothing, since an unreadable
// owner is never platform-owned (D11).
func (registry *TenantRegistry) scanServiceOwners(ctx context.Context) (*scannedServiceOwners, error) {
	serviceFacts, scanError := registry.factStore.Scan(ctx, types.ScanDesiredServices)
	if scanError != nil {
		return nil, fmt.Errorf("reading service owners: %w", scanError)
	}
	owners := &scannedServiceOwners{
		ownerByService:           ownersInScannedFacts(types.ScanDesiredServices, serviceFacts),
		desiredFactKeysByService: make(map[string][]string),
		desiredServiceFacts:      serviceFacts,
	}
	for _, fact := range serviceFacts {
		if serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey {
			owners.desiredFactKeysByService[serviceName] = append(owners.desiredFactKeysByService[serviceName], fact.Key)
		}
	}
	return owners, nil
}

// isOwnedBy reports whether the service's owner is tenantName; a service
// without desired facts or without owner is platform-owned, never a tenant's.
func (owners *scannedServiceOwners) isOwnedBy(serviceName string, tenantName string) bool {
	ownerTenant := owners.ownerByService[serviceName]
	return ownerTenant != "" && ownerTenant == tenantName
}

// servicesOwnedBy returns the services owned by tenantName, sorted.
func (owners *scannedServiceOwners) servicesOwnedBy(tenantName string) []string {
	var ownedServices []string
	for serviceName := range owners.ownerByService {
		if owners.isOwnedBy(serviceName, tenantName) {
			ownedServices = append(ownedServices, serviceName)
		}
	}
	slices.Sort(ownedServices)
	return ownedServices
}

// ownersInScannedFacts returns the owner of every service seen in a scan of
// scanPrefix whose owner key lies under scanPrefix: the owner fact's value,
// or "" (platform-owned) when the scan holds no owner fact for it.
func ownersInScannedFacts(scanPrefix string, scannedFacts []store.Fact) map[string]string {
	ownerByService := make(map[string]string)
	for _, fact := range scannedFacts {
		if serviceName, fieldPath, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey && fieldPath == ownerFieldPath {
			ownerByService[serviceName] = string(fact.Value)
		}
	}
	for _, fact := range scannedFacts {
		serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices)
		if !isServiceKey || !strings.HasPrefix(types.KeyDesiredServiceOwner(serviceName), scanPrefix) {
			continue
		}
		if _, known := ownerByService[serviceName]; !known {
			ownerByService[serviceName] = ""
		}
	}
	return ownerByService
}
