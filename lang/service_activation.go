// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"context"
	"fmt"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// serviceActivation is what makes one declared service start (Flow 44).
type serviceActivation struct {
	serviceName string     // serviceName is the declared service.
	operations  []store.Op // operations puts each of its activation facts once.
}

// serviceActivationKeys returns the keys a controller creates instances from:
// the declaration, every instance count apply writes, and the service's kind.
func serviceActivationKeys(serviceName string) []string {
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

// splitServiceActivationFacts separates facts into those stored one by one, in
// their order, and one activation per declared service, in declaration order.
// A key compiled twice keeps its last value: a transaction takes a key once.
func splitServiceActivationFacts(services []ServiceDecl, facts []Fact) ([]Fact, []serviceActivation) {
	var activations []serviceActivation
	activationByKey := make(map[string]int)
	for _, serviceDecl := range services {
		if _, declaredBefore := activationByKey[types.KeyDesiredService(serviceDecl.Name)]; declaredBefore {
			continue
		}
		for _, activationKey := range serviceActivationKeys(serviceDecl.Name) {
			activationByKey[activationKey] = len(activations)
		}
		activations = append(activations, serviceActivation{serviceName: serviceDecl.Name})
	}

	var otherFacts []Fact
	operationByKey := make(map[string]int)
	for _, fact := range facts {
		activationIndex, isActivationFact := activationByKey[fact.Key]
		if !isActivationFact {
			otherFacts = append(otherFacts, fact)
			continue
		}
		operation := store.Op{Type: store.OpPut, Key: fact.Key, Value: []byte(fact.Value)}
		activation := &activations[activationIndex]
		if operationIndex, compiledBefore := operationByKey[fact.Key]; compiledBefore {
			activation.operations[operationIndex] = operation
			continue
		}
		operationByKey[fact.Key] = len(activation.operations)
		activation.operations = append(activation.operations, operation)
	}
	return otherFacts, activations
}

// storeServiceActivations commits each service's activation facts in one
// transaction, so a reconcile sees all of them or none.
func storeServiceActivations(ctx context.Context, stateStore store.StateStore, activations []serviceActivation) error {
	for _, activation := range activations {
		if _, transactionError := stateStore.Transaction(ctx, nil, activation.operations, nil); transactionError != nil {
			return fmt.Errorf("writing service %s: %w", activation.serviceName, transactionError)
		}
	}
	return nil
}
