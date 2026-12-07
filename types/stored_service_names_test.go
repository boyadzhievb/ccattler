// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// sortedFactsFromPairs returns key/value pairs as facts sorted by key, as a
// store scan returns them.
func sortedFactsFromPairs(keyValuePairs ...string) []store.Fact {
	var facts []store.Fact
	for pairIndex := 0; pairIndex+1 < len(keyValuePairs); pairIndex += 2 {
		facts = append(facts, store.Fact{Key: keyValuePairs[pairIndex], Value: []byte(keyValuePairs[pairIndex+1])})
	}
	slices.SortFunc(facts, func(left store.Fact, right store.Fact) int { return strings.Compare(left.Key, right.Key) })
	return facts
}

// TestFindStoredServiceNameCollisions checks the D5' scan: every stored name
// with "/" is found; names with a field root or a sub-key segment come with
// their colliding key and damaged service, in either declaration order of
// payments and payments/image; a nested name without one (payments/checkout)
// has no shared key. Init steps and dynamic field paths ending in /image (a
// tag or config file named image) are not reported.
func TestFindStoredServiceNameCollisions(t *testing.T) {
	// The shared key desired/service/payments/image holds payments' image when
	// payments was written last, and payments/image's empty marker otherwise.
	for _, sharedKeyValue := range []string{"nginx:1.28", ""} {
		facts := sortedFactsFromPairs(
			KeyDesiredService("web"), "", KeyDesiredServiceImage("web"), "nginx:1.28",
			KeyDesiredService("web/image"), "", KeyDesiredServiceImage("web/image"), "evil:1",
			KeyDesiredService("payments"), "", KeyDesiredServiceImage("payments"), sharedKeyValue,
			KeyDesiredServiceImage("payments/image"), "other:1",
			KeyDesiredService("payments/port"), "", KeyDesiredServiceImage("payments/port"), "x:1",
			KeyDesiredService("payments/checkout"), "", KeyDesiredServiceImage("payments/checkout"), "y:1",
			KeyDesiredServiceTag("payments/checkout", "image"), "blue",
			KeyDesiredServiceInitStep("payments/checkout", 0), "",
			KeyDesiredServiceConfigFile("web", "image"), "content",
		)
		wantCollisions := []StoredServiceNameCollision{
			{ServiceName: "payments/checkout"},
			{ServiceName: "payments/image", ReservedSegment: "image", CollidingKey: KeyDesiredServiceImage("payments"), DamagedService: "payments"},
			{ServiceName: "payments/port", ReservedSegment: "port", CollidingKey: KeyNetworkVIPServicePort("payments"), DamagedService: "payments"},
			{ServiceName: "web/image", ReservedSegment: "image", CollidingKey: KeyDesiredServiceImage("web"), DamagedService: "web"},
		}
		if gotCollisions := FindStoredServiceNameCollisions(facts); !slices.Equal(gotCollisions, wantCollisions) {
			t.Errorf("shared key %q: stored invalid names %+v, want %+v", sharedKeyValue, gotCollisions, wantCollisions)
		}
	}
	webImageCollision := StoredServiceNameCollision{ServiceName: "web/image", ReservedSegment: "image",
		CollidingKey: KeyDesiredServiceImage("web"), DamagedService: "web"}
	for factKey, wantCovered := range map[string]bool{
		KeyDesiredServiceImage("web"): true, KeyDesiredServiceImage("web/image"): true,
		KeyDesiredServiceInstances("web"): false, KeyDesiredService("web"): false, KeyDesiredService("web/imagex"): false,
	} {
		if webImageCollision.Covers(factKey) != wantCovered {
			t.Errorf("Covers(%s) = %v, want %v", factKey, !wantCovered, wantCovered)
		}
	}
	nestedName := StoredServiceNameCollision{ServiceName: "payments/checkout"}
	for _, factKey := range []string{KeyDesiredService("payments"), KeyDesiredServiceImage("payments"), KeyDesiredService("payments/checkout")} {
		if nestedName.Covers(factKey) {
			t.Errorf("a nested name without a shared key covers %s; applies of payments must go on", factKey)
		}
	}
}
