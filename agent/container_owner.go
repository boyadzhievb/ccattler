// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_owner.go gives a runtime that acts only on its own containers the node's owner ID, which is
// created once and kept in observed/node/{node}/container_owner (M358).
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// containerOwnerIDBytes is the length of an owner ID: 128 random bits.
const containerOwnerIDBytes = 16

// ClaimContainerOwner gives the runtime the node's owner ID. A failure is retried by the next call; one that
// is runtime.ErrContainerOwnerHeld means that another process runs this node's containers.
func (nodeAgent *Agent) ClaimContainerOwner(ctx context.Context) error {
	scopedRuntime, isScoped := nodeAgent.runtime.(runtime.OwnerScoped)
	if !isScoped || nodeAgent.containerOwnerClaimed {
		return nil
	}
	ownerID, readError := nodeAgent.ensureContainerOwnerID(ctx)
	if readError != nil {
		return fmt.Errorf("container owner of node %s: %w", nodeAgent.nodeID, readError)
	}
	if claimError := scopedRuntime.ClaimOwner(ownerID); claimError != nil {
		return fmt.Errorf("container owner of node %s: %w", nodeAgent.nodeID, claimError)
	}
	nodeAgent.containerOwnerClaimed = true
	return nil
}

// ensureContainerOwnerID returns the node's stored owner ID, creating it when there is none.
func (nodeAgent *Agent) ensureContainerOwnerID(ctx context.Context) (string, error) {
	key := types.KeyObservedNodeContainerOwner(nodeAgent.nodeID)
	fact, readError := nodeAgent.store.Get(ctx, key)
	if errors.Is(readError, store.ErrKeyNotFound) {
		random := make([]byte, containerOwnerIDBytes)
		if _, randomError := rand.Read(random); randomError != nil {
			return "", randomError
		}
		create := store.Op{Type: store.OpPut, Key: key, Value: []byte(hex.EncodeToString(random))}
		if _, createError := nodeAgent.store.Transaction(ctx, []store.Compare{{Key: key}}, []store.Op{create}, nil); createError != nil {
			return "", createError
		}
		fact, readError = nodeAgent.store.Get(ctx, key)
	}
	if readError != nil {
		return "", readError
	}
	return string(fact.Value), nil
}
