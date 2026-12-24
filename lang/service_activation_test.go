// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"context"
	"errors"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// revisionCheckingStore calls checkRevision after every write and refuses a
// transaction that names one key twice, as etcd does.
type revisionCheckingStore struct {
	store.StateStore
	checkRevision func() // checkRevision inspects the store after each write.
}

// Put writes and checks the new revision.
func (checkingStore *revisionCheckingStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	revision, putError := checkingStore.StateStore.Put(ctx, key, value)
	checkingStore.checkRevision()
	return revision, putError
}

// Delete deletes and checks the new revision.
func (checkingStore *revisionCheckingStore) Delete(ctx context.Context, key string) error {
	deleteError := checkingStore.StateStore.Delete(ctx, key)
	checkingStore.checkRevision()
	return deleteError
}

// Transaction refuses duplicate keys, commits and checks the new revision.
func (checkingStore *revisionCheckingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	operationKeys := make(map[string]bool, len(onSuccess))
	for _, operation := range onSuccess {
		if operationKeys[operation.Key] {
			return false, errors.New("duplicate key given in txn request: " + operation.Key)
		}
		operationKeys[operation.Key] = true
	}
	committed, transactionError := checkingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
	checkingStore.checkRevision()
	return committed, transactionError
}

// everyServiceKindSource has a stateless, a stateful and a
// per-node service, with volumes, probes and scaling limits.
const everyServiceKindSource = `volume data {
    size 10Gi
    persistent true
}

service web {
    image web:1
    instances 2
    expose 8080
    scale {
        horizontal {
            min 2
            max 5
            target cpu = 60%
        }
    }
    readiness {
        http /ready
        port 8080
        every 5s
    }
}

service database {
    image database:1
    instances 3
    stateful
    volume data /var/lib/database
    liveness {
        http /live
        port 5432
        every 5s
    }
}

service monitor {
    image monitor:1
    instances 1
    placement {
        mode per-node
    }
}
`

// activationKeys lists the keys that make serviceName start.
func activationKeys(serviceName string) []string {
	return []string{
		types.KeyDesiredService(serviceName),
		types.KeyDesiredServiceInstances(serviceName),
		types.KeyIntentUserServiceInstances(serviceName),
		types.KeyEffectiveServiceInstances(serviceName),
		types.KeyDesiredServiceStateful(serviceName),
		types.KeyEffectiveServiceStateful(serviceName),
		types.KeyDesiredServicePlacementMode(serviceName),
	}
}

// compiledActivationFacts splits the compiled facts of source into each
// service's activation keys and the set of all other keys.
func compiledActivationFacts(t *testing.T, source string, serviceNames []string) (map[string][]string, []string) {
	t.Helper()
	file, parseError := Parse(source)
	if parseError != nil {
		t.Fatal(parseError)
	}
	facts, compileError := Compile(file)
	if compileError != nil {
		t.Fatal(compileError)
	}
	remainingKeys := make(map[string]bool, len(facts))
	for _, fact := range facts {
		remainingKeys[fact.Key] = true
	}
	activationByService := make(map[string][]string, len(serviceNames))
	for _, serviceName := range serviceNames {
		for _, key := range activationKeys(serviceName) {
			if remainingKeys[key] {
				activationByService[serviceName] = append(activationByService[serviceName], key)
				delete(remainingKeys, key)
			}
		}
	}
	otherKeys := make([]string, 0, len(remainingKeys))
	for key := range remainingKeys {
		otherKeys = append(otherKeys, key)
	}
	return activationByService, otherKeys
}

// storedCount returns how many of keys are stored.
func storedCount(factStore store.StateStore, keys []string) int {
	found := 0
	for _, key := range keys {
		if _, getError := factStore.Get(context.Background(), key); getError == nil {
			found++
		}
	}
	return found
}

// TestApplyStoresServiceStartFactsLast: M313, at every revision a service's
// activation facts are all absent or all present, and then every other applied
// fact is stored and the removed owner fact is gone.
func TestApplyStoresServiceStartFactsLast(t *testing.T) {
	serviceNames := []string{"web", "database", "monitor"}
	activationByService, otherKeys := compiledActivationFacts(t, everyServiceKindSource, serviceNames)
	memoryStore := store.NewMemoryStore()
	defer func() { _ = memoryStore.Close() }()
	ownerKey := types.KeyDesiredServiceOwner("web")
	if _, putError := memoryStore.Put(context.Background(), ownerKey, []byte("payments")); putError != nil {
		t.Fatal(putError)
	}
	checkingStore := &revisionCheckingStore{StateStore: memoryStore, checkRevision: func() {
		for _, serviceName := range serviceNames {
			keys := activationByService[serviceName]
			switch stored := storedCount(memoryStore, keys); {
			case stored == 0:
			case stored != len(keys):
				t.Errorf("%s: %d of %d activation facts visible", serviceName, stored, len(keys))
			case storedCount(memoryStore, otherKeys) != len(otherKeys):
				t.Errorf("%s started before every other fact was stored", serviceName)
			case serviceName == "web" && storedCount(memoryStore, []string{ownerKey}) != 0:
				t.Errorf("web started while its removed owner was still stored")
			}
		}
	}}
	if applyError := Apply(context.Background(), checkingStore, everyServiceKindSource); applyError != nil {
		t.Fatal(applyError)
	}
	for _, serviceName := range serviceNames {
		if keys := activationByService[serviceName]; storedCount(memoryStore, keys) != len(keys) {
			t.Errorf("%s: activation facts missing after apply", serviceName)
		}
	}
}

// TestApplyRepeatedServiceDeclarationKeepsLastValue: a file declaring one
// service twice still applies (etcd refuses a repeated key in a transaction).
func TestApplyRepeatedServiceDeclarationKeepsLastValue(t *testing.T) {
	const source = "service web {\n    image web:1\n    instances 1\n}\n" +
		"service web {\n    image web:2\n    instances 4\n}\n"
	memoryStore := store.NewMemoryStore()
	defer func() { _ = memoryStore.Close() }()
	checkingStore := &revisionCheckingStore{StateStore: memoryStore, checkRevision: func() {}}
	if applyError := Apply(context.Background(), checkingStore, source); applyError != nil {
		t.Fatal(applyError)
	}
	if got := store.ReadValueOrEmpty(context.Background(), memoryStore, types.KeyEffectiveServiceInstances("web")); got != "4" {
		t.Errorf("instances: %q, want the last declaration's 4", got)
	}
}
