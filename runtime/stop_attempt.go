// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"errors"
	"time"

	"github.com/boyadzhievb/ccattler/types"
)

// errStopNotAttempted marks a failed stop that never reached the container: no signal was sent or tried.
var errStopNotAttempted = errors.New("no stop was attempted")

// notAttemptedError is such a failure; its message is that of the cause.
type notAttemptedError struct{ error }

// Is matches the mark.
func (notAttemptedError) Is(target error) bool { return target == errStopNotAttempted }

// Unwrap returns the cause.
func (notAttempted notAttemptedError) Unwrap() error { return notAttempted.error }

// MarkStopNotAttempted marks a stop error as one before any signal; nil stays nil.
func MarkStopNotAttempted(stopError error) error {
	if stopError == nil {
		return nil
	}
	return notAttemptedError{stopError}
}

// StopNotAttempted reports whether a failed stop never reached the container, so the retry is a first attempt.
func StopNotAttempted(stopError error) bool { return errors.Is(stopError, errStopNotAttempted) }

// boundedGracePeriod keeps a grace period within 0 and the longest accepted one (M358).
func boundedGracePeriod(gracePeriod time.Duration) time.Duration {
	return min(max(gracePeriod, 0), types.MaximumTerminationGracePeriod)
}
