// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The iptables data plane beside another user of the lock of iptables-legacy (M376): the check of the node's
// egress rule takes it every second, so every command of the data plane has to wait for it.

package network

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime/egresstest"
)

// lockHeldFor is how long the other user keeps the lock in a test.
const lockHeldFor = 300 * time.Millisecond

// holdXtablesLock takes the lock of iptables-legacy, as another program does, and lets it go after lockHeldFor.
func holdXtablesLock(t *testing.T) {
	t.Helper()
	lock, openError := os.OpenFile(os.Getenv("XTABLES_LOCKFILE"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G703: the test's own lock file
	if openError != nil {
		t.Fatal(openError)
	}
	if lockError := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); lockError != nil {
		t.Fatal(lockError)
	}
	release := time.AfterFunc(lockHeldFor, func() { _ = lock.Close() })
	t.Cleanup(func() {
		release.Stop()
		_ = lock.Close()
	})
}

// TestIptablesCommandsWaitForTheLock: with iptables-legacy no command of the data plane fails because another
// program holds the lock at that moment.
func TestIptablesCommandsWaitForTheLock(t *testing.T) {
	if !egresstest.RunInPrivateNetwork(t, trafficNetworkProbe) {
		return
	}
	egresstest.UseFirewall(t, egresstest.IptablesLegacy)
	plane := NewIptablesDataPlane()
	services := []ServiceVIPConfig{{ServiceName: "web", VirtualIP: trafficServiceAddress, Port: trafficPort,
		Backends: []DataPlaneBackend{{Address: "10.100.1.5", Port: trafficPort}}}}
	steps := []struct {
		name string       // name says which command meets the held lock first.
		run  func() error // run is the step.
	}{
		{"availability probe", CheckIptablesAvailable},
		{"check of a shared rule", plane.ensureGlobalChainAndJumpRules},
		{"added rule", func() error { return runIptablesStrict("-t", "nat", "-N", "CCA_PROBE_ADDED") }},
		{"ignored removal", func() error { return runIptables("-t", "nat", "-X", "CCA_PROBE_ADDED") }},
		{"listing of the main chain", func() error { _, listError := listMainChainRules(); return listError }},
		{"first pass", func() error { return plane.ReconcileVIPDataPlane(context.Background(), services) }},
		{"repeated pass", func() error { return plane.ReconcileVIPDataPlane(context.Background(), services) }},
		{"pass that removes a service", func() error { return plane.ReconcileVIPDataPlane(context.Background(), nil) }},
	}
	for _, step := range steps {
		holdXtablesLock(t)
		if stepError := step.run(); stepError != nil {
			t.Errorf("%s: %v", step.name, stepError)
		}
	}
}
