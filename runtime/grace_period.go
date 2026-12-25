// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import "errors"

// errGracePeriodSpent marks a failed stop whose container already had its whole grace period.
var errGracePeriodSpent = errors.New("the grace period is spent")

// graceSpentError is a stop error after the grace period ran out; its message is that of the cause.
type graceSpentError struct{ error }

// Is matches the mark.
func (graceSpentError) Is(target error) bool { return target == errGracePeriodSpent }

// Unwrap returns the cause.
func (spent graceSpentError) Unwrap() error { return spent.error }

// MarkGracePeriodSpent marks a stop error as one after the grace period; nil stays nil.
func MarkGracePeriodSpent(stopError error) error {
	if stopError == nil {
		return nil
	}
	return graceSpentError{stopError}
}

// GracePeriodSpent reports whether a failed stop already gave the grace period, so a retry may kill at once.
func GracePeriodSpent(stopError error) bool { return errors.Is(stopError, errGracePeriodSpent) }
