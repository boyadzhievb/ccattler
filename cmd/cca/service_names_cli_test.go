// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"strings"
	"testing"
)

// TestLintAndSimulateRefuseServiceNameWithFieldRoot: spec service-naming,
// "Lint and simulate". cca lint and cca apply --simulate on a configuration
// declaring web/image, or payments/checkout, both exit non-zero naming the
// service and suggesting owner (D3').
func TestLintAndSimulateRefuseServiceNameWithFieldRoot(t *testing.T) {
	configurationByRefusedName := map[string]string{
		"web/image":         "service web {\n  image nginx:1.28\n  instances 1\n}\nservice web/image {\n  image evil:1\n  instances 1\n}\n",
		"payments/checkout": "service payments/checkout {\n  image nginx:1.28\n  instances 1\n}\n",
	}
	environment := []string{"HOME=" + t.TempDir()}
	for refusedName, configuration := range configurationByRefusedName {
		configurationPath := writeTempFile(t, t.TempDir(), "names.cca", configuration)
		for _, commandArgs := range [][]string{{"lint", configurationPath}, {"apply", "--simulate", configurationPath}} {
			stdoutText, stderrText, exitCode := runCCAWithEnv(t, environment, commandArgs...)
			combinedOutput := stdoutText + stderrText
			if exitCode == 0 || !strings.Contains(combinedOutput, `"`+refusedName+`"`) || !strings.Contains(combinedOutput, "owner") {
				t.Errorf("cca %s with %s: exit %d, output %q; want non-zero naming %s and suggesting owner",
					strings.Join(commandArgs, " "), refusedName, exitCode, combinedOutput, refusedName)
			}
		}
	}
}
