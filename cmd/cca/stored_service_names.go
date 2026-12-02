// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

// reportStoredInvalidServiceNames logs every stored service name that breaks
// the service name rule, with its colliding key and the service it may have
// damaged, and never stops the server (spec service-naming, design D5).
// M230 stub: the scan comes with task 4.1, which also wires it into startup.
func reportStoredInvalidServiceNames(_ context.Context, _ store.StateStore, _ *logging.Logger) {
}
