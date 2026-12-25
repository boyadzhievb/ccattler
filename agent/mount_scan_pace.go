// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// mount_scan_pace.go spaces slow scans of the containers' mounts (M358), so that they do not take the time of
// the node's loop. A scan that is not due gives no report: nothing is ever decided from an older one.
package agent

import (
	"errors"
	"time"
)

const (
	// mountScanSlowDuration is the duration from which a scan counts as slow.
	mountScanSlowDuration = 500 * time.Millisecond

	// mountScanPauseFactor is how many times its duration the next scan waits after a slow one.
	mountScanPauseFactor = 4

	// mountScanLongestPause is the longest wait before the next scan.
	mountScanLongestPause = time.Minute
)

// errMountScanNotDue says that the containers' mounts are not looked at yet: a slow scan is too recent.
var errMountScanNotDue = errors.New("the next look at the containers' mounts is not due yet")

// mountScanPace decides when the mounts may be scanned again.
type mountScanPace struct {
	now       func() time.Time // now is the clock.
	notBefore time.Time        // notBefore is when the next scan is due; zero means at once.
	lastCycle uint64           // lastCycle is the reconcile cycle of the last scan.
}

// newMountScanPace returns a pace by the system clock with nothing to wait for.
func newMountScanPace() *mountScanPace { return &mountScanPace{now: time.Now} }

// due reports whether a scan may run now.
func (pace *mountScanPace) due() bool { return !pace.now().Before(pace.notBefore) }

// scannedIn reports whether the cycle has scanned already. A release looks once more then, although no scan is
// due: otherwise the scan that found it releasable would keep its own last question waiting for ever.
func (pace *mountScanPace) scannedIn(cycle uint64) bool { return pace.lastCycle == cycle }

// finished notes a scan of the cycle, successful or not, that began at started.
func (pace *mountScanPace) finished(cycle uint64, started time.Time) {
	pace.lastCycle = cycle
	ended := pace.now()
	duration := ended.Sub(started)
	if duration < mountScanSlowDuration {
		pace.notBefore = time.Time{}
		return
	}
	pace.notBefore = ended.Add(min(mountScanPauseFactor*duration, mountScanLongestPause))
}

// allowNow makes the next scan due at once: this agent changed what an exclusive volume depends on.
func (pace *mountScanPace) allowNow() { pace.notBefore = time.Time{} }
