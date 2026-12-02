// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"strings"
	"testing"
)

// TestLintAndSimulateRefuseServiceNameWithFieldRoot: spec service-naming,
// "Lint and simulate". cca lint and cca apply --simulate on a configuration
// declaring web/image both exit non-zero naming web/image and the root image.
func TestLintAndSimulateRefuseServiceNameWithFieldRoot(t *testing.T) {
	configurationPath := writeTempFile(t, t.TempDir(), "names.cca",
		"service web {\n  image nginx:1.28\n  instances 1\n}\nservice web/image {\n  image evil:1\n  instances 1\n}\n")
	environment := []string{"HOME=" + t.TempDir()}
	for _, commandArgs := range [][]string{{"lint", configurationPath}, {"apply", "--simulate", configurationPath}} {
		stdoutText, stderrText, exitCode := runCCAWithEnv(t, environment, commandArgs...)
		combinedOutput := stdoutText + stderrText
		if exitCode == 0 || !strings.Contains(combinedOutput, `"web/image"`) || !strings.Contains(combinedOutput, `segment "image"`) {
			t.Errorf("cca %s: exit %d, output %q; want non-zero naming web/image and segment image",
				strings.Join(commandArgs, " "), exitCode, combinedOutput)
		}
	}
}
