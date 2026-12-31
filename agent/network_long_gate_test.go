// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime/egresstest"
	"github.com/boyadzhievb/ccattler/types"
)

// TestLongGateNameDoesNotHoldInitSteps: with stored sticky gates whose names are over the limit of apply, the
// network of a node is set up with real tools and the waiting init step runs (F5).
func TestLongGateNameDoesNotHoldInitSteps(t *testing.T) {
	providers := map[string]func() network.DataPlaneProvider{
		"nftables": func() network.DataPlaneProvider { return network.NewNftablesDataPlane() },
		"iptables": func() network.DataPlaneProvider { return network.NewIptablesDataPlane() },
	}
	for backend, newProvider := range providers {
		t.Run(backend, func(t *testing.T) {
			if !egresstest.RunInPrivateNetwork(t, privateNetworkProbe) {
				return
			}
			if output, probeError := exec.Command("nft", "list", "tables").CombinedOutput(); probeError != nil {
				t.Skipf("nft is not usable here: %v: %s", probeError, output)
			}
			if output, linkError := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); linkError != nil {
				t.Fatalf("lo: %v: %s", linkError, output)
			}
			fixture := newStartFixture(t, startShortWait)
			fixture.nodeAgent.SetDataPlaneProvider(newProvider())
			fixture.addRemoteBackend(t, "web-remote", startRemoteIP)
			for gateName, sticky := range map[string]string{strings.Repeat("s", 253): "source-ip", strings.Repeat("c", 253): "cookie"} {
				fixture.put(t, types.KeyDesiredRouteService(gateName), "web")
				fixture.put(t, types.KeyDesiredRouteSticky(gateName), sticky)
				fixture.put(t, types.KeyDerivedRouteBackends(gateName), startRemoteIP+":80")
			}
			fixture.placeInstance(t, "app-1", "app", "migrate")
			fixture.run(t)

			deadline := time.Now().Add(startTestLimit)
			for !fixture.isRunning("app-1") {
				if time.Now().After(deadline) {
					t.Fatalf("the instance does not run: %.600s", fixture.read(types.KeyObservedInstanceStatusReason("app-1")))
				}
				<-time.After(startPassInterval)
			}
		})
	}
}
