// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"testing"
	"time"

	"github.com/containerd/containerd/v2/pkg/cio"

	"github.com/boyadzhievb/ccattler/types"
)

// neverEndingProcessIO is a cio.IO whose streams never reach EOF: Wait ends only after Cancel.
type neverEndingProcessIO struct {
	cancelled chan struct{} // cancelled is closed by Cancel and releases Wait
}

// Config returns an empty IO configuration.
func (processIO *neverEndingProcessIO) Config() cio.Config { return cio.Config{} }

// Cancel releases Wait.
func (processIO *neverEndingProcessIO) Cancel() { close(processIO.cancelled) }

// Wait blocks until Cancel is called.
func (processIO *neverEndingProcessIO) Wait() { <-processIO.cancelled }

// Close does nothing.
func (processIO *neverEndingProcessIO) Close() error { return nil }

// TestContainerdCleanupNeverCompleteWithoutEOF: spec exec-output-capture, "never complete without EOF". The
// exit-status wait hits its deadline before the stop sequence's own deadline, as when the first process exits
// before the limit. The wait must not release the streams while the sequence runs, and a copy that ends by a
// release must never be classified complete.
func TestContainerdCleanupNeverCompleteWithoutEOF(t *testing.T) {
	const testDeadline = 100 * time.Millisecond
	const sequenceStartDelay = 40 * time.Millisecond
	processIO := &neverEndingProcessIO{cancelled: make(chan struct{})}
	outputCapture, captureError := newExecOutputCapture(StopAtLimitPolicy(MaxDebugExecOutputBytes))
	if captureError != nil {
		t.Fatal(captureError)
	}
	terminator := &containerdExecTerminator{outputWatcher: startExecOutputWatcher(processIO), outputCapture: outputCapture,
		cleanupDeadline: testDeadline, stopSequence: newExecStopSequence()}
	go func() {
		time.Sleep(sequenceStartDelay) // the limit is hit after the wait started, so its deadline ends later
		terminator.stopSequence.start(func() {
			terminator.finishCleanup(time.Now().Add(testDeadline), func() bool { return false }, false)
		})
	}()
	terminator.awaitOutputEnd()
	if got := outputCapture.result().Cleanup; got != types.ExecCleanupIncomplete {
		t.Errorf("cleanup %q for streams that never reached EOF, want %q", got, types.ExecCleanupIncomplete)
	}
	if terminator.outputWatcher.reachedEOF() {
		t.Errorf("a copy ended by release was counted as EOF")
	}
}
