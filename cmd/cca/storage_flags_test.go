// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
)

const (
	// storageFlagBackend and storageFlagDirectory are the two flags of the storage pair.
	storageFlagBackend   = "--storage-backend"
	storageFlagDirectory = "--storage-dir"

	// storageTestDirectory is a valid absolute storage directory.
	storageTestDirectory = "/var/lib/cca/volumes"

	// storagePathAllowlistText is the end of the message for a directory with a character outside the allowlist.
	storagePathAllowlistText = ` may contain only letters, digits, ".", "_", "-" and "/"`
)

// generateSetupScriptWithFlags runs `cca init` with the given extra flags into
// a new directory and returns the text of its setup.sh. It fails the test when
// cca init does not succeed.
func generateSetupScriptWithFlags(t *testing.T, extraFlags ...string) string {
	t.Helper()
	outputDirectory := filepath.Join(t.TempDir(), "cca-init")
	initArgs := append([]string{"init", "--node-id", "ctrl", "--advertise-address", "127.0.0.1", "-o", outputDirectory}, extraFlags...)
	if _, stderrContent, exitCode := runCCABinaryFromPackageMain(t, initArgs...); exitCode != 0 {
		t.Fatalf("cca init %v: exit %d: %s", extraFlags, exitCode, stderrContent)
	}
	setupScript, readError := os.ReadFile(filepath.Join(outputDirectory, "setup.sh")) //nolint:gosec // G304: path under t.TempDir()
	if readError != nil {
		t.Fatal(readError)
	}
	return string(setupScript)
}

// TestAgentRejectsIncompleteStorageFlags: spec persistent-volumes, "The agent's
// storage flags work as a pair". Each error names the flag as the operator types it.
func TestAgentRejectsIncompleteStorageFlags(t *testing.T) {
	for _, testCase := range []struct {
		name          string   // name of the subcase
		storageArgs   []string // storageArgs are the storage flags given
		wantErrorText []string // wantErrorText are the texts the error must contain
	}{
		{"directory only", []string{storageFlagDirectory, storageTestDirectory},
			[]string{storageFlagBackend + " is required when " + storageFlagDirectory + " is set"}},
		{"backend only", []string{storageFlagBackend, "local"},
			[]string{storageFlagDirectory + " is required when " + storageFlagBackend + " is set"}},
		{"unknown backend", []string{storageFlagBackend, "ceph", storageFlagDirectory, storageTestDirectory},
			[]string{storageFlagBackend, "ceph"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			agentArgs := append([]string{"--store", "memory", "--node-id", "worker-1", "--runtime", "process"}, testCase.storageArgs...)
			_, parseError := parseAgentCommandArgs(agentArgs)
			if parseError == nil {
				t.Fatalf("cca agent %v was accepted", testCase.storageArgs)
			}
			for _, wantText := range testCase.wantErrorText {
				if !strings.Contains(parseError.Error(), wantText) {
					t.Errorf("error %q does not contain %q", parseError, wantText)
				}
			}
		})
	}
}

// TestAgentStorageStartupLine: spec persistent-volumes, "Startup line". An
// agent without a backend prints the new line naming both flags; with a
// backend it prints the existing "storage enabled" line and not the new one.
func TestAgentStorageStartupLine(t *testing.T) {
	const noBackendLine = "Agent node-1: no storage backend: instances whose service declares a volume do not start on this node (set --storage-backend and --storage-dir)\n"
	for _, testCase := range []struct {
		name         string             // name of the subcase
		storageSetup agentCommandConfig // storageSetup holds the storage flags
		wantOutput   string             // wantOutput is a text the output must contain
		unwantedText string             // unwantedText must not be in the output
	}{
		{"no backend", agentCommandConfig{nodeID: "node-1"}, noBackendLine, "storage enabled"},
		{"local", agentCommandConfig{nodeID: "node-1", storageBackend: "local", storageDirectory: t.TempDir()},
			"Agent node-1: storage enabled (local-path: ", "no storage backend"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			factStore := store.NewMemoryStore()
			defer factStore.Close()
			nodeAgent := agent.New("node-1", factStore, runtime.NewSimulatorRuntime())
			printedOutput := captureTopOutput(t, func() { configureAgentStorageProvider(nodeAgent, testCase.storageSetup) })
			if !strings.Contains(printedOutput, testCase.wantOutput) {
				t.Errorf("output %q does not contain %q", printedOutput, testCase.wantOutput)
			}
			if strings.Contains(printedOutput, testCase.unwantedText) {
				t.Errorf("output %q contains %q", printedOutput, testCase.unwantedText)
			}
		})
	}
}

// TestJoinOutputNamesStorageFlags: spec persistent-volumes, "Join output". The
// three lines of the agent start command stay as they were, and the storage
// flags are named after the command.
func TestJoinOutputNamesStorageFlags(t *testing.T) {
	credentialPaths := joinedCredentialPaths{nodeCertificatePath: "/etc/cca/node.pem", nodeKeyPath: "/etc/cca/node-key.pem", clusterCAPath: "/etc/cca/ca.pem"}
	startCommandLines := "\nStart the agent with:\n  " + buildJoinedAgentStartCommand("worker-1", credentialPaths) + "\n"

	printedOutput := captureTopOutput(t, func() { printJoinedAgentStartInstructions("worker-1", credentialPaths) })

	if !strings.HasPrefix(printedOutput, startCommandLines) {
		t.Fatalf("output %q does not start with the agent start command lines %q", printedOutput, startCommandLines)
	}
	storageNote := strings.TrimPrefix(printedOutput, startCommandLines)
	for _, wantText := range []string{storageFlagBackend + " local|nfs", storageFlagDirectory} {
		if !strings.Contains(storageNote, wantText) {
			t.Errorf("output after the agent command does not name %q: %q", wantText, storageNote)
		}
	}
}

// TestSetupScriptAgentStorageFlags: spec host-setup, "Both flags given" and
// "Neither flag given". The agent unit in setup.sh carries the pair or nothing.
func TestSetupScriptAgentStorageFlags(t *testing.T) {
	for _, testCase := range []struct {
		name          string   // name of the subcase
		initFlags     []string // initFlags are the storage flags given to cca init
		wantBackend   string   // wantBackend is the agent unit's --storage-backend; empty means the flag is absent
		wantDirectory string   // wantDirectory is the agent unit's --storage-dir; empty means the flag is absent
	}{
		{"local", []string{storageFlagBackend, "local", storageFlagDirectory, storageTestDirectory}, "local", storageTestDirectory},
		{"nfs", []string{storageFlagBackend, "nfs", storageFlagDirectory, "/mnt/nfs/cca-volumes"}, "nfs", "/mnt/nfs/cca-volumes"},
		{"without flags", nil, "", ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			setupScript := generateSetupScriptWithFlags(t, testCase.initFlags...)
			invocations := extractDaemonInvocations(setupScript)["agent"]
			if len(invocations) != 1 {
				t.Fatalf("setup.sh has %d agent units, want 1", len(invocations))
			}
			agentConfig, parseError := parseAgentCommandArgs(invocations[0])
			if parseError != nil {
				t.Fatalf("parse the agent unit: %v", parseError)
			}
			if agentConfig.storageBackend != testCase.wantBackend || agentConfig.storageDirectory != testCase.wantDirectory {
				t.Errorf("agent unit storage = %q %q, want %q %q", agentConfig.storageBackend, agentConfig.storageDirectory,
					testCase.wantBackend, testCase.wantDirectory)
			}
			if testCase.wantBackend == "" && strings.Contains(setupScript, "--storage-") {
				t.Errorf("setup.sh without storage flags names a storage flag")
			}
		})
	}
}

// TestInitRejectsIncompleteStorageFlags: spec host-setup, "Incomplete or
// invalid storage flags". Each case exits non-zero with its exact message and
// leaves the output directory without a file. The valid pair is the control.
func TestInitRejectsIncompleteStorageFlags(t *testing.T) {
	for _, testCase := range []struct {
		name      string   // name of the case
		initFlags []string // initFlags are the storage flags given
		wantError string   // wantError is the exact error message; empty means cca init must succeed
	}{
		{"backend only", []string{storageFlagBackend, "local"},
			storageFlagDirectory + " is required when " + storageFlagBackend + " is set"},
		{"directory only", []string{storageFlagDirectory, storageTestDirectory},
			storageFlagBackend + " is required when " + storageFlagDirectory + " is set"},
		{"unknown backend", []string{storageFlagBackend, "ceph", storageFlagDirectory, storageTestDirectory},
			storageFlagBackend + ` "ceph" is not supported (use "local" or "nfs")`},
		{"relative directory", []string{storageFlagBackend, "local", storageFlagDirectory, "volumes"},
			storageFlagDirectory + ` "volumes" must be an absolute path`},
		{"directory with a space", []string{storageFlagBackend, "local", storageFlagDirectory, "/var/lib/cca vol"},
			storageFlagDirectory + ` "/var/lib/cca vol"` + storagePathAllowlistText},
		{"directory with a newline", []string{storageFlagBackend, "local", storageFlagDirectory, "/var/lib/cca\nvol"},
			storageFlagDirectory + ` "/var/lib/cca\nvol"` + storagePathAllowlistText},
		{"directory not clean", []string{storageFlagBackend, "local", storageFlagDirectory, "/var/lib/../cca"},
			storageFlagDirectory + ` "/var/lib/../cca" must be a clean path (no "..", "." or "//")`},
		{"valid pair", []string{storageFlagBackend, "local", storageFlagDirectory, storageTestDirectory}, ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			outputDirectory := filepath.Join(t.TempDir(), "cca-init")
			initArgs := append([]string{"init", "--node-id", "ctrl", "--advertise-address", "127.0.0.1", "-o", outputDirectory}, testCase.initFlags...)
			_, stderrContent, exitCode := runCCABinaryFromPackageMain(t, initArgs...)
			if testCase.wantError == "" {
				if exitCode != 0 {
					t.Fatalf("cca init %v: exit %d: %s", testCase.initFlags, exitCode, stderrContent)
				}
				return
			}
			if exitCode == 0 {
				t.Fatalf("cca init %v succeeded", testCase.initFlags)
			}
			if !strings.Contains(stderrContent, testCase.wantError) {
				t.Errorf("stderr %q does not contain the message %q", stderrContent, testCase.wantError)
			}
			if _, statError := os.Stat(outputDirectory); !os.IsNotExist(statError) {
				t.Errorf("cca init wrote %s although the storage flags were invalid", outputDirectory)
			}
		})
	}
}
