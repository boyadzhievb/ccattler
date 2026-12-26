// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// TestDisabledNodeReusesOnlyHeldSecrets: spec node-administration, "Agent restarted without a reboot".
func TestDisabledNodeReusesOnlyHeldSecrets(t *testing.T) {
	for name, held := range map[string]bool{"material held": true, "nothing held": false} {
		t.Run(name, func(t *testing.T) {
			nodeAgent, deliveryClient, _, memoryStore, materialStore := newDeliveryTestAgent(t)
			instance := placedInstanceInfo{id: "inst-1", service: "web"}
			if held {
				nodeAgent.reconcileDesiredInstance(t.Context(), instance)
			}
			fetchesBefore := deliveryClient.fetches()
			if _, putError := memoryStore.Put(t.Context(), types.KeyDesiredNodeAdministrativeState("node-1"),
				[]byte(types.NodeAdministrativeDisabled)); putError != nil {
				t.Fatal(putError)
			}
			deliveryClient.setDeliveryError(&SecretDeliveryError{Reason: SecretWaitNotAuthorized, Detail: "node is disabled"})
			// The agent process starts again: same tmpfs, no memory of its own, no container.
			restartedRuntime := newSpecRecordingRuntime()
			restarted := New("node-1", memoryStore, restartedRuntime)
			restarted.SetSecretDelivery(deliveryClient, materialStore)
			restarted.legacyKeyFilePath = nodeAgent.legacyKeyFilePath

			restarted.reconcileDesiredInstance(t.Context(), instance)

			_, started := restartedRuntime.startedSpec("inst-1")
			asked := deliveryClient.fetches() - fetchesBefore
			if held && (!started || asked != 0) {
				t.Errorf("started=%v, asked %d times; want a start with the held material", started, asked)
			}
			if !held && (started || readInstanceState(memoryStore, "inst-1") != types.InstanceWaitingForSecrets) {
				t.Errorf("started=%v without material", started)
			}
		})
	}
}
