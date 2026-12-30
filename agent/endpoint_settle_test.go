// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

// TestEndpointSettleCutShortIsLogged: a settle time the context ends is logged, naming the node and not as
// endpoints still there; a full one logs nothing.
func TestEndpointSettleCutShortIsLogged(t *testing.T) {
	for name, testCase := range map[string]struct {
		limit  time.Duration // limit is when the context ends.
		logged bool          // logged says whether a warning is wanted.
	}{
		"cut_short": {limit: endpointRemovalSettleTime / 2, logged: true},
		"full":      {limit: agentStopWithdrawalLimit, logged: false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logged bytes.Buffer
				previous := logging.Default()
				logging.SetDefault(logging.New(&logged, logging.LevelInfo, logging.FormatHuman))
				defer logging.SetDefault(previous)
				nodeAgent := &Agent{nodeID: "node-7", store: store.NewMemoryStore()}
				ctx, cancel := context.WithTimeout(context.Background(), testCase.limit)
				defer cancel()

				nodeAgent.awaitEndpointRemoval(ctx, map[string]bool{"gone": true})

				output := logged.String()
				if !testCase.logged {
					if output != "" {
						t.Errorf("logged %q, want nothing", output)
					}
					return
				}
				if !strings.Contains(output, "WARN") || !strings.Contains(output, "settle time cut short") ||
					!strings.Contains(output, "agent=node-7") || strings.Contains(output, "still there") {
					t.Errorf("logged %q, want a warning that the settle time was cut short on node-7", output)
				}
			})
		})
	}
}
