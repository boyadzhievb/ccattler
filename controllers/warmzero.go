// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"strconv"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// WarmZeroController manages the activation lifecycle for services that support
// scale-to-zero (min=0 with idle_timeout configured). It transitions services
// between inactive/activating/active states based on traffic patterns and
// instance availability.
type WarmZeroController struct {
	timeNow func() time.Time
}

// NewWarmZeroController creates a WarmZeroController with the real clock.
func NewWarmZeroController() *WarmZeroController {
	return &WarmZeroController{
		timeNow: time.Now,
	}
}

func (warmZeroController *WarmZeroController) Name() string { return "warm-zero" }

func (warmZeroController *WarmZeroController) Watch() []string {
	return []string{
		types.ScanDesiredServices,
		types.ScanObservedServices,
		types.ScanDerivedServices,
		types.ScanObservedInstances,
		types.ScanEndpoints,
	}
}

// Reconcile evaluates each warm-zero-enabled service and manages activation
// state transitions:
//   - idle too long with running instances → inactive (autoscaler scales to 0)
//   - activating with endpoints available → active
//   - active with no running instances → inactive
func (warmZeroController *WarmZeroController) Reconcile(_ context.Context, facts []store.Fact) ([]Change, error) {
	warmZeroConfigs := extractWarmZeroConfigs(facts)
	activationStates := extractActivationStates(facts)
	instanceCounts := countRunningInstancesPerService(facts)
	endpointCounts := countEndpointsPerService(facts)
	lastRequestTimes := extractLastRequestTimes(facts)

	var changes []Change
	currentTime := warmZeroController.timeNow()

	for serviceName, warmZeroConfig := range warmZeroConfigs {
		currentState := activationStates[serviceName]
		runningCount := instanceCounts[serviceName]
		endpointCount := endpointCounts[serviceName]
		lastRequestTime := lastRequestTimes[serviceName]

		newState := warmZeroController.computeDesiredState(
			currentState, runningCount, endpointCount,
			lastRequestTime, warmZeroConfig.idleTimeoutSeconds, currentTime,
		)

		if newState != "" && newState != currentState {
			changes = append(changes, Change{
				Type:  store.OpPut,
				Key:   types.KeyDerivedServiceActivationState(serviceName),
				Value: []byte(newState),
			})
		}
	}

	return changes, nil
}

func (warmZeroController *WarmZeroController) computeDesiredState(
	currentState string, runningCount int, endpointCount int,
	lastRequestTime time.Time, idleTimeoutSeconds int, currentTime time.Time,
) string {
	switch currentState {
	case "activating":
		if endpointCount > 0 {
			return "active"
		}
		return ""
	case "active":
		if runningCount == 0 {
			return "inactive"
		}
		if !lastRequestTime.IsZero() && idleTimeoutSeconds > 0 {
			idleDuration := currentTime.Sub(lastRequestTime)
			if idleDuration > time.Duration(idleTimeoutSeconds)*time.Second {
				return "inactive"
			}
		}
		return ""
	case "inactive", "":
		if runningCount > 0 && endpointCount > 0 {
			return "active"
		}
		if currentState == "" && runningCount == 0 {
			return "inactive"
		}
		return ""
	default:
		return ""
	}
}

// warmZeroConfig holds the parsed warm-zero settings for a service.
type warmZeroConfig struct {
	idleTimeoutSeconds       int
	activationTimeoutSeconds int
}

func extractWarmZeroConfigs(facts []store.Fact) map[string]warmZeroConfig {
	configs := make(map[string]warmZeroConfig)
	minValues := make(map[string]int)

	for _, fact := range store.FactsWithPrefix(facts, types.ScanDesiredServices) {
		serviceName, suffix, hasSuffix := splitServiceFieldKey(fact.Key, types.ScanDesiredServices)
		if !hasSuffix {
			continue
		}

		switch suffix {
		case "scale/horizontal/min":
			parsedValue, parseError := strconv.Atoi(string(fact.Value))
			if parseError == nil {
				minValues[serviceName] = parsedValue
			}
		case "scale/horizontal/idle_timeout":
			config := configs[serviceName]
			config.idleTimeoutSeconds = parseDurationSeconds(string(fact.Value))
			configs[serviceName] = config
		case "scale/horizontal/activation_timeout":
			config := configs[serviceName]
			config.activationTimeoutSeconds = parseDurationSeconds(string(fact.Value))
			configs[serviceName] = config
		}
	}

	for serviceName := range configs {
		if minValues[serviceName] != 0 {
			delete(configs, serviceName)
		}
	}

	return configs
}

func extractActivationStates(facts []store.Fact) map[string]string {
	return collectServiceStringValuesByField(facts, types.ScanDerivedServices, "activation/state")
}

func countRunningInstancesPerService(facts []store.Fact) map[string]int {
	serviceForInstance := make(map[string]string)
	runningInstances := make(map[string]bool)

	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedInstances) {
		instanceID, suffix, hasSuffix := splitEntityFactKeyAtFirstSlash(fact.Key, types.ScanObservedInstances)
		if !hasSuffix {
			continue
		}
		switch suffix {
		case "service":
			serviceForInstance[instanceID] = string(fact.Value)
		case "state":
			if string(fact.Value) == string(types.InstanceRunning) {
				runningInstances[instanceID] = true
			}
		}
	}

	counts := make(map[string]int)
	for instanceID, serviceName := range serviceForInstance {
		if runningInstances[instanceID] {
			counts[serviceName]++
		}
	}
	return counts
}

// countEndpointsPerService counts endpoint facts by service name, split from
// the end so nested services count their own endpoints (M230).
func countEndpointsPerService(facts []store.Fact) map[string]int {
	counts := make(map[string]int)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanEndpoints) {
		if serviceName, _, _, isEndpointKey := types.SplitServiceEndpointKey(fact.Key); isEndpointKey {
			counts[serviceName]++
		}
	}
	return counts
}

func extractLastRequestTimes(facts []store.Fact) map[string]time.Time {
	times := make(map[string]time.Time)
	for _, fact := range store.FactsWithPrefix(facts, types.ScanObservedServices) {
		serviceName, suffix, hasSuffix := splitServiceFieldKey(fact.Key, types.ScanObservedServices)
		if hasSuffix && suffix == "last_request_time" {
			millis, parseError := strconv.ParseInt(string(fact.Value), 10, 64)
			if parseError == nil {
				times[serviceName] = time.UnixMilli(millis)
			}
		}
	}
	return times
}
