// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_sweep.go releases what earlier agent processes and versions left, the addresses of instances that are
// not placed here any more, and retries failed releases (M360 D8, D11, D12, D15).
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

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// networkSweepReadingGap is the time between readings; two in a row must show a leftover.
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

	// unrecordedRulesReason marks reported NAT rules of which nothing else is left.
	unrecordedRulesReason = "NAT rules without a record"
)

// NetworkSweeper is implemented by runtimes that hold network resources beyond their containers. The agent
// calls it once per cycle (M360).
type NetworkSweeper interface {
	// SweepNetworkLeftovers releases a few proven leftovers and returns what is left; false while unknown.
	// placedInstances are the IDs placed on this node, from a complete reading; nil means unknown.
	SweepNetworkLeftovers(ctx context.Context, placedInstances map[string]bool) (types.NetworkLeftovers, bool)
}

// NodeNamed is implemented by runtimes that name their node in what they report.
type NodeNamed interface {
	// SetNodeName names the node the runtime works for.
	SetNodeName(nodeName string)
}

// ContainerdRuntime names its node; a signature drift must fail to compile.
var _ NodeNamed = (*ContainerdRuntime)(nil)

// ContainerdRuntime holds network resources of its own; a signature drift must fail to compile.
var _ NetworkSweeper = (*ContainerdRuntime)(nil)

// networkSweeper is the sweep's state in one agent process, with the schedule of all attempts.
type networkSweeper struct {
	networkSchedule
	mutex       sync.Mutex                       // mutex guards the fields below.
	lastReading map[string]bool                  // lastReading are the stale IDs of the last reading, nil before it.
	readAt      time.Time                        // readAt is when it was made.
	finished    bool                             // finished is set after the second reading.
	preserved   map[string]types.NetworkLeftover // preserved holds what is kept without proof, by path or name.
}

// failedRemovalError is a release whose proofs held and whose removal left something.
type failedRemovalError struct {
	cause error // cause is what was left, and why.
}

// Error is the cause's.
func (failed *failedRemovalError) Error() string { return failed.cause.Error() }

// Unwrap returns the cause.
func (failed *failedRemovalError) Unwrap() error { return failed.cause }

// note remembers the outcome of a release: done, kept without proof, or to be tried again.
func (sweeper *networkSweeper) note(instanceID string, releaseError error, now time.Time) {
	var unproven *unprovenNetworkError
	var failedRemoval *failedRemovalError
	var damaged *damagedRecordError
	var kept []types.NetworkLeftover
	switch {
	case releaseError == nil || errors.Is(releaseError, errContainerExists):
		sweeper.forgetRelease(instanceID)
		sweeper.mutex.Lock()
		defer sweeper.mutex.Unlock()
		maps.DeleteFunc(sweeper.preserved, func(_ string, kept types.NetworkLeftover) bool { return kept.Name == instanceID })
		return
	case errors.As(releaseError, &damaged):
		kept = []types.NetworkLeftover{damaged.leftover(instanceID)}
	case errors.As(releaseError, &unproven):
		kept = unproven.leftovers
	default:
		sweeper.noteFailedRelease(instanceID, releaseError.Error(), errors.As(releaseError, &failedRemoval), now)
		return
	}
	sweeper.forgetRelease(instanceID)
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	sweeper.preserve(kept)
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

// SweepNetworkLeftovers takes the sweep one cycle further and returns what was not released or is kept. An ID
// that is not placed here any more also loses its address; nil placedInstances releases no address.
func (containerdRuntime *ContainerdRuntime) SweepNetworkLeftovers(ctx context.Context,
	placedInstances map[string]bool) (types.NetworkLeftovers, bool) {
	if containerdRuntime.networkName == "" {
		return types.NetworkLeftovers{}, false
	}
	containerdRuntime.sweeper.forgetUnplaced(placedInstances)
	containerdRuntime.advanceSweepReadings(ctx, placedInstances)
	started := time.Now()
	for _, instanceID := range containerdRuntime.sweeper.due(containerdRuntime.host.now()) {
		if ctx.Err() != nil || time.Since(started) > networkSweepCycleBudget {
			break
		}
		extent := releaseNetworkOnly
		if placedInstances != nil && !placedInstances[instanceID] {
			extent = releaseEverything
		}
		if releaseError := containerdRuntime.releaseExtentOf(ctx, instanceID, extent); releaseError != nil {
			logging.Default().Warn("a leftover network is not released", "instance", instanceID, "error", releaseError.Error())
		}
	}
	containerdRuntime.sweeper.endCycle() // the sweep is the last step of a cycle
	return containerdRuntime.sweeper.report()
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
	leftovers.Entries = sweeper.failedReleases()
	leftovers.Failed = len(leftovers.Entries)
	for _, key := range slices.Sorted(maps.Keys(sweeper.preserved)) {
		leftovers.Preserved++
		leftovers.Entries = append(leftovers.Entries, sweeper.preserved[key])
	}
	leftovers.Entries = leftovers.Entries[:min(len(leftovers.Entries), types.NetworkLeftoverEntryLimit)]
	return leftovers, sweeper.finished || leftovers.Failed > 0
}

// advanceSweepReadings reads the machine once per reading gap. What two readings in a row show as releasable is
// queued; what is kept for lack of proof is what the last reading shows. An incomplete reading changes nothing.
func (containerdRuntime *ContainerdRuntime) advanceSweepReadings(ctx context.Context, placedInstances map[string]bool) {
	sweeper := &containerdRuntime.sweeper
	now := containerdRuntime.host.now()
	sweeper.mutex.Lock()
	notDue := sweeper.lastReading != nil && now.Sub(sweeper.readAt) < networkSweepReadingGap
	sweeper.mutex.Unlock()
	if notDue {
		return
	}
	stale, preserved, readError := containerdRuntime.readStaleNetworks(ctx, placedInstances)
	if readError != nil {
		logging.Default().Warn("cannot look for leftover networks, nothing is released", "error", readError.Error())
		return
	}
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	previous := sweeper.lastReading
	sweeper.lastReading, sweeper.readAt = stale, now
	if previous == nil {
		return
	}
	for instanceID := range stale {
		if previous[instanceID] {
			sweeper.queueRelease(instanceID)
		}
	}
	sweeper.finished = true
	earlier := sweeper.preserved
	sweeper.preserved = nil
	sweeper.preserve(preserved)
	if !slices.Equal(slices.Sorted(maps.Keys(earlier)), slices.Sorted(maps.Keys(sweeper.preserved))) {
		logPreserved(preserved)
	}
}

// logPreserved logs what stays for lack of proof, with its number and paths.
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

// readStaleNetworks reads the machine once: the recorded IDs without a container that have something to release,
// and what without one is kept for lack of proof.
func (containerdRuntime *ContainerdRuntime) readStaleNetworks(ctx context.Context,
	placedInstances map[string]bool) (map[string]bool, []types.NetworkLeftover, error) {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return nil, nil, readError
	}
	existing, containerError := containerdRuntime.readExistingHolders(ctx)
	if containerError != nil {
		return nil, nil, containerError
	}
	others, otherError := containerdRuntime.readOtherNetworks()
	if otherError != nil {
		return nil, nil, otherError
	}
	holders, natError := containerdRuntime.natRuleHolders(ctx)
	if natError != nil {
		logging.Default().Warn("cannot read the NAT rules", "error", natError.Error())
	}
	stale := make(map[string]bool)
	var preserved []types.NetworkLeftover
	for instanceID, resources := range inventory.byID {
		placed := placedInstances == nil || placedInstances[instanceID]
		switch {
		case existing[instanceID] || existing[runtimePath(containerdRuntime.namespacePath(instanceID))]:
		case resources.damagedRecord != "":
			preserved = append(preserved, (&damagedRecordError{path: resources.damagedRecord}).leftover(instanceID))
		case !resources.owned():
			preserved = append(preserved, unprovenLeftovers(instanceID, resources)...)
		case !placed || !containerdRuntime.keptOnly(resources) || slices.Contains(holders, instanceID):
			stale[instanceID] = true
		}
	}
	for _, unattributed := range append(others, inventory.unattributed...) {
		if unattributed.Name == "" || !existing[unattributed.Name] {
			preserved = append(preserved, unattributed)
		}
	}
	preserved = append(preserved, unrecordedRules(inventory, existing, holders)...)
	if natError != nil {
		preserved = append(preserved, containerdRuntime.sweeper.keptRules()...) // unread is not gone
	}
	return stale, preserved, nil
}

// readExistingHolders returns the names and namespace paths that existing containers hold.
func (containerdRuntime *ContainerdRuntime) readExistingHolders(ctx context.Context) (map[string]bool, error) {
	reports, readError := containerdRuntime.readEveryContainer(ctx)
	if readError != nil {
		return nil, readError
	}
	existing := make(map[string]bool)
	for _, report := range reports {
		for _, name := range holderNames(report) {
			existing[name] = true
		}
		existing[runtimePath(report.NetworkNamespacePath)] = true
	}
	return existing, nil
}

// keptRules returns the reported NAT rules without a record.
func (sweeper *networkSweeper) keptRules() []types.NetworkLeftover {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	var kept []types.NetworkLeftover
	for _, key := range slices.Sorted(maps.Keys(sweeper.preserved)) {
		if leftover := sweeper.preserved[key]; leftover.Reason == unrecordedRulesReason {
			kept = append(kept, leftover)
		}
	}
	return kept
}

// unrecordedRules names the NAT rules of IDs of which nothing else is left.
func unrecordedRules(inventory *networkInventory, existing map[string]bool, holders []string) []types.NetworkLeftover {
	var leftovers []types.NetworkLeftover
	for _, instanceID := range holders {
		if inventory.byID[instanceID] == nil && !existing[instanceID] {
			leftovers = append(leftovers, types.NetworkLeftover{Name: instanceID, Reason: unrecordedRulesReason})
		}
	}
	return leftovers
}
