// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_host.go is the machine as a container's network sees it (M360): where its resources are on disk, how
// namespaces and NAT rules are reached. Unit tests give it directories of their own and stand-ins.
package runtime

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	// networkReleaseTimeout bounds the release of one container's network, and a start's wait for one.
	networkReleaseTimeout = 15 * time.Second

	// networkRecordDirectory holds the records of what CCattler creates in the network (M360 D1).
	networkRecordDirectory = "/var/lib/ccattler/network"

	// cniReservationDirectory holds the address reservations of every network, one directory each.
	cniReservationDirectory = "/var/lib/cni/networks"

	// cniAttachmentDirectory holds the CNI library's stored attachments.
	cniAttachmentDirectory = "/var/lib/cni/results"
)

// networkHost is the machine a container's network lives on.
type networkHost struct {
	recordDirectory      string // recordDirectory holds CCattler's network records.
	lockDirectory        string // lockDirectory holds the lock that keeps starts and releases apart.
	reservationDirectory string // reservationDirectory holds one directory of address reservations per network.
	attachmentDirectory  string // attachmentDirectory holds the CNI library's stored attachments.
	namespaceDirectory   string // namespaceDirectory holds the named network namespaces.

	createNamespace     func(path string) error                                   // createNamespace creates a namespace at path.
	removeNamespace     func(path string) error                                   // removeNamespace unmounts and removes it.
	namespaceHasProcess func(path string) (bool, error)                           // namespaceHasProcess asks the kernel who lives in it.
	runNAT              func(ctx context.Context, args ...string) (string, error) // runNAT runs iptables on the nat table.
	now                 func() time.Time                                          // now is the clock.
}

// newMachineNetworkHost returns the machine this process runs on.
func newMachineNetworkHost() networkHost {
	return networkHost{
		recordDirectory:      networkRecordDirectory,
		lockDirectory:        rootLockDirectory,
		reservationDirectory: cniReservationDirectory,
		attachmentDirectory:  cniAttachmentDirectory,
		namespaceDirectory:   netnsBaseDirectory,
		createNamespace:      createNetworkNamespace,
		removeNamespace:      deleteNetworkNamespace,
		namespaceHasProcess:  namespaceHasProcess,
		runNAT:               runNATCommand,
		now:                  time.Now,
	}
}

// runNATCommand runs "iptables -w -t nat" with the arguments, as the CNI plugins do.
func runNATCommand(ctx context.Context, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "iptables", append([]string{"-w", "-t", "nat"}, args...)...) //nolint:gosec // fixed table; rule fields come from validated IDs
	var errorOutput strings.Builder
	command.Stderr = &errorOutput
	output, runError := command.Output()
	if runError != nil {
		return "", fmt.Errorf("iptables %s: %w: %s", strings.Join(args, " "), runError, strings.TrimSpace(errorOutput.String()))
	}
	return string(output), nil
}
