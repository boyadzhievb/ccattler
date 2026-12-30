// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// agent_restart_test.go checks who looks at an instance that is pending because its agent restarts (M379 D7, D8).
package controllers

import (
	"context"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// restartingServiceFacts returns an active warm-zero service, used now, whose one instance is in the state.
func restartingServiceFacts(state types.InstanceState, idleFor time.Duration) []store.Fact {
	facts := buildWarmZeroFacts("web", "active", 0, 0, time.Now().Add(-idleFor).UnixMilli(), "5m")
	if state != "" {
		facts = append(facts,
			store.Fact{Key: types.KeyObservedInstanceService("web-a"), Value: []byte("web")},
			store.Fact{Key: types.KeyObservedInstanceState("web-a"), Value: []byte(state)})
	}
	store.SortFacts(facts)
	return facts
}

// activationChanges returns what the warm-zero controller writes about the service's activation state.
func activationChanges(t *testing.T, facts []store.Fact) string {
	t.Helper()
	changes, reconcileError := NewWarmZeroController().Reconcile(context.Background(), facts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	return changesToMap(changes)[types.KeyDerivedServiceActivationState("web")]
}

// TestWarmZeroStaysActiveDuringRestart: spec service-scaling, "The only instance's agent is restarted", and
// every other state of an instance that waits to be started.
func TestWarmZeroStaysActiveDuringRestart(t *testing.T) {
	for _, state := range []types.InstanceState{types.InstancePending, types.InstanceStarting, types.InstancePulling,
		types.InstanceImagePullBackoff, types.InstanceWaitingForSecrets, types.InstanceCrashLoopBackoff} {
		if got := activationChanges(t, restartingServiceFacts(state, time.Second)); got != "" {
			t.Errorf("with a %s instance the service becomes %q, want it to stay active", state, got)
		}
	}
}

// TestWarmZeroStillBecomesInactive: spec service-scaling, "Idle or without instances".
func TestWarmZeroStillBecomesInactive(t *testing.T) {
	stoppedByController := restartingServiceFacts(types.InstancePending, time.Second)
	stoppedByController = append(stoppedByController,
		store.Fact{Key: types.KeyDerivedInstanceControllerStopped("web-a"), Value: []byte("true")})
	store.SortFacts(stoppedByController)
	for name, facts := range map[string][]store.Fact{
		"idle_while_restarting": restartingServiceFacts(types.InstancePending, time.Hour),
		"idle_while_running":    restartingServiceFacts(types.InstanceRunning, time.Hour),
		"no_instance":           restartingServiceFacts("", time.Second),
		"only_stopped":          restartingServiceFacts(types.InstanceStopped, time.Second),
		"only_failed":           restartingServiceFacts(types.InstanceFailed, time.Second),
		"stopped_by_controller": stoppedByController,
	} {
		t.Run(name, func(t *testing.T) {
			if got := activationChanges(t, facts); got != "inactive" {
				t.Errorf("activation change = %q, want inactive", got)
			}
		})
	}
}

// TestNodeFailureMarksPendingInstances: design D8, node failure marks also an instance pending for a restart.
func TestNodeFailureMarksPendingInstances(t *testing.T) {
	controller := NewNodeFailureController()
	facts := []store.Fact{
		{Key: types.KeyLeaseNode("node-1"), Value: []byte("1")},
		{Key: types.KeyObservedNodeState("node-1"), Value: []byte("alive")},
		{Key: types.KeyPlacementInstance("web-a"), Value: []byte("node-1")},
		{Key: types.KeyObservedInstanceState("web-a"), Value: []byte(types.InstancePending)},
	}
	store.SortFacts(facts)

	changes, reconcileError := controller.Reconcile(context.Background(), facts)

	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	if got := changesToMap(changes)[types.KeyDerivedInstanceNodeFailure("web-a")]; got == "" {
		t.Errorf("the pending instance of a lost node is not marked: %+v", changes)
	}
}

// TestCredentialsOfPendingInstanceAreDeleted: design D8, the record is deleted while the instance is pending
// and issued again after its start.
func TestCredentialsOfPendingInstanceAreDeleted(t *testing.T) {
	facts := []store.Fact{
		{Key: "desired/cloud_identity/payments_s3", Value: []byte("")},
		{Key: "desired/cloud_identity/payments_s3/provider", Value: []byte("aws")},
		{Key: types.KeyObservedInstanceService("inst-1"), Value: []byte("payments")},
		{Key: types.KeyObservedInstanceState("inst-1"), Value: []byte(types.InstancePending)},
		{Key: types.KeyDerivedCredentialState("inst-1", "payments_s3"), Value: []byte("active")},
	}
	store.SortFacts(facts)

	changes, reconcileError := newTestBroker(t).Reconcile(context.Background(), facts)

	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	deleted := false
	for _, change := range changes {
		deleted = deleted || change.Type == store.OpDelete && change.Key == types.KeyDerivedCredentialState("inst-1", "payments_s3")
	}
	if !deleted {
		t.Errorf("the credential record of the pending instance stays: %+v", changes)
	}
}

// TestRolloutDoesNotCountPendingAsHealthy: design D8, a rollout waits for an instance that is pending.
func TestRolloutDoesNotCountPendingAsHealthy(t *testing.T) {
	rule := rolloutHealthRule{now: time.Now()}
	if healthy, _ := rule.evaluate(rolloutInstanceInfo{state: types.InstancePending}); healthy {
		t.Error("a pending instance counts as healthy")
	}
}

// TestOtherStatusReasonsMakeNoEvent: design D10, only the reasons of D1 are events.
func TestOtherStatusReasonsMakeNoEvent(t *testing.T) {
	for _, reason := range []string{"running", "starting", "waiting for volumes: pg", "init:1/2"} {
		kind, _, _ := classifyWatchEventAsSemanticEvent(store.Event{Type: store.EventPut,
			Fact: store.Fact{Key: types.KeyObservedInstanceStatusReason("web-a"), Value: []byte(reason)}})
		if kind != "" {
			t.Errorf("reason %q makes a %s event", reason, kind)
		}
	}
}
