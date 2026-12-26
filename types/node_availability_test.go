// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// TestUnknownAdministrativeStateIsNotAvailable: spec node-administration,
// "Unknown value"; only alive with no recorded decision may get instances.
func TestUnknownAdministrativeStateIsNotAvailable(t *testing.T) {
	cases := []struct {
		name     string  // name is the node's situation.
		liveness string  // liveness is the observed state, "" for none.
		decision *string // decision is the administrative state, nil for none.
		want     bool    // want is whether the node may get instances.
	}{
		{"alive", "alive", nil, true},
		{"unreachable", "unreachable", nil, false},
		{"never reported", "", nil, false},
		{"disabled", "alive", ptr("disabled"), false},
		{"draining", "alive", ptr("draining"), false},
		{"unknown value", "alive", ptr("retired"), false},
		{"empty value", "alive", ptr(""), false},
		{"decision only", "", ptr("disabled"), false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var facts []store.Fact
			if testCase.decision != nil {
				facts = append(facts, store.Fact{Key: KeyDesiredNodeAdministrativeState("n1"), Value: []byte(*testCase.decision)})
			}
			if testCase.liveness != "" {
				facts = append(facts, store.Fact{Key: KeyObservedNodeState("n1"), Value: []byte(testCase.liveness)})
			}
			availability := ParseNodeAvailability(facts)["n1"]
			if got := availability.MayGetInstances(); got != testCase.want {
				t.Errorf("MayGetInstances = %v, want %v (%+v)", got, testCase.want, availability)
			}
		})
	}
}

// ptr returns a pointer to value.
func ptr(value string) *string { return &value }
