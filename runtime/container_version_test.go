// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNerdctlVersionIsChecked: only nerdctl 2.4.0 or newer is accepted, and a refusal says what to do (M358).
func TestNerdctlVersionIsChecked(t *testing.T) {
	for output, accepted := range map[string]bool{
		"nerdctl version 1.7.7": false, "nerdctl version 2.1.6": false, "nerdctl version 2.3.9": false,
		"nerdctl version 2.4.0-rc.1": false, "nerdctl version unknown": false, "something else 3.0.0": false, "": false,
		"nerdctl version 2.4.0": true, "nerdctl version 2.4.5": true, "nerdctl version v2.10.0": true,
		"nerdctl version 3.0.0+build": true,
	} {
		t.Run(output, func(t *testing.T) {
			script := filepath.Join(t.TempDir(), "nerdctl")
			content := "#!/bin/sh\n[ \"$1\" = --version ] || exit 2\necho '" + output + "'\n"
			if writeError := os.WriteFile(script, []byte(content), 0o700); writeError != nil { //nolint:gosec // an executable fake
				t.Fatal(writeError)
			}
			subject := NewContainerRuntime()
			subject.containerCommand = script
			checkError := subject.CheckVersion(context.Background())
			if accepted != (checkError == nil) {
				t.Fatalf("error %v, accepted %v", checkError, accepted)
			}
			if !accepted && (!strings.Contains(checkError.Error(), "2.4.0 or newer") ||
				!strings.Contains(checkError.Error(), "--runtime containerd") ||
				!strings.Contains(checkError.Error(), "stop the agent and remove or resolve") || !strings.Contains(checkError.Error(), output)) {
				t.Errorf("the message does not say what was found and what to do: %v", checkError)
			}
		})
	}
}
