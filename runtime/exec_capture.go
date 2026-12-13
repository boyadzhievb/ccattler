// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// exec_capture.go holds the two output capture policies every ExecCapture
// call must name, and the one shared writer that enforces them while the
// output is captured (M311 exec-output-capture).
package runtime

import (
	"errors"
	"sync"

	"github.com/boyadzhievb/ccattler/types"
)

// MaxDebugExecOutputBytes is the most stdout and stderr together a debug exec
// captures; the command is stopped when it writes more.
const MaxDebugExecOutputBytes = 4 << 20

// ExecCaptureMode names what a capture does with output beyond its byte limit.
type ExecCaptureMode string

const (
	// ExecCaptureStopAtLimit keeps the first bytes and stops the command at the limit.
	ExecCaptureStopAtLimit ExecCaptureMode = "stop-at-limit"
	// ExecCaptureKeepTail keeps the last bytes and drains the rest, never stopping the command.
	ExecCaptureKeepTail ExecCaptureMode = "keep-tail"
)

// ErrExecCapturePolicyMissing refuses an ExecCapture call that names no
// valid capture policy; no default is ever applied.
var ErrExecCapturePolicyMissing = errors.New("exec capture policy missing: name stop-at-limit or keep-tail with a positive byte limit")

// ExecCapturePolicy is how one ExecCapture call bounds the output it holds.
// The zero value names no policy and is refused.
type ExecCapturePolicy struct {
	Mode       ExecCaptureMode // Mode selects stop-at-limit or keep-tail
	LimitBytes int             // LimitBytes is the most output held, stdout and stderr combined
}

// StopAtLimitPolicy keeps the first limitBytes of output and stops the command
// when it writes more (debug exec).
func StopAtLimitPolicy(limitBytes int) ExecCapturePolicy {
	return ExecCapturePolicy{Mode: ExecCaptureStopAtLimit, LimitBytes: limitBytes}
}

// KeepTailPolicy keeps the last tailBytes of output and drains the rest,
// never stopping the command (exec probes).
func KeepTailPolicy(tailBytes int) ExecCapturePolicy {
	return ExecCapturePolicy{Mode: ExecCaptureKeepTail, LimitBytes: tailBytes}
}

// validate refuses a policy that names no mode or no positive limit.
func (policy ExecCapturePolicy) validate() error {
	if (policy.Mode != ExecCaptureStopAtLimit && policy.Mode != ExecCaptureKeepTail) || policy.LimitBytes <= 0 {
		return ErrExecCapturePolicyMissing
	}
	return nil
}

// ExecCaptureResult is what ExecCapture returns besides its error.
type ExecCaptureResult struct {
	Output    []byte                 // Output is the held output, in write order
	Truncated bool                   // Truncated is true when output was dropped; under stop-at-limit the command was stopped
	Cleanup   types.ExecCleanupState // Cleanup is how stopping the exec ended; empty when the runtime never stopped it
}

// execOutputCapture is the one writer behind both policies for containerd,
// nerdctl and the simulator. It is safe for the concurrent stdout and stderr
// copies and never holds more than the policy's limit.
type execOutputCapture struct {
	policy       ExecCapturePolicy      // policy bounds the held output
	mutex        sync.Mutex             // mutex serializes writes from the stdout and stderr copies
	held         []byte                 // held is the output kept so far, never longer than policy.LimitBytes
	truncated    bool                   // truncated is true once any output was dropped
	cleanup      types.ExecCleanupState // cleanup is how stopping the exec ended; set by the runtime's stop sequence
	stopFunction func()                 // stopFunction starts ending the exec without blocking the copy; set before output flows
	stopOnce     sync.Once              // stopOnce makes the stop request happen once
}

// newExecOutputCapture validates policy and returns an empty capture.
func newExecOutputCapture(policy ExecCapturePolicy) (*execOutputCapture, error) {
	if validateError := policy.validate(); validateError != nil {
		return nil, validateError
	}
	return &execOutputCapture{policy: policy}, nil
}

// setStopFunction names how to end the command when stop-at-limit is reached.
func (outputCapture *execOutputCapture) setStopFunction(stopFunction func()) {
	outputCapture.mutex.Lock()
	defer outputCapture.mutex.Unlock()
	outputCapture.stopFunction = stopFunction
}

// Write applies the policy to one chunk. It always accepts the whole chunk, so
// the copy goroutines keep draining the pipe until the command is gone.
func (outputCapture *execOutputCapture) Write(chunk []byte) (int, error) {
	outputCapture.mutex.Lock()
	reachedLimit := outputCapture.appendLocked(chunk)
	stopFunction := outputCapture.stopFunction
	outputCapture.mutex.Unlock()
	if reachedLimit && stopFunction != nil {
		outputCapture.stopOnce.Do(stopFunction)
	}
	return len(chunk), nil
}

// appendLocked adds chunk under the policy and reports whether a stop-at-limit
// capture just dropped output. The caller holds the mutex.
func (outputCapture *execOutputCapture) appendLocked(chunk []byte) bool {
	limitBytes := outputCapture.policy.LimitBytes
	if outputCapture.policy.Mode == ExecCaptureKeepTail {
		outputCapture.held = append(outputCapture.held, chunk...)
		if overflow := len(outputCapture.held) - limitBytes; overflow > 0 {
			copy(outputCapture.held, outputCapture.held[overflow:])
			outputCapture.held = outputCapture.held[:limitBytes]
			outputCapture.truncated = true
		}
		return false
	}
	room := limitBytes - len(outputCapture.held)
	if len(chunk) > room {
		outputCapture.held = append(outputCapture.held, chunk[:room]...)
		outputCapture.truncated = true
		return true
	}
	outputCapture.held = append(outputCapture.held, chunk...)
	return false
}

// result returns a copy of what is held and whether output was dropped.
func (outputCapture *execOutputCapture) result() ExecCaptureResult {
	outputCapture.mutex.Lock()
	defer outputCapture.mutex.Unlock()
	return ExecCaptureResult{Output: append([]byte(nil), outputCapture.held...), Truncated: outputCapture.truncated,
		Cleanup: outputCapture.cleanup}
}

// setCleanup records how stopping the exec ended, for the result.
func (outputCapture *execOutputCapture) setCleanup(cleanupState types.ExecCleanupState) {
	outputCapture.mutex.Lock()
	defer outputCapture.mutex.Unlock()
	outputCapture.cleanup = cleanupState
}

// stoppedByLimit reports whether a stop-at-limit capture dropped output, so
// the command's own exit error (the kill) is not an execution failure.
func (outputCapture *execOutputCapture) stoppedByLimit() bool {
	outputCapture.mutex.Lock()
	defer outputCapture.mutex.Unlock()
	return outputCapture.policy.Mode == ExecCaptureStopAtLimit && outputCapture.truncated
}
