// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_variant.go extends the release of a network (M360) to the variant of iptables that the node does not
// use: rules a switch left there would count as an existing container's once it runs again (M376, decision 10).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

const (
	// otherVariantCallLimit bounds one reading, or one removal, of the variant not in use.
	otherVariantCallLimit = time.Second

	// otherVariantCooldown is how long no instance asks that variant after it did not answer in time.
	otherVariantCooldown = time.Minute
)

// otherVariantPause is the time during which the variant not in use is not asked.
type otherVariantPause struct {
	mutex   sync.Mutex  // mutex guards the fields below, releases run in parallel.
	variant egressPlace // variant is the one that did not answer.
	until   time.Time   // until is when it is asked again.
}

// running returns the skipped variant, and whether it is still skipped at that time.
func (pause *otherVariantPause) running(now time.Time) (egressPlace, bool) {
	pause.mutex.Lock()
	defer pause.mutex.Unlock()
	return pause.variant, now.Before(pause.until)
}

// begin skips the variant from that time on; false when it is skipped already.
func (pause *otherVariantPause) begin(variant egressPlace, now time.Time) bool {
	pause.mutex.Lock()
	defer pause.mutex.Unlock()
	if now.Before(pause.until) {
		return false
	}
	pause.variant, pause.until = variant, now.Add(otherVariantCooldown)
	return true
}

// otherVariantEntries is what the variant of iptables not in use holds of an instance.
type otherVariantEntries struct {
	variant egressPlace  // variant is that variant, "" when it cannot be told.
	tool    firewallTool // tool is its program.
	own     natEntries   // own are the instance's rules and chain there.
}

// holdsSomething reports whether there is something to remove.
func (entries otherVariantEntries) holdsSomething() bool {
	return entries.own.count() > 0 || entries.own.chain != ""
}

// readOtherVariant reads the instance's entries in the variant not in use. Nothing is there without iptables,
// without the other program, or without a nat table of iptables-legacy; none is created.
func (containerdRuntime *ContainerdRuntime) readOtherVariant(ctx context.Context,
	instanceID string) (otherVariantEntries, error) {
	var entries otherVariantEntries
	version, versionError := containerdRuntime.host.runFirewall(ctx, iptablesTool, "--version")
	switch {
	case errors.Is(versionError, exec.ErrNotFound):
		return entries, nil
	case versionError != nil:
		return entries, fmt.Errorf("the variant of iptables in use cannot be told: %w", versionError)
	}
	entries.variant, entries.tool = placeIptablesNft, iptablesNftTool
	if placeOfVersion(version) == placeIptablesNft {
		entries.variant, entries.tool = placeIptablesLegacy, iptablesLegacyTool
		listed, listError := legacyNATTableExists(containerdRuntime.host.legacyTablesFile)
		if listError != nil || !listed {
			return entries, listError
		}
	}
	lines, readError := containerdRuntime.readNATTable(ctx, entries.tool)
	switch {
	case errors.Is(readError, exec.ErrNotFound):
		return entries, nil
	case readError != nil:
		return entries, readError
	}
	entries.own = containerdRuntime.ownIptablesEntries(lines, instanceID)
	return entries, nil
}

// otherVariantHolds reads the variant not in use, within its limit and unless it is skipped. It returns what is
// there of the instance, and whether that is anything. It only logs.
func (containerdRuntime *ContainerdRuntime) otherVariantHolds(ctx context.Context,
	instanceID string) (otherVariantEntries, bool) {
	if variant, skipped := containerdRuntime.otherPause.running(containerdRuntime.host.now()); skipped {
		containerdRuntime.logOtherVariantSkipped(variant, instanceID)
		return otherVariantEntries{}, false
	}
	limited, cancelReading := context.WithTimeout(ctx, otherVariantCallLimit)
	defer cancelReading()
	entries, readError := containerdRuntime.readOtherVariant(limited, instanceID)
	if readError != nil {
		containerdRuntime.noteOtherVariantFailure(ctx, limited, entries, instanceID, readError)
		return entries, false
	}
	return entries, entries.holdsSomething()
}

// clearOtherVariant reads again and removes the instance's rules and chain from the variant not in use. The
// caller holds the release's locks and has proven that no container uses them. It only logs.
func (containerdRuntime *ContainerdRuntime) clearOtherVariant(ctx context.Context, instanceID string) {
	entries, found := containerdRuntime.otherVariantHolds(ctx, instanceID)
	if !found {
		return
	}
	limited, cancelRemoval := context.WithTimeout(ctx, otherVariantCallLimit)
	defer cancelRemoval()
	if removeError := containerdRuntime.removeIptablesEntries(limited, entries.tool, entries.own); removeError != nil {
		containerdRuntime.noteOtherVariantFailure(ctx, limited, entries, instanceID, removeError)
	}
}

// clearReleasedUnderLock removes the old rules of an instance that was released earlier, under the locks and
// proofs of a release. A start must not queue behind other starts for it, so the locks are waited for briefly.
func (containerdRuntime *ContainerdRuntime) clearReleasedUnderLock(ctx context.Context, instanceID string) error {
	removeOld := func(*networkResources) error {
		containerdRuntime.clearOtherVariant(ctx, instanceID)
		return nil
	}
	return containerdRuntime.withReleaseProof(ctx, instanceID, otherVariantCallLimit, removeOld)
}

// noteOtherVariantFailure starts the pause when the variant's own command ran out of its limit, not when the
// caller gave up or the tool failed; anything else is logged as it is.
func (containerdRuntime *ContainerdRuntime) noteOtherVariantFailure(ctx context.Context, limited context.Context,
	entries otherVariantEntries, instanceID string, cause error) {
	if limited.Err() != nil {
		cause = errors.Join(limited.Err(), cause)
	}
	timedOut := entries.tool != "" && ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded)
	switch {
	case !timedOut:
		containerdRuntime.logOtherVariantFailure(entries.variant, instanceID, cause)
	case containerdRuntime.otherPause.begin(entries.variant, containerdRuntime.host.now()):
		logging.Default().Warn("the iptables variant not in use does not answer, no instance asks it for a while",
			"variant", string(entries.variant), "instance", instanceID, "chain", containerdRuntime.chainOfInstance(instanceID),
			"skipped_for", otherVariantCooldown.String(), "error", cause.Error())
	default:
		containerdRuntime.logOtherVariantSkipped(entries.variant, instanceID)
	}
}

// chainOfInstance is the instance's chain in CCattler's network.
func (containerdRuntime *ContainerdRuntime) chainOfInstance(instanceID string) string {
	return natChainName(containerdRuntime.networkName, instanceID)
}

// logOtherVariantSkipped names an instance whose rules are not looked for during the pause.
func (containerdRuntime *ContainerdRuntime) logOtherVariantSkipped(variant egressPlace, instanceID string) {
	logging.Default().Info("the iptables variant not in use is skipped", "variant", string(variant),
		"instance", instanceID, "chain", containerdRuntime.chainOfInstance(instanceID))
}

// logOtherVariantFailure names the variant, the instance, its chain and the cause; nothing without a cause.
func (containerdRuntime *ContainerdRuntime) logOtherVariantFailure(variant egressPlace, instanceID string,
	cause error) {
	if cause == nil {
		return
	}
	logging.Default().Warn("rules in the iptables variant not in use are not removed, they are looked for again when the instance "+
		"starts or stops here",
		"variant", string(variant), "instance", instanceID,
		"chain", containerdRuntime.chainOfInstance(instanceID), "error", cause.Error())
}
