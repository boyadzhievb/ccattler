// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_release.go releases what an instance holds in the network, only with proof that a record of CCattler
// names it and that no container and no process uses it (M360 D3 to D5). What the machine shows decides.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// releaseExtent says how much of an instance's network a release takes (D12).
type releaseExtent int

// The two extents.
const (
	releaseNetworkOnly releaseExtent = iota // releaseNetworkOnly keeps the record and the address reservation.
	releaseEverything                       // releaseEverything is for an instance that is not placed here any more.
)

// errContainerExists means a container of the ID, or one using its namespace, exists: nothing is a leftover.
var errContainerExists = errors.New("a container of this ID or using its network namespace exists")

// errStillNeeded means the facts no longer show that the instance will not run again.
var errStillNeeded = errors.New("the instance may run again: its network and address are kept")

// unprovenNetworkError means that no record shows the resources to be CCattler's.
type unprovenNetworkError struct {
	leftovers []types.NetworkLeftover // leftovers are the resources that are kept.
}

// Error names the kept paths.
func (unproven *unprovenNetworkError) Error() string {
	paths := make([]string, len(unproven.leftovers))
	for index, leftover := range unproven.leftovers {
		paths[index] = leftover.Path
	}
	return "no record shows that CCattler created " + strings.Join(paths, ", ") + "; it is kept"
}

// unprovenLeftovers describes resources that nothing proves to be CCattler's.
func unprovenLeftovers(instanceID string, resources *networkResources) []types.NetworkLeftover {
	var leftovers []types.NetworkLeftover
	for _, path := range resources.paths() {
		leftovers = append(leftovers, types.NetworkLeftover{Name: instanceID, Path: path,
			Reason: "no record shows that CCattler created it"})
	}
	return leftovers
}

// releaseNetwork ensures that no namespace, interface, NAT rule or attachment of the instance is left,
// whichever agent process created it. Its address stays reserved.
func (containerdRuntime *ContainerdRuntime) releaseNetwork(ctx context.Context, instanceID string) error {
	return containerdRuntime.releaseExtentOf(ctx, instanceID, releaseNetworkOnly)
}

// releaseExtentOf releases to the extent. It does nothing when the machine has nothing to release, and tries
// nothing while the sweeper defers it. The outcome is remembered for the sweep.
func (containerdRuntime *ContainerdRuntime) releaseExtentOf(ctx context.Context, instanceID string, extent releaseExtent) error {
	if containerdRuntime.networkName == "" || !InstanceIDPattern.MatchString(instanceID) {
		return nil
	}
	if containerdRuntime.creationPending(instanceID) {
		return errNamespaceCreationPending
	}
	inventory, releaseError := containerdRuntime.readNetworkResources()
	// The variant not in use is read before any lock and outside the release's time (M376); only with a record.
	var other otherVariantEntries
	otherHolds := false
	if releaseError == nil && inventory.byID[instanceID] != nil && inventory.byID[instanceID].owned() {
		other, otherHolds = containerdRuntime.otherVariantHolds(ctx, instanceID)
	}
	started := time.Now() // before the time limit starts: a release that hangs is charged at least all of it
	releaseContext, cancelRelease := context.WithTimeout(ctx, containerdRuntime.releaseTimeout)
	defer cancelRelease()
	// The first look was without the lock and without asking containerd: most IDs have nothing.
	pending := releaseError == nil && inventory.byID[instanceID] != nil &&
		(extent == releaseEverything || !containerdRuntime.settled(releaseContext, instanceID, inventory.byID[instanceID]))
	if releaseError == nil && !pending && otherHolds { // nothing else is left of a network-only release
		cleanupError := containerdRuntime.clearReleasedUnderLock(releaseContext, instanceID)
		containerdRuntime.logOtherVariantFailure(other.variant, instanceID, cleanupError)
	}
	if pending {
		sweeper := &containerdRuntime.sweeper
		if deferred := sweeper.admitRelease(instanceID, containerdRuntime.host.now(), containerdRuntime.releaseBudget); deferred != nil {
			return deferred
		}
		switch releaseError = containerdRuntime.releaseUnderLock(releaseContext, instanceID, extent, otherHolds); {
		case errors.Is(releaseError, errStillNeeded):
			sweeper.startOver(instanceID)
		case releaseError != nil:
			sweeper.charge(time.Since(started), containerdRuntime.host.now())
		}
	}
	containerdRuntime.sweeper.note(instanceID, releaseError, containerdRuntime.host.now())
	return releaseError
}

// keptOnly reports whether nothing but the record and the reservation of its address is left.
func (containerdRuntime *ContainerdRuntime) keptOnly(resources *networkResources) bool {
	if !resources.recorded || resources.address == "" || resources.namespacePath != "" || resources.attachmentPath != "" {
		return false
	}
	kept := containerdRuntime.reservationPath(resources.address)
	return !slices.ContainsFunc(resources.reservations, func(path string) bool { return path != kept })
}

// settled reports whether a network release has nothing to do: only the address is kept and no NAT rule is left.
func (containerdRuntime *ContainerdRuntime) settled(ctx context.Context, instanceID string, resources *networkResources) bool {
	if !containerdRuntime.keptOnly(resources) {
		return false
	}
	own, natError := containerdRuntime.readOwnNATEntries(ctx, instanceID)
	return natError == nil && own.count() == 0 && own.chain == ""
}

// withReleaseProof runs the act while no start creates network resources or takes an address (D7, D12), after
// proving that a record names what there is of the ID and that nothing uses it; both locks together are waited
// for at most lockWait. Without anything named after the ID the act does not run.
func (containerdRuntime *ContainerdRuntime) withReleaseProof(ctx context.Context, instanceID string,
	lockWait time.Duration, act func(*networkResources) error) error {
	lockContext, cancelLockWait := context.WithTimeout(ctx, lockWait) // the proofs and the act keep ctx
	defer cancelLockWait()
	unlock, lockError := lockNetwork(lockContext, containerdRuntime.host.lockDirectory, true)
	if lockError != nil {
		return lockError
	}
	defer unlock()
	unlockAddresses, lockError := containerdRuntime.lockAddresses(lockContext)
	if lockError != nil {
		return lockError
	}
	defer unlockAddresses()
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return readError
	}
	resources := inventory.byID[instanceID]
	if resources == nil {
		return nil
	}
	if resources.damagedRecord != "" {
		return &damagedRecordError{path: resources.damagedRecord} // nothing of the ID is touched
	}
	absenceError := containerdRuntime.proveAbsence(ctx, instanceID, resources)
	if !resources.owned() && !errors.Is(absenceError, errContainerExists) {
		return &unprovenNetworkError{leftovers: unprovenLeftovers(instanceID, resources)}
	}
	if absenceError != nil {
		return absenceError
	}
	return act(resources)
}

// releaseUnderLock releases to the extent what the proofs allow; with clearOther, the variant of iptables not
// in use afterwards, under the same locks.
func (containerdRuntime *ContainerdRuntime) releaseUnderLock(ctx context.Context, instanceID string,
	extent releaseExtent, clearOther bool) error {
	release := func(resources *networkResources) error {
		return containerdRuntime.releaseProven(ctx, instanceID, resources, extent, clearOther)
	}
	return containerdRuntime.withReleaseProof(ctx, instanceID, containerdRuntime.releaseTimeout, release)
}

// releaseProven releases resources that are proven to be CCattler's and unused. The caller holds the locks.
func (containerdRuntime *ContainerdRuntime) releaseProven(ctx context.Context, instanceID string,
	resources *networkResources, extent releaseExtent, clearOther bool) error {
	if recordError := containerdRuntime.keepProof(instanceID, resources, extent); recordError != nil {
		return recordError
	}
	// Last before anything that drops the reservation: no lock is waited for after this.
	if extent == releaseEverything && !resources.neverRan && !containerdRuntime.stillFinished(ctx, instanceID) {
		return errStillNeeded
	}
	if removalError := containerdRuntime.removeResources(ctx, instanceID, resources, extent); removalError != nil {
		return &failedRemovalError{cause: removalError}
	}
	if clearOther {
		containerdRuntime.clearOtherVariant(ctx, instanceID) // logs only (M376)
	}
	return nil
}

// keepProof records the instance before anything is removed: the plugin's delete also removes the stored
// attachment and the reservation. An earlier version's one address is taken over into the record.
func (containerdRuntime *ContainerdRuntime) keepProof(instanceID string, resources *networkResources, extent releaseExtent) error {
	takeOver := ""
	if resources.address == "" && len(resources.reservations) == 1 {
		takeOver = filepath.Base(resources.reservations[0])
		resources.address = takeOver
	}
	if resources.address == "" && len(resources.reservations) > 1 && extent == releaseNetworkOnly {
		return &addressError{reason: "more than one address claims to be its own: " + strings.Join(resources.reservations, " ")}
	}
	if resources.recorded && takeOver == "" {
		return nil
	}
	return containerdRuntime.writeNetworkRecord(instanceID, recordedAddress{Address: takeOver})
}

// proveAbsence succeeds only when a complete reading of containerd shows no container of the ID and none using
// its namespace, and no process lives in it (D4).
func (containerdRuntime *ContainerdRuntime) proveAbsence(ctx context.Context, instanceID string, resources *networkResources) error {
	reports, readError := containerdRuntime.readEveryContainer(ctx)
	if readError != nil {
		return readError
	}
	for _, report := range reports {
		if isContainerOf(report, instanceID) || (report.NetworkNamespacePath != "" &&
			containerdRuntime.isNamespaceOf(report.NetworkNamespacePath, instanceID)) {
			return fmt.Errorf("%w: %s", errContainerExists, report.DisplayName())
		}
	}
	// The record is the proof a marked leftover is judged by: it stays as long as runc has its state (M374).
	if mark, marked, _ := containerdRuntime.readStartMark(instanceID); marked {
		state, stateError := containerdRuntime.readLeftoverState(ctx, mark.ContainerName)
		if stateError != nil {
			return stateError
		}
		if state.recorded {
			return fmt.Errorf("%w: an interrupted start left %s", errContainerExists, mark.ContainerName)
		}
	}
	if resources.namespacePath == "" {
		return nil
	}
	inUse, processError := containerdRuntime.host.namespaceHasProcess(resources.namespacePath)
	if processError != nil {
		return fmt.Errorf("whether a process uses %s is unknown: %w", resources.namespacePath, processError)
	}
	if inUse {
		return fmt.Errorf("a process still lives in %s", resources.namespacePath)
	}
	return nil
}

// readEveryContainer is the machine-wide reading; one container that cannot be read makes it incomplete.
func (containerdRuntime *ContainerdRuntime) readEveryContainer(ctx context.Context) ([]ContainerMounts, error) {
	reports, readError := containerdRuntime.readContainerdMounts(ctx)
	if readError != nil {
		return nil, fmt.Errorf("whether a container exists is unknown: %w", readError)
	}
	return reports, unreadableReport(reports)
}

// unreadableReport is the error of a reading in which a container cannot be read.
func unreadableReport(reports []ContainerMounts) error {
	for _, report := range reports {
		if report.Unreadable {
			return fmt.Errorf("whether a container exists is unknown: %s cannot be read", report.DisplayName())
		}
	}
	return nil
}

// holderNames are the names under which a container can hold network resources. One whose instance is
// established is only that instance's (D14); else its label, name and the forms of cca-{id} and nerdctl count.
func holderNames(report ContainerMounts) []string {
	if report.InstanceID != "" {
		return []string{report.InstanceID}
	}
	return []string{report.LabelledInstanceID, report.ContainerName,
		strings.TrimPrefix(report.ContainerName, namespaceNamePrefix), report.Namespace + "-" + report.ContainerName}
}

// removeResources runs the plugins' delete while the namespace exists, removes the namespace and the NAT rules
// left, puts a kept address's reservation back, and judges by what remains, never by the plugins' answer.
func (containerdRuntime *ContainerdRuntime) removeResources(ctx context.Context, instanceID string,
	resources *networkResources, extent releaseExtent) error {
	var pluginError error
	if len(resources.paths()) > 0 {
		pluginError = containerdRuntime.deleteThroughPlugin(ctx, instanceID)
	}
	var namespaceError error
	if resources.namespacePath != "" {
		namespaceError = containerdRuntime.host.removeNamespace(resources.namespacePath)
	}
	natError := containerdRuntime.removeSurvivingNATRules(ctx, instanceID)
	if pluginError != nil {
		logging.Default().Warn("the network plugin's delete reported an error", "instance", instanceID, "error", pluginError.Error())
	}
	var reservationError error
	if extent == releaseNetworkOnly {
		reservationError = containerdRuntime.restoreReservations()
	} else if resources.address != "" {
		// The plugin cannot find a destroyed reservation by its holder.
		path := containerdRuntime.reservationPath(resources.address)
		holder, exists, readError := reservationHolder(path)
		reservationError = readError
		if exists && holder == "" && slices.Contains(resources.reservations, path) {
			reservationError = removeFile(path)
		}
	}
	verifyError := errors.Join(reservationError, containerdRuntime.confirmReleased(ctx, instanceID, extent))
	if verifyError != nil {
		return fmt.Errorf("network not released: %w", errors.Join(verifyError, pluginError, namespaceError, natError))
	}
	return nil
}

// deleteThroughPlugin asks the plugins to delete the instance's network; also with a namespace that is gone.
func (containerdRuntime *ContainerdRuntime) deleteThroughPlugin(ctx context.Context, instanceID string) error {
	if initError := containerdRuntime.ensureCNIInitialized(); initError != nil {
		return initError
	}
	return containerdRuntime.cniNetwork.Remove(ctx, instanceID, containerdRuntime.namespacePath(instanceID))
}

// confirmReleased reads again: no namespace, NAT rule or chain may be left, and no reservation but the kept one.
// Then the stored attachment is removed, and the record when no address is kept.
func (containerdRuntime *ContainerdRuntime) confirmReleased(ctx context.Context, instanceID string, extent releaseExtent) error {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return readError
	}
	resources := inventory.of(instanceID)
	keep := extent == releaseNetworkOnly && resources.address != ""
	left := slices.DeleteFunc(slices.Clone(resources.reservations), func(path string) bool {
		return keep && path == containerdRuntime.reservationPath(resources.address)
	})
	if resources.namespacePath != "" || len(left) > 0 {
		return fmt.Errorf("left: %s %s", resources.namespacePath, strings.Join(left, " "))
	}
	own, natError := containerdRuntime.readOwnNATEntries(ctx, instanceID)
	if natError != nil {
		return natError
	}
	if own.count() > 0 || own.chain != "" {
		return fmt.Errorf("left: %d NAT rules and chain %q", own.count(), own.chain)
	}
	if resources.attachmentPath != "" {
		if removeError := removeFile(resources.attachmentPath); removeError != nil {
			return removeError
		}
	}
	if keep {
		return nil
	}
	return removeFile(containerdRuntime.recordPath(instanceID))
}

// isContainerOf reports whether the container may be the instance's.
func isContainerOf(report ContainerMounts, instanceID string) bool {
	return slices.Contains(holderNames(report), instanceID)
}
