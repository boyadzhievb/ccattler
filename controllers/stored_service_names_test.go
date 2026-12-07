// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// instanceIDPlaceholder replaces instance IDs in compared changes: IDs are
// generated per run, so the same change gets a different ID in another run.
const instanceIDPlaceholder = "<instance>"

// storedServiceFacts returns the facts an earlier release left for a service:
// marker, image, counts, a config env var and an exposed port.
func storedServiceFacts(serviceName string, instanceCount string) map[string]string {
	return map[string]string{
		types.KeyDesiredService(serviceName):                       "",
		types.KeyDesiredServiceImage(serviceName):                  "nginx:1.28",
		types.KeyDesiredServiceInstances(serviceName):              instanceCount,
		types.KeyIntentUserServiceInstances(serviceName):           instanceCount,
		types.KeyEffectiveServiceInstances(serviceName):            instanceCount,
		types.KeyDesiredServiceConfigEnv(serviceName, "MODE"):      serviceName + "-mode",
		types.KeyDesiredServiceExpose(serviceName, 8080):           "",
		types.KeyDesiredServiceUpdateMaxExtra(serviceName):         "1",
		types.KeyDesiredServiceDisruptionMinAvailable(serviceName): "1",
	}
}

// reconciledChangeLines runs a fixed set of controllers once over the facts
// (each sees only its watched prefixes) and returns every proposed change as
// "controller type key=value", instance IDs replaced, sorted. Changes of
// excludedService (its keys and its new instances) are left out.
func reconciledChangeLines(t *testing.T, factValues map[string]string, excludedService string) []string {
	t.Helper()
	var allFacts []store.Fact
	for factKey, factValue := range factValues {
		allFacts = append(allFacts, store.Fact{Key: factKey, Value: []byte(factValue)})
	}
	store.SortFacts(allFacts)
	instanceController := NewInstanceController()
	instanceController.NewID = seqIDGen()
	reconciledControllers := []Controller{NewIntentResolverController(), NewNetworkController(), instanceController,
		NewRolloutController(), NewAutoscaleController(), NewEvictionController(), NewEndpointController(),
		NewWarmZeroController(), NewDrainController(), NewInitController(), NewStatefulVolumeController()}
	changesByController := make(map[string][]Change, len(reconciledControllers))
	excludedInstanceIDs := make(map[string]bool)
	for _, reconciledController := range reconciledControllers {
		var watchedFacts []store.Fact
		for _, fact := range allFacts {
			if slices.ContainsFunc(reconciledController.Watch(), func(prefix string) bool { return strings.HasPrefix(fact.Key, prefix) }) {
				watchedFacts = append(watchedFacts, fact)
			}
		}
		changes, reconcileError := reconciledController.Reconcile(context.Background(), watchedFacts)
		if reconcileError != nil {
			t.Fatalf("%s: %v", reconciledController.Name(), reconcileError)
		}
		changesByController[reconciledController.Name()] = changes
		for _, change := range changes {
			if instanceID, fieldPath := splitInstanceKey(change.Key); fieldPath == "service" && string(change.Value) == excludedService {
				excludedInstanceIDs[instanceID] = true
			}
		}
	}
	var changeLines []string
	for controllerName, changes := range changesByController {
		for _, change := range changes {
			instanceID, _ := splitInstanceKey(change.Key)
			if excludedService != "" && (excludedInstanceIDs[instanceID] || strings.Contains(change.Key, "/"+excludedService+"/") ||
				strings.HasSuffix(change.Key, "/"+excludedService)) {
				continue
			}
			normalizedKey := change.Key
			if instanceID != "" {
				normalizedKey = strings.Replace(change.Key, instanceID, instanceIDPlaceholder, 1)
			}
			changeLines = append(changeLines, fmt.Sprintf("%s %v %s=%s", controllerName, change.Type, normalizedKey, change.Value))
		}
	}
	slices.Sort(changeLines)
	return changeLines
}

// splitInstanceKey returns the instance ID and field path of an observed or
// derived instance key, or two empty strings for any other key.
func splitInstanceKey(factKey string) (string, string) {
	for _, instancePrefix := range []string{types.ScanObservedInstances, types.ScanDerivedInstances} {
		if relativePath, isInstanceKey := strings.CutPrefix(factKey, instancePrefix); isInstanceKey {
			instanceID, fieldPath, _ := strings.Cut(relativePath, "/")
			return instanceID, fieldPath
		}
	}
	return "", ""
}

// TestStoredNestedServiceLeavesParentUnchanged: spec service-naming, "A
// stored nested name is never read as its parent's fields". Every controller
// change for payments, its spec and its VIP are the same with and without the
// facts of a stored payments/checkout.
func TestStoredNestedServiceLeavesParentUnchanged(t *testing.T) {
	parentOnlyFacts := storedServiceFacts("payments", "2")
	parentOnlyFacts[types.KeyNetworkVIPService("payments")] = "10.200.0.1"
	parentOnlyFacts[types.KeyNetworkVIPServicePort("payments")] = "8080"
	parentOnlyLines := reconciledChangeLines(t, parentOnlyFacts, "")
	// payments/web sorts after every field key of payments, so a reader that
	// let a later key win would take the nested service's values.
	for _, nestedName := range []string{"payments/checkout", "payments/web"} {
		withNestedFacts := make(map[string]string, len(parentOnlyFacts))
		for factKey, factValue := range parentOnlyFacts {
			withNestedFacts[factKey] = factValue
		}
		for factKey, factValue := range storedServiceFacts(nestedName, "3") {
			withNestedFacts[factKey] = factValue
		}
		withNestedFacts[types.KeyDesiredServiceImage(nestedName)] = "nested:9"

		withNestedLines := reconciledChangeLines(t, withNestedFacts, nestedName)
		if !slices.Equal(parentOnlyLines, withNestedLines) {
			t.Errorf("payments' changes differ with a stored %s:\nwithout: %q\nwith:    %q", nestedName, parentOnlyLines, withNestedLines)
		}
		var withNestedStoreFacts []store.Fact
		for factKey, factValue := range withNestedFacts {
			withNestedStoreFacts = append(withNestedStoreFacts, store.Fact{Key: factKey, Value: []byte(factValue)})
		}
		store.SortFacts(withNestedStoreFacts)
		parentSpec, specError := types.ServiceFromFacts("payments", withNestedStoreFacts)
		if specError != nil || parentSpec.Image != "nginx:1.28" || parentSpec.Instances != 2 || !slices.Equal(parentSpec.Ports, []int{8080}) {
			t.Errorf("payments' spec with a stored %s = %+v (error %v), want image nginx:1.28, 2 instances, port 8080", nestedName, parentSpec, specError)
		}
		existingVIPs, existingVIPPorts := collectExistingVIPAllocations(withNestedStoreFacts)
		if existingVIPs["payments"] != "10.200.0.1" || existingVIPPorts["payments"] != "8080" {
			t.Errorf("payments' VIP with a stored %s = %q port %q, want 10.200.0.1 port 8080",
				nestedName, existingVIPs["payments"], existingVIPPorts["payments"])
		}
	}
}

// TestStoredAmbiguousNameKeepsSharedKey: spec service-naming, "A shared key
// whose owner cannot be reconstructed". With payments and payments/image
// stored in either order, the controllers read desired/service/payments/image
// only as payments' image and propose no change to it or to payments/image.
func TestStoredAmbiguousNameKeepsSharedKey(t *testing.T) {
	sharedKey := types.KeyDesiredServiceImage("payments")
	for _, sharedKeyValue := range []string{"nginx:1.28", ""} {
		storedFacts := storedServiceFacts("payments", "2")
		for factKey, factValue := range storedServiceFacts("payments/image", "3") {
			storedFacts[factKey] = factValue
		}
		storedFacts[sharedKey] = sharedKeyValue // the later write of either service won it
		for _, changeLine := range reconciledChangeLines(t, storedFacts, "") {
			if strings.Contains(changeLine, " "+sharedKey+"=") ||
				strings.HasPrefix(strings.SplitN(changeLine, " ", 3)[2], types.ScanDesiredServices) {
				t.Errorf("shared key %q: a controller changed a desired fact of payments or payments/image: %s", sharedKeyValue, changeLine)
			}
		}
		var storeFacts []store.Fact
		for factKey, factValue := range storedFacts {
			storeFacts = append(storeFacts, store.Fact{Key: factKey, Value: []byte(factValue)})
		}
		store.SortFacts(storeFacts)
		if desiredImages := extractDesiredImages(storeFacts); desiredImages["payments"] != sharedKeyValue {
			t.Errorf("shared key %q read as payments' image %q, want the stored value", sharedKeyValue, desiredImages["payments"])
		}
		for factKey := range collectDeclaredServiceKeys(storeFacts) {
			if declaredName, _, _ := types.SplitServiceFactKey(factKey, types.ScanDesiredServices); declaredName == "payments/image" &&
				sharedKeyValue != "" {
				t.Errorf("shared key %q (payments' image) declared payments/image", sharedKeyValue)
			}
		}
	}
}
