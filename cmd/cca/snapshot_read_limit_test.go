// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"testing"

	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
)

// everyServerController returns every controller `cca server` can run: the
// core set, the ones startControllersWithLeaderElection always adds, and the
// optional route TLS and cloud controllers. Only Watch() is called on them,
// so their dependencies are nil.
func everyServerController() []controllers.Controller {
	return append(coreControllers(),
		controllers.NewNodeFailureController(),
		controllers.NewDrainController(),
		controllers.NewNetworkController(),
		controllers.NewNetworkPolicyController(),
		controllers.NewWarmZeroController(),
		controllers.NewStorageController(nil),
		controllers.NewGateKeyMigrationController(nil),
		controllers.NewKeyringMigrationController(nil),
		controllers.NewKeyringRotationController(nil, controllers.DefaultKeyringRetireGrace),
		controllers.NewRouteTLSController(nil, nil),
		controllers.NewNodeLifecycleController(nil),
		controllers.NewCloudLoadBalancerController(nil, nil),
		controllers.NewCloudRouteController(nil, nil),
	)
}

// TestEveryServerControllerWatchFitsOneSnapshotRead asserts every server
// controller's watch list fits one snapshot read, so a controller that grows
// past the limit fails in CI, not on a cluster (M265 D3).
func TestEveryServerControllerWatchFitsOneSnapshotRead(t *testing.T) {
	serverControllers := everyServerController()
	if !containsSchedulerController(serverControllers) {
		t.Fatal("the scheduler, the largest watch list, is missing from the server controllers")
	}
	for _, controller := range serverControllers {
		if watchedPrefixes := len(controller.Watch()); watchedPrefixes > store.MaxPrefixesPerSnapshotRead {
			t.Errorf("controller %s watches %d prefixes, over the one-read limit %d",
				controller.Name(), watchedPrefixes, store.MaxPrefixesPerSnapshotRead)
		}
	}
}

// containsSchedulerController reports whether the list holds the scheduler.
func containsSchedulerController(controllerList []controllers.Controller) bool {
	for _, controller := range controllerList {
		if _, isScheduler := controller.(*scheduler.Scheduler); isScheduler {
			return true
		}
	}
	return false
}
