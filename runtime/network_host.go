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

// firewallTool is a program that holds the masquerade rules.
type firewallTool string

// The two tools the CNI plugins write rules with (D10).
const (
	iptablesTool firewallTool = "iptables" // iptablesTool holds rules in the nat table.
	nftablesTool firewallTool = "nft"      // nftablesTool holds them in the plugins' own table.
)

// networkHost is the machine a container's network lives on.
type networkHost struct {
	recordDirectory      string // recordDirectory holds CCattler's network records.
	lockDirectory        string // lockDirectory holds the lock that keeps starts and releases apart.
	reservationDirectory string // reservationDirectory holds one directory of address reservations per network.
	attachmentDirectory  string // attachmentDirectory holds the CNI library's stored attachments.
	namespaceDirectory   string // namespaceDirectory holds the named network namespaces.

	createNamespace     func(path string) error         // createNamespace creates a namespace at path.
	removeNamespace     func(path string) error         // removeNamespace unmounts and removes it.
	namespaceHasProcess func(path string) (bool, error) // namespaceHasProcess asks the kernel who lives in it.
	// runFirewall runs a firewall tool, iptables on the nat table. A tool that is not installed is exec.ErrNotFound.
	runFirewall func(ctx context.Context, tool firewallTool, args ...string) (string, error)
	// dialContainer connects from the node to the probe port at a container's address; nil means connected.
	dialContainer   func(ctx context.Context, address string) error
	deleteNeighbour func(ctx context.Context, address string) error // deleteNeighbour forgets the node's MAC for it.
	now             func() time.Time                                // now is the clock.
	startDirectory  string                                          // startDirectory holds the marks of containers not started yet (M374).
	leftovers       leftoverHost                                    // leftovers is what an interrupted start can leave behind.
	// lockStart takes a lock of the starts in the lock directory, waiting as long as ctx lasts.
	lockStart func(ctx context.Context, directory string, name string, exclusive bool) (func(), error)
	// writeMark writes a start mark so that it has reached the disk; syncDirectory makes its removal do so.
	writeMark     func(path string, content []byte) error
	syncDirectory func(path string) error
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
		runFirewall:          runFirewallTool,
		dialContainer:        dialContainerAddress,
		deleteNeighbour:      deleteBridgeNeighbour,
		now:                  time.Now,
		startDirectory:       startMarkDirectory,
		leftovers:            newMachineLeftoverHost(),
		lockStart:            lockMachineFile,
		writeMark:            writeFileDurably,
		syncDirectory:        syncPath,
	}
}

// runFirewallTool runs the tool with the arguments, iptables as "iptables -w -t nat" as the CNI plugins do.
func runFirewallTool(ctx context.Context, tool firewallTool, args ...string) (string, error) {
	if tool == iptablesTool {
		args = append([]string{"-w", "-t", "nat"}, args...)
	}
	command := exec.CommandContext(ctx, string(tool), args...) //nolint:gosec // two fixed programs; rule fields come from validated IDs
	var errorOutput strings.Builder
	command.Stderr = &errorOutput
	output, runError := command.Output()
	if runError != nil {
		return "", fmt.Errorf("%s %s: %w: %s", tool, strings.Join(args, " "), runError, strings.TrimSpace(errorOutput.String()))
	}
	return string(output), nil
}
