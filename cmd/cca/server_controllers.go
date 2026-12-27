// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"time"

	"github.com/boyadzhievb/ccattler/cloud"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
)

// serverControllerRunner names a controller runner `cca server` starts.
type serverControllerRunner string

const (
	// leaderElectedRunner is the HA runner: its controllers run on the leader only.
	leaderElectedRunner serverControllerRunner = "leader-elected"
	// apiAuthorizationSyncRunner runs in every API process and feeds auth/
	// grants and policies into that process's authorizer.
	apiAuthorizationSyncRunner serverControllerRunner = "api-authorization-sync"
)

// serverControllerDependencies holds what the server's controllers are built
// from. A runner's call sets only the fields its controllers use.
type serverControllerDependencies struct {
	factStore          store.StateStore                // read by the storage and cloud controllers
	vipPool            *controllers.ServiceAddressPool // the --vip-cidr pool; nil: the controller's default
	keyringCodec       *security.KeyringEnvelopeCodec  // keyring and gate-key migration and rotation
	keyringRetireGrace time.Duration                   // how long a retiring KEK version is kept
	routeTLSController *controllers.RouteTLSController // nil: no gate certificate issuer, not run
	cloudProvider      cloud.CloudProvider             // nil: no --cloud-provider, no cloud controllers
	apiAuthorizer      *security.APIAuthorizer         // the API process's in-memory authorizer
}

// parseServiceAddressPoolFlag parses a --vip-cidr value: nil when it is not
// given, an error naming flag and value when it is unusable (M213).
func parseServiceAddressPoolFlag(vipCIDR string) (*controllers.ServiceAddressPool, error) {
	if vipCIDR == "" {
		return nil, nil
	}
	addressPool, parseError := controllers.ParseServiceAddressPool(vipCIDR)
	if parseError != nil {
		return nil, fmt.Errorf("--vip-cidr %s: %w", vipCIDR, parseError)
	}
	return &addressPool, nil
}

// serverControllers returns every controller `cca server` runs in the given
// runner. The server builds both runners from it, and the watch-list test
// walks it, so the two cannot drift (M265 review P1).
func serverControllers(runner serverControllerRunner, dependencies serverControllerDependencies) []controllers.Controller {
	if runner == apiAuthorizationSyncRunner {
		return []controllers.Controller{controllers.NewAuthController(dependencies.apiAuthorizer)}
	}
	networkController := controllers.NewNetworkController()
	if dependencies.vipPool != nil {
		networkController = controllers.NewNetworkControllerWithPool(*dependencies.vipPool)
	}
	controllerList := append(coreControllers(),
		controllers.NewNodeFailureController(),
		controllers.NewDrainController(),
		networkController,
		controllers.NewNetworkPolicyController(),
		controllers.NewWarmZeroController(),
		controllers.NewStorageController(dependencies.factStore),
		controllers.NewGateKeyMigrationController(dependencies.keyringCodec),
		controllers.NewKeyringMigrationController(dependencies.keyringCodec),
		controllers.NewKeyringRotationController(dependencies.keyringCodec, dependencies.keyringRetireGrace))
	if dependencies.routeTLSController != nil {
		controllerList = append(controllerList, dependencies.routeTLSController)
	}
	if dependencies.cloudProvider != nil {
		controllerList = append(controllerList,
			controllers.NewNodeLifecycleController(dependencies.cloudProvider),
			controllers.NewCloudLoadBalancerController(dependencies.cloudProvider, dependencies.factStore),
			controllers.NewCloudRouteController(dependencies.cloudProvider, dependencies.factStore),
		)
	}
	return controllerList
}
