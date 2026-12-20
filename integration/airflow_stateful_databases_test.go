// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// airflowDatabaseServices are the single-instance databases M336 declares stateful.
var airflowDatabaseServices = []string{"metadata-db", "redis"}

// airflowDatabaseVolumeFacts are the volume declarations and mount bindings of
// the two databases as they were before they became stateful (M336 task 3.4):
// the data paths and volume names must not change.
var airflowDatabaseVolumeFacts = map[string]string{
	types.KeyDesiredVolumeSize("pgdata"):                   "10Gi",
	types.KeyDesiredVolumePersistent("pgdata"):             "true",
	types.KeyDesiredVolumeSize("redisdata"):                "1Gi",
	types.KeyDesiredVolumePersistent("redisdata"):          "true",
	types.KeyDesiredServiceVolume("metadata-db", "pgdata"): "/var/lib/postgresql/data",
	types.KeyDesiredServiceVolume("redis", "redisdata"):    "/data",
}

// compileAirflowWorkloadFacts compiles test/e2e/workloads/airflow.cca into facts by key.
func compileAirflowWorkloadFacts(testContext *testing.T) ([]store.Fact, map[string]string) {
	testContext.Helper()
	parsedFile := parseTestWorkloadFileAST(testContext, filepath.Join(projectRoot, testWorkloadsDirectory, "airflow.cca"))
	compiledFacts, compileError := lang.Compile(parsedFile)
	if compileError != nil {
		testContext.Fatalf("compile airflow.cca: %v", compileError)
	}
	storeFacts := make([]store.Fact, 0, len(compiledFacts))
	valuesByKey := make(map[string]string, len(compiledFacts))
	for _, compiledFact := range compiledFacts {
		storeFacts = append(storeFacts, store.Fact{Key: compiledFact.Key, Value: []byte(compiledFact.Value)})
		valuesByKey[compiledFact.Key] = compiledFact.Value
	}
	return sortedFacts(storeFacts), valuesByKey
}

// TestE2EAirflowDatabasesAreStatefulWithUnchangedVolumes checks M336 task 3.4:
// both databases are stateful, their volume declarations and mount paths are the
// pre-change ones, the instance controller gives them ordinal IDs, and the
// per-ordinal volumes the stateful path adds do not replace the mounted ones.
func TestE2EAirflowDatabasesAreStatefulWithUnchangedVolumes(testContext *testing.T) {
	testContext.Parallel()
	compiledFacts, valuesByKey := compileAirflowWorkloadFacts(testContext)
	for _, serviceName := range airflowDatabaseServices {
		if valuesByKey[types.KeyDesiredServiceStateful(serviceName)] != "true" || valuesByKey[types.KeyEffectiveServiceStateful(serviceName)] != "true" {
			testContext.Errorf("service %s is not declared stateful", serviceName)
		}
	}
	for factKey, wantValue := range airflowDatabaseVolumeFacts {
		if valuesByKey[factKey] != wantValue {
			testContext.Errorf("%s = %q, want %q (volumes and data paths must not change)", factKey, valuesByKey[factKey], wantValue)
		}
	}
	instanceChanges, reconcileError := controllers.NewInstanceController().Reconcile(context.Background(), compiledFacts)
	if reconcileError != nil {
		testContext.Fatal(reconcileError)
	}
	createdInstances := map[string]string{} // instance ID -> service, for the databases
	for _, change := range instanceChanges {
		for _, serviceName := range airflowDatabaseServices {
			if strings.HasSuffix(change.Key, "/service") && string(change.Value) == serviceName {
				createdInstances[strings.TrimSuffix(strings.TrimPrefix(change.Key, types.ScanObservedInstances), "/service")] = serviceName
			}
		}
	}
	wantInstances := map[string]string{"metadata-db-0": "metadata-db", "redis-0": "redis"}
	if len(createdInstances) != len(wantInstances) {
		testContext.Errorf("database instances created = %v, want exactly %v", createdInstances, wantInstances)
	}
	for instanceID, serviceName := range wantInstances {
		if createdInstances[instanceID] != serviceName {
			testContext.Errorf("instance %s of %s not created: %v", instanceID, serviceName, createdInstances)
		}
	}
	assertPerOrdinalVolumesLeaveMountsUnchanged(testContext, compiledFacts)
}

// assertPerOrdinalVolumesLeaveMountsUnchanged runs the stateful volume controller
// and checks it only adds {service}-{ordinal}-{volume} declarations: no
// service mount binding or template volume is written or changed.
func assertPerOrdinalVolumesLeaveMountsUnchanged(testContext *testing.T, compiledFacts []store.Fact) {
	testContext.Helper()
	volumeChanges, reconcileError := controllers.NewStatefulVolumeController().Reconcile(context.Background(), compiledFacts)
	if reconcileError != nil {
		testContext.Fatal(reconcileError)
	}
	var writtenKeys []string
	for _, change := range volumeChanges {
		writtenKeys = append(writtenKeys, change.Key)
		if strings.HasPrefix(change.Key, types.KeyDesiredServiceVolume("metadata-db", "")) || strings.HasPrefix(change.Key, types.KeyDesiredServiceVolume("redis", "")) {
			testContext.Errorf("stateful volume controller rewrote a service mount binding: %s", change.Key)
		}
		if !strings.Contains(change.Key, "metadata-db-0-pgdata") && !strings.Contains(change.Key, "redis-0-redisdata") {
			testContext.Errorf("stateful volume controller wrote an unexpected key: %s", change.Key)
		}
	}
	sort.Strings(writtenKeys)
	testContext.Logf("per-ordinal volume facts added (unmounted by the agent, which resolves a service's declared volumes): %v", writtenKeys)
}

// TestE2EAirflowDatabaseRolloutAddsNoInstance checks that a rollout of either
// database has max_extra 0 (production pacing) and the guard's surge places none.
func TestE2EAirflowDatabaseRolloutAddsNoInstance(testContext *testing.T) {
	testContext.Parallel()
	servicesByName := compileDefaultWorkloads(testContext, nil).servicesByName
	for _, serviceName := range airflowDatabaseServices {
		serviceDecl := servicesByName[serviceName]
		if !serviceDecl.Stateful {
			testContext.Errorf("%s is not stateful", serviceName)
		}
		if surgeCount := rolloutSurgeInstanceCount(serviceDecl); surgeCount != 0 {
			testContext.Errorf("%s: rollout surge = %d, want 0", serviceName, surgeCount)
		}
		pacing := types.ResolveRolloutPacing(types.WorkloadStateful, serviceDecl.Instances, nil, nil)
		if pacing.MaxExtra != 0 || pacing.MaxUnavailable != 1 {
			testContext.Errorf("%s: pacing max_extra %d max_unavailable %d, want 0 and 1", serviceName, pacing.MaxExtra, pacing.MaxUnavailable)
		}
		surgeViolations := expectedPlacementViolations(testContext, nil, serviceName)
		steadyViolations := expectedPlacementViolations(testContext, nil, "")
		if strings.Join(surgeViolations, "|") != strings.Join(steadyViolations, "|") {
			testContext.Errorf("%s: rollout changes the placement result: steady %v, rollout %v", serviceName, steadyViolations, surgeViolations)
		}
	}
}
