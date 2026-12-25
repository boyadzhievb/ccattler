// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_sweep.go releases, after an agent start, what earlier agent processes and versions left, and retries
// failed releases (M360 D8, D11).
package runtime

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/backoff"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// networkSweepReadingGap is the least time between the two readings that both must show a leftover.
	networkSweepReadingGap = time.Minute

	// networkSweepReleaseLimit is how many releases one cycle runs at most.
	networkSweepReleaseLimit = 5

	// networkSweepCycleBudget is the time after which a cycle starts no further release: the time of the sweep,
	// and the time that failing releases of starts, stops and the sweep may take together.
	networkSweepCycleBudget = 10 * time.Second

	// networkBudgetRefill returns that time to a process in which no sweep ends a cycle.
	networkBudgetRefill = time.Minute

	// networkRetryBaseDelay is the pause after the first failed release.
	networkRetryBaseDelay = 5 * time.Second

	// networkRetryMaxDelay is the longest pause between two attempts.
	networkRetryMaxDelay = 5 * time.Minute
)

// NetworkSweeper is implemented by runtimes that hold network resources beyond their containers. The agent
// calls it once per cycle (M360).
type NetworkSweeper interface {
	// SweepNetworkLeftovers releases a few proven leftovers and returns what is left; false while unknown.
	SweepNetworkLeftovers(ctx context.Context) (types.NetworkLeftovers, bool)
}

// ContainerdRuntime holds network resources of its own; a signature drift must fail to compile.
var _ NetworkSweeper = (*ContainerdRuntime)(nil)

// pendingRelease is a leftover that waits to be released.
type pendingRelease struct {
	attempts  int       // attempts counts the failed releases.
	notBefore time.Time // notBefore is when the next attempt is due.
	reason    string    // reason is why the last one failed.
	removal   bool      // removal is set when it was the removal that failed, not the proof: starts wait out the pause.
}

// networkSweeper is the sweep's state in one agent process.
type networkSweeper struct {
	mutex        sync.Mutex                       // mutex guards the fields below.
	firstReading map[string]bool                  // firstReading are the stale IDs of the first reading, nil before it.
	firstAt      time.Time                        // firstAt is when it was made.
	finished     bool                             // finished is set after the second reading.
	pending      map[string]*pendingRelease       // pending holds the leftovers to release, by instance ID.
	preserved    map[string]types.NetworkLeftover // preserved holds what is kept without proof, by path or name.
	failingTime  time.Duration                    // failingTime is what failed releases took since the last refill.
	failingSince time.Time                        // failingSince is when the first of them failed.
}

// errNetworkBudgetSpent means no release is tried now: failing ones have used the cycle's time.
var errNetworkBudgetSpent = errors.New("failing network releases have used the time of this cycle; it is released later")

// failedRemovalError is a release whose proofs held and whose removal left something.
type failedRemovalError struct {
	cause error // cause is what was left, and why.
}

// Error is the cause's.
func (failed *failedRemovalError) Error() string { return failed.cause.Error() }

// Unwrap returns the cause.
func (failed *failedRemovalError) Unwrap() error { return failed.cause }

// deferral says why the ID is not to be released now, nil when it is: its removal failed and the pause is not
// over, or the time for failing releases is used up, and then it is queued for the sweep.
func (sweeper *networkSweeper) deferral(instanceID string, now time.Time, budget time.Duration) error {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	if entry := sweeper.pending[instanceID]; entry != nil && entry.removal && now.Before(entry.notBefore) {
		return errors.New(entry.reason)
	}
	if now.Sub(sweeper.failingSince) >= networkBudgetRefill {
		sweeper.failingTime = 0
	}
	if sweeper.failingTime >= budget {
		sweeper.queue(instanceID)
		return errNetworkBudgetSpent
	}
	return nil
}

// charge counts the time a failed release took against the cycle's budget.
func (sweeper *networkSweeper) charge(taken time.Duration, now time.Time) {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	if sweeper.failingTime == 0 {
		sweeper.failingSince = now
	}
	sweeper.failingTime += taken
}

// endCycle gives the next cycle its whole time for failing releases.
func (sweeper *networkSweeper) endCycle() {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	sweeper.failingTime = 0
}

// note remembers the outcome of a release: done, kept without proof, or to be tried again.
func (sweeper *networkSweeper) note(instanceID string, releaseError error, now time.Time) {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	var unproven *unprovenNetworkError
	var failedRemoval *failedRemovalError
	switch {
	case releaseError == nil || errors.Is(releaseError, errContainerExists):
		delete(sweeper.pending, instanceID)
	case errors.As(releaseError, &unproven):
		delete(sweeper.pending, instanceID)
		sweeper.preserve(unproven.leftovers)
	default:
		entry := sweeper.queue(instanceID)
		if removal := errors.As(releaseError, &failedRemoval); removal != entry.removal {
			entry.removal, entry.attempts = removal, 0 // the other kind of failure starts its own pauses
		}
		entry.attempts++
		entry.notBefore = now.Add(backoff.Delay(networkRetryBaseDelay, networkRetryMaxDelay, entry.attempts))
		entry.reason = releaseError.Error()
	}
}

// queue returns the ID's pending release, made if needed. The caller holds the mutex.
func (sweeper *networkSweeper) queue(instanceID string) *pendingRelease {
	if sweeper.pending == nil {
		sweeper.pending = make(map[string]*pendingRelease)
	}
	if sweeper.pending[instanceID] == nil {
		sweeper.pending[instanceID] = &pendingRelease{}
	}
	return sweeper.pending[instanceID]
}

// preserve keeps the leftovers for the report. The caller holds the mutex.
func (sweeper *networkSweeper) preserve(leftovers []types.NetworkLeftover) {
	if sweeper.preserved == nil {
		sweeper.preserved = make(map[string]types.NetworkLeftover)
	}
	for _, leftover := range leftovers {
		key := leftover.Path
		if key == "" {
			key = leftover.Name
		}
		sweeper.preserved[key] = leftover
	}
}

// SweepNetworkLeftovers takes the sweep one cycle further and returns what was not released or is kept.
func (containerdRuntime *ContainerdRuntime) SweepNetworkLeftovers(ctx context.Context) (types.NetworkLeftovers, bool) {
	if containerdRuntime.networkName == "" {
		return types.NetworkLeftovers{}, false
	}
	containerdRuntime.advanceSweepReadings(ctx)
	started := time.Now()
	for _, instanceID := range containerdRuntime.sweeper.due(containerdRuntime.host.now()) {
		if ctx.Err() != nil || time.Since(started) > networkSweepCycleBudget {
			break
		}
		if releaseError := containerdRuntime.releaseNetwork(ctx, instanceID); releaseError != nil {
			logging.Default().Warn("a leftover network is not released", "instance", instanceID, "error", releaseError.Error())
		}
	}
	containerdRuntime.sweeper.endCycle() // the sweep is the last step of a cycle
	return containerdRuntime.sweeper.report()
}

// due returns the IDs to release now: at most the limit, those that failed least often first.
func (sweeper *networkSweeper) due(now time.Time) []string {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	var due []string
	for instanceID, entry := range sweeper.pending {
		if !now.Before(entry.notBefore) {
			due = append(due, instanceID)
		}
	}
	slices.SortFunc(due, func(left, right string) int {
		if difference := sweeper.pending[left].attempts - sweeper.pending[right].attempts; difference != 0 {
			return difference
		}
		return strings.Compare(left, right)
	})
	return due[:min(len(due), networkSweepReleaseLimit)]
}

// report summarises what is left; false until the sweep has seen the machine or a release has failed.
func (sweeper *networkSweeper) report() (types.NetworkLeftovers, bool) {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	maps.DeleteFunc(sweeper.preserved, func(_ string, kept types.NetworkLeftover) bool {
		_, statError := os.Lstat(kept.Path)
		return kept.Path != "" && errors.Is(statError, os.ErrNotExist)
	})
	var leftovers types.NetworkLeftovers
	for _, instanceID := range slices.Sorted(maps.Keys(sweeper.pending)) {
		if entry := sweeper.pending[instanceID]; entry.attempts > 0 {
			leftovers.Failed++
			leftovers.Entries = append(leftovers.Entries, types.NetworkLeftover{Name: instanceID, Reason: entry.reason})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(sweeper.preserved)) {
		leftovers.Preserved++
		leftovers.Entries = append(leftovers.Entries, sweeper.preserved[key])
	}
	leftovers.Entries = leftovers.Entries[:min(len(leftovers.Entries), types.NetworkLeftoverEntryLimit)]
	return leftovers, sweeper.finished || leftovers.Failed > 0
}

// advanceSweepReadings makes the first reading, and at least a minute later the second, whose stale IDs that the
// first showed too are queued for release. An incomplete reading releases nothing and is repeated.
func (containerdRuntime *ContainerdRuntime) advanceSweepReadings(ctx context.Context) {
	sweeper := &containerdRuntime.sweeper
	now := containerdRuntime.host.now()
	sweeper.mutex.Lock()
	notDue := sweeper.finished || (sweeper.firstReading != nil && now.Sub(sweeper.firstAt) < networkSweepReadingGap)
	sweeper.mutex.Unlock()
	if notDue {
		return
	}
	stale, preserved, readError := containerdRuntime.readStaleNetworks(ctx)
	if readError != nil {
		logging.Default().Warn("cannot look for leftover networks, nothing is released", "error", readError.Error())
		return
	}
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	if sweeper.firstReading == nil {
		sweeper.firstReading, sweeper.firstAt = stale, now
		return
	}
	for instanceID := range stale {
		if sweeper.firstReading[instanceID] {
			sweeper.queue(instanceID)
		}
	}
	sweeper.finished = true
	sweeper.preserve(preserved)
	logPreserved(preserved)
}

// logPreserved logs once what stays for lack of proof, with its number and paths.
func logPreserved(preserved []types.NetworkLeftover) {
	if len(preserved) == 0 {
		return
	}
	described := make([]string, len(preserved))
	for index, leftover := range preserved {
		described[index] = leftover.Name + " " + leftover.Path
	}
	logging.Default().Warn("network resources are kept: no record shows that CCattler created them",
		"count", strconv.Itoa(len(preserved)), "resources", strings.Join(described, ", "))
}

// readStaleNetworks reads the machine once: the recorded IDs without a container, and what without one is kept
// for lack of proof.
func (containerdRuntime *ContainerdRuntime) readStaleNetworks(ctx context.Context) (map[string]bool, []types.NetworkLeftover, error) {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return nil, nil, readError
	}
	reports, containerError := containerdRuntime.readEveryContainer(ctx)
	if containerError != nil {
		return nil, nil, containerError
	}
	existing := make(map[string]bool)
	for _, report := range reports {
		for _, name := range holderNames(report) {
			existing[name] = true
		}
		existing[runtimePath(report.NetworkNamespacePath)] = true
	}
	others, otherError := containerdRuntime.readOtherNetworks()
	if otherError != nil {
		return nil, nil, otherError
	}
	stale := make(map[string]bool)
	var preserved []types.NetworkLeftover
	for instanceID, resources := range inventory.byID {
		switch {
		case existing[instanceID] || existing[runtimePath(containerdRuntime.namespacePath(instanceID))]:
		case resources.owned():
			stale[instanceID] = true
		default:
			preserved = append(preserved, unprovenLeftovers(instanceID, resources)...)
		}
	}
	for _, unattributed := range append(others, inventory.unattributed...) {
		if unattributed.Name == "" || !existing[unattributed.Name] {
			preserved = append(preserved, unattributed)
		}
	}
	return stale, append(preserved, containerdRuntime.unrecordedRules(ctx, inventory, existing)...), nil
}

// unrecordedRules names the NAT rules of IDs of which nothing else is left; rules that cannot be read name none.
func (containerdRuntime *ContainerdRuntime) unrecordedRules(ctx context.Context, inventory *networkInventory,
	existing map[string]bool) []types.NetworkLeftover {
	holders, readError := containerdRuntime.natRuleHolders(ctx)
	if readError != nil {
		logging.Default().Warn("cannot read the NAT rules", "error", readError.Error())
		return nil
	}
	var leftovers []types.NetworkLeftover
	for _, instanceID := range holders {
		if inventory.byID[instanceID] == nil && !existing[instanceID] {
			leftovers = append(leftovers, types.NetworkLeftover{Name: instanceID, Reason: "NAT rules without a record"})
		}
	}
	return leftovers
}
