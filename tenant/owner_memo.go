// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// ServiceOwnerMemo remembers service owners for one read or one stream, so
// visibility needs no owner read per fact (M230 D12). Owners come from
// scanned owner facts, then from the resolver; a read error is never stored.
// Not safe for concurrent use: one request or one stream goroutine owns it.
type ServiceOwnerMemo struct {
	registry         *TenantRegistry   // registry resolves owners the memo does not hold
	ownerByService   map[string]string // ownerByService holds known owners ("" = platform-owned)
	isStreamMemo     bool              // isStreamMemo is true for a watch stream: only followed owners are kept
	followedPrefix   string            // followedPrefix is the stream's watch prefix; its owner events update the memo
	snapshotRevision int64             // snapshotRevision is the store revision of the followed owners' scan, 0 when none (M296 D4)
}

// NewServiceOwnerMemo returns a memo for one read (state request, audit
// query): every resolved owner is kept for the rest of the read.
func NewServiceOwnerMemo(factStore store.StateStore) *ServiceOwnerMemo {
	return &ServiceOwnerMemo{registry: NewTenantRegistry(factStore), ownerByService: make(map[string]string)}
}

// NewStreamServiceOwnerMemo returns a memo for one stream on watchPrefix,
// created after the watch is subscribed. It keeps an owner only when its owner
// key is under the prefix, so ObserveEvent sees every later change; those
// owners are read now, at snapshotRevision, other owners at each lookup. A
// failed read is returned.
func NewStreamServiceOwnerMemo(ctx context.Context, factStore store.StateStore, watchPrefix string) (*ServiceOwnerMemo, error) {
	ownerMemo := &ServiceOwnerMemo{registry: NewTenantRegistry(factStore), ownerByService: make(map[string]string),
		isStreamMemo: true, followedPrefix: watchPrefix}
	ownerScanPrefix, coversOwners := followedOwnerScanPrefix(watchPrefix)
	if !coversOwners {
		return ownerMemo, nil
	}
	scanResult, scanError := factStore.ScanWithRevision(ctx, ownerScanPrefix)
	if scanError != nil {
		return nil, fmt.Errorf("reading service owners for the stream: %w", scanError)
	}
	ownerMemo.RecordScannedFacts(ownerScanPrefix, scanResult.Facts)
	ownerMemo.snapshotRevision = scanResult.Revision
	return ownerMemo, nil
}

// followedOwnerScanPrefix returns the narrowest scan prefix holding every
// owner fact under watchPrefix, and false when the prefix holds none.
func followedOwnerScanPrefix(watchPrefix string) (string, bool) {
	if watchPrefixCoversServices := strings.HasPrefix(types.ScanDesiredServices, watchPrefix); watchPrefixCoversServices { //nolint:gocritic // the watch prefix is the prefix here (e.g. desired/)
		return types.ScanDesiredServices, true
	}
	return watchPrefix, strings.HasPrefix(watchPrefix, types.ScanDesiredServices)
}

// RecordScannedFacts fills the memo from the result of a scan of scanPrefix:
// each owner fact gives its service's owner, and a service seen in the result
// whose owner key lies under scanPrefix but is absent has no owner.
func (ownerMemo *ServiceOwnerMemo) RecordScannedFacts(scanPrefix string, scannedFacts []store.Fact) {
	maps.Copy(ownerMemo.ownerByService, ownersInScannedFacts(scanPrefix, scannedFacts))
}

// ObserveEvent updates the memo from a watch event on an owner fact: a put
// sets the owner, a delete makes the service platform-owned. Call it for
// every event, delivered or not, before filtering later events.
func (ownerMemo *ServiceOwnerMemo) ObserveEvent(event store.Event) {
	serviceName, fieldPath, isServiceKey := types.SplitServiceFactKey(event.Fact.Key, types.ScanDesiredServices)
	if !isServiceKey || fieldPath != ownerFieldPath || !ownerMemo.keepsOwnerOf(serviceName) {
		return
	}
	if event.Type == store.EventDelete {
		ownerMemo.ownerByService[serviceName] = ""
		return
	}
	ownerMemo.ownerByService[serviceName] = string(event.Fact.Value)
}

// OwnerOf returns the service's owner ("" = platform-owned) from the memo or
// the resolver; a read error is returned and not remembered.
func (ownerMemo *ServiceOwnerMemo) OwnerOf(ctx context.Context, serviceName string) (string, error) {
	if owner, known := ownerMemo.ownerByService[serviceName]; known {
		return owner, nil
	}
	owner, resolveError := ownerMemo.registry.ResolveTenantForService(ctx, serviceName)
	if resolveError != nil {
		return "", resolveError
	}
	if ownerMemo.keepsOwnerOf(serviceName) {
		ownerMemo.ownerByService[serviceName] = owner
	}
	return owner, nil
}

// keepsOwnerOf reports whether the memo may keep the service's owner: always
// for one read, and for a stream only when the stream sees its owner events.
func (ownerMemo *ServiceOwnerMemo) keepsOwnerOf(serviceName string) bool {
	return !ownerMemo.isStreamMemo || strings.HasPrefix(types.KeyDesiredServiceOwner(serviceName), ownerMemo.followedPrefix)
}

// ownerFieldPath is the field path of a service's owner fact.
const ownerFieldPath = "owner"
