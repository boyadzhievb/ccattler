// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

// captureChunkBytes is the size of one write in the capture tests, like a copy buffer's.
const captureChunkBytes = 32 << 10

// patternedChunk returns chunkSize bytes continuing a repeating 0..250
// pattern from offset, so kept output is checked for order and position.
func patternedChunk(offset int, chunkSize int) []byte {
	chunk := make([]byte, chunkSize)
	for index := range chunk {
		chunk[index] = byte((offset + index) % 251) //nolint:gosec // the value is below 251
	}
	return chunk
}

// newCountingCapture returns a capture under policy and a counter of its stop requests.
func newCountingCapture(t *testing.T, policy ExecCapturePolicy) (*execOutputCapture, *atomic.Int32) {
	t.Helper()
	outputCapture, policyError := newExecOutputCapture(policy)
	if policyError != nil {
		t.Fatal(policyError)
	}
	var stopCount atomic.Int32
	outputCapture.setStopFunction(func() { stopCount.Add(1) })
	return outputCapture, &stopCount
}

// writePattern writes totalBytes of the pattern in captureChunkBytes chunks and
// returns the most the capture held after any write.
func writePattern(outputCapture *execOutputCapture, totalBytes int) int {
	largestHeld := 0
	for written := 0; written < totalBytes; written += captureChunkBytes {
		chunkSize := min(captureChunkBytes, totalBytes-written)
		_, _ = outputCapture.Write(patternedChunk(written, chunkSize))
		outputCapture.mutex.Lock()
		largestHeld = max(largestHeld, len(outputCapture.held))
		outputCapture.mutex.Unlock()
	}
	return largestHeld
}

// TestExecCaptureStopAtLimitPolicy: spec exec-output-capture, "Output below,
// at and above the limit". Stop-at-limit keeps the first 4 MiB in write
// order, marks the rest truncated, requests the stop once, and never holds
// more than the limit, whatever is written.
func TestExecCaptureStopAtLimitPolicy(t *testing.T) {
	const limitBytes = MaxDebugExecOutputBytes
	cases := []struct {
		name          string
		totalBytes    int
		wantKept      int
		wantTruncated bool
		wantStops     int32
	}{
		{"below", limitBytes - 1, limitBytes - 1, false, 0},
		{"at", limitBytes, limitBytes, false, 0},
		{"above", 64 << 20, limitBytes, true, 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			outputCapture, stopCount := newCountingCapture(t, StopAtLimitPolicy(limitBytes))
			largestHeld := writePattern(outputCapture, testCase.totalBytes)
			captured := outputCapture.result()
			if !bytes.Equal(captured.Output, patternedChunk(0, testCase.wantKept)) {
				t.Errorf("kept %d bytes, want the first %d in write order", len(captured.Output), testCase.wantKept)
			}
			if captured.Truncated != testCase.wantTruncated || stopCount.Load() != testCase.wantStops {
				t.Errorf("truncated=%v stops=%d, want %v and %d", captured.Truncated, stopCount.Load(), testCase.wantTruncated, testCase.wantStops)
			}
			if largestHeld > limitBytes {
				t.Errorf("held %d bytes, more than the limit", largestHeld)
			}
		})
	}
	t.Run("combined streams", func(t *testing.T) {
		outputCapture, stopCount := newCountingCapture(t, StopAtLimitPolicy(limitBytes))
		var writers sync.WaitGroup
		for range 2 { // stdout and stderr copy concurrently; 3 MiB each is 6 MiB combined
			writers.Add(1)
			go func() {
				defer writers.Done()
				writePattern(outputCapture, 3<<20)
			}()
		}
		writers.Wait()
		captured := outputCapture.result()
		if len(captured.Output) != limitBytes || !captured.Truncated || stopCount.Load() != 1 {
			t.Errorf("kept %d truncated=%v stops=%d, want the combined limit, truncated, one stop",
				len(captured.Output), captured.Truncated, stopCount.Load())
		}
	})
	t.Run("memory bound", func(t *testing.T) {
		outputCapture, _ := newCountingCapture(t, StopAtLimitPolicy(1024))
		if largestHeld := writePattern(outputCapture, 64<<20); largestHeld > 1024 {
			t.Errorf("held %d bytes under a 1 KiB limit", largestHeld)
		}
	})
}

// TestExecCaptureKeepTailPolicy: spec exec-output-capture, "The tail policy
// keeps only the last bytes". Keep-tail holds the last 512 bytes, drains the
// rest and never requests a stop.
func TestExecCaptureKeepTailPolicy(t *testing.T) {
	const tailBytes = 512
	t.Run("short output", func(t *testing.T) {
		outputCapture, stopCount := newCountingCapture(t, KeepTailPolicy(tailBytes))
		_, _ = outputCapture.Write([]byte("short"))
		captured := outputCapture.result()
		if string(captured.Output) != "short" || captured.Truncated || stopCount.Load() != 0 {
			t.Errorf("got %q truncated=%v stops=%d, want the whole output", captured.Output, captured.Truncated, stopCount.Load())
		}
	})
	t.Run("tail of 64 MiB", func(t *testing.T) {
		outputCapture, _ := newCountingCapture(t, KeepTailPolicy(tailBytes))
		const totalBytes = 64 << 20
		largestHeld := writePattern(outputCapture, totalBytes)
		captured := outputCapture.result()
		if !bytes.Equal(captured.Output, patternedChunk(totalBytes-tailBytes, tailBytes)) || !captured.Truncated {
			t.Errorf("kept %d bytes truncated=%v, want the last %d", len(captured.Output), captured.Truncated, tailBytes)
		}
		if largestHeld > tailBytes {
			t.Errorf("held %d bytes, more than the tail", largestHeld)
		}
	})
	t.Run("combined streams", func(t *testing.T) {
		outputCapture, stopCount := newCountingCapture(t, KeepTailPolicy(tailBytes))
		var writers sync.WaitGroup
		for range 2 {
			writers.Add(1)
			go func() {
				defer writers.Done()
				writePattern(outputCapture, 3<<20)
			}()
		}
		writers.Wait()
		captured := outputCapture.result()
		if len(captured.Output) != tailBytes || !captured.Truncated || stopCount.Load() != 0 {
			t.Errorf("kept %d truncated=%v stops=%d, want the tail, truncated, no stop", len(captured.Output), captured.Truncated, stopCount.Load())
		}
	})
	t.Run("never stops", func(t *testing.T) {
		outputCapture, stopCount := newCountingCapture(t, KeepTailPolicy(tailBytes))
		writePattern(outputCapture, 16<<20)
		if stopCount.Load() != 0 {
			t.Errorf("a keep-tail capture requested %d stops", stopCount.Load())
		}
	})
}

// TestExecCaptureRequiresPolicy: spec exec-output-capture, "A capture without
// a policy". Every runtime that captures refuses a call with no valid policy,
// with an error that names it, and runs nothing.
func TestExecCaptureRequiresPolicy(t *testing.T) {
	simulator := NewSimulatorRuntime()
	_ = simulator.Start(context.Background(), Spec{ID: "policy-1", ServiceName: "web", Image: "whoami"})
	nerdctlRuntime := NewContainerRuntime()
	nerdctlRuntime.containerIDs["policy-1"] = "policy-container"
	nerdctlRuntime.containerCommand = "/nonexistent/nerdctl-must-not-run"
	capturers := map[string]ExecCapturer{
		"simulator":  simulator,
		"nerdctl":    nerdctlRuntime,
		"containerd": &ContainerdRuntime{}, // the policy is checked before any containerd call
	}
	policies := map[string]ExecCapturePolicy{
		"zero value":     {},
		"mode, no limit": {Mode: ExecCaptureKeepTail},
		"limit, no mode": {LimitBytes: 512},
		"unknown mode":   {Mode: "default", LimitBytes: 512},
		"negative limit": {Mode: ExecCaptureStopAtLimit, LimitBytes: -1},
	}
	for capturerName, capturer := range capturers {
		for policyName, policy := range policies {
			t.Run(capturerName+"/"+policyName, func(t *testing.T) {
				_, captureError := capturer.ExecCapture(context.Background(), "policy-1", ExecSpec{Args: []string{"true"}}, policy)
				if !errors.Is(captureError, ErrExecCapturePolicyMissing) {
					t.Errorf("error %v, want ErrExecCapturePolicyMissing", captureError)
				}
			})
		}
	}
}
