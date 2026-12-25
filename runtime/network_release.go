// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_release.go releases what an instance holds in the network, only with proof that a record of CCattler
// names it and that no container and no process uses it (M360 D3 to D5). What the machine shows decides.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// errContainerExists means a container of the ID, or one using its namespace, exists: nothing is a leftover.
var errContainerExists = errors.New("a container of this ID or using its network namespace exists")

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

// releaseNetwork ensures that nothing of the instance is left in the network, whichever agent process created
// it. It does nothing when the machine has nothing of the ID, and tries nothing while the sweeper defers it. The
// outcome is remembered for the sweep.
func (containerdRuntime *ContainerdRuntime) releaseNetwork(ctx context.Context, instanceID string) error {
	if containerdRuntime.networkName == "" || !InstanceIDPattern.MatchString(instanceID) {
		return nil
	}
	started := time.Now() // before the time limit starts: a release that hangs is charged at least all of it
	releaseContext, cancelRelease := context.WithTimeout(ctx, containerdRuntime.releaseTimeout)
	defer cancelRelease()
	// A first look without the lock and without asking containerd: most IDs have nothing.
	inventory, releaseError := containerdRuntime.readNetworkResources()
	if releaseError == nil && inventory.byID[instanceID] != nil {
		sweeper := &containerdRuntime.sweeper
		if deferred := sweeper.deferral(instanceID, containerdRuntime.host.now(), containerdRuntime.releaseBudget); deferred != nil {
			return deferred
		}
		if releaseError = containerdRuntime.releaseUnderLock(releaseContext, instanceID); releaseError != nil {
			sweeper.charge(time.Since(started), containerdRuntime.host.now())
		}
	}
	containerdRuntime.sweeper.note(instanceID, releaseError, containerdRuntime.host.now())
	return releaseError
}

// releaseUnderLock proves and releases while no start creates network resources (D7).
func (containerdRuntime *ContainerdRuntime) releaseUnderLock(ctx context.Context, instanceID string) error {
	unlock, lockError := lockNetwork(ctx, containerdRuntime.host.lockDirectory, true)
	if lockError != nil {
		return lockError
	}
	defer unlock()
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return readError
	}
	resources := inventory.byID[instanceID]
	if resources == nil {
		return nil
	}
	if !resources.owned() {
		return &unprovenNetworkError{leftovers: unprovenLeftovers(instanceID, resources)}
	}
	if absenceError := containerdRuntime.proveAbsence(ctx, instanceID, resources); absenceError != nil {
		return absenceError
	}
	// The plugin's delete also removes the stored attachment: the proof must survive a release that stops halfway.
	if !resources.recorded {
		if recordError := containerdRuntime.writeNetworkRecord(instanceID); recordError != nil {
			return recordError
		}
	}
	if removalError := containerdRuntime.removeResources(ctx, instanceID, resources); removalError != nil {
		return &failedRemovalError{cause: removalError}
	}
	return nil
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
	reports, readError := containerdRuntime.ContainerMounts(ctx)
	if readError != nil {
		return nil, fmt.Errorf("whether a container exists is unknown: %w", readError)
	}
	for _, report := range reports {
		if report.Unreadable {
			return nil, fmt.Errorf("whether a container exists is unknown: %s cannot be read", report.DisplayName())
		}
	}
	return reports, nil
}

// holderNames are the names under which a container can hold network resources: its ID, its label's, and the
// forms CCattler (cca-{id}) and nerdctl ({namespace}-{name}) give them.
func holderNames(report ContainerMounts) []string {
	return []string{report.InstanceID, report.LabelledInstanceID, report.ContainerName,
		strings.TrimPrefix(report.ContainerName, namespaceNamePrefix), report.Namespace + "-" + report.ContainerName}
}

// isContainerOf reports whether the container may be the instance's.
func isContainerOf(report ContainerMounts, instanceID string) bool {
	for _, name := range holderNames(report) {
		if name == instanceID {
			return true
		}
	}
	return false
}

// removeResources runs the plugins' delete while the namespace exists, removes the namespace and the NAT rules
// left, and judges by what remains, never by the plugins' answer.
func (containerdRuntime *ContainerdRuntime) removeResources(ctx context.Context, instanceID string, resources *networkResources) error {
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
	if verifyError := containerdRuntime.confirmReleased(ctx, instanceID); verifyError != nil {
		return fmt.Errorf("network not released: %w (%w)", verifyError, errors.Join(pluginError, namespaceError, natError))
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

// confirmReleased reads again: no namespace, reservation, NAT rule or chain may be left. Then the stored
// attachment and last the record are removed.
func (containerdRuntime *ContainerdRuntime) confirmReleased(ctx context.Context, instanceID string) error {
	inventory, readError := containerdRuntime.readNetworkResources()
	if readError != nil {
		return readError
	}
	resources := inventory.byID[instanceID]
	if resources != nil && (resources.namespacePath != "" || len(resources.reservations) > 0) {
		return fmt.Errorf("left: %s %s", resources.namespacePath, strings.Join(resources.reservations, " "))
	}
	own, natError := containerdRuntime.readOwnNATEntries(ctx, instanceID)
	if natError != nil {
		return natError
	}
	if len(own.rules) > 0 || own.chain != "" {
		return fmt.Errorf("left: %d NAT rules and chain %q", len(own.rules), own.chain)
	}
	if resources != nil && resources.attachmentPath != "" {
		if removeError := removeFile(resources.attachmentPath); removeError != nil {
			return removeError
		}
	}
	return removeFile(containerdRuntime.recordPath(instanceID))
}
