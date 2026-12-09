// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"testing"

	"github.com/boyadzhievb/ccattler/cloud"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/scheduler"
	"github.com/boyadzhievb/ccattler/store"
)

// everyServerController returns every controller `cca server` runs, from
// the production serverControllers of both runners, with the optional route
// TLS and cloud controllers enabled. Only Watch() is called on them, so the
// other dependencies are nil.
func everyServerController() []controllers.Controller {
	allOptionalControllers := serverControllerDependencies{
		routeTLSController: controllers.NewRouteTLSController(nil, nil),
		cloudProvider:      cloud.NewSimulatorCloudProvider(),
	}
	return append(serverControllers(leaderElectedRunner, allOptionalControllers),
		serverControllers(apiAuthorizationSyncRunner, allOptionalControllers)...)
}

// TestEveryServerControllerWatchFitsOneSnapshotRead asserts every server
// controller's watch list fits one snapshot read, so a controller that grows
// past the limit fails in CI, not on a cluster (M265 D3).
func TestEveryServerControllerWatchFitsOneSnapshotRead(t *testing.T) {
	serverControllerList := everyServerController()
	for _, requiredController := range []struct {
		name      string                            // what the failure message names
		isPresent func(controllers.Controller) bool // matches the required controller
	}{
		{"the scheduler (the largest watch list)", func(controller controllers.Controller) bool {
			_, isScheduler := controller.(*scheduler.Scheduler)
			return isScheduler
		}},
		{"the API authorization sync", func(controller controllers.Controller) bool {
			_, isAuth := controller.(*controllers.AuthController)
			return isAuth
		}},
		{"route TLS", func(controller controllers.Controller) bool {
			_, isRouteTLS := controller.(*controllers.RouteTLSController)
			return isRouteTLS
		}},
		{"cloud routes", func(controller controllers.Controller) bool {
			_, isCloudRoute := controller.(*controllers.CloudRouteController)
			return isCloudRoute
		}},
	} {
		if !containsController(serverControllerList, requiredController.isPresent) {
			t.Fatalf("%s is missing from the server controllers", requiredController.name)
		}
	}
	for _, controller := range serverControllerList {
		if watchedPrefixes := len(controller.Watch()); watchedPrefixes > store.MaxPrefixesPerSnapshotRead {
			t.Errorf("controller %s watches %d prefixes, over the one-read limit %d",
				controller.Name(), watchedPrefixes, store.MaxPrefixesPerSnapshotRead)
		}
	}
}

// containsController reports whether any controller in the list matches.
func containsController(controllerList []controllers.Controller, matches func(controllers.Controller) bool) bool {
	for _, controller := range controllerList {
		if matches(controller) {
			return true
		}
	}
	return false
}
