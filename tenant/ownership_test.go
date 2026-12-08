// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ownershipCaseTenants are the tenants of the ownership cases.
var ownershipCaseTenants = []string{"payments", "frontend"}

// wantTenantByService is the tenant every component must give each service of
// the spec scenario "All components agree" ("" = platform-owned).
var wantTenantByService = map[string]string{
	"checkout": "payments", "web": "", "payments/db": "frontend", "payments/x": "",
}

// seedOwnershipStore writes the services of "All components agree": each
// with a marker, image, 1 CPU, 2 instances, 2 running instances and an
// export, and an owner fact only for checkout and payments/db.
func seedOwnershipStore(t *testing.T, factStore store.StateStore) {
	t.Helper()
	ctx := context.Background()
	putFact := func(factKey string, factValue string) {
		if _, putError := factStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	for _, tenantName := range ownershipCaseTenants {
		putFact(types.KeyDesiredTenant(tenantName), "")
		putFact(types.KeyDesiredTenantQuotaInstances(tenantName), "100")
	}
	for _, serviceName := range slices.Sorted(mapKeys(wantTenantByService)) {
		putFact(types.KeyDesiredService(serviceName), "")
		putFact(types.KeyDesiredServiceImage(serviceName), "nginx:1.28")
		putFact(types.KeyDesiredServiceResourcesCPU(serviceName), "1000m")
		putFact(types.KeyDesiredServiceInstances(serviceName), "2")
		putFact(types.KeyExportService(serviceName), wantTenantByService[serviceName])
		for instanceIndex := range 2 {
			instanceID := strings.ReplaceAll(serviceName, "/", "-") + "-" + strconv.Itoa(instanceIndex)
			putFact(types.KeyObservedInstanceService(instanceID), serviceName)
			putFact(types.KeyObservedInstanceState(instanceID), string(types.InstanceRunning))
		}
	}
	putFact(types.KeyDesiredServiceOwner("checkout"), "payments")
	putFact(types.KeyDesiredServiceOwner("payments/db"), "frontend")
}

// mapKeys returns the keys of a string map (for sorted iteration).
func mapKeys(stringMap map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for mapKey := range stringMap {
			if !yield(mapKey) {
				return
			}
		}
	}
}

// servicesOwnedBy returns, sorted, the services wantTenantByService gives tenantName.
func servicesOwnedBy(tenantName string) []string {
	var ownedServices []string
	for serviceName, ownerTenant := range wantTenantByService {
		if ownerTenant == tenantName {
			ownedServices = append(ownedServices, serviceName)
		}
	}
	slices.Sort(ownedServices)
	return ownedServices
}

// visibleServiceNames returns the services whose desired facts
// ScanVisibleToTeams returns to tenantName.
func visibleServiceNames(t *testing.T, factStore store.StateStore, tenantName string) []string {
	t.Helper()
	visibleFacts, scanError := ScanVisibleToTeams(context.Background(), factStore, NewServiceOwnerMemo(factStore), NewInstanceAttributionMemo(factStore), types.ScanDesiredServices, []string{tenantName})
	if scanError != nil {
		t.Fatal(scanError)
	}
	serviceSet := make(map[string]bool)
	for _, fact := range visibleFacts {
		if serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey {
			serviceSet[serviceName] = true
		}
	}
	var serviceNames []string
	for serviceName := range serviceSet {
		serviceNames = append(serviceNames, serviceName)
	}
	slices.Sort(serviceNames)
	return serviceNames
}

// TestOwnershipResolvedTheSameEverywhere: spec service-ownership, "Explicit
// owner", "Omitted owner", "Stored nested name without an owner fact", "All
// components agree" and "A deleting tenant does not block platform-owned
// services". Every component gives checkout payments, web none, the stored
// payments/db frontend and the stored payments/x none.
func TestOwnershipResolvedTheSameEverywhere(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	seedOwnershipStore(t, factStore)
	registry := NewTenantRegistry(factStore)

	for serviceName, wantTenant := range wantTenantByService {
		if gotTenant, resolveError := registry.ResolveTenantForService(ctx, serviceName); resolveError != nil || gotTenant != wantTenant {
			t.Errorf("resolver: %s → %q (error %v), want %q", serviceName, gotTenant, resolveError, wantTenant)
		}
	}
	ownerFacts := map[string]string{"checkout": "payments", "payments/db": "frontend"}
	allServiceNames := slices.Sorted(mapKeys(wantTenantByService))
	fairShares, shareError := NewFairScheduler(factStore, registry).ComputeFairShares(ctx, 100000)
	if shareError != nil {
		t.Fatal(shareError)
	}
	for _, tenantName := range ownershipCaseTenants {
		wantServices := servicesOwnedBy(tenantName)
		if gotServices := visibleServiceNames(t, factStore, tenantName); !slices.Equal(gotServices, wantServices) {
			t.Errorf("state visibility: team %s sees %v, want %v", tenantName, gotServices, wantServices)
		}
		if gotServices := FilterServiceNamesByTeams(allServiceNames, []string{tenantName}, ownerFacts); !slices.Equal(gotServices, wantServices) {
			t.Errorf("status visibility: team %s sees %v, want %v", tenantName, gotServices, wantServices)
		}
		listedServices, listError := registry.ListServicesForTenant(ctx, tenantName)
		slices.Sort(listedServices)
		if listError != nil || !slices.Equal(listedServices, wantServices) {
			t.Errorf("lifecycle and firewall: tenant %s owns %v (error %v), want %v", tenantName, listedServices, listError, wantServices)
		}
		assertGarbageCollectedServices(t, factStore, registry, tenantName, wantServices)
		assertTenantUsage(t, factStore, registry, tenantName, len(wantServices))
		for _, share := range fairShares {
			if share.TenantName == tenantName && (share.InstanceCount != 2*len(wantServices) || share.CurrentCPU != 2000*len(wantServices)) {
				t.Errorf("fair share: tenant %s has %d instances, %d mCPU; want %d, %d", tenantName,
					share.InstanceCount, share.CurrentCPU, 2*len(wantServices), 2000*len(wantServices))
			}
		}
	}
	assertNetworkAndSharingAgree(t, factStore, registry)
	assertDeletingTenantBlocksOnlyItsServices(t)
}

// assertGarbageCollectedServices checks that the tenant garbage collector
// collects exactly the tenant's services.
func assertGarbageCollectedServices(t *testing.T, factStore store.StateStore, registry *TenantRegistry, tenantName string, wantServices []string) {
	t.Helper()
	resourceLevels, collectError := NewGarbageCollector(factStore, registry).CollectTenantResources(context.Background(), tenantName)
	if collectError != nil {
		t.Fatal(collectError)
	}
	var collectedServices []string
	for _, resourceLevel := range resourceLevels {
		for _, resource := range resourceLevel {
			if resource.resourceType == "service" {
				collectedServices = append(collectedServices, resource.resourceName)
			}
		}
	}
	slices.Sort(collectedServices)
	if !slices.Equal(collectedServices, wantServices) {
		t.Errorf("garbage collector: tenant %s collects %v, want %v", tenantName, collectedServices, wantServices)
	}
}

// assertTenantUsage checks the quota usage facts: 2 instances and 2000 mCPU
// per owned service.
func assertTenantUsage(t *testing.T, factStore store.StateStore, registry *TenantRegistry, tenantName string, ownedServiceCount int) {
	t.Helper()
	ctx := context.Background()
	if usageError := NewQuotaAdmission(factStore, registry).UpdateUsageFacts(ctx, tenantName); usageError != nil {
		t.Fatal(usageError)
	}
	instanceUsage, _ := factStore.Get(ctx, types.KeyObservedTenantUsageInstances(tenantName))
	cpuUsage, _ := factStore.Get(ctx, types.KeyObservedTenantUsageCPU(tenantName))
	if instanceUsage == nil || cpuUsage == nil || string(instanceUsage.Value) != strconv.Itoa(2*ownedServiceCount) ||
		string(cpuUsage.Value) != strconv.Itoa(2000*ownedServiceCount) {
		t.Errorf("quota usage: tenant %s has %v instances, %v mCPU; want %d, %d", tenantName,
			instanceUsage, cpuUsage, 2*ownedServiceCount, 2000*ownedServiceCount)
	}
}

// assertNetworkAndSharingAgree checks network isolation, SPIFFE identities,
// shared-service imports and secret delivery against wantTenantByService.
func assertNetworkAndSharingAgree(t *testing.T, factStore store.StateStore, registry *TenantRegistry) {
	t.Helper()
	ctx := context.Background()
	isolation := NewTenantNetworkIsolation(factStore, registry, security.NewNetworkPolicyEngine(factStore))
	if _, reason, _ := isolation.EvaluateTraffic(ctx, "checkout", "payments/x", 8080); reason != "no-tenant-fallback" {
		t.Errorf("network isolation: checkout → payments/x is %q, want no-tenant-fallback (payments/x is platform-owned)", reason)
	}
	if _, reason, _ := isolation.EvaluateTraffic(ctx, "checkout", "payments/db", 8080); reason != "cross-tenant-denied" {
		t.Errorf("network isolation: checkout → payments/db is %q, want cross-tenant-denied (payments vs frontend)", reason)
	}
	for serviceName, wantIdentity := range map[string]string{
		"checkout": "spiffe://ccattler/payments/checkout", "payments/db": "spiffe://ccattler/frontend/payments/db",
	} {
		if gotIdentity := SPIFFEIdentity(wantTenantByService[serviceName], serviceName); gotIdentity != wantIdentity {
			t.Errorf("SPIFFE identity of %s = %s, want %s", serviceName, gotIdentity, wantIdentity)
		}
	}
	sharedServices := NewSharedServiceManager(factStore, registry)
	for _, importCase := range []struct {
		consumerService string // consumerService imports exportedService
		exportedService string // exportedService is exported with its owner as the export value
		wantAllowed     bool   // wantAllowed is whether the consumer's tenant equals the export's
	}{
		{"checkout", "checkout", true}, {"payments/x", "checkout", false}, {"payments/x", "web", true},
		{"payments/db", "checkout", false}, {"web", "payments/db", false},
	} {
		allowed, importError := sharedServices.IsImportAllowed(ctx, importCase.consumerService, importCase.exportedService)
		if importError != nil || allowed != importCase.wantAllowed {
			t.Errorf("shared service: %s uses %s: allowed %v (error %v), want %v", importCase.consumerService,
				importCase.exportedService, allowed, importError, importCase.wantAllowed)
		}
	}
	masterKey := make([]byte, 32)
	secretStore, keyError := security.NewSecretStoreWithMasterKey(factStore, masterKey)
	if keyError != nil {
		t.Fatal(keyError)
	}
	tenantSecrets := NewTenantSecretStore(secretStore, registry)
	if putError := tenantSecrets.PutSecret(ctx, "payments", "db-password", []byte("s3cret")); putError != nil {
		t.Fatal(putError)
	}
	for serviceName, wantTenant := range wantTenantByService {
		_, _, secretError := tenantSecrets.GetSecretForService(ctx, serviceName, "payments/db-password")
		if deniedAsOtherTenant := secretError != nil && strings.Contains(secretError.Error(), "cannot access secret"); deniedAsOtherTenant != (wantTenant != "payments") {
			t.Errorf("secret delivery: %s reading payments/db-password: %v, want denied = %v", serviceName, secretError, wantTenant != "payments")
		}
	}
}

// assertDeletingTenantBlocksOnlyItsServices checks the policy gate with
// payments being deleted: checkout with owner payments is refused at the
// security stage, web without an owner is applied.
func assertDeletingTenantBlocksOnlyItsServices(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	_, _ = factStore.Put(ctx, types.KeyDesiredTenant("payments"), nil)
	_, _ = factStore.Put(ctx, types.KeyDesiredTenantState("payments"), []byte(TenantDeleting))
	registry := NewTenantRegistry(factStore)
	gate := NewPolicyGate(factStore, registry, NewQuotaAdmission(factStore, registry), nil, security.NewInMemoryAuditLog(10))
	ownedResult, ownedError := gate.Evaluate(ctx, "user:alice", "service checkout {\n  image nginx:1.28\n  instances 1\n  owner payments\n}\n", nil)
	if ownedError != nil || ownedResult.Allowed || ownedResult.Stage != "security" {
		t.Errorf("policy gate: checkout owned by deleting payments: %+v (error %v), want refused at security", ownedResult, ownedError)
	}
	platformResult, platformError := gate.Evaluate(ctx, "user:alice", "service web {\n  image nginx:1.28\n  instances 1\n}\n", nil)
	if platformError != nil || !platformResult.Allowed {
		t.Errorf("policy gate: platform-owned web while payments is deleting: %+v (error %v), want applied", platformResult, platformError)
	}
}

// errOwnerReadFailed is the read error of ownerReadFailingStore.
var errOwnerReadFailed = errors.New("owner read failed: etcd unavailable")

// ownerReadFailingStore fails every read of failingServiceName's owner fact
// with errOwnerReadFailed, not with store.ErrKeyNotFound.
type ownerReadFailingStore struct {
	store.StateStore          // StateStore serves every other read and write
	failingServiceName string // failingServiceName is the service whose owner read fails
}

// Get fails for the owner fact of failingServiceName and reads anything else.
func (failingStore *ownerReadFailingStore) Get(ctx context.Context, factKey string) (*store.Fact, error) {
	if factKey == types.KeyDesiredServiceOwner(failingStore.failingServiceName) {
		return nil, errOwnerReadFailed
	}
	return failingStore.StateStore.Get(ctx, factKey)
}

// Scan leaves out the owner fact of failingServiceName, as if the read of it
// were the one that failed, so visibility must look it up with Get.
func (failingStore *ownerReadFailingStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	scannedFacts, scanError := failingStore.StateStore.Scan(ctx, prefix)
	return slices.DeleteFunc(scannedFacts, func(fact store.Fact) bool {
		return fact.Key == types.KeyDesiredServiceOwner(failingStore.failingServiceName)
	}), scanError
}

// TestOwnerReadErrorIsNotPlatformOwned: spec service-ownership, "The owner
// fact cannot be read". The resolver returns the error, visibility hides
// checkout from its team, quota admission and the policy gate refuse.
func TestOwnerReadErrorIsNotPlatformOwned(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	seedOwnershipStore(t, memoryStore)
	failingStore := &ownerReadFailingStore{StateStore: memoryStore, failingServiceName: "checkout"}
	registry := NewTenantRegistry(failingStore)

	if ownerTenant, resolveError := registry.ResolveTenantForService(ctx, "checkout"); !errors.Is(resolveError, errOwnerReadFailed) {
		t.Errorf("resolver: checkout → %q (error %v), want the read error", ownerTenant, resolveError)
	}
	if visibleServices := visibleServiceNames(t, failingStore, "payments"); slices.Contains(visibleServices, "checkout") {
		t.Errorf("visibility: team payments sees checkout although its owner could not be read (%v)", visibleServices)
	}
	if visibleServices := visibleServiceNames(t, failingStore, "platform"); slices.Contains(visibleServices, "checkout") {
		t.Errorf("visibility: checkout read as platform-owned and shown to team platform (%v)", visibleServices)
	}
	// Quota counts from one scan of the owners (task 11.5), so its read fails
	// as a real store's would: the Get and every scan covering checkout's owner.
	unreadableStore := &ownerUnreadableStore{StateStore: memoryStore, failingServiceName: "checkout"}
	unreadableRegistry := NewTenantRegistry(unreadableStore)
	admission := NewQuotaAdmission(unreadableStore, unreadableRegistry)
	if _, admissionError := admission.CheckInstanceAdmission(ctx, "payments", 1); admissionError == nil {
		t.Error("quota admission: counting payments' instances with checkout's owner unreadable returned no error")
	}
	gate := NewPolicyGate(unreadableStore, unreadableRegistry, admission, nil, security.NewInMemoryAuditLog(10))
	gateResult, gateError := gate.Evaluate(ctx, "user:alice", "service orders {\n  image nginx:1.28\n  instances 1\n  owner payments\n}\n", nil)
	if gateError == nil && (gateResult == nil || gateResult.Allowed) {
		t.Errorf("policy gate: apply for payments with an unreadable owner allowed: %+v", gateResult)
	}
}

// TestPlatformOwnedServiceOutsideTenantAccounting: spec service-ownership,
// "Quota and fair share". payments (quota 10) has checkout with 4 running
// instances; web without an owner has 50. Admission counts 4 used (5 more
// allowed, 7 refused, also through the policy gate), and fair share and
// usage exclude web.
func TestPlatformOwnedServiceOutsideTenantAccounting(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	putFact := func(factKey string, factValue string) { _, _ = factStore.Put(ctx, factKey, []byte(factValue)) }
	putFact(types.KeyDesiredTenant("payments"), "")
	putFact(types.KeyDesiredTenantQuotaInstances("payments"), "10")
	for serviceName, instanceCount := range map[string]int{"checkout": 4, "web": 50} {
		putFact(types.KeyDesiredService(serviceName), "")
		putFact(types.KeyDesiredServiceImage(serviceName), "nginx:1.28")
		putFact(types.KeyDesiredServiceResourcesCPU(serviceName), "100m")
		putFact(types.KeyDesiredServiceInstances(serviceName), strconv.Itoa(instanceCount))
		for instanceIndex := range instanceCount {
			instanceID := serviceName + "-" + strconv.Itoa(instanceIndex)
			putFact(types.KeyObservedInstanceService(instanceID), serviceName)
			putFact(types.KeyObservedInstanceState(instanceID), string(types.InstanceRunning))
		}
	}
	putFact(types.KeyDesiredServiceOwner("checkout"), "payments")
	registry := NewTenantRegistry(factStore)
	admission := NewQuotaAdmission(factStore, registry)

	gate := NewPolicyGate(factStore, registry, admission, nil, security.NewInMemoryAuditLog(10))
	for additionalInstances, wantAllowed := range map[int]bool{5: true, 7: false} {
		gateResult, gateError := gate.Evaluate(ctx, "user:alice", "service orders {\n  image nginx:1.28\n  instances "+
			strconv.Itoa(additionalInstances)+"\n  owner payments\n}\n", nil)
		if gateError != nil || gateResult.Allowed != wantAllowed {
			t.Errorf("policy gate: orders (owner payments) with %d instances: %+v (error %v), want allowed = %v",
				additionalInstances, gateResult, gateError, wantAllowed)
		}
	}
	platformResult, platformError := gate.Evaluate(ctx, "user:alice", "service batch {\n  image nginx:1.28\n  instances 70\n}\n", nil)
	if platformError != nil || !platformResult.Allowed {
		t.Errorf("policy gate: platform-owned batch with 70 instances: %+v (error %v), want allowed (no tenant quota)", platformResult, platformError)
	}
	if usageError := admission.UpdateUsageFacts(ctx, "payments"); usageError != nil {
		t.Fatal(usageError)
	}
	if instanceUsage, _ := factStore.Get(ctx, types.KeyObservedTenantUsageInstances("payments")); instanceUsage == nil || string(instanceUsage.Value) != "4" {
		t.Errorf("payments' instance usage %v, want 4 (web excluded)", instanceUsage)
	}
	fairShares, shareError := NewFairScheduler(factStore, registry).ComputeFairShares(ctx, 100000)
	if shareError != nil || len(fairShares) != 1 || fairShares[0].InstanceCount != 4 || fairShares[0].CurrentCPU != 400 {
		t.Errorf("fair shares %+v (error %v), want payments with 4 instances and 400 mCPU", fairShares, shareError)
	}
}

// TestTenantDeletionNeverTakesPlatformOwnedServices: spec service-ownership,
// "Tenant deletion". Deleting payments removes checkout's facts and export;
// web, platform-owned and exported, keeps its facts and export; garbage
// collection of payments never collects web.
func TestTenantDeletionNeverTakesPlatformOwnedServices(t *testing.T) {
	ctx := context.Background()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	putFact := func(factKey string, factValue string) { _, _ = factStore.Put(ctx, factKey, []byte(factValue)) }
	putFact(types.KeyDesiredTenant("payments"), "")
	putFact(types.KeyDesiredTenantQuotaInstances("payments"), "100")
	for _, serviceName := range []string{"checkout", "web"} {
		putFact(types.KeyDesiredService(serviceName), "")
		putFact(types.KeyDesiredServiceImage(serviceName), "nginx:1.28")
		putFact(types.KeyEffectiveServiceInstances(serviceName), "1")
		putFact(types.KeyExportServiceAllowTenant(serviceName, "frontend"), "")
	}
	putFact(types.KeyDesiredServiceOwner("checkout"), "payments")
	putFact(types.KeyExportService("checkout"), "payments")
	putFact(types.KeyExportService("web"), "") // exported while platform-owned
	registry := NewTenantRegistry(factStore)
	assertGarbageCollectedServices(t, factStore, registry, "payments", []string{"checkout"})

	if _, deleteError := NewTenantLifecycle(factStore, registry).DeleteTenant(ctx, "payments"); deleteError != nil {
		t.Fatal(deleteError)
	}
	for _, removedKey := range []string{types.KeyDesiredServiceImage("checkout"), types.KeyExportService("checkout"),
		types.KeyExportServiceAllowTenant("checkout", "frontend")} {
		if remainingFact, _ := factStore.Get(ctx, removedKey); remainingFact != nil {
			t.Errorf("payments deleted, but checkout's %s is still there", removedKey)
		}
	}
	for _, keptKey := range []string{types.KeyDesiredService("web"), types.KeyDesiredServiceImage("web"),
		types.KeyEffectiveServiceInstances("web"), types.KeyExportService("web"), types.KeyExportServiceAllowTenant("web", "frontend")} {
		if keptFact, _ := factStore.Get(ctx, keptKey); keptFact == nil {
			t.Errorf("deleting payments removed platform-owned %s", keptKey)
		}
	}
}
