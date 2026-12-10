// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// store_config.go provides shared store configuration resolution for all CLI
// commands. Instead of requiring --store and --endpoints on every invocation,
// the resolver checks multiple sources in priority order.
package main

import (
	"os"
	"strings"

	"github.com/boyadzhievb/ccattler/store"
)

const (
	endpointsConfigPath   = "/etc/ccattler/endpoints"
	endpointsEnvVariable  = "CCA_ENDPOINTS"
	defaultEtcdEndpoints  = "localhost:2379"
	defaultStoreKeyPrefix = "/ccattler/"
)

// storeDefaults holds resolved store configuration that can be used as defaults
// by any command's argument parser.
type storeDefaults struct {
	// storeBackend is etcd when endpoints are available, memory otherwise.
	storeBackend store.Backend
	// etcdEndpoints is the resolved comma-separated endpoint list.
	etcdEndpoints string
	// storeKeyPrefix is the key prefix for namespacing within etcd.
	storeKeyPrefix string
	// etcdCertPath is the TLS client certificate for etcd, auto-detected for https.
	etcdCertPath string
	// etcdKeyPath is the TLS client key for etcd, auto-detected for https.
	etcdKeyPath string
	// etcdCACertPath is the TLS CA certificate for verifying etcd, auto-detected for https.
	etcdCACertPath string
}

// resolveStoreDefaults determines the store backend and endpoints by checking
// multiple sources in priority order:
//
//  1. CCA_ENDPOINTS environment variable
//  2. /etc/ccattler/endpoints file (written by "cca join")
//  3. Fall back to memory store (no endpoints available)
//
// Command-line flags (--endpoints, --store) parsed later override these defaults.
func resolveStoreDefaults() storeDefaults {
	defaults := storeDefaults{
		storeBackend:   store.BackendMemory,
		etcdEndpoints:  defaultEtcdEndpoints,
		storeKeyPrefix: defaultStoreKeyPrefix,
	}

	if envEndpoints := os.Getenv(endpointsEnvVariable); envEndpoints != "" {
		defaults.storeBackend = store.BackendEtcd
		defaults.etcdEndpoints = envEndpoints
		populateEtcdTLSDefaults(&defaults)
		return defaults
	}

	fileContent, readError := os.ReadFile(endpointsConfigPath)
	if readError == nil {
		trimmedEndpoints := strings.TrimSpace(string(fileContent))
		if trimmedEndpoints != "" {
			defaults.storeBackend = store.BackendEtcd
			defaults.etcdEndpoints = trimmedEndpoints
			populateEtcdTLSDefaults(&defaults)
			return defaults
		}
	}

	return defaults
}

// populateEtcdTLSDefaults sets the etcd client files from the installed PKI
// (M280 names, else node.pem and ca.pem) when the endpoints use https://.
func populateEtcdTLSDefaults(defaults *storeDefaults) {
	if !strings.Contains(defaults.etcdEndpoints, "https://") {
		return
	}
	if etcdClientFiles, found := findInstalledPKIFileSet(installedEtcdClientFileSets); found {
		defaults.etcdCertPath = etcdClientFiles.certificatePath
		defaults.etcdKeyPath = etcdClientFiles.privateKeyPath
		defaults.etcdCACertPath = etcdClientFiles.caCertificatePath
	}
}

// resolveStoreDefaultsForDaemon returns defaults appropriate for long-running
// daemon commands (server, agent) that always use etcd.
func resolveStoreDefaultsForDaemon() storeDefaults {
	defaults := resolveStoreDefaults()
	defaults.storeBackend = store.BackendEtcd
	return defaults
}

// writeEndpointsConfig writes the etcd endpoints to the system-wide config file
// so subsequent CLI commands can auto-detect the store without flags.
func writeEndpointsConfig(endpoints string) error {
	if mkdirError := os.MkdirAll("/etc/ccattler", 0750); mkdirError != nil {
		return mkdirError
	}
	return os.WriteFile(endpointsConfigPath, []byte(endpoints+"\n"), 0600)
}
