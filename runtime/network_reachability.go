// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_reachability.go proves, after an instance got its address back, that the new container's network
// answers its node at that address, before any process is started there (M367 D2 to D5).
package runtime

import (
	"context"
	"errors"
	"net"
	"strconv"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
)

const (
	// reachabilityCheckTimeout bounds all attempts of one check together.
	reachabilityCheckTimeout = 3 * time.Second

	// reachabilityAttemptTimeout bounds one connect; a new one sends a new request at once.
	reachabilityAttemptTimeout = 500 * time.Millisecond

	// reachabilityRetryPause is between two attempts, for errors that come back at once.
	reachabilityRetryPause = 100 * time.Millisecond

	// reachabilityProbePort is one that nobody listens on, so that the namespace's kernel refuses the connect.
	reachabilityProbePort = 1
)

// unansweredAddressError means that nothing showed the container to be reachable at its address.
type unansweredAddressError struct {
	address string // address is the instance's.
}

// Error names the address.
func (unanswered *unansweredAddressError) Error() string {
	return "the container's network does not answer at " + unanswered.address + " from this node"
}

// confirmReachable forgets the node's old MAC for the address and connects to it until it answers or the time
// is over. Without an answer the start waits. No lock is held here.
func (containerdRuntime *ContainerdRuntime) confirmReachable(ctx context.Context, instanceID string, address string) error {
	if neighbourError := containerdRuntime.host.deleteNeighbour(ctx, address); neighbourError != nil {
		logging.Default().Warn("the node's neighbour entry is not removed", "instance", instanceID,
			"address", address, "error", neighbourError.Error())
	}
	checkContext, cancelCheck := context.WithTimeout(ctx, containerdRuntime.reachabilityTimeout)
	defer cancelCheck()
	var dialError error
	for checkContext.Err() == nil {
		if dialError = containerdRuntime.host.dialContainer(checkContext, address); addressAnswered(dialError) {
			return nil
		}
		select {
		case <-checkContext.Done():
		case <-time.After(reachabilityRetryPause):
		}
	}
	logging.Default().Warn("the container does not answer, its process is not started", "instance", instanceID,
		"address", address, "error", errors.Join(dialError, checkContext.Err()).Error())
	return networkWaitError(instanceID, &unansweredAddressError{address: address})
}

// addressAnswered reports whether the result of a connect shows that something at the address answered.
// A connect that was accepted or refused is an answer; every other error says nothing.
func addressAnswered(dialError error) bool {
	return dialError == nil || errors.Is(dialError, syscall.ECONNREFUSED)
}

// dialContainerAddress connects from this node to the probe port at the address.
func dialContainerAddress(ctx context.Context, address string) error {
	dialer := net.Dialer{Timeout: reachabilityAttemptTimeout}
	connection, dialError := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(reachabilityProbePort)))
	if dialError != nil {
		return dialError
	}
	return connection.Close()
}
