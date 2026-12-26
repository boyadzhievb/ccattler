// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Agent command implementation for the cca CLI.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/agent"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/storage"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// subnetRetryFirstPause is the first pause before the node's subnet is read again.
const subnetRetryFirstPause = 2 * time.Second

// agentCommandConfig holds parsed flags for the "agent" command, which runs
// the node agent against a shared state store.
type agentCommandConfig struct {
	storeBackend           store.Backend
	etcdEndpoints          string
	storeKeyPrefix         string
	nodeID                 string
	runtimeBackend         string
	advertiseAddress       string
	tlsCertPath            string
	tlsKeyPath             string
	tlsCACertPath          string
	etcdCertPath           string
	etcdKeyPath            string
	etcdCACertPath         string
	proxyEnabled           bool
	proxyListenAddress     string
	proxyTLSListenAddress  string // gate HTTPS listener; defaults to the proxy host on port 443
	logLevel               string
	logFormat              string
	apiServerAddress       string // apiServerAddress is the control-plane API (host:port) for secret delivery; defaults to /etc/ccattler/server-address.
	debugListenAddress     string // debugListenAddress is the address for the agent debug HTTP API (e.g. "127.0.0.1:9771").
	secretAPIListenAddress string // secretAPIListenAddress is the address for the per-instance secret HTTP API (e.g. "0.0.0.0:9772").
	dataPlaneBackend       string // dataPlaneBackend selects the data plane provider: "auto", "nftables", "iptables", "shadow" or "ebpf" (default "auto").
	clusterCIDR            string // clusterCIDR overrides the default overlay network CIDR for container IPs (e.g. "10.100.0.0/16").
	networkMode            string // networkMode selects overlay networking: "local" (bridge only) or "vxlan" (cross-node tunnels).
	dnsUpstream            string // dnsUpstream is the control plane DNS address for cca.local queries (e.g. "10.0.0.5:15353").
	storageBackend         string // storageBackend selects the storage provider: "local" or "nfs" (empty means no storage).
	storageDirectory       string // storageDirectory is the base path for volume storage (e.g. "/var/lib/cca/volumes" for local, "/mnt/nfs/cca-volumes" for NFS).
}

// parseAgentCommandArgs parses the flags following "agent". An unknown flag,
// a flag without its value and a positional argument are errors (M227).
func parseAgentCommandArgs(args []string) (agentCommandConfig, error) {
	defaults := resolveStoreDefaultsForDaemon()
	parsedConfig := agentCommandConfig{
		storeBackend:     defaults.storeBackend,
		etcdEndpoints:    defaults.etcdEndpoints,
		storeKeyPrefix:   defaults.storeKeyPrefix,
		runtimeBackend:   "containerd",
		dataPlaneBackend: "auto",
	}

	flagSet := newDaemonFlagSet("agent")
	registerAgentNodeFlags(flagSet, &parsedConfig)
	registerAgentListenerFlags(flagSet, &parsedConfig)
	if parseError := parseDaemonFlagSet(flagSet, args); parseError != nil {
		return parsedConfig, parseError
	}

	if parsedConfig.proxyEnabled && parsedConfig.proxyListenAddress == "" {
		parsedConfig.proxyListenAddress = "0.0.0.0:80"
	}
	if parsedConfig.proxyEnabled && parsedConfig.proxyTLSListenAddress == "" {
		parsedConfig.proxyTLSListenAddress = deriveGateHTTPSListenAddress(parsedConfig.proxyListenAddress)
	}
	return parsedConfig, validateAgentCommandConfig(parsedConfig)
}

// registerAgentNodeFlags registers the store, TLS, logging, runtime, network
// and storage flags of `cca agent`.
func registerAgentNodeFlags(flagSet *flag.FlagSet, parsedConfig *agentCommandConfig) {
	registerStoreFlags(flagSet, &parsedConfig.storeBackend, &parsedConfig.etcdEndpoints, &parsedConfig.storeKeyPrefix)
	registerCertificateFlags(flagSet,
		tlsFileFlagTargets{certificatePath: &parsedConfig.tlsCertPath, privateKeyPath: &parsedConfig.tlsKeyPath,
			caCertificatePath: &parsedConfig.tlsCACertPath},
		tlsFileFlagTargets{certificatePath: &parsedConfig.etcdCertPath, privateKeyPath: &parsedConfig.etcdKeyPath,
			caCertificatePath: &parsedConfig.etcdCACertPath})
	registerLogFlags(flagSet, &parsedConfig.logLevel, &parsedConfig.logFormat)
	flagSet.StringVar(&parsedConfig.nodeID, "node-id", "", "name of this node (required)")
	flagSet.StringVar(&parsedConfig.runtimeBackend, "runtime", parsedConfig.runtimeBackend,
		"workload runtime: process, container or containerd")
	flagSet.StringVar(&parsedConfig.dataPlaneBackend, "dataplane", parsedConfig.dataPlaneBackend,
		"data plane: auto, nftables, iptables, shadow or ebpf")
	flagSet.StringVar(&parsedConfig.clusterCIDR, "cluster-cidr", "", "overlay network CIDR for container IPs")
	flagSet.StringVar(&parsedConfig.networkMode, "network-mode", "", "overlay networking: local or vxlan")
	flagSet.StringVar(&parsedConfig.dnsUpstream, "dns-upstream", "", "control-plane DNS address for cca.local names")
	flagSet.StringVar(&parsedConfig.storageBackend, "storage-backend", "", "volume storage: local or nfs (without it, instances whose service declares a volume do not start)")
	flagSet.StringVar(&parsedConfig.storageDirectory, "storage-dir", "", "base directory for volumes (with --storage-backend)")
}

// registerAgentListenerFlags registers the addresses `cca agent` listens on or
// connects to; either gate proxy listen flag also enables the proxy.
func registerAgentListenerFlags(flagSet *flag.FlagSet, parsedConfig *agentCommandConfig) {
	flagSet.StringVar(&parsedConfig.advertiseAddress, "advertise-address", "", "address other nodes use to reach this node")
	flagSet.StringVar(&parsedConfig.apiServerAddress, "api-server", "", "control-plane API address (host:port) for secret delivery")
	flagSet.StringVar(&parsedConfig.debugListenAddress, "debug-listen", "", "listen address of the agent debug API")
	flagSet.StringVar(&parsedConfig.secretAPIListenAddress, "secret-api-listen", "", "listen address of the per-instance secret API")
	flagSet.BoolVar(&parsedConfig.proxyEnabled, "proxy", false, "start the gate proxy (default listen 0.0.0.0:80)")
	flagSet.Func("proxy-listen", "gate proxy HTTP listen address; enables --proxy", func(flagValue string) error {
		parsedConfig.proxyListenAddress = flagValue
		parsedConfig.proxyEnabled = true
		return nil
	})
	flagSet.Func("proxy-tls-listen", "gate proxy HTTPS listen address; enables --proxy", func(flagValue string) error {
		parsedConfig.proxyTLSListenAddress = flagValue
		parsedConfig.proxyEnabled = true
		return nil
	})
}

// validateAgentCommandConfig rejects unknown backend names and incomplete
// flag groups (storage directory, TLS file trio).
func validateAgentCommandConfig(parsedConfig agentCommandConfig) error {
	if _, backendError := store.ParseBackend(string(parsedConfig.storeBackend)); backendError != nil {
		return backendError
	}
	if !slices.Contains(runtime.Backends(), runtime.Backend(parsedConfig.runtimeBackend)) {
		return fmt.Errorf("unknown runtime %q (must be \"process\", \"container\", or \"containerd\")", parsedConfig.runtimeBackend)
	}
	knownDataPlaneBackends := map[string]bool{"auto": true, "nftables": true, "iptables": true, "shadow": true, "ebpf": true}
	if !knownDataPlaneBackends[parsedConfig.dataPlaneBackend] {
		return fmt.Errorf("unknown dataplane %q (must be \"auto\", \"nftables\", \"iptables\", \"shadow\", or \"ebpf\")", parsedConfig.dataPlaneBackend)
	}
	knownNetworkModes := map[string]bool{"": true, "local": true, "vxlan": true}
	if !knownNetworkModes[parsedConfig.networkMode] {
		return fmt.Errorf("unknown network-mode %q (must be \"local\" or \"vxlan\")", parsedConfig.networkMode)
	}
	if parsedConfig.storageBackend != "" && !supportedStorageBackends[storageBackendName(parsedConfig.storageBackend)] {
		return fmt.Errorf("unknown --storage-backend %q (must be \"local\" or \"nfs\")", parsedConfig.storageBackend)
	}
	if pairError := validateStorageFlagPair(parsedConfig.storageBackend, parsedConfig.storageDirectory); pairError != nil {
		return pairError
	}

	tlsFlagCount := 0
	for _, tlsPath := range []string{parsedConfig.tlsCertPath, parsedConfig.tlsKeyPath, parsedConfig.tlsCACertPath} {
		if tlsPath != "" {
			tlsFlagCount++
		}
	}
	if tlsFlagCount > 0 && tlsFlagCount < 3 {
		return errors.New("--cert, --key, and --ca must all be provided together")
	}
	return nil
}

// executeAgentCommand starts the node agent, which watches the shared state store
// for placements assigned to this node and reconciles the local runtime. It
// registers the node, starts the appropriate runtime, and blocks until Ctrl+C.
func executeAgentCommand(parsedConfig agentCommandConfig) {
	configureLogger(parsedConfig.logLevel, parsedConfig.logFormat)
	if runtime.Backend(parsedConfig.runtimeBackend) == runtime.BackendContainer {
		requireSupportedNerdctl()
	}
	factStore, storeCreationError := createStateStoreFromServerConfig(
		parsedConfig.storeBackend, parsedConfig.etcdEndpoints, parsedConfig.storeKeyPrefix,
		parsedConfig.etcdCertPath, parsedConfig.etcdKeyPath, parsedConfig.etcdCACertPath)
	if storeCreationError != nil {
		fmt.Fprintf(os.Stderr, "error creating %s store: %v\n", parsedConfig.storeBackend, storeCreationError)
		os.Exit(1)
	}
	defer func() { _ = factStore.Close() }()

	if parsedConfig.storeBackend == store.BackendEtcd {
		fmt.Printf("CCattler agent %s connected to etcd at %s (prefix: %s)\n",
			parsedConfig.nodeID, parsedConfig.etcdEndpoints, parsedConfig.storeKeyPrefix)
	}

	agentTLSConfig := loadAgentTLSCredentialsIfPresent(parsedConfig.nodeID, parsedConfig.tlsCertPath, parsedConfig.tlsKeyPath, parsedConfig.tlsCACertPath)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	registerAgentNode(ctx, factStore, parsedConfig.nodeID)

	containerNetworkCIDR := parsedConfig.clusterCIDR
	var vxlanReconciler *agent.VXLANReconciler

	switch parsedConfig.networkMode { //nolint:gocritic // switch kept for future network modes
	case "vxlan":
		overlayNetworkCIDR := network.DefaultClusterCIDR
		if parsedConfig.clusterCIDR != "" {
			overlayNetworkCIDR = parsedConfig.clusterCIDR
		}
		vxlanReconciler = agent.NewVXLANReconciler(parsedConfig.nodeID, factStore, parsedConfig.advertiseAddress, overlayNetworkCIDR)
		// Never a guess: containers get this node's subnet or the agent waits (M360 D12).
		nodeSubnet, subnetError := vxlanReconciler.AwaitSubnet(ctx, subnetRetryFirstPause)
		if subnetError != nil {
			return // stopped while waiting
		}
		containerNetworkCIDR = nodeSubnet
		fmt.Printf("Agent %s: container bridge using node subnet %s\n", parsedConfig.nodeID, nodeSubnet)
		fmt.Printf("Agent %s: VXLAN overlay networking enabled (CIDR: %s)\n", parsedConfig.nodeID, overlayNetworkCIDR)
	}

	runtimeAdapter := createAgentRuntimeAdapter(parsedConfig.runtimeBackend, parsedConfig.advertiseAddress, containerNetworkCIDR)
	nodeAgent := agent.New(parsedConfig.nodeID, factStore, runtimeAdapter)
	// A second agent process of this node ends here; any other failure is retried by every cycle.
	if claimError := nodeAgent.ClaimContainerOwner(ctx); errors.Is(claimError, runtime.ErrContainerOwnerHeld) {
		fmt.Fprintf(os.Stderr, "error: %v\n", claimError)
		os.Exit(1)
	}

	if vxlanReconciler != nil {
		nodeAgent.SetVXLANReconciler(vxlanReconciler)
	}

	// Pass node subnet to agent for data plane providers that need it (e.g. eBPF node registration).
	if containerNetworkCIDR != "" && containerNetworkCIDR != parsedConfig.clusterCIDR {
		nodeAgent.SetNodeSubnet(containerNetworkCIDR)
	}

	if parsedConfig.advertiseAddress != "" {
		nodeAgent.SetAdvertiseAddress(parsedConfig.advertiseAddress)
		dataPlaneProvider := createDataPlaneProvider(parsedConfig.dataPlaneBackend, factStore, "ccattler", parsedConfig.nodeID)
		nodeAgent.SetDataPlaneProvider(dataPlaneProvider)
		fmt.Printf("Agent %s: data plane enabled (advertise-address: %s)\n",
			parsedConfig.nodeID, parsedConfig.advertiseAddress)
	}

	if parsedConfig.advertiseAddress != "" && parsedConfig.dnsUpstream != "" {
		systemUpstream := network.ParseSystemResolvers("/etc/resolv.conf", parsedConfig.advertiseAddress)
		dnsForwarder := network.NewDNSForwarder(
			net.JoinHostPort(parsedConfig.advertiseAddress, nodeDNSForwarderPort),
			parsedConfig.dnsUpstream,
			systemUpstream,
		)
		nodeAgent.SetDNSForwarder(dnsForwarder)
		fmt.Printf("Agent %s: DNS forwarder enabled (cca upstream: %s, system upstream: %s)\n",
			parsedConfig.nodeID, parsedConfig.dnsUpstream, systemUpstream)
	}

	secretMaterialStore := configureAgentSecretDelivery(nodeAgent, parsedConfig, agentTLSConfig)
	configureAgentStorageProvider(nodeAgent, parsedConfig)

	if parsedConfig.secretAPIListenAddress != "" {
		secretAPIServer := agent.NewSecretAPIServer(parsedConfig.nodeID, parsedConfig.secretAPIListenAddress, secretMaterialStore, factStore)
		nodeAgent.SetSecretAPIServer(secretAPIServer)
		go func() {
			if secretAPIError := secretAPIServer.Start(ctx); secretAPIError != nil {
				logging.Default().Error("secret API server error", "node", parsedConfig.nodeID, "error", secretAPIError.Error())
			}
		}()
		fmt.Printf("Agent %s: secret API listening on %s\n", parsedConfig.nodeID, parsedConfig.secretAPIListenAddress)
	}

	agentLoopDone := make(chan struct{})
	go func() {
		defer close(agentLoopDone)
		if runError := nodeAgent.Run(ctx); runError != nil {
			logging.Default().Error("node agent exited with error", "node", parsedConfig.nodeID, "error", runError.Error())
		}
	}()

	if parsedConfig.debugListenAddress != "" {
		startAgentDebugServer(ctx, factStore, runtimeAdapter, parsedConfig, agentTLSConfig)
	}

	go agent.PublishGateProxyCapabilityUntilDone(ctx, factStore, parsedConfig.nodeID, parsedConfig.proxyEnabled)
	if parsedConfig.proxyEnabled {
		gateKeyCache := startAgentGateKeySync(ctx, factStore, parsedConfig, agentTLSConfig)
		startAgentHTTPProxy(ctx, factStore, gateKeyCache, parsedConfig.nodeID, parsedConfig.proxyListenAddress, parsedConfig.proxyTLSListenAddress)
	}

	fmt.Printf("Agent %s running (runtime: %s). Watching for placements. Press Ctrl+C to stop.\n",
		parsedConfig.nodeID, parsedConfig.runtimeBackend)

	<-ctx.Done()
	fmt.Printf("\nAgent %s shutting down...\n", parsedConfig.nodeID)
	select {
	case <-agentLoopDone: // no cycle starts or stops a container while they are all stopped
	case <-time.After(agentLoopStopTimeout):
		logging.Default().Warn("the agent loop has not ended, stopping the workloads anyway", "node", parsedConfig.nodeID)
	}
	performAgentShutdownCleanup(nodeAgent, runtimeAdapter)
}

// agentLoopStopTimeout bounds the wait for the agent loop to end before the workloads are stopped.
const agentLoopStopTimeout = 5 * time.Second

// registerAgentNode registers this node with its real schedulable capacity
// (agent.DetectNodeCapacity: all CPUs, MemTotal minus the system reserve).
// The simulated 4000m / 8192Mi default let the scheduler overcommit small
// machines; run and demo modes keep it through registerLocalNode.
func registerAgentNode(ctx context.Context, factStore store.StateStore, nodeID string) {
	nodeCapacity := agent.DetectNodeCapacity()
	if writeError := types.WriteNode(ctx, factStore, types.Node{
		ID: nodeID, State: types.NodeAlive,
		CapacityCPU: nodeCapacity.CPUMillicores, CapacityMemory: nodeCapacity.MemoryMiB,
		AvailableCPU: nodeCapacity.CPUMillicores, AvailableMemory: nodeCapacity.MemoryMiB,
	}); writeError != nil {
		logging.Default().Error("failed to write node", "node", nodeID, "error", writeError.Error())
		return
	}
	fmt.Printf("Agent %s: capacity %dm CPU, %dMi memory — %s\n",
		nodeID, nodeCapacity.CPUMillicores, nodeCapacity.MemoryMiB, nodeCapacity.Source)
}

// startAgentDebugServer starts the debug API and publishes its URL. With TLS
// credentials it requires mTLS from a cluster-admin principal (the API server
// proxy, Flow 24); without them a non-loopback address is a configuration
// error and the agent exits.
func startAgentDebugServer(ctx context.Context, factStore store.StateStore, runtimeAdapter runtime.Runtime, parsedConfig agentCommandConfig, agentTLSConfig *tls.Config) {
	debugServer := agent.NewDebugServer(parsedConfig.nodeID, parsedConfig.debugListenAddress, runtimeAdapter, runtime.ContainerdLogBaseDir)
	if agentTLSConfig != nil {
		debugServer.SetMutualTLS(agentTLSConfig, agent.NewClusterAdminGrantChecker(factStore))
	}
	if securityError := debugServer.CheckListenSecurity(); securityError != nil {
		fmt.Fprintf(os.Stderr, "error: agent %s: %v\n", parsedConfig.nodeID, securityError)
		os.Exit(1)
	}
	go func() {
		if debugError := debugServer.Start(ctx); debugError != nil {
			logging.Default().Error("debug API server error", "node", parsedConfig.nodeID, "error", debugError.Error())
		}
	}()

	publishedDebugURL := buildPublishedDebugURL(parsedConfig.debugListenAddress, parsedConfig.advertiseAddress, agentTLSConfig != nil)
	if _, putError := factStore.Put(ctx, types.KeyObservedNodeDebugAddress(parsedConfig.nodeID), []byte(publishedDebugURL)); putError != nil {
		logging.Default().Error("failed to publish debug address", "node", parsedConfig.nodeID, "error", putError.Error())
	}
	fmt.Printf("Agent %s: debug API listening on %s (published as %s)\n", parsedConfig.nodeID, parsedConfig.debugListenAddress, publishedDebugURL)
}

// buildPublishedDebugURL returns the debug API URL other components use. A
// TLS listener is published as https:// on the reachable address; a plain
// listener is loopback-only and published as http:// on its listen address.
func buildPublishedDebugURL(debugListenAddress string, advertiseAddress string, tlsEnabled bool) string {
	if tlsEnabled {
		return "https://" + buildPublishableDebugAddress(debugListenAddress, advertiseAddress)
	}
	return "http://" + debugListenAddress
}

// loadAgentTLSCredentialsIfPresent discovers TLS credentials in the default data
// directory if no explicit paths were provided, and loads them if found. Prints
// status messages about credential discovery and loading. Returns the mTLS
// server config built from the credentials, or nil when none were found.
func loadAgentTLSCredentialsIfPresent(nodeID, tlsCertPath, tlsKeyPath, tlsCACertPath string) *tls.Config {
	if tlsCertPath == "" {
		if nodeIdentityFiles, found := findInstalledPKIFileSet(installedNodeIdentityFileSets); found {
			tlsCertPath = nodeIdentityFiles.certificatePath
			tlsKeyPath = nodeIdentityFiles.privateKeyPath
			tlsCACertPath = nodeIdentityFiles.caCertificatePath
			fmt.Printf("Agent %s auto-discovered credentials %s\n", nodeID, tlsCertPath)
		}
	}
	if tlsCertPath == "" {
		return nil
	}
	agentTLSConfig := loadServerTLSConfig(tlsCertPath, tlsKeyPath, tlsCACertPath, false)
	fmt.Printf("Agent %s TLS credentials loaded\n", nodeID)
	return agentTLSConfig
}

// createAgentRuntimeAdapter creates the appropriate runtime adapter based on
// the configured backend. For "container" it creates a ContainerRuntime (nerdctl)
// with the cluster network configured. For "containerd" it creates a
// ContainerdRuntime that talks to containerd directly via gRPC, bypassing nerdctl.
// For "process" it creates a ProcessRuntime. When clusterCIDR is empty the
// default overlay CIDR is used.
func createAgentRuntimeAdapter(runtimeBackend string, advertiseAddress string, clusterCIDR string) runtime.Runtime {
	overlayNetworkCIDR := network.DefaultClusterCIDR
	if clusterCIDR != "" {
		overlayNetworkCIDR = clusterCIDR
	}

	switch runtime.Backend(runtimeBackend) {
	case runtime.BackendContainerd:
		containerdRuntime, connectError := runtime.NewContainerdRuntime("")
		if connectError != nil {
			fmt.Fprintf(os.Stderr, "error: cannot connect to containerd: %v\n", connectError)
			os.Exit(1)
		}
		containerdRuntime.SetNetwork("cca-net", overlayNetworkCIDR)
		if advertiseAddress != "" {
			containerdRuntime.SetDNS(advertiseAddress)
		}
		return containerdRuntime

	case runtime.BackendContainer:
		if _, lookupError := exec.LookPath("nerdctl"); lookupError != nil {
			fmt.Fprintln(os.Stderr, "error: nerdctl is not installed or not in PATH")
			os.Exit(1)
		}
		containerRuntime := runtime.NewContainerRuntime()
		containerRuntime.SetNetwork("cca-net", overlayNetworkCIDR)
		if advertiseAddress != "" {
			containerRuntime.SetDNS(advertiseAddress)
		}
		return containerRuntime

	default:
		return runtime.NewProcessRuntime()
	}
}

// dataPlaneToolProbes checks whether the host tools behind the nftables and
// iptables data planes are usable. Each probe returns nil when its tool works.
type dataPlaneToolProbes struct {
	nftablesAvailable func() error // nftablesAvailable probes the nft CLI and kernel support.
	iptablesAvailable func() error // iptablesAvailable probes the iptables CLI and nat table.
}

// hostDataPlaneToolProbes probes the real host tools.
var hostDataPlaneToolProbes = dataPlaneToolProbes{
	nftablesAvailable: network.CheckNftablesAvailable,
	iptablesAvailable: network.CheckIptablesAvailable,
}

// resolveRuleBasedDataPlaneBackend resolves "auto", "nftables", "iptables"
// and "shadow" to the backend that will run, failing when its host tool is
// missing instead of starting a data plane that cannot program rules. Other
// backends pass through unchanged.
func resolveRuleBasedDataPlaneBackend(requestedBackend string, toolProbes dataPlaneToolProbes) (string, error) {
	switch requestedBackend {
	case "nftables":
		if probeError := toolProbes.nftablesAvailable(); probeError != nil {
			return "", fmt.Errorf("--dataplane nftables: %w (install the nftables package)", probeError)
		}
		return requestedBackend, nil
	case "iptables", "shadow":
		if probeError := toolProbes.iptablesAvailable(); probeError != nil {
			return "", fmt.Errorf("--dataplane %s: %w (install the iptables package)", requestedBackend, probeError)
		}
		return requestedBackend, nil
	case "ebpf":
		return requestedBackend, nil
	}
	nftablesError := toolProbes.nftablesAvailable()
	if nftablesError == nil {
		return "nftables", nil
	}
	if iptablesError := toolProbes.iptablesAvailable(); iptablesError != nil {
		return "", fmt.Errorf("no data plane backend available: nftables: %v; iptables: %v (install the nftables package)", nftablesError, iptablesError)
	}
	return "iptables", nil
}

// createDataPlaneProvider selects the data plane implementation based on
// the --dataplane flag ("auto": nftables, else iptables; "shadow": iptables
// active, nftables generated for comparison; "ebpf" needs the ebpf build tag).
// Exits when the selected backend's host tool is missing.
func createDataPlaneProvider(dataPlaneBackend string, factStore store.StateStore, clusterName string, nodeID string) network.DataPlaneProvider {
	resolvedBackend, resolveError := resolveRuleBasedDataPlaneBackend(dataPlaneBackend, hostDataPlaneToolProbes)
	if resolveError != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", resolveError)
		os.Exit(1)
	}
	isAutoSelected := dataPlaneBackend != resolvedBackend
	switch resolvedBackend {
	case "nftables":
		if isAutoSelected {
			fmt.Println("Data plane: nftables (auto-detected)")
		} else {
			fmt.Println("Data plane: nftables (forced)")
		}
		return network.NewNftablesDataPlane()
	case "iptables":
		if isAutoSelected {
			fmt.Println("Data plane: iptables (nftables not available, falling back)")
		} else {
			fmt.Println("Data plane: iptables (forced)")
		}
		return network.NewIptablesDataPlane()
	case "shadow":
		fmt.Println("Data plane: shadow (iptables active, nftables generating for comparison)")
		return network.NewShadowDataPlane()
	case "ebpf":
		ebpfFactory := network.LookupDataPlaneFactory("ebpf")
		if ebpfFactory == nil {
			fmt.Fprintln(os.Stderr, "error: ebpf data plane requested but not compiled in (build with -tags ebpf)")
			os.Exit(1)
		}
		fmt.Println("Data plane: independent eBPF (socket LB + tc DNAT)")
		return ebpfFactory(factStore, clusterName, nodeID)
	default:
		fmt.Fprintf(os.Stderr, "error: unknown data plane backend %q\n", resolvedBackend)
		os.Exit(1)
		return nil
	}
}

// defaultGateHTTPSPort is the port the gate HTTPS listener uses when
// --proxy-tls-listen is not given.
const defaultGateHTTPSPort = "443"

// nodeDNSForwarderPort is the port of the agent's DNS forwarder on the advertise
// address, which the node's containers query (setup.sh prints its rule, M286 D5).
const nodeDNSForwarderPort = "53"

// deriveGateHTTPSListenAddress returns the proxy listen host with the default
// gate HTTPS port, so both listeners bind the same interface.
func deriveGateHTTPSListenAddress(proxyListenAddress string) string {
	proxyHost, _, splitError := net.SplitHostPort(proxyListenAddress)
	if splitError != nil {
		proxyHost = "0.0.0.0"
	}
	return net.JoinHostPort(proxyHost, defaultGateHTTPSPort)
}

// startAgentGateKeySync creates the tmpfs gate-key cache and starts the
// syncer that fills it from POST /api/node/gate-keys (Flow 28). Without a node
// certificate or API address it only serves pairs cached earlier this boot.
func startAgentGateKeySync(ctx context.Context, factStore store.StateStore, parsedConfig agentCommandConfig, agentTLSConfig *tls.Config) *agent.GateKeyCache {
	gateKeyCache := agent.NewGateKeyCache(agent.DefaultGateKeyCacheDirectory)
	gateKeyCache.RequireMemoryFilesystem()
	// Load before the proxy starts, so the first handshakes after a restart
	// already find the cached pairs.
	fmt.Printf("Agent %s: gate-key cache loaded (%d gates)\n", parsedConfig.nodeID, gateKeyCache.Load())
	var gateKeyFetcher agent.GateKeyFetcher
	if apiServerAddress := resolveAgentAPIServerAddress(parsedConfig); agentTLSConfig != nil && apiServerAddress != "" {
		gateKeyFetcher = agent.NewHTTPGateKeyClient(apiServerAddress, buildMTLSClientTLSConfig(agentTLSConfig))
	} else {
		fmt.Fprintf(os.Stderr, "Agent %s: gate-key delivery not configured (needs node certificate and --api-server); gate TLS unavailable\n", parsedConfig.nodeID)
	}
	go agent.NewGateKeySyncer(parsedConfig.nodeID, factStore, gateKeyFetcher, gateKeyCache).Run(ctx)
	return gateKeyCache
}

// startAgentHTTPProxy starts the gate proxy: plain HTTP with Host header
// routing on proxyListenAddress, and gate HTTPS (certificate by SNI from the
// delivered gate-key cache) on proxyTLSListenAddress.
func startAgentHTTPProxy(ctx context.Context, factStore store.StateStore, gateCertificateSource network.GateCertificateSource, nodeID, proxyListenAddress, proxyTLSListenAddress string) {
	serviceResolver := network.NewStoreBackedResolver(factStore)
	serviceProxy := network.NewUserSpaceProxy(serviceResolver, proxyListenAddress, factStore)
	serviceProxy.SetGateCertificateSource(gateCertificateSource)
	serviceProxy.SetLocalNodeID(nodeID)
	go func() {
		if proxyStartError := serviceProxy.Start(ctx); proxyStartError != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "Proxy error: %v\n", proxyStartError)
		}
	}()
	go func() {
		if tlsStartError := serviceProxy.StartTLS(ctx, proxyTLSListenAddress); tlsStartError != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "Gate HTTPS proxy error: %v\n", tlsStartError)
		}
	}()
	fmt.Printf("Agent %s: HTTP proxy listening on %s, gate HTTPS on %s (Host/SNI routing)\n",
		nodeID, proxyListenAddress, proxyTLSListenAddress)
}

// performAgentShutdownCleanup cleans up the data plane provider, VXLAN overlay,
// and stops all running workloads when the agent is shutting down.
func performAgentShutdownCleanup(nodeAgent *agent.Agent, runtimeAdapter runtime.Runtime) {
	defer nodeAgent.KeepHeartbeats()() // until everything below has ended (M358)
	if nodeAgent.DataPlaneProvider() != nil {
		if cleanupError := nodeAgent.DataPlaneProvider().Cleanup(context.Background()); cleanupError != nil {
			logging.Default().Error("data plane cleanup failed", "error", cleanupError.Error())
		}
	}
	if nodeAgent.VXLANReconciler() != nil {
		nodeAgent.VXLANReconciler().Cleanup(context.Background())
	}
	nodeAgent.StopAllWorkloads(context.Background())
	if closer, closes := runtimeAdapter.(io.Closer); closes {
		_ = closer.Close()
	}
}

// configureAgentSecretDelivery sets up control-plane secret delivery (Flow 27):
// the agent holds no key and never reads secrets/. It needs the node mTLS
// identity and the API address (--api-server, else the address saved by
// cca join). Without them, instances that need secrets wait with reason
// delivery_not_configured. Returns the tmpfs material store.
func configureAgentSecretDelivery(nodeAgent *agent.Agent, parsedConfig agentCommandConfig, agentTLSConfig *tls.Config) *agent.SecretMaterialStore {
	secretMaterialStore := agent.NewSecretMaterialStore(agent.DefaultSecretMaterialDirectory)
	secretMaterialStore.RequireMemoryFilesystem()
	apiServerAddress := resolveAgentAPIServerAddress(parsedConfig)
	if agentTLSConfig == nil || apiServerAddress == "" {
		nodeAgent.SetSecretDelivery(nil, secretMaterialStore)
		fmt.Fprintf(os.Stderr, "Agent %s: secret delivery not configured (needs node certificate and --api-server); instances that need secrets will wait\n", parsedConfig.nodeID)
		return secretMaterialStore
	}
	deliveryClient := agent.NewHTTPSecretDeliveryClient(apiServerAddress, buildMTLSClientTLSConfig(agentTLSConfig))
	nodeAgent.SetSecretDelivery(deliveryClient, secretMaterialStore)
	fmt.Printf("Agent %s: secret delivery from %s (material on %s)\n", parsedConfig.nodeID, apiServerAddress, agent.DefaultSecretMaterialDirectory)
	return secretMaterialStore
}

// resolveAgentAPIServerAddress returns --api-server, else the address saved by
// cca join, else "" (delivery not configured).
func resolveAgentAPIServerAddress(parsedConfig agentCommandConfig) string {
	if parsedConfig.apiServerAddress != "" {
		return parsedConfig.apiServerAddress
	}
	if fileContent, readError := os.ReadFile(serverAddressConfigPath); readError == nil {
		return strings.TrimSpace(string(fileContent))
	}
	return ""
}

// configureAgentStorageProvider sets up the agent's storage provider based on
// the --storage-backend and --storage-dir flags. When not set, the agent has no
// storage backend: it prints one line saying that instances whose service
// declares a volume do not start on this node (M316).
func configureAgentStorageProvider(nodeAgent *agent.Agent, parsedConfig agentCommandConfig) {
	if parsedConfig.storageBackend == "" {
		fmt.Printf("Agent %s: no storage backend: instances whose service declares a volume do not start on this node "+
			"(set --storage-backend and --storage-dir)\n", parsedConfig.nodeID)
		return
	}

	switch storageBackendName(parsedConfig.storageBackend) {
	case storageBackendLocal:
		localStorageProvider, createError := storage.NewLocalPathStorageProvider(parsedConfig.storageDirectory)
		if createError != nil {
			fmt.Fprintf(os.Stderr, "error: create local storage provider: %v\n", createError)
			os.Exit(1)
		}
		nodeAgent.SetStorageProvider(localStorageProvider)
		fmt.Printf("Agent %s: storage enabled (local-path: %s)\n",
			parsedConfig.nodeID, parsedConfig.storageDirectory)
	case storageBackendNFS:
		nfsStorageProvider, createError := storage.NewNFSStorageProvider(parsedConfig.storageDirectory)
		if createError != nil {
			fmt.Fprintf(os.Stderr, "error: create NFS storage provider: %v\n", createError)
			os.Exit(1)
		}
		nodeAgent.SetStorageProvider(nfsStorageProvider)
		fmt.Printf("Agent %s: storage enabled (NFS: %s)\n",
			parsedConfig.nodeID, parsedConfig.storageDirectory)

		localVolumePath := "/var/lib/cca/volumes"
		localStorageProvider, localCreateError := storage.NewLocalPathStorageProvider(localVolumePath)
		if localCreateError != nil {
			fmt.Fprintf(os.Stderr, "warning: local storage fallback unavailable: %v\n", localCreateError)
		} else {
			nodeAgent.SetLocalStorageProvider(localStorageProvider)
			fmt.Printf("Agent %s: local storage fallback enabled (%s)\n",
				parsedConfig.nodeID, localVolumePath)
		}
	}
}

// buildPublishableDebugAddress returns the debug API address that remote
// clients should use. When the listen address binds to 0.0.0.0 or 127.0.0.1
// and an advertise address is configured, the advertise IP replaces the host
// portion so the address is reachable from other machines.
func buildPublishableDebugAddress(debugListenAddress string, advertiseAddress string) string {
	if advertiseAddress == "" {
		return debugListenAddress
	}
	host, port, splitError := net.SplitHostPort(debugListenAddress)
	if splitError != nil {
		return debugListenAddress
	}
	if host == "0.0.0.0" || host == "127.0.0.1" || host == "" {
		return net.JoinHostPort(advertiseAddress, port)
	}
	return debugListenAddress
}
