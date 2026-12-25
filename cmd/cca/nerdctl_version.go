// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"fmt"
	"os"

	"github.com/boyadzhievb/ccattler/runtime"
)

// requireSupportedNerdctl exits when the installed nerdctl is too old for the nerdctl runtime. Call it where
// that runtime is selected, before anything else is touched (M358).
func requireSupportedNerdctl() {
	if versionError := runtime.NewContainerRuntime().CheckVersion(context.Background()); versionError != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", versionError)
		os.Exit(1)
	}
}
