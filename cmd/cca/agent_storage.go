// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	// storageBackendFlagName and storageDirectoryFlagName are the flags of the agent storage pair.
	storageBackendFlagName   = "--storage-backend"
	storageDirectoryFlagName = "--storage-dir"

	// storageDirectoryAllowedPunctuation are the characters besides letters and digits a storage directory may hold.
	storageDirectoryAllowedPunctuation = "._-/"
)

// storageBackendName is a volume storage backend an agent can be given.
type storageBackendName string

const (
	storageBackendLocal storageBackendName = "local" // storageBackendLocal is the local-path backend.
	storageBackendNFS   storageBackendName = "nfs"   // storageBackendNFS is the NFS backend.
)

// supportedStorageBackends is the set of backends --storage-backend accepts.
var supportedStorageBackends = map[storageBackendName]bool{storageBackendLocal: true, storageBackendNFS: true}

// validateStorageFlagPair accepts both storage flags or neither; it is the
// one check of `cca init` and `cca agent`.
func validateStorageFlagPair(backend string, directory string) error {
	switch {
	case backend != "" && directory == "":
		return errors.New(storageDirectoryFlagName + " is required when " + storageBackendFlagName + " is set")
	case backend == "" && directory != "":
		return errors.New(storageBackendFlagName + " is required when " + storageDirectoryFlagName + " is set")
	}
	return nil
}

// agentStorageConfiguration is the storage pair `cca init` writes into the
// agent unit of its setup.sh; both fields empty means no storage flags.
type agentStorageConfiguration struct {
	backend   string // backend is "local" or "nfs".
	directory string // directory is the absolute base path of the volumes.
}

// registerInitStorageFlags registers --storage-backend and --storage-dir of `cca init`.
func registerInitStorageFlags(flagSet *flag.FlagSet, agentStorage *agentStorageConfiguration) {
	flagSet.StringVar(&agentStorage.backend, "storage-backend", "", "volume storage of the agent unit: local or nfs (with --storage-dir)")
	flagSet.StringVar(&agentStorage.directory, "storage-dir", "", "absolute base directory for volumes in the agent unit (with --storage-backend)")
}

// validateAgentStorageConfiguration accepts both flags or neither, a known
// backend and a safe absolute directory: it goes into a root-run script and a
// systemd unit line, so only letters, digits and "._-/" are allowed (M316 D5).
func validateAgentStorageConfiguration(agentStorage agentStorageConfiguration) error {
	if pairError := validateStorageFlagPair(agentStorage.backend, agentStorage.directory); pairError != nil {
		return pairError
	}
	switch {
	case agentStorage.backend == "":
		return nil
	case !supportedStorageBackends[storageBackendName(agentStorage.backend)]:
		return fmt.Errorf("%s %q is not supported (use \"local\" or \"nfs\")", storageBackendFlagName, agentStorage.backend)
	case !strings.HasPrefix(agentStorage.directory, "/"):
		return fmt.Errorf("%s %q must be an absolute path", storageDirectoryFlagName, agentStorage.directory)
	case strings.IndexFunc(agentStorage.directory, isDisallowedStorageDirectoryRune) >= 0:
		return fmt.Errorf("%s %q may contain only letters, digits, \".\", \"_\", \"-\" and \"/\"", storageDirectoryFlagName, agentStorage.directory)
	case filepath.Clean(agentStorage.directory) != agentStorage.directory:
		return fmt.Errorf("%s %q must be a clean path (no \"..\", \".\" or \"//\")", storageDirectoryFlagName, agentStorage.directory)
	}
	return nil
}

// isDisallowedStorageDirectoryRune reports whether a rune of a storage
// directory is outside ASCII letters, digits and the allowed punctuation.
func isDisallowedStorageDirectoryRune(character rune) bool {
	isLetterOrDigit := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9')
	return !isLetterOrDigit && !strings.ContainsRune(storageDirectoryAllowedPunctuation, character)
}

// writeSetupScriptAgentStorageFlags writes the two storage flag lines of the
// agent unit's ExecStart, or nothing when no storage was chosen.
func writeSetupScriptAgentStorageFlags(scriptBuilder *strings.Builder, agentStorage agentStorageConfiguration) {
	if agentStorage.backend == "" {
		return
	}
	fmt.Fprintf(scriptBuilder, "  %s %s \\\n", storageBackendFlagName, agentStorage.backend)
	fmt.Fprintf(scriptBuilder, "  %s %s \\\n", storageDirectoryFlagName, agentStorage.directory)
}
