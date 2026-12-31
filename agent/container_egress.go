// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_egress.go keeps the node's egress rule in a loop of its own, reports why it cannot and removes it
// at an orderly stop (M376).
package agent

import (
	"context"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// egressCheckInterval is the time between two checks of the egress rule.
	egressCheckInterval = 1 * time.Second

	// egressReportLimit bounds the reading and writing of the report: a store that does not answer must not
	// slow the checks down.
	egressReportLimit = 1 * time.Second
)

// containerEgressKeeper returns the keeper of the runtime's egress rule, nil without a container network.
func (nodeAgent *Agent) containerEgressKeeper() *runtime.EgressKeeper {
	provider, keeps := nodeAgent.runtime.(runtime.ContainerEgressProvider)
	if !keeps {
		return nil
	}
	return provider.ContainerEgress()
}

// startEgressLoop starts the checks of the egress rule, at once and then at its interval, and returns the
// channel that is closed when they have ended. A runtime without a container network has none.
func (nodeAgent *Agent) startEgressLoop(ctx context.Context) <-chan struct{} {
	ended := make(chan struct{})
	egressKeeper := nodeAgent.containerEgressKeeper()
	if egressKeeper == nil {
		close(ended)
		return ended
	}
	go func() {
		defer close(ended)
		ticker := time.NewTicker(nodeAgent.egressCheckInterval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			nodeAgent.keepContainerEgress(ctx, egressKeeper)
			select {
			case <-ctx.Done():
			case <-ticker.C:
			}
		}
	}()
	return ended
}

// keepContainerEgress makes the egress rule right, logs a change of what is wrong and publishes it. It does not
// take part in the readiness that init steps wait for (M376 D6).
func (nodeAgent *Agent) keepContainerEgress(ctx context.Context, egressKeeper *runtime.EgressKeeper) {
	restored, ensureError := egressKeeper.Ensure(ctx)
	if ctx.Err() != nil {
		return // cut off by the stop: nothing is known
	}
	if restored {
		logging.Default().Info("container egress rule restored", "agent", nodeAgent.nodeID)
	}
	reason := ""
	if ensureError != nil {
		reason = networkFailureReason(ensureError)
	}
	nodeAgent.noteEgressReason(reason)
	nodeAgent.publishEgressProblem(ctx)
}

// noteEgressReason logs a new reason once, and once that the problem is over.
func (nodeAgent *Agent) noteEgressReason(reason string) {
	if reason == nodeAgent.egressProblem.Reason {
		return
	}
	if reason == "" {
		logging.Default().Info("container egress rule is right again", "agent", nodeAgent.nodeID)
		nodeAgent.egressProblem = types.ContainerEgressProblem{}
		return
	}
	logging.Default().Warn("containers may have no way out of the cluster", "agent", nodeAgent.nodeID, "reason", reason)
	nodeAgent.egressProblem = types.ContainerEgressProblem{Reason: reason, Since: time.Now().UTC()}
}

// publishEgressProblem stores the current problem, or removes the fact without one. An earlier process's time is
// kept for the same reason; a failed write is repeated on the next pass.
func (nodeAgent *Agent) publishEgressProblem(ctx context.Context) {
	ctx, cancelReport := context.WithTimeout(ctx, egressReportLimit)
	defer cancelReport()
	loaded := nodeAgent.egressFact.load(func() (*store.Fact, error) {
		return nodeAgent.store.Get(ctx, types.KeyObservedNodeContainerEgress(nodeAgent.nodeID))
	})
	if !loaded {
		return
	}
	var wanted []byte
	if nodeAgent.egressProblem.Reason != "" {
		stored, decoded := types.DecodeContainerEgressProblem(nodeAgent.egressFact.stored)
		if decoded && stored.Reason == nodeAgent.egressProblem.Reason {
			nodeAgent.egressProblem.Since = stored.Since
		}
		wanted = nodeAgent.egressProblem.Encode()
	}
	writeError := nodeAgent.egressFact.converge(wanted,
		func(value []byte) error {
			_, putError := nodeAgent.store.Put(ctx, types.KeyObservedNodeContainerEgress(nodeAgent.nodeID), value)
			return putError
		},
		func() error {
			return nodeAgent.store.Delete(ctx, types.KeyObservedNodeContainerEgress(nodeAgent.nodeID))
		})
	if writeError != nil {
		logging.Default().Debug("failed to publish the container egress problem", "agent", nodeAgent.nodeID,
			"error", writeError.Error())
	}
}

// removeContainerEgress removes the egress rule when the runtime confirms that no container is left. Otherwise
// it stays: it matches only the node's subnet, and the next agent corrects it.
func (nodeAgent *Agent) removeContainerEgress(ctx context.Context) {
	egressKeeper := nodeAgent.containerEgressKeeper()
	if egressKeeper == nil {
		return
	}
	statuses, listError := nodeAgent.runtime.List(ctx)
	if listError != nil || len(statuses) > 0 {
		logging.Default().Warn("the container egress rule stays: containers are left or cannot be listed",
			"agent", nodeAgent.nodeID)
		return
	}
	if removeError := egressKeeper.Remove(ctx); removeError != nil {
		logging.Default().Error("failed to remove the container egress rule", "agent", nodeAgent.nodeID,
			"error", removeError.Error())
	}
}
