// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers

import "context"

// ExecuteCycleForTest runs one reconciliation cycle of controller with the
// runner's real commit path, for deterministic tests in controllers_test.
func (controllerRunner *Runner) ExecuteCycleForTest(ctx context.Context, controller Controller) error {
	return controllerRunner.executeReconciliationCycle(ctx, controller, nil)
}
