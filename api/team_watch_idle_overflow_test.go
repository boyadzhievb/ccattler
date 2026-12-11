// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// idleTeamWatchChannelCapacity is the small store watch channel of the
// idle-store team watch test, so a few facts overflow it.
const idleTeamWatchChannelCapacity = 4

// idleTeamWatchDroppedFacts is how many of checkout's facts are committed past
// the store watch's channel while the reader stalls.
const idleTeamWatchDroppedFacts = 3

// idleTeamWatchCloseBound is how long the stream may take to end after the
// reader has taken the held facts (spec service-ownership: 2 seconds).
const idleTeamWatchCloseBound = 2 * time.Second

// TestTeamWatchEndsOnIdleStoreAfterMissedEvents: spec service-ownership, "A
// team watch that missed events on an idle store ends" (M305 D4). A
// team/payments stream on desired/service/, opened through the production
// tenant.OpenTeamFactStream, stalls while more of checkout's facts are
// committed than its store watch holds; nothing is written after them. Once
// the reader resumes, the stream delivers the held facts and ends with the
// "events may have been missed" close frame within 2 seconds.
func TestTeamWatchEndsOnIdleStoreAfterMissedEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), ownershipWatchTimeout)
	defer cancel()
	factStore := store.NewMemoryStore()
	defer factStore.Close()
	factStore.SetWatchChannelBufferSize(idleTeamWatchChannelCapacity)
	if _, putError := factStore.Put(ctx, types.KeyDesiredServiceOwner("checkout"), []byte("payments")); putError != nil {
		t.Fatal(putError)
	}
	eventChannel, streamFilter, openError := tenant.OpenTeamFactStream(ctx, factStore, types.ScanDesiredServices, []string{"payments"})
	if openError != nil {
		t.Fatal(openError)
	}
	// The reader is stalled: no stream goroutine runs while these are committed.
	for factIndex := range idleTeamWatchChannelCapacity + idleTeamWatchDroppedFacts {
		envKey := types.KeyDesiredServiceConfigEnv("checkout", "K"+strconv.Itoa(factIndex))
		if _, putError := factStore.Put(ctx, envKey, []byte("v")); putError != nil {
			t.Fatal(putError)
		}
	}
	writer := newStreamCaptureWriter()
	streamEnded := make(chan struct{})
	go func() {
		defer close(streamEnded)
		streamWatchEventsAsSSE(ctx, eventChannel, writer, writer, streamFilter)
	}()
	for heldIndex := range idleTeamWatchChannelCapacity {
		select {
		case <-writer.flushed:
		case <-ctx.Done():
			t.Fatalf("the stream delivered %d of the %d held facts", heldIndex, idleTeamWatchChannelCapacity)
		}
	}
	closeDeadline := time.NewTimer(idleTeamWatchCloseBound)
	defer closeDeadline.Stop()
	select {
	case <-streamEnded:
	case <-closeDeadline.C:
		cancel()
		<-streamEnded
		t.Fatalf("idle store: the team stream stayed open %s after the held facts; body:\n%s", idleTeamWatchCloseBound, writer.capturedBody())
	}
	wantCloseFrame := "event: closed\ndata: {\"reason\":\"" + string(streamClosedEventsMayBeMissed) + "\"}\n\n"
	if body := writer.capturedBody(); !strings.HasSuffix(body, wantCloseFrame) {
		t.Errorf("the stream ended without the close frame %q; body:\n%s", wantCloseFrame, body)
	}
}
