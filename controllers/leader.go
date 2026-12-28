// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

// LeaderElection implements leader election for multi-node control planes.
// Only the current leader runs controllers; standby nodes continuously
// attempt to acquire leadership when it expires. Leadership is maintained
// by periodically renewing a lease key in the fact store.
type LeaderElection struct {
	// nodeID identifies this control-plane node.
	nodeID string
	// factStore is the shared state store used for the lease key.
	factStore store.StateStore
	// leaseDuration is how long a lease is valid before it must be renewed.
	leaseDuration time.Duration
	// renewInterval is how often the leader refreshes its lease.
	renewInterval time.Duration
	// isLeader tracks whether this node currently holds the lease.
	isLeader bool
	// lastSuccessfulRenewal is the time written into the lease by the last successful acquire or renewal.
	lastSuccessfulRenewal time.Time
	// onAcquired is called when this node becomes the leader.
	onAcquired func()
	// onLost is called when this node loses leadership.
	onLost func()
	// onStopping ends the leader's work when the server stops and reports whether it ended in time.
	onStopping func(stopWait time.Duration) bool
	// olderServers names the servers that hold this node back from taking the leadership.
	olderServers func(ctx context.Context) ([]string, error)
	// heldBackReason is why the leadership was last not taken, "" when nothing held it back.
	heldBackReason string
	// controllerStopTimeout is the longest a stopping leader waits for its controllers.
	controllerStopTimeout time.Duration
	// expirySafetyMargin is how long before the lease can expire that wait ends at the latest.
	expirySafetyMargin time.Duration
	// releaseTimeout bounds the removal of the lease when the server stops.
	releaseTimeout time.Duration
	mutex          sync.Mutex
}

// ErrControllersStillRunning is Run's result when the controllers did not end before the stop
// wait did: the lease is kept, and the process has to end before it can expire (M377).
var ErrControllersStillRunning = errors.New("controllers did not end in time; the leader lease is kept")

// LeaderElectionConfig holds settings for leader election.
type LeaderElectionConfig struct {
	// NodeID identifies this control-plane node.
	NodeID string
	// LeaseDuration is how long a lease is valid (default 15s).
	LeaseDuration time.Duration
	// RenewInterval is how often the leader renews (default 5s).
	RenewInterval time.Duration
	// OnAcquired is called when this node becomes leader.
	OnAcquired func()
	// OnLost is called when this node loses leadership.
	OnLost func()
	// OnStopping ends the leader's work within stopWait when Run's context ends, before the lease is
	// released, and reports whether it ended. Nil calls OnLost instead.
	OnStopping func(stopWait time.Duration) bool
	// OlderServers names the running servers of an earlier version; while there is one, or it cannot
	// be read, this node does not take the leadership (M370 D12). Nil holds nothing back.
	OlderServers func(ctx context.Context) ([]string, error)
}

const (
	// leaderLeaseKey is the fact store key used for the leader lease.
	leaderLeaseKey = "leader/controlplane"

	// leaderLeaseHolderKey stores the identity of the current leader.
	leaderLeaseHolderKey = "leader/controlplane/holder"

	// defaultLeaderLeaseDuration is how long a leader lease is valid before
	// it must be renewed. If the leader fails to renew within this window,
	// another node may acquire leadership.
	defaultLeaderLeaseDuration = 15 * time.Second

	// defaultLeaderLeaseRenewInterval is how often the current leader
	// refreshes its lease timestamp in the fact store.
	defaultLeaderLeaseRenewInterval = 5 * time.Second

	// leaseReleaseTimeout bounds the removal of the lease when the server stops.
	leaseReleaseTimeout = 5 * time.Second

	// leaseExpirySafetyMargin is how long before the lease can expire a stopping leader gives up
	// waiting for its controllers; it also covers clocks of two servers that differ (M377).
	leaseExpirySafetyMargin = 2 * time.Second
)

// NewLeaderElection creates a leader election instance for the given node.
func NewLeaderElection(factStore store.StateStore, config LeaderElectionConfig) *LeaderElection {
	leaseDuration := config.LeaseDuration
	if leaseDuration == 0 {
		leaseDuration = defaultLeaderLeaseDuration
	}
	renewInterval := config.RenewInterval
	if renewInterval == 0 {
		renewInterval = defaultLeaderLeaseRenewInterval
	}

	return &LeaderElection{
		nodeID:                config.NodeID,
		factStore:             factStore,
		leaseDuration:         leaseDuration,
		renewInterval:         renewInterval,
		onAcquired:            config.OnAcquired,
		onLost:                config.OnLost,
		onStopping:            config.OnStopping,
		olderServers:          config.OlderServers,
		controllerStopTimeout: stopControllersTimeout,
		expirySafetyMargin:    leaseExpirySafetyMargin,
		releaseTimeout:        leaseReleaseTimeout,
	}
}

// Run acquires or renews the lease until ctx is cancelled, then hands the leadership over.
// It returns ctx's error, or ErrControllersStillRunning when the lease had to be kept.
func (election *LeaderElection) Run(ctx context.Context) error {
	ticker := time.NewTicker(election.renewInterval)
	defer ticker.Stop()

	election.tryAcquireOrRenew(ctx)

	for {
		select {
		case <-ctx.Done():
			if handOverError := election.handOverLeadership(ctx); handOverError != nil {
				return handOverError
			}
			return ctx.Err()
		case <-ticker.C:
			election.tryAcquireOrRenew(ctx)
		}
	}
}

// IsLeader returns whether this node currently holds the leader lease.
func (election *LeaderElection) IsLeader() bool {
	election.mutex.Lock()
	defer election.mutex.Unlock()
	return election.isLeader
}

// CurrentLeader returns the node ID of the current leader, or empty string
// if no leader is elected.
func (election *LeaderElection) CurrentLeader(ctx context.Context) string {
	holderFact, err := election.factStore.Get(ctx, leaderLeaseHolderKey)
	if err != nil {
		return ""
	}
	return string(holderFact.Value)
}

// tryAcquireOrRenew attempts to acquire or renew the leader lease.
func (election *LeaderElection) tryAcquireOrRenew(ctx context.Context) {
	election.mutex.Lock()
	defer election.mutex.Unlock()

	now := time.Now() // taken before the transaction: the lease's age counts from what it says
	nowStr := formatLeaseTimestamp(now)

	if election.isLeader {
		election.renewLeaseWithCAS(ctx, now)
		return
	}

	if !election.mayTakeLeadership(ctx) {
		return
	}

	// Check if current lease has expired.
	leaseFact, err := election.factStore.Get(ctx, leaderLeaseKey)
	if err != nil {
		// No lease exists — try to acquire.
		election.acquireLease(ctx, now)
		return
	}

	leaseTimestamp := parseLeaseTimestamp(string(leaseFact.Value))
	leaseAge := now.Sub(leaseTimestamp)

	if leaseAge > election.leaseDuration {
		// Lease expired — try to acquire using compare-and-swap.
		ok, txnErr := election.factStore.Transaction(ctx,
			[]store.Compare{{Key: leaderLeaseKey, Revision: leaseFact.Revision}},
			[]store.Op{
				{Type: store.OpPut, Key: leaderLeaseKey, Value: []byte(nowStr)},
				{Type: store.OpPut, Key: leaderLeaseHolderKey, Value: []byte(election.nodeID)},
			},
			nil,
		)
		if txnErr != nil {
			return
		}
		if ok {
			election.becomeLeader(now, "acquired leadership (expired lease)")
		}
	}
}

// mayTakeLeadership reports whether no older server holds this node back, and logs each change
// of the reason once. A leader that already leads is not asked.
func (election *LeaderElection) mayTakeLeadership(ctx context.Context) bool {
	if election.olderServers == nil {
		return true
	}
	olderServerIDs, readError := election.olderServers(ctx)
	reason := ""
	switch {
	case readError != nil:
		reason = readError.Error()
	case len(olderServerIDs) > 0:
		reason = "servers of an earlier version run: " + strings.Join(olderServerIDs, ", ")
	}
	if reason != election.heldBackReason && reason != "" {
		logging.Default().Warn("not taking the leadership", "node", election.nodeID, "reason", reason)
	} else if reason != election.heldBackReason {
		logging.Default().Info("nothing holds the leadership back any more", "node", election.nodeID)
	}
	election.heldBackReason = reason
	return reason == ""
}

// becomeLeader records that the lease saying writtenAt is this node's and notifies the callback.
func (election *LeaderElection) becomeLeader(writtenAt time.Time, message string) {
	election.isLeader = true
	election.lastSuccessfulRenewal = writtenAt
	logging.Default().Info(message, "node", election.nodeID)
	if election.onAcquired != nil {
		election.onAcquired()
	}
}

// acquireLease writes the initial lease, saying writtenAt, when no lease exists.
func (election *LeaderElection) acquireLease(ctx context.Context, writtenAt time.Time) {
	ok, err := election.factStore.Transaction(ctx,
		[]store.Compare{{Key: leaderLeaseKey, Revision: 0}},
		[]store.Op{
			{Type: store.OpPut, Key: leaderLeaseKey, Value: []byte(formatLeaseTimestamp(writtenAt))},
			{Type: store.OpPut, Key: leaderLeaseHolderKey, Value: []byte(election.nodeID)},
		},
		nil,
	)
	if err != nil {
		logging.Default().Warn("leader election transaction failed", "node", election.nodeID, "error", err.Error())
		return
	}
	if ok {
		election.becomeLeader(writtenAt, "acquired leadership (new lease)")
	}
}

// renewLeaseWithCAS renews the leader lease using compare-and-swap to detect
// if another node has taken over. Transient etcd errors (timeouts, unavailable)
// do not immediately relinquish leadership — the node retains leadership as
// long as the time since the last successful renewal is within the lease
// duration. Only a confirmed holder change or exceeding the lease window
// triggers leadership loss.
func (election *LeaderElection) renewLeaseWithCAS(ctx context.Context, writtenAt time.Time) {
	holderFact, getErr := election.factStore.Get(ctx, leaderLeaseHolderKey)
	if getErr != nil {
		election.handleTransientRenewalFailure(ctx, "holder read failed")
		return
	}
	if string(holderFact.Value) != election.nodeID {
		election.relinquishLeadership("holder changed")
		return
	}
	renewed, txnErr := election.factStore.Transaction(ctx,
		[]store.Compare{{Key: leaderLeaseHolderKey, Revision: holderFact.Revision}},
		[]store.Op{{Type: store.OpPut, Key: leaderLeaseKey, Value: []byte(formatLeaseTimestamp(writtenAt))}},
		nil,
	)
	if txnErr != nil {
		election.handleTransientRenewalFailure(ctx, "CAS transaction error")
		return
	}
	if !renewed {
		election.relinquishLeadership("CAS failed")
		return
	}
	election.lastSuccessfulRenewal = writtenAt
}

// handleTransientRenewalFailure gives up the leadership if the last successful renewal is older
// than the lease duration, else keeps it. A failure because Run's ctx ended decides nothing:
// handOverLeadership does, within the time the lease still allows (M377).
func (election *LeaderElection) handleTransientRenewalFailure(ctx context.Context, reason string) {
	if ctx.Err() != nil {
		return
	}
	sinceLast := time.Since(election.lastSuccessfulRenewal)
	if sinceLast > election.leaseDuration {
		election.relinquishLeadership(fmt.Sprintf("%s (exceeded lease duration: %s since last renewal)", reason, sinceLast.Round(time.Second)))
		return
	}
	logging.Default().Warn("transient renewal failure, retaining leadership",
		"node", election.nodeID, "reason", reason,
		"since_last_renewal", sinceLast.Round(time.Second).String(),
		"lease_duration", election.leaseDuration.String())
}

// relinquishLeadership gives up the leader role and notifies the callback.
func (election *LeaderElection) relinquishLeadership(reason string) {
	election.isLeader = false
	logging.Default().Warn("lost leadership during renewal", "node", election.nodeID, "reason", reason)
	if election.onLost != nil {
		election.onLost()
	}
}

// handOverLeadership ends a stopping leader's work and then releases the lease. If the work did
// not end, the lease is kept and ErrControllersStillRunning is returned (M377).
func (election *LeaderElection) handOverLeadership(ctx context.Context) error {
	election.mutex.Lock()
	defer election.mutex.Unlock()

	if !election.isLeader {
		return nil
	}
	if !election.endLeaderWork() {
		logging.Default().Error("controllers did not end in time; leader lease kept", "node", election.nodeID)
		return ErrControllersStillRunning
	}
	election.releaseLease(ctx)
	election.isLeader = false
	return nil
}

// endLeaderWork stops what leadership started and reports whether it ended.
func (election *LeaderElection) endLeaderWork() bool {
	if election.onStopping != nil {
		return election.onStopping(election.controllerStopWait())
	}
	if election.onLost != nil {
		election.onLost()
	}
	return true
}

// controllerStopWait is how long a stopping leader may wait for its controllers: the stop timeout,
// but never into the safety margin before the lease can expire. Zero when no time is left.
func (election *LeaderElection) controllerStopWait() time.Duration {
	leaseExpiry := election.lastSuccessfulRenewal.Add(election.leaseDuration)
	untilMargin := time.Until(leaseExpiry) - election.expirySafetyMargin
	return max(0, min(election.controllerStopTimeout, untilMargin))
}

// releaseLease removes this node's lease. It has a context of its own, because the stop has
// cancelled ctx, and it never deletes another node's lease.
func (election *LeaderElection) releaseLease(ctx context.Context) {
	releaseContext, cancelRelease := context.WithTimeout(context.WithoutCancel(ctx), election.releaseTimeout)
	defer cancelRelease()

	holderFact, getError := election.factStore.Get(releaseContext, leaderLeaseHolderKey)
	switch {
	case errors.Is(getError, store.ErrKeyNotFound):
		logging.Default().Warn("leader lease already gone", "node", election.nodeID)
	case getError != nil:
		election.logReleaseFailure(getError)
	case string(holderFact.Value) != election.nodeID:
		logging.Default().Warn("leader lease not released: held by another server",
			"node", election.nodeID, "holder", string(holderFact.Value))
	default:
		election.deleteLease(releaseContext, holderFact.Revision)
	}
}

// deleteLease deletes the lease if the holder is still at holderRevision and logs the outcome.
func (election *LeaderElection) deleteLease(ctx context.Context, holderRevision int64) {
	deleted, transactionError := election.factStore.Transaction(ctx,
		[]store.Compare{{Key: leaderLeaseHolderKey, Revision: holderRevision}},
		[]store.Op{
			{Type: store.OpDelete, Key: leaderLeaseKey},
			{Type: store.OpDelete, Key: leaderLeaseHolderKey},
		},
		nil,
	)
	switch {
	case transactionError != nil:
		election.logReleaseFailure(transactionError)
	case !deleted:
		logging.Default().Warn("leader lease not released: it changed during the release",
			"node", election.nodeID, "holder", election.CurrentLeader(ctx))
	default:
		logging.Default().Info("released leadership", "node", election.nodeID)
	}
}

// logReleaseFailure logs why the lease could not be released; it then expires by itself.
func (election *LeaderElection) logReleaseFailure(releaseError error) {
	logging.Default().Error("failed to release leader lease", "node", election.nodeID, "error", releaseError.Error())
}

// formatLeaseTimestamp writes a time as the lease value, a millisecond Unix timestamp.
func formatLeaseTimestamp(writtenAt time.Time) string {
	return strconv.FormatInt(writtenAt.UnixMilli(), 10)
}

// parseLeaseTimestamp parses a millisecond Unix timestamp string.
func parseLeaseTimestamp(value string) time.Time {
	var millis int64
	if _, scanErr := fmt.Sscanf(value, "%d", &millis); scanErr != nil {
		logging.Default().Warn("corrupt lease timestamp", "value", value)
	}
	return time.UnixMilli(millis)
}
