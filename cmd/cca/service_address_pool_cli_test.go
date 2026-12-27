// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnusableServiceAddressPoolIsRefused: cca server and cca init end with an
// error naming --vip-cidr and the value, and write nothing.
func TestUnusableServiceAddressPoolIsRefused(testContext *testing.T) {
	for _, unusable := range []string{"10.200.0.0", "10.200.0.0/33", "fd00::/64", "10.0.0.0/31", "10.0.0.1/32"} {
		testContext.Run("server_"+strings.ReplaceAll(unusable, "/", "_"), func(subtestContext *testing.T) {
			stdoutContent, stderrContent, exitCode := runCCA(subtestContext, "server", "--store", "memory",
				"--listen", "127.0.0.1:0", "--secret-root-key", filepath.Join(subtestContext.TempDir(), "root.key"),
				"--vip-cidr", unusable)
			if exitCode <= 0 || !strings.Contains(stderrContent, "--vip-cidr") || !strings.Contains(stderrContent, unusable) {
				subtestContext.Errorf("exit %d, stderr %q; want an error naming --vip-cidr %s", exitCode, stderrContent, unusable)
			}
			if stdoutContent != "" {
				subtestContext.Errorf("cca server started work before refusing the pool: %q", stdoutContent)
			}
		})
		testContext.Run("init_"+strings.ReplaceAll(unusable, "/", "_"), func(subtestContext *testing.T) {
			outputDirectory := filepath.Join(subtestContext.TempDir(), "cca-init")
			_, stderrContent, exitCode := runCCA(subtestContext, "init", "--vip-cidr", unusable, "-o", outputDirectory)
			if exitCode <= 0 || !strings.Contains(stderrContent, "--vip-cidr") || !strings.Contains(stderrContent, unusable) {
				subtestContext.Errorf("exit %d, stderr %q; want an error naming --vip-cidr %s", exitCode, stderrContent, unusable)
			}
			if _, statError := os.Stat(outputDirectory); !os.IsNotExist(statError) {
				subtestContext.Errorf("cca init wrote %s although --vip-cidr was unusable", outputDirectory)
			}
		})
	}
}
