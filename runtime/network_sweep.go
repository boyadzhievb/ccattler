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

	// waitingReason marks a release that waits for its turn (D17).
	waitingReason = "waits for its turn to be released"

	// unrecordedRulesReason marks reported NAT rules of which nothing else is left.
	unrecordedRulesReason = "NAT rules without a record"
)

// NetworkSweeper is implemented by runtimes that hold network resources beyond their containers. The agent
// calls it once per cycle (M360).
type NetworkSweeper interface {
	// SweepNetworkLeftovers releases a few proven leftovers and returns what is left; false while unknown.
	// judge reads the facts of one instance; only two InstanceFinished release its address (D16).
	SweepNetworkLeftovers(ctx context.Context, judge InstanceJudge) (types.NetworkLeftovers, bool)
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
	lastReading map[string]instanceReading       // lastReading is the last reading by ID, nil before it.
	confirmed   map[string]int64                 // confirmed maps the IDs finished twice to their incarnation.
	judge       InstanceJudge                    // judge reads an instance's facts, as the last sweep was given it.
	readAt      time.Time                        // readAt is when it was finished.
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
	case releaseError == nil || errors.Is(releaseError, errContainerExists) || errors.Is(releaseError, errStillNeeded):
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
// that the judge finds finished in two readings also loses its address.
func (containerdRuntime *ContainerdRuntime) SweepNetworkLeftovers(ctx context.Context,
	judge InstanceJudge) (types.NetworkLeftovers, bool) {
	if containerdRuntime.networkName == "" {
		return types.NetworkLeftovers{}, false
	}
	sweeper := &containerdRuntime.sweeper
	sweeper.mutex.Lock()
	sweeper.judge = judge
	sweeper.mutex.Unlock()
	containerdRuntime.advanceSweepReadings(ctx, judge)
	started := time.Now()
	for _, instanceID := range sweeper.due(containerdRuntime.host.now()) {
		if ctx.Err() != nil || time.Since(started) > networkSweepCycleBudget {
			break
		}
		extent := containerdRuntime.sweepExtent(instanceID)
		if releaseError := containerdRuntime.releaseExtentOf(ctx, instanceID, extent); releaseError != nil {
			logging.Default().Warn("a leftover network is not released", "instance", instanceID, "error", releaseError.Error())
		}
	}
	sweeper.endCycle() // the sweep is the last step of a cycle
	return sweeper.report(sweeper.waitingLeftovers(ctx, judge))
}

// waitingLeftovers describes the releases that wait for their turn. A placed instance that waits for its own
// start is no leftover: the last reading says which may run, the judge for what it has not seen.
func (sweeper *networkSweeper) waitingLeftovers(ctx context.Context, judge InstanceJudge) []types.NetworkLeftover {
	judging, cancel := context.WithTimeout(ctx, networkSweepCycleBudget)
	defer cancel()
	var waiting []types.NetworkLeftover
	for _, instanceID := range sweeper.waitingReleases() {
		sweeper.mutex.Lock()
		reading, read := sweeper.lastReading[instanceID]
		sweeper.mutex.Unlock()
		if !read {
			reading.judgement = judgeWithin(judging, judge, instanceID)
		}
		if reading.judgement.Verdict != InstanceMayRun {
			waiting = append(waiting, types.NetworkLeftover{Name: instanceID, Reason: waitingReason})
		}
	}
	return waiting
}

// report summarises what is left; false until the sweep has seen the machine or a release has failed or waits.
func (sweeper *networkSweeper) report(waiting []types.NetworkLeftover) (types.NetworkLeftovers, bool) {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	maps.DeleteFunc(sweeper.preserved, func(_ string, kept types.NetworkLeftover) bool {
		_, statError := os.Lstat(kept.Path)
		return kept.Path != "" && errors.Is(statError, os.ErrNotExist)
	})
	var leftovers types.NetworkLeftovers
	leftovers.Entries = sweeper.failedReleases()
	leftovers.Failed = len(leftovers.Entries)
	leftovers.Waiting = len(waiting)
	leftovers.Entries = append(leftovers.Entries, waiting...)
	for _, key := range slices.Sorted(maps.Keys(sweeper.preserved)) {
		leftovers.Preserved++
		leftovers.Entries = append(leftovers.Entries, sweeper.preserved[key])
	}
	leftovers.Entries = leftovers.Entries[:min(len(leftovers.Entries), types.NetworkLeftoverEntryLimit)]
	return leftovers, sweeper.finished || leftovers.Failed > 0 || leftovers.Waiting > 0
}

// advanceSweepReadings reads the machine once per reading gap. What two readings in a row show as releasable is
// queued; what is kept for lack of proof is what the last reading shows. An incomplete reading changes nothing.
func (containerdRuntime *ContainerdRuntime) advanceSweepReadings(ctx context.Context, judge InstanceJudge) {
	sweeper := &containerdRuntime.sweeper
	now := containerdRuntime.host.now()
	sweeper.mutex.Lock()
	notDue := sweeper.lastReading != nil && now.Sub(sweeper.readAt) < networkSweepReadingGap
	sweeper.mutex.Unlock()
	if notDue {
		return
	}
	sweeper.forgetFinished(ctx, judge)
	readings, preserved, readError := containerdRuntime.readStaleNetworks(ctx, judge)
	if readError != nil {
		logging.Default().Warn("cannot look for leftover networks, nothing is released", "error", readError.Error())
		return
	}
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	previous := sweeper.lastReading
	sweeper.lastReading, sweeper.readAt = readings, containerdRuntime.host.now() // the gap counts from its end
	if previous == nil {
		return
	}
	sweeper.compareReadings(previous)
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

// readStaleNetworks reads the machine once: the recorded IDs without a container, each judged now, and what
// without a record is kept for lack of proof.
func (containerdRuntime *ContainerdRuntime) readStaleNetworks(ctx context.Context,
	judge InstanceJudge) (map[string]instanceReading, []types.NetworkLeftover, error) {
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
	readings := make(map[string]instanceReading)
	var preserved []types.NetworkLeftover
	judging, cancelJudging := context.WithTimeout(ctx, networkSweepCycleBudget)
	defer cancelJudging()
	for _, instanceID := range slices.Sorted(maps.Keys(inventory.byID)) {
		resources := inventory.byID[instanceID]
		switch {
		case existing[instanceID] || existing[runtimePath(containerdRuntime.namespacePath(instanceID))]:
		case resources.damagedRecord != "":
			preserved = append(preserved, (&damagedRecordError{path: resources.damagedRecord}).leftover(instanceID))
		case !resources.owned():
			preserved = append(preserved, unprovenLeftovers(instanceID, resources)...)
		default:
			judgement := judgeWithin(judging, judge, instanceID)
			readings[instanceID] = instanceReading{judgement: judgement, stale: judgement.Verdict == InstanceFinished ||
				!containerdRuntime.keptOnly(resources) || slices.Contains(holders, instanceID)}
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
	return readings, preserved, nil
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
