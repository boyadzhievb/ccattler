// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Server command implementation for the cca CLI.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/cloud"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// defaultAPIListenPort is the default port for the CCattler API server.
	defaultAPIListenPort = "9770"

	// defaultCACertificateValidity is the validity period for the self-signed
	// CA certificate created in auto-TLS mode.
	defaultCACertificateValidity = 10 * 365 * 24 * time.Hour

	// defaultServerCertificateTTL is the TTL for server TLS certificates,
	// which are automatically rotated before expiry.
	defaultServerCertificateTTL = 24 * time.Hour

	// defaultNodeCertificateTTL is the lifetime for certificates issued to nodes
	// during enrollment. This is distinct from the join token TTL (set via --ttl).
	defaultNodeCertificateTTL = 365 * 24 * time.Hour

	// defaultDNSListenPort is the default port for the built-in DNS server.
	defaultDNSListenPort = "15353"
)

// serverCommandConfig holds parsed flags for the "server" command, which runs
// the control plane (controllers + API) against a shared state store.
type serverCommandConfig struct {
	// storeBackend selects the state store implementation (store.Backends).
	storeBackend store.Backend
	// etcdEndpoints is the comma-separated list of etcd server addresses.
	etcdEndpoints string
	// storeKeyPrefix is the key prefix for namespacing within a shared etcd cluster.
	storeKeyPrefix string
	// listenAddress is the host:port the API server binds to.
	listenAddress string
	// tlsEnabled turns on mTLS for the API server with an auto-generated CA.
	tlsEnabled bool
	// tlsCertPath is the path to a PEM-encoded server certificate file.
	tlsCertPath string
	// tlsKeyPath is the path to a PEM-encoded server private key file.
	tlsKeyPath string
	// tlsCACertPath is the path to a PEM-encoded CA certificate for verifying client certs.
	tlsCACertPath string
	// tlsCAKeyPath is the path to a PEM-encoded CA private key for signing enrollment certs.
	// When provided alongside --cert/--key/--ca, enables node enrollment via cca join.
	tlsCAKeyPath string
	// etcdCertPath is the path to a PEM-encoded client certificate for etcd mTLS.
	etcdCertPath string
	// etcdKeyPath is the path to a PEM-encoded client private key for etcd mTLS.
	etcdKeyPath string
	// etcdCACertPath is the path to a PEM-encoded CA certificate for verifying etcd server certs.
	etcdCACertPath string
	// gateCACertPath is the gate HTTPS CA certificate that signs gate certificates (M280 D3).
	gateCACertPath string
	// gateCAKeyPath is the gate HTTPS CA private key; set together with gateCACertPath.
	gateCAKeyPath string
	// controlPlaneNodeCertificatePath is this host's node identity (node-identity-for-api.pem);
	// the server records that node as enrolled (M280 SA-H1). Empty: the server certificate's CN, as before.
	controlPlaneNodeCertificatePath string
	// etcdAccessCAKeyPath is the private key of the etcd access CA (--etcd-ca); with it,
	// enrollment issues each node its own etcd client certificate (M280 D4).
	etcdAccessCAKeyPath string
	// dnsEnabled starts the built-in DNS server alongside the control plane.
	dnsEnabled bool
	// dnsListenAddress is the host:port the DNS server binds to (default ":15353").
	dnsListenAddress string
	// logLevel controls the minimum severity of log messages (debug/info/warn/error).
	logLevel string
	// logFormat selects human-readable or JSON log output (human/json).
	logFormat string
	// apiOnly runs the stateless API server without controllers, for horizontal scaling.
	apiOnly bool
	// controllersOnly runs leader-elected controllers without the API server.
	controllersOnly bool
	// nodeID identifies this control-plane replica for leader election (defaults to hostname).
	nodeID string
	// cloudProviderName selects the cloud provider for node lifecycle, load balancers,
	// and routes. Empty means no cloud integration. Valid: "aws", "gcp", "azure", "simulator".
	cloudProviderName string
	// cloudRegion is the cloud region for the provider (e.g. "us-east-1").
	cloudRegion string
	// oidcIssuerURL is the external OIDC provider's issuer URL (e.g. "https://accounts.google.com").
	// When set, enables external OIDC authentication in the authenticator chain.
	oidcIssuerURL string
	// oidcClientID is the OAuth2 client ID for the external OIDC provider.
	oidcClientID string
	// oidcClaimTeam is the JWT claim name used to extract team membership from
	// external OIDC tokens (default: "team").
	oidcClaimTeam string
	// authnWebhookURL is the HTTPS endpoint to POST bearer tokens to for
	// external webhook-based authentication.
	authnWebhookURL string
	// clusterCIDR overrides the default overlay network CIDR for container IPs (e.g. "10.100.0.0/16").
	clusterCIDR string
	// vipCIDR overrides the default service virtual IP CIDR (e.g. "10.200.0.0/24").
	vipCIDR string
	// secretRootKeyPath is the root key file that protects the secret keyring
	// (Flow 29); ignored when rootKeyProviderName is set.
	secretRootKeyPath string
	// rootKeyProviderName selects a cloud key as the secret root key
	// ("aws-kms" for AWS KMS, "gcp-kms" for GCP Cloud KMS).
	rootKeyProviderName string
	// rootKeyID identifies the cloud key used as the secret root key.
	rootKeyID string
	// keyringRetireGrace is how long a retiring KEK version is kept before it
	// is deleted (--keyring-retire-grace, Flow 30).
	keyringRetireGrace time.Duration
	// tokenIssuerURL is the cluster token issuer (--token-issuer-url): stored at
	// the first start; a later start with a different one refuses (M283).
	tokenIssuerURL string
	// maxUserTokenTTL is the longest lifetime POST /api/user/token mints
	// (--max-user-token-ttl, default 24h).
	maxUserTokenTTL time.Duration
}

// parseServerCommandArgs parses the flags following "server". An unknown flag,
// a flag without its value and a positional argument are errors (M227).
func parseServerCommandArgs(args []string) (serverCommandConfig, error) {
	defaults := resolveStoreDefaultsForDaemon()
	parsedConfig := serverCommandConfig{
		storeBackend:       defaults.storeBackend,
		etcdEndpoints:      defaults.etcdEndpoints,
		storeKeyPrefix:     defaults.storeKeyPrefix,
		listenAddress:      "0.0.0.0:" + defaultAPIListenPort,
		secretRootKeyPath:  security.DefaultSecretRootKeyPath,
		keyringRetireGrace: controllers.DefaultKeyringRetireGrace,
		maxUserTokenTTL:    security.DefaultMaxUserTokenTTL,
	}
	explicitListenProvided := false

	flagSet := newDaemonFlagSet("server")
	registerServerListenerFlags(flagSet, &parsedConfig, &explicitListenProvided)
	registerServerIdentityFlags(flagSet, &parsedConfig)
	registerServerSecretKeyFlags(flagSet, &parsedConfig)
	registerServerTokenFlags(flagSet, &parsedConfig)
	if parseError := parseDaemonFlagSet(flagSet, args); parseError != nil {
		return parsedConfig, parseError
	}
	return finalizeServerCommandConfig(parsedConfig, explicitListenProvided)
}

// registerServerListenerFlags registers the store, TLS, API listener, DNS and
// logging flags of `cca server`.
func registerServerListenerFlags(flagSet *flag.FlagSet, parsedConfig *serverCommandConfig, explicitListenProvided *bool) {
	registerStoreFlags(flagSet, &parsedConfig.storeBackend, &parsedConfig.etcdEndpoints, &parsedConfig.storeKeyPrefix)
	registerCertificateFlags(flagSet,
		tlsFileFlagTargets{certificatePath: &parsedConfig.tlsCertPath, privateKeyPath: &parsedConfig.tlsKeyPath,
			caCertificatePath: &parsedConfig.tlsCACertPath},
		tlsFileFlagTargets{certificatePath: &parsedConfig.etcdCertPath, privateKeyPath: &parsedConfig.etcdKeyPath,
			caCertificatePath: &parsedConfig.etcdCACertPath})
	registerLogFlags(flagSet, &parsedConfig.logLevel, &parsedConfig.logFormat)
	flagSet.Func("listen", "API listen address (default 0.0.0.0:"+defaultAPIListenPort+" with TLS, 127.0.0.1 without)",
		func(flagValue string) error {
			parsedConfig.listenAddress = flagValue
			*explicitListenProvided = true
			return nil
		})
	flagSet.BoolVar(&parsedConfig.tlsEnabled, "tls", false, "mTLS with an auto-generated cluster CA")
	flagSet.StringVar(&parsedConfig.tlsCAKeyPath, "ca-key", "", "PEM CA private key; enables node enrollment (cca join)")
	flagSet.StringVar(&parsedConfig.gateCACertPath, "gate-ca-cert", "", "PEM gate HTTPS CA certificate that signs gate certificates")
	flagSet.StringVar(&parsedConfig.gateCAKeyPath, "gate-ca-key", "", "PEM gate HTTPS CA private key (with --gate-ca-cert)")
	flagSet.StringVar(&parsedConfig.controlPlaneNodeCertificatePath, "control-plane-node-cert", "",
		"PEM node identity of this host's agent; the server records that node as enrolled")
	flagSet.StringVar(&parsedConfig.etcdAccessCAKeyPath, "etcd-access-ca-key", "",
		"PEM private key of the etcd access CA (--etcd-ca); enrollment then issues etcd client certificates")
	flagSet.BoolVar(&parsedConfig.dnsEnabled, "dns", false, "start the built-in DNS server")
	flagSet.Func("dns-listen", "DNS listen address (default :"+defaultDNSListenPort+"); enables --dns",
		func(flagValue string) error {
			parsedConfig.dnsListenAddress = flagValue
			parsedConfig.dnsEnabled = true
			return nil
		})
	flagSet.StringVar(&parsedConfig.clusterCIDR, "cluster-cidr", "", "overlay network CIDR for container IPs")
	flagSet.StringVar(&parsedConfig.vipCIDR, "vip-cidr", "", "service virtual IP CIDR")
}

// registerServerIdentityFlags registers the replica role, cloud provider and
// external authentication flags of `cca server`.
func registerServerIdentityFlags(flagSet *flag.FlagSet, parsedConfig *serverCommandConfig) {
	flagSet.BoolVar(&parsedConfig.apiOnly, "api-only", false, "run the API server without controllers")
	flagSet.BoolVar(&parsedConfig.controllersOnly, "controllers-only", false, "run the controllers without the API server")
	flagSet.StringVar(&parsedConfig.nodeID, "node-id", "", "name of this control-plane replica (default: hostname)")
	flagSet.StringVar(&parsedConfig.cloudProviderName, "cloud-provider", "", "cloud provider: aws, gcp, azure or simulator")
	flagSet.StringVar(&parsedConfig.cloudRegion, "cloud-region", "", "cloud region, e.g. us-east-1")
	flagSet.StringVar(&parsedConfig.oidcIssuerURL, "oidc-issuer", "", "issuer URL of an external OIDC provider")
	flagSet.StringVar(&parsedConfig.oidcClientID, "oidc-client-id", "", "OAuth2 client ID at the OIDC provider")
	flagSet.StringVar(&parsedConfig.oidcClaimTeam, "oidc-claim-team", "", "token claim holding the team (default: team)")
	flagSet.StringVar(&parsedConfig.authnWebhookURL, "authn-webhook-url", "", "HTTPS endpoint that checks bearer tokens")
}

// registerServerSecretKeyFlags registers the secret root key flags of `cca server`.
func registerServerSecretKeyFlags(flagSet *flag.FlagSet, parsedConfig *serverCommandConfig) {
	flagSet.StringVar(&parsedConfig.secretRootKeyPath, "secret-root-key", parsedConfig.secretRootKeyPath,
		"root key file that protects the secret keyring")
	flagSet.StringVar(&parsedConfig.rootKeyProviderName, "root-key-provider", "",
		"cloud key as the secret root key: aws-kms or gcp-kms")
	flagSet.StringVar(&parsedConfig.rootKeyID, "root-key-id", "", "ID of the cloud key (with --root-key-provider)")
	flagSet.Func("keyring-retire-grace", "how long a retiring key version is kept, e.g. 168h",
		func(flagValue string) error {
			retireGrace, graceError := parseKeyringRetireGrace(flagValue)
			if graceError != nil {
				return graceError
			}
			parsedConfig.keyringRetireGrace = retireGrace
			return nil
		})
}

// finalizeServerCommandConfig checks flag combinations and fills the values
// that depend on other flags (DNS and API listen addresses, replica name).
func finalizeServerCommandConfig(parsedConfig serverCommandConfig, explicitListenProvided bool) (serverCommandConfig, error) {
	if parsedConfig.dnsEnabled && parsedConfig.dnsListenAddress == "" {
		parsedConfig.dnsListenAddress = ":" + defaultDNSListenPort
	}

	if _, backendError := store.ParseBackend(string(parsedConfig.storeBackend)); backendError != nil {
		return parsedConfig, backendError
	}

	if parsedConfig.tlsCertPath != "" || parsedConfig.tlsKeyPath != "" || parsedConfig.tlsCACertPath != "" {
		if parsedConfig.tlsCertPath == "" || parsedConfig.tlsKeyPath == "" || parsedConfig.tlsCACertPath == "" {
			return parsedConfig, errors.New("--cert, --key, and --ca must all be specified together")
		}
		parsedConfig.tlsEnabled = true
	}

	if (parsedConfig.gateCACertPath == "") != (parsedConfig.gateCAKeyPath == "") {
		return parsedConfig, errors.New("--gate-ca-cert and --gate-ca-key must be specified together")
	}
	if parsedConfig.etcdAccessCAKeyPath != "" && parsedConfig.etcdCACertPath == "" {
		return parsedConfig, errors.New("--etcd-access-ca-key needs --etcd-ca, the etcd access CA certificate")
	}

	if _, vipPoolError := parseServiceAddressPoolFlag(parsedConfig.vipCIDR); vipPoolError != nil {
		return parsedConfig, vipPoolError
	}

	if parsedConfig.apiOnly && parsedConfig.controllersOnly {
		return parsedConfig, errors.New("--api-only and --controllers-only are mutually exclusive")
	}

	// Without a client ID there is no expected audience, and tokens the
	// provider issued for other applications would be accepted (M228).
	if parsedConfig.oidcIssuerURL != "" && parsedConfig.oidcClientID == "" {
		return parsedConfig, errors.New("--oidc-issuer requires --oidc-client-id (the audience tokens must carry)")
	}
	if parsedConfig.oidcClientID != "" && parsedConfig.oidcIssuerURL == "" {
		return parsedConfig, errors.New("--oidc-client-id requires --oidc-issuer")
	}

	if parsedConfig.nodeID == "" {
		hostname, _ := os.Hostname()
		if hostname != "" {
			parsedConfig.nodeID = hostname
		} else {
			parsedConfig.nodeID = "controlplane-1"
		}
	}

	// Default to localhost-only when TLS is not enabled to prevent exposing
	// the token-authenticated API to the network.
	if !explicitListenProvided && !parsedConfig.tlsEnabled {
		parsedConfig.listenAddress = "127.0.0.1:" + defaultAPIListenPort
	}
	if explicitListenProvided && !parsedConfig.tlsEnabled && strings.HasPrefix(parsedConfig.listenAddress, "0.0.0.0:") {
		fmt.Fprintln(os.Stderr, "WARNING: non-TLS server bound to 0.0.0.0 — use --tls for network-accessible deployments")
	}

	return parsedConfig, nil
}

// createGuardedServerStore opens the server's state store and wraps it with
// the job-marker guard before any component gets it (M296 D11): every
// controller, the API server, the logs and the collector use this one store.
func createGuardedServerStore(parsedConfig serverCommandConfig) (store.StateStore, error) {
	rawStore, storeCreationError := createStateStoreFromServerConfig(
		parsedConfig.storeBackend, parsedConfig.etcdEndpoints, parsedConfig.storeKeyPrefix,
		parsedConfig.etcdCertPath, parsedConfig.etcdKeyPath, parsedConfig.etcdCACertPath)
	if storeCreationError != nil {
		return nil, storeCreationError
	}
	return types.NewJobMarkerGuardedStore(rawStore), nil
}

// serverStoreComponents is the server's one guarded store and the components
// built on it before anything else starts. executeServerCommand takes every
// store-backed dependency from here (M296 D11, D15).
type serverStoreComponents struct {
	factStore       store.StateStore              // factStore is the guarded store every other component gets
	rbacAuthorizer  *security.RBACAuthorizer      // rbacAuthorizer holds the builtin store-layer roles
	auditLog        *security.StoreBackedAuditLog // auditLog persists audit entries in factStore
	authorizedStore *security.AuthorizedStore     // authorizedStore is the API server's store, wrapping factStore
	eventLog        *types.EventLog               // eventLog persists cluster events in factStore
}

// buildServerStoreComponents opens the guarded server store and builds the
// authorization layer and the event log on it. The caller closes factStore.
func buildServerStoreComponents(parsedConfig serverCommandConfig) (serverStoreComponents, error) {
	factStore, storeCreationError := createGuardedServerStore(parsedConfig)
	if storeCreationError != nil {
		return serverStoreComponents{}, storeCreationError
	}
	rbacAuthorizer, auditLog, authorizedStore := initializeAuthorizationLayer(factStore)
	return serverStoreComponents{
		factStore:       factStore,
		rbacAuthorizer:  rbacAuthorizer,
		auditLog:        auditLog,
		authorizedStore: authorizedStore,
		eventLog:        types.NewEventLog(factStore, types.DefaultEventLogMaxEvents),
	}, nil
}

// attachAPIServerLookupStores gives the API server its unaudited stores, all
// the guarded server store: owner and instance lookups (raw so they write no
// audit entry, M230 group 13), persisted audit entries and the watch
// multiplexer. Called before the server serves.
func attachAPIServerLookupStores(statusAPIServer *api.Server, factStore store.StateStore) {
	statusAPIServer.SetServiceOwnerStore(factStore)
	statusAPIServer.SetAuditStore(factStore)
	statusAPIServer.SetWatchMultiplexer(api.NewWatchMultiplexer(factStore))
}

// controllerHandoverTimeout is the longest a stopping server waits for the leadership handover;
// it is above the controllers' stop wait plus the lease release (M377).
const controllerHandoverTimeout = 20 * time.Second

// executeServerCommand starts the control plane: all reconciliation controllers
// and the HTTP API server. It connects to the shared state store and blocks
// until Ctrl+C. No node agent or runtime — that runs separately via "cca agent".
func executeServerCommand(parsedConfig serverCommandConfig) {
	configureLogger(parsedConfig.logLevel, parsedConfig.logFormat)

	if parsedConfig.storeBackend == store.BackendEtcd {
		runServerPreflightChecks(parsedConfig)
	}
	if singleCAWarning := singleCAClusterWarning(parsedConfig); singleCAWarning != "" {
		logging.Default().Warn(singleCAWarning)
	}
	// Verified before the store exists: a bad identity file stops the server
	// before it writes anything or runs as leader.
	verifiedIdentity, identityError := checkServerIdentityFiles(parsedConfig)
	if identityError != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", identityError)
		os.Exit(1)
	}

	storeComponents, storeCreationError := buildServerStoreComponents(parsedConfig)
	if storeCreationError != nil {
		fmt.Fprintf(os.Stderr, "error creating %s store: %v\n", parsedConfig.storeBackend, storeCreationError)
		os.Exit(1)
	}
	factStore := storeComponents.factStore

	if parsedConfig.storeBackend == store.BackendEtcd {
		fmt.Printf("CCattler server connected to etcd at %s (prefix: %s)\n", parsedConfig.etcdEndpoints, parsedConfig.storeKeyPrefix)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	context.AfterFunc(ctx, cancel) // gives the signals back: a second one ends the process at once
	reportStoredInvalidServiceNames(ctx, factStore, logging.Default())

	serverTLSConfig, clusterCertificateAuthority, enrollmentEnabled := resolveServerTLSConfiguration(ctx, parsedConfig)

	runControllers := !parsedConfig.apiOnly
	runAPIServer := !parsedConfig.controllersOnly
	eventLog := storeComponents.eventLog
	// One envelope codec for the secret store, the controllers that seal
	// system-owned secrets (route-tls, gate-key-migration) and the keyring
	// migration (Flow 29).
	keyringCodec := startSecretEnvelopeCodec(ctx, factStore, parsedConfig)
	secretStore := security.NewSecretStore(factStore, keyringCodec)
	// The API's token signing identity lives in the keyring (Flow 37): loaded
	// before anything serves; a lost or unreadable one stops the server.
	var tokenSigningIdentity *security.TokenSigningIdentity
	if runAPIServer {
		tokenSigningIdentity = establishServerTokenSigningIdentity(ctx, factStore, keyringCodec, parsedConfig)
	}

	var electionEnded <-chan struct{} // stays nil, nothing to wait for, without controllers
	if runControllers {
		electionEnded = startControllersWithLeaderElection(ctx, factStore, eventLog, parsedConfig, clusterCertificateAuthority, keyringCodec)
	}

	if runAPIServer {
		configureAndStartAPIServer(ctx, factStore, storeComponents.authorizedStore, storeComponents.rbacAuthorizer, storeComponents.auditLog, eventLog, parsedConfig,
			serverTLSConfig, clusterCertificateAuthority, enrollmentEnabled, secretStore, keyringCodec, verifiedIdentity, tokenSigningIdentity)
	}

	printStartupBannerAndAwaitShutdown(ctx, parsedConfig, runAPIServer)
	closeStoreAfterHandover(factStore, electionEnded, controllerHandoverTimeout)
}

// initializeAuthorizationLayer creates the RBAC authorizer with all builtin
// roles, a store-backed persistent audit log, and an AuthorizedStore that wraps
// the raw fact store with authorization enforcement. Controllers use the raw
// store directly (they are internal trusted components). The API server uses
// the AuthorizedStore as service:api-server, limited by the api-server role;
// users are authorized by capability at the API layer (Flow 25).
func initializeAuthorizationLayer(factStore store.StateStore) (*security.RBACAuthorizer, *security.StoreBackedAuditLog, *security.AuthorizedStore) {
	rbacAuthorizer := security.NewRBACAuthorizer()
	for _, builtinRole := range security.BuiltinRoles() {
		rbacAuthorizer.AddRole(builtinRole)
	}
	auditLog := security.NewStoreBackedAuditLog(factStore, types.DefaultEventLogMaxEvents)
	authorizedStore := security.NewAuthorizedStore(factStore, rbacAuthorizer, auditLog)
	authorizedStore.SetServicePrincipal(security.APIServerPrincipal)
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: security.APIServerPrincipal, RoleName: "api-server"})
	return rbacAuthorizer, auditLog, authorizedStore
}

// startControllersWithLeaderElection builds the leader-elected controllers
// (serverControllers: core, HA-only and the optional route TLS and cloud ones)
// and starts them in an HA runner in the background. The returned channel is
// closed when the leader election has ended.
func startControllersWithLeaderElection(ctx context.Context, factStore store.StateStore, eventLog *types.EventLog, parsedConfig serverCommandConfig, clusterCertificateAuthority *security.CertificateAuthority, keyringCodec *security.KeyringEnvelopeCodec) <-chan struct{} {
	var cloudProviderInstance cloud.CloudProvider
	if parsedConfig.cloudProviderName != "" {
		cloudProviderInstance = createCloudProvider(ctx, parsedConfig.cloudProviderName, parsedConfig.cloudRegion)
		if cloudProviderInstance != nil {
			fmt.Printf("Cloud controllers enabled (provider: %s)\n", parsedConfig.cloudProviderName)
		}
	}
	vipPool, vipPoolError := parseServiceAddressPoolFlag(parsedConfig.vipCIDR)
	if vipPoolError != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", vipPoolError)
		os.Exit(1)
	}
	controllerList := serverControllers(leaderElectedRunner, serverControllerDependencies{
		factStore:          factStore,
		vipPool:            vipPool,
		keyringCodec:       keyringCodec,
		keyringRetireGrace: parsedConfig.keyringRetireGrace,
		routeTLSController: buildRouteTLSController(parsedConfig, clusterCertificateAuthority, keyringCodec),
		cloudProvider:      cloudProviderInstance,
	})
	metricsCollector := controllers.NewMetricsCollector()

	// Each time this server becomes leader it converts before its controllers start: an older
	// leader may have written the old values. Only a leader converts node states (M370 D12).
	haControllerRunner := controllers.NewHARunner(factStore, parsedConfig.nodeID, metricsCollector,
		controllers.LeadershipConversionsPrecondition(factStore), controllerList...)
	haControllerRunner.SetEventLog(eventLog)

	// The runner starts only after the startup migration gave legacy bare
	// recommendations units, so no reader takes old millicores for cores (M243
	// D9). It retries with back-off in the background; the API server and the
	// rest of the server come up meanwhile, only the controllers wait.
	return runElectionInBackground(ctx, factStore, func(electionContext context.Context) error {
		fmt.Printf("Controllers started with leader election (node: %s)\n", parsedConfig.nodeID)
		return haControllerRunner.Run(electionContext)
	}, os.Exit)
}

// runElectionInBackground runs runElection after the startup resource migration and closes the
// returned channel when it has ended or never ran. Controllers that did not end stop the process
// here and now: exitProcess closes nothing, and the lease cannot expire before it (M377).
func runElectionInBackground(ctx context.Context, factStore store.StateStore,
	runElection func(context.Context) error, exitProcess func(int),
) <-chan struct{} {
	electionEnded := make(chan struct{})
	go func() {
		defer close(electionEnded)
		controllers.RunControllersAfterResourceMigration(ctx, factStore, func() {
			runError := runElection(ctx)
			switch {
			case errors.Is(runError, controllers.ErrControllersStillRunning):
				logging.Default().Error("ending the process while controllers still run", "error", runError.Error())
				exitProcess(0) // the stop was asked for
			case runError != nil && ctx.Err() == nil:
				fmt.Fprintf(os.Stderr, "controller runner error: %v\n", runError)
			}
		})
	}()
	return electionEnded
}

// closeStoreAfterHandover waits at most handoverTimeout for the leader election to end, then
// closes the store. A nil electionEnded means this server has no controllers.
func closeStoreAfterHandover(factStore store.StateStore, electionEnded <-chan struct{}, handoverTimeout time.Duration) {
	if electionEnded != nil {
		select {
		case <-electionEnded:
		case <-time.After(handoverTimeout):
			logging.Default().Error("the leadership handover did not end in time", "waited", handoverTimeout.String())
		}
	}
	_ = factStore.Close()
}

// resolveServerTLSConfiguration determines the TLS configuration for the API
// server based on the parsed flags. When explicit cert/key/ca paths are given,
// it loads them from disk. When --tls is set without explicit paths, it creates
// an auto-generated CA with certificate rotation. Returns the TLS config (nil
// if TLS is disabled), the cluster CA (nil unless auto-generated), and whether
// enrollment is enabled.
func resolveServerTLSConfiguration(ctx context.Context, parsedConfig serverCommandConfig) (*tls.Config, *security.CertificateAuthority, bool) {
	if parsedConfig.tlsCertPath != "" {
		enrollmentEnabled := parsedConfig.tlsCAKeyPath != ""
		tlsConfig := loadServerTLSConfig(parsedConfig.tlsCertPath, parsedConfig.tlsKeyPath, parsedConfig.tlsCACertPath, enrollmentEnabled)
		var clusterCertificateAuthority *security.CertificateAuthority
		if enrollmentEnabled {
			var caError error
			clusterCertificateAuthority, caError = security.LoadCertificateAuthorityFromFiles(parsedConfig.tlsCACertPath, parsedConfig.tlsCAKeyPath)
			if caError != nil {
				fmt.Fprintf(os.Stderr, "error loading CA for enrollment: %v\n", caError)
				os.Exit(1)
			}
		}
		return tlsConfig, clusterCertificateAuthority, enrollmentEnabled
	}
	if parsedConfig.tlsEnabled {
		serverTLSConfig, clusterCertificateAuthority := buildServerTLSConfig(ctx, parsedConfig.listenAddress)
		return serverTLSConfig, clusterCertificateAuthority, true
	}
	return nil, nil, false
}

// resolveServerIssuerURL derives an issuer URL from the server's listen
// address: the cluster token issuer stored at the first start when
// --token-issuer-url is not set (Flow 37); later starts use the stored one.
func resolveServerIssuerURL(parsedConfig serverCommandConfig) string {
	scheme := "http"
	if parsedConfig.tlsEnabled {
		scheme = "https"
	}
	listenHost := parsedConfig.listenAddress
	if strings.HasPrefix(listenHost, "0.0.0.0:") {
		hostname, _ := os.Hostname()
		if hostname == "" {
			hostname = "localhost"
		}
		listenHost = hostname + ":" + strings.TrimPrefix(listenHost, "0.0.0.0:")
	}
	return scheme + "://" + listenHost
}

// buildServerAuthenticatorAndBindings assembles the authenticator chain and
// binds the bootstrap admin principals. Order: mTLS (TLS mode), local token,
// internal JWT, external OIDC, webhook. Each claims only its own credential
// shape or issuer, so the webhook (last) never sees local or internal tokens.
// Returns the chain and the server's own principal ("" without TLS).
func buildServerAuthenticatorAndBindings(serverTLSConfig *tls.Config, rbacAuthorizer *security.RBACAuthorizer, tokenSigningIdentity *security.TokenSigningIdentity, factStore store.StateStore, parsedConfig serverCommandConfig) (*security.AuthenticatorChain, string) {
	var chainAuthenticators []security.Authenticator
	if serverTLSConfig != nil {
		chainAuthenticators = append(chainAuthenticators, security.NewMTLSAuthenticator())
	}

	localTokenAuthenticator, tokenError := security.NewLocalTokenAuthenticator("")
	switch {
	case tokenError == nil:
		chainAuthenticators = append(chainAuthenticators, localTokenAuthenticator)
		rbacAuthorizer.BindRole(security.RoleBinding{Principal: "user:local-admin", RoleName: "cluster-admin"})
		if serverTLSConfig == nil {
			fmt.Fprintf(os.Stderr, "local auth token: %s\n", localTokenAuthenticator.TokenFilePath())
		}
	case serverTLSConfig == nil:
		// Non-TLS mode has no other way in for the operator.
		fmt.Fprintf(os.Stderr, "error: %v\n", tokenError)
		os.Exit(1)
	}

	chainAuthenticators = appendBearerTokenAuthenticators(chainAuthenticators, tokenSigningIdentity, factStore, parsedConfig)
	authenticatorChain := security.NewAuthenticatorChain(chainAuthenticators...)
	return authenticatorChain, bindServerPrincipal(serverTLSConfig, rbacAuthorizer)
}

// bindServerPrincipal binds "node:<server-cert-CN>" to cluster-admin in the
// store-layer RBAC and returns it. Returns "" without TLS or a static cert.
func bindServerPrincipal(serverTLSConfig *tls.Config, rbacAuthorizer *security.RBACAuthorizer) string {
	serverLeafCert := parseStaticServerLeafCertificate(serverTLSConfig)
	if serverLeafCert == nil {
		return ""
	}
	serverPrincipal := "node:" + serverLeafCert.Subject.CommonName
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: serverPrincipal, RoleName: "cluster-admin"})
	return serverPrincipal
}

// parseStaticServerLeafCertificate returns the leaf of the static server
// certificate, or nil without TLS, with a rotating certificate, or without a CN.
func parseStaticServerLeafCertificate(serverTLSConfig *tls.Config) *x509.Certificate {
	if serverTLSConfig == nil || len(serverTLSConfig.Certificates) == 0 || len(serverTLSConfig.Certificates[0].Certificate) == 0 {
		return nil
	}
	serverLeafCert, parseError := x509.ParseCertificate(serverTLSConfig.Certificates[0].Certificate[0])
	if parseError != nil || serverLeafCert.Subject.CommonName == "" {
		return nil
	}
	return serverLeafCert
}

// serverLeafCertificateForEnrollment returns the static server certificate, or
// the current rotating one, whose CN named the control-plane node before M280.
func serverLeafCertificateForEnrollment(serverTLSConfig *tls.Config) *x509.Certificate {
	serverLeafCert := parseStaticServerLeafCertificate(serverTLSConfig)
	if serverLeafCert == nil && serverTLSConfig != nil && serverTLSConfig.GetCertificate != nil {
		if rotatingCertificate, getError := serverTLSConfig.GetCertificate(&tls.ClientHelloInfo{}); getError == nil && rotatingCertificate != nil && len(rotatingCertificate.Certificate) > 0 {
			serverLeafCert, _ = x509.ParseCertificate(rotatingCertificate.Certificate[0])
		}
	}
	return serverLeafCert
}

// appendBearerTokenAuthenticators adds the JWT and webhook authenticators in
// claim order: internal JWT (the cluster's stored issuer, key by kid), external
// OIDC (--oidc-issuer), then the webhook for any remaining bearer token.
func appendBearerTokenAuthenticators(chainAuthenticators []security.Authenticator, tokenSigningIdentity *security.TokenSigningIdentity, factStore store.StateStore, parsedConfig serverCommandConfig) []security.Authenticator {
	if tokenSigningIdentity != nil {
		// A user token counts only while its user record exists and predates
		// it: deleting or re-creating a user revokes its tokens (M216).
		chainAuthenticators = append(chainAuthenticators, tokenSigningIdentity.BuildInternalTokenAuthenticator(factStore))
	}
	if parsedConfig.oidcIssuerURL != "" {
		externalOIDCAuthenticator := buildExternalOIDCAuthenticator(parsedConfig)
		if externalOIDCAuthenticator != nil {
			chainAuthenticators = append(chainAuthenticators, externalOIDCAuthenticator)
			fmt.Printf("External OIDC authentication enabled (issuer: %s)\n", parsedConfig.oidcIssuerURL)
		}
	}
	if parsedConfig.authnWebhookURL != "" {
		webhookAuthenticator := security.NewWebhookAuthenticator(security.WebhookAuthenticatorConfig{
			EndpointURL: parsedConfig.authnWebhookURL,
		})
		chainAuthenticators = append(chainAuthenticators, webhookAuthenticator)
		fmt.Printf("Webhook authentication enabled (endpoint: %s)\n", parsedConfig.authnWebhookURL)
	}
	return chainAuthenticators
}

// buildExternalOIDCAuthenticator creates a BearerTokenAuthenticator for an
// external OIDC provider by fetching the provider's JWKS. Returns nil if the
// JWKS fetch fails (the server still starts, but external OIDC auth is
// unavailable).
func buildExternalOIDCAuthenticator(parsedConfig serverCommandConfig) *security.BearerTokenAuthenticator {
	discoveryClient := security.NewOIDCDiscoveryClient(parsedConfig.oidcIssuerURL)
	fetchError := discoveryClient.FetchAndCacheKeys()
	if fetchError != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to fetch external OIDC keys from %s: %v\n", parsedConfig.oidcIssuerURL, fetchError)
		return nil
	}
	firstPublicKey := discoveryClient.FirstPublicKey()
	if firstPublicKey == nil {
		fmt.Fprintf(os.Stderr, "warning: external OIDC provider %s has no usable keys\n", parsedConfig.oidcIssuerURL)
		return nil
	}
	teamClaim := parsedConfig.oidcClaimTeam
	if teamClaim == "" {
		teamClaim = "team"
	}
	externalOIDCConfig := security.OIDCConfig{
		Issuer:   parsedConfig.oidcIssuerURL,
		Audience: parsedConfig.oidcClientID,
		ClaimMapping: security.ClaimMapping{
			PrincipalClaim: "sub",
			TeamClaim:      teamClaim,
		},
	}
	return security.NewBearerTokenAuthenticator(
		security.NewOIDCAuthenticator(externalOIDCConfig, firstPublicKey),
	)
}

// configureAndStartAPIServer sets up the full API server stack: TLS, authentication,
// authorization, policy gate, secret store, enrollment, and DNS. It launches the
// HTTP listener in the background and attaches all optional server components.
func configureAndStartAPIServer(
	ctx context.Context,
	factStore store.StateStore,
	authorizedStore *security.AuthorizedStore,
	rbacAuthorizer *security.RBACAuthorizer,
	auditLog security.AuditLogger,
	eventLog *types.EventLog,
	parsedConfig serverCommandConfig,
	serverTLSConfig *tls.Config,
	clusterCertificateAuthority *security.CertificateAuthority,
	enrollmentEnabled bool,
	secretStore *security.SecretStore,
	keyringCodec *security.KeyringEnvelopeCodec,
	verifiedIdentity *verifiedNodeIdentity,
	tokenSigningIdentity *security.TokenSigningIdentity,
) {
	authenticatorChain, serverPrincipal := buildServerAuthenticatorAndBindings(serverTLSConfig, rbacAuthorizer, tokenSigningIdentity, factStore, parsedConfig)

	// API-layer capability authorizer. Maps builtin roles to capability grants.
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.SetAuditLogger(auditLog)
	apiAuthorizer.GrantRole("user:local-admin", "cluster-admin")
	if serverPrincipal != "" {
		apiAuthorizer.GrantRole(serverPrincipal, "cluster-admin")
	}

	bootstrapAdminGrants(factStore, serverPrincipal)
	if enrollmentError := bootstrapControlPlaneNodeEnrollment(factStore, serverTLSConfig, verifiedIdentity); enrollmentError != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", enrollmentError)
		os.Exit(1)
	}
	startAPIAuthorizationSync(ctx, factStore, apiAuthorizer)

	statusAPIServer := buildClusterAPIServer(authorizedStore, authenticatorChain, tokenSigningIdentity, parsedConfig)
	attachAPIServerLookupStores(statusAPIServer, factStore)
	serveStatusAPIServer(statusAPIServer, parsedConfig.listenAddress, serverTLSConfig, enrollmentEnabled)
	statusAPIServer.SetEventLog(eventLog)
	statusAPIServer.SetAPIAuthorizer(apiAuthorizer)
	statusAPIServer.SetAgentDebugClientTLS(buildMTLSClientTLSConfig(serverTLSConfig))

	if parsedConfig.oidcIssuerURL != "" && parsedConfig.oidcClientID != "" {
		statusAPIServer.SetExternalOIDCConfig(parsedConfig.oidcIssuerURL, parsedConfig.oidcClientID)
	}

	tenantRegistry := tenant.NewTenantRegistry(factStore)
	quotaAdmission := tenant.NewQuotaAdmission(factStore, tenantRegistry)
	policyGate := tenant.NewPolicyGate(factStore, tenantRegistry, quotaAdmission, security.NewCapabilityFactAuthorizer(apiAuthorizer), auditLog)
	statusAPIServer.SetPolicyGate(policyGate)

	configureSecretStoreAndDelivery(statusAPIServer, factStore, rbacAuthorizer, auditLog, secretStore)
	statusAPIServer.SetKeyringAdministration(keyringCodec, version)

	if parsedConfig.apiOnly {
		statusAPIServer.SetServerMode(api.ServerModeAPIOnly)
	}

	if clusterCertificateAuthority != nil {
		statusAPIServer.SetEnrollmentService(buildEnrollmentService(factStore, clusterCertificateAuthority, rbacAuthorizer, parsedConfig))
		fmt.Println("Node enrollment enabled — use 'cca token create' to generate join tokens")
	}

	if parsedConfig.dnsEnabled {
		startDNSServer(ctx, factStore, parsedConfig.dnsListenAddress)
	}
}

// configureSecretStoreAndDelivery attaches the secret store and enables node
// secret delivery (Flow 27) and gate-key delivery (Flow 28) through a store
// bound to the secret-delivery principal, so the api-server role never reads secrets/.
func configureSecretStoreAndDelivery(statusAPIServer *api.Server, factStore store.StateStore, rbacAuthorizer *security.RBACAuthorizer, auditLog security.AuditLogger, secretStore *security.SecretStore) {
	statusAPIServer.SetSecretStore(secretStore)

	deliveryStore := security.NewAuthorizedStore(factStore, rbacAuthorizer, auditLog)
	deliveryStore.SetServicePrincipal(security.SecretDeliveryPrincipal)
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: security.SecretDeliveryPrincipal, RoleName: "secret-delivery"})
	statusAPIServer.SetSecretDeliveryService(security.NewSecretDeliveryService(deliveryStore, secretStore, auditLog))
	statusAPIServer.SetGateKeyDeliveryService(security.NewGateKeyDeliveryService(deliveryStore, secretStore, auditLog))
	fmt.Println("Secret store initialized (envelope encryption, local key); node secret and gate-key delivery enabled")
}

// startDNSServer launches the built-in DNS server in a background goroutine.
// The server resolves service names to their current endpoints using facts
// from the store.
func startDNSServer(ctx context.Context, factStore store.StateStore, dnsListenAddress string) {
	serviceResolver := network.NewStoreBackedResolver(factStore)
	dnsServer := network.NewDNSServer(serviceResolver, dnsListenAddress)
	go func() {
		if dnsStartError := dnsServer.Start(ctx); dnsStartError != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "DNS server error: %v\n", dnsStartError)
		}
	}()
	fmt.Printf("DNS server listening on %s (resolving *.%s)\n",
		dnsListenAddress, network.DefaultDNSDomain)
}

// printStartupBannerAndAwaitShutdown prints the server mode and protocol to
// stdout, then blocks until the context is cancelled (typically by Ctrl+C).
// This is the final step of server startup — all components are already running
// when this function is called.
func printStartupBannerAndAwaitShutdown(ctx context.Context, parsedConfig serverCommandConfig, runAPIServer bool) {
	modeLabel := "full"
	if parsedConfig.apiOnly {
		modeLabel = "api-only"
	} else if parsedConfig.controllersOnly {
		modeLabel = "controllers-only"
	}

	protocol := "http"
	if parsedConfig.tlsEnabled {
		protocol = "https (mTLS)"
	}

	if runAPIServer {
		fmt.Printf("Server running (%s). API on %s (%s). Press Ctrl+C to stop.\n",
			modeLabel, parsedConfig.listenAddress, protocol)
	} else {
		fmt.Printf("Server running (%s). Leader election active (node: %s). Press Ctrl+C to stop.\n",
			modeLabel, parsedConfig.nodeID)
	}

	<-ctx.Done()
	fmt.Println("\nServer shutting down...")
}

// createCloudProvider returns a CloudProvider for the given provider name, or
// nil if the name is unrecognized. Azure and simulator are always available.
// AWS and GCP require building with -tags cloudprovider; without that tag
// their factory is not registered and a warning is printed.
func createCloudProvider(ctx context.Context, providerName string, region string) cloud.CloudProvider {
	switch providerName {
	case "azure":
		return cloud.NewAzureCloudProvider("", "", region)
	case "simulator":
		return cloud.NewSimulatorCloudProvider()
	default:
		factory := cloud.LookupCloudProviderFactory(providerName)
		if factory == nil {
			fmt.Fprintf(os.Stderr, "warning: unknown cloud provider %q — build with -tags cloudprovider for aws/gcp\n", providerName)
			return nil
		}
		cloudProviderInstance, factoryError := factory(ctx, "", region)
		if factoryError != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to create %s provider: %v\n", providerName, factoryError)
			return nil
		}
		return cloudProviderInstance
	}
}

// with auto-rotation, and returns a tls.Config plus the CA. The TLS config uses
// VerifyClientCertIfGiven so the enrollment endpoint can accept unauthenticated
// connections while all other endpoints enforce client certs via middleware. The
// CA certificate is written to /etc/ccattler/ca.pem.
func buildServerTLSConfig(ctx context.Context, listenAddress string) (*tls.Config, *security.CertificateAuthority) {
	certificateAuthority, err := security.NewCertificateAuthority(security.ClusterIdentityCertificateAuthority, defaultCACertificateValidity)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error creating CA: %v\n", err)
		os.Exit(1)
	}

	listenHost, _, splitError := net.SplitHostPort(listenAddress)
	if splitError != nil {
		listenHost = listenAddress
	}

	var serverIPAddresses []net.IP
	if parsedIP := net.ParseIP(listenHost); parsedIP != nil {
		serverIPAddresses = append(serverIPAddresses, parsedIP)
	}
	serverIPAddresses = append(serverIPAddresses, net.ParseIP("127.0.0.1"))

	serverDNSNames := []string{"localhost"}
	if net.ParseIP(listenHost) == nil && listenHost != "" {
		serverDNSNames = append(serverDNSNames, listenHost)
	}

	certificateRequest := security.IssueCertificateRequest{
		CommonName:  security.ServerCertificateCommonName,
		SubjectUnit: security.SubjectUnitAPIServerIdentity,
		// Server and client: the API server is also a client of the agents' debug API.
		Usage:       security.UsageServerAndClient,
		DNSNames:    serverDNSNames,
		IPAddresses: serverIPAddresses,
		TTL:         defaultServerCertificateTTL,
	}

	serverCertRotator, err := security.NewCertificateRotator(certificateAuthority, certificateRequest, 0.7)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error creating server certificate: %v\n", err)
		os.Exit(1)
	}
	serverCertRotator.Start(ctx)

	caCertPool := x509.NewCertPool()
	caCertPool.AppendCertsFromPEM(certificateAuthority.CACertificatePEM())

	const stateDirectory = "/etc/ccattler"
	_ = os.MkdirAll(stateDirectory, 0700)

	caCertPath := stateDirectory + "/ca.pem"
	if writeError := os.WriteFile(caCertPath, certificateAuthority.CACertificatePEM(), 0600); writeError != nil {
		fmt.Fprintf(os.Stderr, "error writing CA certificate: %v\n", writeError)
		os.Exit(1)
	}
	fmt.Printf("CA certificate written to %s\n", caCertPath)

	return &tls.Config{
		GetCertificate: serverCertRotator.GetCertificate,
		ClientCAs:      caCertPool,
		ClientAuth:     tls.VerifyClientCertIfGiven,
		MinVersion:     tls.VersionTLS13,
	}, certificateAuthority
}

// loadServerTLSConfig reads PEM-encoded certificate, key, and CA files from
// disk and returns a tls.Config that serves mTLS using those credentials.
// Used when --cert/--key/--ca flags are provided instead of --tls auto-generation.
// When enrollmentEnabled is true, client certificates are optional at the TLS
// layer (the HTTP middleware enforces them for non-enrollment paths).
func loadServerTLSConfig(certPath, keyPath, caCertPath string, enrollmentEnabled bool) *tls.Config {
	serverCertificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error loading server certificate: %v\n", err)
		os.Exit(1)
	}

	caCertPEM, err := os.ReadFile(caCertPath) //nolint:gosec // reads user-specified config file
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading CA certificate: %v\n", err)
		os.Exit(1)
	}

	caCertPool := x509.NewCertPool()
	if !caCertPool.AppendCertsFromPEM(caCertPEM) {
		fmt.Fprintln(os.Stderr, "error: CA certificate file contains no valid certificates")
		os.Exit(1)
	}

	appendCACertificateToChain(&serverCertificate, caCertPEM)

	warnIfCertificateExpiringSoon(certPath, &serverCertificate)

	fmt.Printf("TLS: cert=%s key=%s ca=%s\n", certPath, keyPath, caCertPath)

	clientAuthPolicy := tls.RequireAndVerifyClientCert
	if enrollmentEnabled {
		clientAuthPolicy = tls.VerifyClientCertIfGiven
	}

	return &tls.Config{
		Certificates: []tls.Certificate{serverCertificate},
		ClientCAs:    caCertPool,
		ClientAuth:   clientAuthPolicy,
		MinVersion:   tls.VersionTLS13,
	}
}

// certificateExpiryWarningThreshold is the lead time before expiry at which
// a warning is printed during startup.
const certificateExpiryWarningThreshold = 7 * 24 * time.Hour

// warnIfCertificateExpiringSoon parses the leaf certificate and prints a
// warning if it expires within the warning threshold, or an error if already
// expired.
func warnIfCertificateExpiringSoon(certPath string, tlsCertificate *tls.Certificate) {
	if len(tlsCertificate.Certificate) == 0 {
		return
	}
	leafCertificate, parseError := x509.ParseCertificate(tlsCertificate.Certificate[0])
	if parseError != nil {
		return
	}
	remainingValidity := time.Until(leafCertificate.NotAfter)
	if remainingValidity <= 0 {
		fmt.Fprintf(os.Stderr, "WARNING: TLS certificate %s EXPIRED on %s\n",
			certPath, leafCertificate.NotAfter.Format("2006-01-02 15:04 UTC"))
	} else if remainingValidity < certificateExpiryWarningThreshold {
		fmt.Fprintf(os.Stderr, "WARNING: TLS certificate %s expires in %s (on %s)\n",
			certPath, remainingValidity.Round(time.Hour), leafCertificate.NotAfter.Format("2006-01-02 15:04 UTC"))
	}
}

// appendCACertificateToChain appends the CA certificate to the server's TLS
// certificate chain so that clients performing fingerprint-based verification
// can find the CA in the presented chain.
func appendCACertificateToChain(serverCertificate *tls.Certificate, caCertPEM []byte) {
	pemBlock, _ := pem.Decode(caCertPEM)
	if pemBlock == nil {
		return
	}
	serverCertificate.Certificate = append(serverCertificate.Certificate, pemBlock.Bytes)
}

// preflightExpectedKeyPermission is the maximum allowed permission bits for
// private key files. Files with broader permissions are flagged as insecure.
const preflightExpectedKeyPermission = 0600

// runServerPreflightChecks validates that certificates, permissions, and etcd
// are properly configured before starting the server. Exits with actionable
// error messages when a prerequisite is missing.
func runServerPreflightChecks(parsedConfig serverCommandConfig) {
	preflightCheckExplicitCertPaths(parsedConfig)
	preflightCheckEtcdCertPaths(parsedConfig)
	preflightCheckDefaultPKIExists(parsedConfig)
	preflightCheckEtcdConnectivity(parsedConfig)
}

// preflightCheckExplicitCertPaths validates that cert/key/ca files provided
// via --cert/--key/--ca exist and have secure permissions.
func preflightCheckExplicitCertPaths(parsedConfig serverCommandConfig) {
	if parsedConfig.tlsCertPath == "" {
		return
	}
	preflightRequireReadableFile(parsedConfig.tlsCertPath, "server certificate (--cert)")
	preflightRequireReadableFile(parsedConfig.tlsKeyPath, "server private key (--key)")
	preflightRequireReadableFile(parsedConfig.tlsCACertPath, "CA certificate (--ca)")
	preflightRequireSecureKeyPermissions(parsedConfig.tlsKeyPath, "server private key")
	if parsedConfig.tlsCAKeyPath != "" {
		preflightRequireReadableFile(parsedConfig.tlsCAKeyPath, "CA private key (--ca-key)")
		preflightRequireSecureKeyPermissions(parsedConfig.tlsCAKeyPath, "CA private key")
	}
	if parsedConfig.controlPlaneNodeCertificatePath != "" {
		preflightRequireReadableFile(parsedConfig.controlPlaneNodeCertificatePath, "control-plane node identity (--control-plane-node-cert)")
	}
	if parsedConfig.etcdAccessCAKeyPath != "" {
		preflightRequireReadableFile(parsedConfig.etcdAccessCAKeyPath, "etcd access CA private key (--etcd-access-ca-key)")
		preflightRequireSecureKeyPermissions(parsedConfig.etcdAccessCAKeyPath, "etcd access CA private key")
	}
	if parsedConfig.gateCAKeyPath != "" {
		preflightRequireReadableFile(parsedConfig.gateCACertPath, "gate HTTPS CA certificate (--gate-ca-cert)")
		preflightRequireReadableFile(parsedConfig.gateCAKeyPath, "gate HTTPS CA private key (--gate-ca-key)")
		preflightRequireSecureKeyPermissions(parsedConfig.gateCAKeyPath, "gate HTTPS CA private key")
	}
}

// preflightCheckEtcdCertPaths validates that etcd client TLS files provided
// via --etcd-cert/--etcd-key/--etcd-ca exist and have secure permissions.
func preflightCheckEtcdCertPaths(parsedConfig serverCommandConfig) {
	if parsedConfig.etcdCertPath == "" {
		return
	}
	preflightRequireReadableFile(parsedConfig.etcdCertPath, "etcd client certificate (--etcd-cert)")
	preflightRequireReadableFile(parsedConfig.etcdKeyPath, "etcd client private key (--etcd-key)")
	preflightRequireReadableFile(parsedConfig.etcdCACertPath, "etcd CA certificate (--etcd-ca)")
	preflightRequireSecureKeyPermissions(parsedConfig.etcdKeyPath, "etcd client private key")
}

// startAPIAuthorizationSync runs the AuthController in this API process so
// role grants, group grants, and ABAC policies stored under auth/ reach the
// APIAuthorizer. It runs on every API replica, not only on the controller
// leader, because each process holds its own in-memory authorizer.
func startAPIAuthorizationSync(ctx context.Context, factStore store.StateStore, apiAuthorizer *security.APIAuthorizer) {
	authorizationSyncRunner := controllers.NewRunner(factStore, serverControllers(apiAuthorizationSyncRunner,
		serverControllerDependencies{apiAuthorizer: apiAuthorizer})...)
	go func() {
		if runError := authorizationSyncRunner.Run(ctx); runError != nil && ctx.Err() == nil {
			logging.Default().Error("authorization sync stopped", "error", runError.Error())
		}
	}()
	fmt.Println("Authorization sync started (auth/ grants and policies)")
}

// buildMTLSClientTLSConfig derives an mTLS client config from a server config:
// its certificate (static or rotated) as client certificate and its client CA
// as roots. Used for the API → agent debug proxy and agent → API secret
// delivery. Returns nil without TLS.
func buildMTLSClientTLSConfig(serverTLSConfig *tls.Config) *tls.Config {
	if serverTLSConfig == nil {
		return nil
	}
	clientTLSConfig := &tls.Config{
		RootCAs:    serverTLSConfig.ClientCAs,
		MinVersion: tls.VersionTLS13,
	}
	if len(serverTLSConfig.Certificates) > 0 {
		clientTLSConfig.Certificates = serverTLSConfig.Certificates
	} else if serverTLSConfig.GetCertificate != nil {
		clientTLSConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return serverTLSConfig.GetCertificate(&tls.ClientHelloInfo{})
		}
	}
	return clientTLSConfig
}

// bootstrapAdminGrants persists the cluster-admin role definition and grants
// to the store so they survive server restarts. The auth controller watches
// these keys and rebuilds the in-memory authorizer on the next cycle.
func bootstrapAdminGrants(factStore store.StateStore, serverPrincipal string) {
	ctx := context.Background()
	_, _ = factStore.Put(ctx, types.KeyAuthRoleCapability("cluster-admin", "cluster.admin"), []byte("true"))
	_, _ = factStore.Put(ctx, types.KeyAuthRoleScope("cluster-admin", "cluster"), []byte("true"))
	_, _ = factStore.Put(ctx, types.KeyAuthGrant("user", "local-admin", "cluster-admin"), []byte("true"))
	if serverPrincipal != "" {
		principalParts := strings.SplitN(serverPrincipal, ":", 2)
		if len(principalParts) == 2 {
			_, _ = factStore.Put(ctx, types.KeyAuthGrant(principalParts[0], principalParts[1], "cluster-admin"), []byte("true"))
		}
	}
}

// preflightCheckDefaultPKIExists warns when TLS is requested but no explicit
// cert paths were given and the default PKI directory is empty, suggesting
// the user should run cca init first.
func preflightCheckDefaultPKIExists(parsedConfig serverCommandConfig) {
	if parsedConfig.tlsCertPath != "" || !parsedConfig.tlsEnabled {
		return
	}
	// Auto-TLS mode generates certs on the fly, so only warn when the
	// canonical PKI path has partial state that might confuse the operator.
	if _, statError := os.Stat(clusterPKIDirectory); statError != nil {
		fmt.Fprintf(os.Stderr, "notice: %s does not exist — auto-generating CA and certificates\n", clusterPKIDirectory)
		fmt.Fprintf(os.Stderr, "  For production, run 'cca init' first to generate persistent PKI.\n")
	}
}

// preflightCheckEtcdConnectivity verifies that at least one etcd endpoint is
// reachable via a TCP dial. This catches the common case of etcd not running
// before the slower store creation attempt.
func preflightCheckEtcdConnectivity(parsedConfig serverCommandConfig) {
	endpointList := strings.Split(parsedConfig.etcdEndpoints, ",")
	for _, endpoint := range endpointList {
		hostPort := strings.TrimPrefix(endpoint, "https://")
		hostPort = strings.TrimPrefix(hostPort, "http://")
		if !strings.Contains(hostPort, ":") {
			hostPort += ":2379"
		}
		dialConnection, dialError := net.DialTimeout("tcp", hostPort, 3*time.Second)
		if dialError == nil {
			_ = dialConnection.Close()
			return
		}
	}
	fmt.Fprintf(os.Stderr, "error: cannot reach etcd at %s\n", parsedConfig.etcdEndpoints)
	fmt.Fprintf(os.Stderr, "  Check:  systemctl status etcd\n")
	fmt.Fprintf(os.Stderr, "  Setup:  run 'cca init' to generate PKI and configure etcd\n")
	os.Exit(1)
}

// preflightRequireReadableFile exits with an error if the file does not exist
// or is not readable.
func preflightRequireReadableFile(filePath string, description string) {
	fileInfo, statError := os.Stat(filePath)
	if statError != nil {
		fmt.Fprintf(os.Stderr, "error: %s not found: %s\n", description, filePath)
		fmt.Fprintf(os.Stderr, "  Fix: run 'cca init' to generate PKI, or provide the correct path\n")
		os.Exit(1)
	}
	if fileInfo.IsDir() {
		fmt.Fprintf(os.Stderr, "error: %s is a directory, expected a file: %s\n", description, filePath)
		os.Exit(1)
	}
}

// preflightRequireSecureKeyPermissions exits with an error if a private key
// file has permissions broader than 0600.
func preflightRequireSecureKeyPermissions(filePath string, description string) {
	fileInfo, statError := os.Stat(filePath)
	if statError != nil {
		return
	}
	fileMode := fileInfo.Mode().Perm()
	if fileMode&^os.FileMode(preflightExpectedKeyPermission) != 0 {
		fmt.Fprintf(os.Stderr, "error: %s has insecure permissions %04o: %s\n", description, fileMode, filePath)
		fmt.Fprintf(os.Stderr, "  Fix: chmod 600 %s\n", filePath)
		os.Exit(1)
	}
}

// clusterStatusResponse is the structured representation of the full cluster status,
// used for JSON serialization via the status API.
type clusterStatusResponse struct {
	Services   []serviceStatusEntry  `json:"services"`             // all registered services with desired/running counts
	Instances  []instanceStatusEntry `json:"instances"`            // all active (non-stopped) instances
	Nodes      []nodeStatusEntry     `json:"nodes"`                // all registered nodes with capacity info
	Networking []networkStatusEntry  `json:"networking,omitempty"` // service VIP and DNS assignments
	Volumes    []volumeStatusEntry   `json:"volumes,omitempty"`    // persistent volumes with attachment state
}

// serviceStatusEntry represents one service in the cluster status output.
type serviceStatusEntry struct {
	Name         string `json:"name"`            // service name from the DSL config
	Image        string `json:"image"`           // container image or process command
	DesiredCount int    `json:"desired"`         // how many instances should be running
	RunningCount int    `json:"running"`         // how many instances are currently running
	ExposedPorts []int  `json:"ports,omitempty"` // ports exposed by this service

	RolloutState          string `json:"rollout_state,omitempty"`           // rollout state (rolling, rolled-back, stalled, ...), M241
	RolloutReason         string `json:"rollout_reason,omitempty"`          // what a rollout in progress waits for, M241
	RolloutRollbackReason string `json:"rollout_rollback_reason,omitempty"` // why the last rollback happened, M241

	InvalidResourceRequest string `json:"invalid_resource_request,omitempty"` // "{key}={value}" of a stored request the scheduler cannot read, M243
}

// instanceStatusEntry represents one instance in the cluster status output.
type instanceStatusEntry struct {
	ID          string `json:"id"`      // unique instance identifier
	ServiceName string `json:"service"` // which service this instance belongs to
	State       string `json:"state"`   // current state: pending, running, failed
	NodeID      string `json:"node"`    // which node this instance is placed on
	IPAddress   string `json:"ip"`      // allocated IP address
	HealthState string `json:"health"`  // health check result: healthy, unhealthy, or "-"
}

// networkStatusEntry represents a service's networking configuration.
type networkStatusEntry struct {
	ServiceName string `json:"service"` // service name
	VIP         string `json:"vip"`     // virtual IP address
	Port        int    `json:"port"`    // VIP port
	DNS         string `json:"dns"`     // DNS name mapping
}

// nodeStatusEntry represents one node in the cluster status output.
type nodeStatusEntry struct {
	ID    string `json:"id"`    // unique node identifier
	State string `json:"state"` // node state: alive or unreachable
	// AdministrativeState is disabled or draining, empty for an available node.
	AdministrativeState string `json:"administrative_state,omitempty"`
	PlacedInstances     int    `json:"instances"`        // number of active instances on this node
	AvailableCPU        int64  `json:"available_cpu"`    // remaining CPU capacity in millicores
	CapacityCPU         int64  `json:"capacity_cpu"`     // total CPU capacity in millicores
	AvailableMemory     int64  `json:"available_memory"` // remaining memory capacity in MiB
	CapacityMemory      int64  `json:"capacity_memory"`  // total memory capacity in MiB
}

// volumeStatusEntry represents one persistent volume in the cluster status output.
type volumeStatusEntry struct {
	Name      string `json:"name"`                 // volume name from the DSL config
	Size      string `json:"size"`                 // declared size (e.g. "50Gi")
	State     string `json:"state"`                // current state: available, attached
	Access    string `json:"access"`               // shared (many nodes) or exclusive (one node)
	Node      string `json:"node,omitempty"`       // node(s, comma-separated) the volume is attached to
	Instance  string `json:"instance,omitempty"`   // instance(s, comma-separated) the volume is mounted into
	MountPath string `json:"mount_path,omitempty"` // filesystem mount path
}

// requireClientCertMiddleware wraps an HTTP handler to reject requests that
// lack a verified client certificate. The /api/enroll path is exempted because
// joining nodes do not yet have credentials. Identity extraction from the
// certificate is handled by the MTLSAuthenticator in the authenticator chain,
// so this middleware only enforces certificate presence.
func requireClientCertMiddleware(wrappedHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/enroll", "/healthz", "/metrics":
			wrappedHandler.ServeHTTP(responseWriter, request)
			return
		}
		hasClientCert := request.TLS != nil && len(request.TLS.PeerCertificates) > 0
		hasBearerToken := request.Header.Get("Authorization") != ""
		if !hasClientCert && !hasBearerToken {
			writeServerJSONError(responseWriter, "client certificate required", http.StatusUnauthorized)
			return
		}
		wrappedHandler.ServeHTTP(responseWriter, request)
	})
}

// demoAlwaysAdminAuthenticator is an authenticator that unconditionally returns
// a local-demo admin principal. It is used by `cca run` and `cca run-container`
// where no real authentication is needed but the fail-closed API authorizer
// requires a principal in the request context.
type demoAlwaysAdminAuthenticator struct{}

// Authenticate always returns a "user:local-demo" principal, granting the demo
// server full access without requiring credentials.
func (demoAuthenticator *demoAlwaysAdminAuthenticator) Authenticate(_ *http.Request) (*security.AuthenticationResult, error) {
	return &security.AuthenticationResult{
		Principal:     "user:local-demo",
		PrincipalKind: security.PrincipalKindUser,
		Groups:        []string{"platform"},
	}, nil
}

// buildClusterAPIServer creates the cca server API with its authenticator
// chain and the cluster's token signing identity attached (issuers, JWKS,
// maximum user token lifetime). The token tests build their replicas with it.
func buildClusterAPIServer(factStore store.StateStore, authenticatorChain *security.AuthenticatorChain, tokenSigningIdentity *security.TokenSigningIdentity, parsedConfig serverCommandConfig) *api.Server {
	apiServer := newStatusAPIServer(factStore, authenticatorChain)
	attachTokenSigningIdentity(apiServer, tokenSigningIdentity, parsedConfig)
	apiServer.SetServerNodeID(parsedConfig.nodeID)
	return apiServer
}

// launchStatusAPIServer creates the API server (newStatusAPIServer) and
// serves it in the background (serveStatusAPIServer). Returns the api.Server
// so callers can attach optional components like EventLog.
func launchStatusAPIServer(factStore store.StateStore, authenticatorChain *security.AuthenticatorChain, listenAddress string, serverTLSConfig *tls.Config, enrollmentEnabled bool) *api.Server {
	apiServer := newStatusAPIServer(factStore, authenticatorChain)
	serveStatusAPIServer(apiServer, listenAddress, serverTLSConfig, enrollmentEnabled)
	return apiServer
}

// newStatusAPIServer creates the API server with authenticatorChain, or, when
// it is nil (cca run demo mode), with a permissive demo authenticator.
func newStatusAPIServer(factStore store.StateStore, authenticatorChain *security.AuthenticatorChain) *api.Server {
	apiServer := api.NewServer(factStore)
	if authenticatorChain != nil {
		apiServer.SetAuthenticatorChain(authenticatorChain)
		apiServer.SetRequirePrincipal(true)
	} else {
		// Demo/run mode: configure a permissive authenticator and authorizer so
		// that the fail-closed requireCapability check passes for all requests.
		// The demo authenticator always returns a "user:local-demo" principal,
		// and the authorizer grants cluster-admin to that principal.
		demoChain := security.NewAuthenticatorChain(&demoAlwaysAdminAuthenticator{})
		apiServer.SetAuthenticatorChain(demoChain)
		demoAuthorizer := security.NewAPIAuthorizer()
		demoAuthorizer.Grant("user:local-demo", security.CapabilityClusterAdmin, security.ScopeCluster)
		apiServer.SetAPIAuthorizer(demoAuthorizer)
	}
	return apiServer
}

// serveStatusAPIServer serves apiServer in the background. Every route is an
// api.Server route; the root-level paths (/healthz, /metrics, OIDC) are
// forwarded to it. A non-nil serverTLSConfig wraps the listener for mTLS; with
// enrollmentEnabled, middleware enforces client certs (except /api/enroll).
func serveStatusAPIServer(apiServer *api.Server, listenAddress string, serverTLSConfig *tls.Config, enrollmentEnabled bool) {
	httpMux := http.NewServeMux()
	httpMux.Handle("/api/", apiServer.Handler())

	// Expose /healthz and /metrics at the root level so load balancers and
	// Prometheus scrapers can reach them without the /api/ prefix.
	httpMux.Handle("/healthz", apiServer.Handler())
	httpMux.Handle("/metrics", apiServer.Handler())

	// Expose OIDC endpoints at root level when configured.
	httpMux.Handle("/.well-known/", apiServer.Handler())
	httpMux.Handle("/oidc/", apiServer.Handler())

	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return
	}
	if serverTLSConfig != nil {
		listener = tls.NewListener(listener, serverTLSConfig)
	}

	var serverHandler http.Handler = httpMux
	if enrollmentEnabled {
		serverHandler = requireClientCertMiddleware(httpMux)
	}

	statusHTTPServer := &http.Server{
		Handler:           serverHandler,
		ReadHeaderTimeout: types.DefaultReadHeaderTimeout,
	}
	go func() {
		if serveError := statusHTTPServer.Serve(listener); serveError != nil {
			fmt.Fprintf(os.Stderr, "status api server: %v\n", serveError)
		}
	}()
}

// buildClusterStatusJSON collects the full cluster state from the fact store
// and assembles it into a structured clusterStatusResponse for JSON serialization.
// Delegates to per-section collector functions for each resource type.
func buildClusterStatusJSON(ctx context.Context, factStore store.StateStore) clusterStatusResponse {
	// Load all instances once and sort by ID for deterministic output.
	// Multiple collectors reference this shared slice.
	allInstances, _ := types.ListInstances(ctx, factStore)
	sort.Slice(allInstances, func(i, j int) bool { return allInstances[i].ID < allInstances[j].ID })

	return clusterStatusResponse{
		Services:   collectServiceStatusEntries(ctx, factStore, allInstances),
		Instances:  collectInstanceStatusEntries(ctx, factStore, allInstances),
		Networking: collectNetworkingStatusEntries(ctx, factStore),
		Volumes:    collectVolumeStatusEntries(ctx, factStore),
		Nodes:      collectNodeStatusEntries(ctx, factStore, allInstances),
	}
}

// collectServiceStatusEntries discovers all unique service names from the desired
// state and builds a status entry for each, including running instance counts.
func collectServiceStatusEntries(ctx context.Context, factStore store.StateStore, allInstances []types.Instance) []serviceStatusEntry {
	desiredFacts, _ := factStore.Scan(ctx, types.ScanDesiredServices)
	uniqueServiceNames := make(map[string]bool)
	for _, fact := range desiredFacts {
		if serviceName, _, isServiceKey := types.SplitServiceFactKey(fact.Key, types.ScanDesiredServices); isServiceKey {
			uniqueServiceNames[serviceName] = true
		}
	}
	sortedServiceNames := make([]string, 0, len(uniqueServiceNames))
	for serviceName := range uniqueServiceNames {
		sortedServiceNames = append(sortedServiceNames, serviceName)
	}
	sort.Strings(sortedServiceNames)

	var serviceEntries []serviceStatusEntry
	for _, serviceName := range sortedServiceNames {
		service, err := types.ReadService(ctx, factStore, serviceName)
		if err != nil {
			continue
		}
		runningInstanceCount := 0
		for _, instance := range allInstances {
			if instance.Service == serviceName && instance.State == types.InstanceRunning {
				runningInstanceCount++
			}
		}
		serviceEntries = append(serviceEntries, serviceStatusEntry{
			Name: service.Name, Image: service.Image, DesiredCount: service.Instances,
			RunningCount: runningInstanceCount, ExposedPorts: service.Ports,
			RolloutState:          store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutState(serviceName)),
			RolloutReason:         store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutReason(serviceName)),
			RolloutRollbackReason: store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedServiceRolloutRollbackReason(serviceName)),

			InvalidResourceRequest: store.ReadValueOrEmpty(ctx, factStore, types.KeyDerivedSchedulerInvalidResourceRequest(serviceName)),
		})
	}
	return serviceEntries
}

// collectInstanceStatusEntries builds status entries for all active (non-stopped)
// instances, including their placement node, health state, and IP address.
func collectInstanceStatusEntries(ctx context.Context, factStore store.StateStore, allInstances []types.Instance) []instanceStatusEntry {
	var instanceEntries []instanceStatusEntry
	for _, instance := range allInstances {
		if instance.State == types.InstanceStopped {
			continue
		}
		placedNodeID := ""
		if placementFact, err := factStore.Get(ctx, types.KeyPlacementInstance(instance.ID)); err == nil {
			placedNodeID = string(placementFact.Value)
		}
		healthDisplay := string(instance.Health)
		if healthDisplay == "" {
			healthDisplay = "-"
		}
		instanceIPAddress := instance.IP
		if instanceIPAddress == "" {
			instanceIPAddress = "-"
		}
		instanceEntries = append(instanceEntries, instanceStatusEntry{
			ID: instance.ID, ServiceName: instance.Service, State: string(instance.State),
			NodeID: placedNodeID, IPAddress: instanceIPAddress, HealthState: healthDisplay,
		})
	}
	return instanceEntries
}

// collectNetworkingStatusEntries reads VIP facts from the store and builds
// networking status entries with service name, VIP address, port, and DNS name.
func collectNetworkingStatusEntries(ctx context.Context, factStore store.StateStore) []networkStatusEntry {
	vipFacts, _ := factStore.Scan(ctx, types.ScanNetworkVIPs)
	vipByService := make(map[string]string)
	vipPortByService := make(map[string]int)
	for _, vipFact := range vipFacts {
		serviceName, isPortKey, isVIPKey := types.SplitServiceVIPKey(vipFact.Key)
		switch {
		case !isVIPKey:
		case isPortKey:
			portValue, parseError := strconv.Atoi(string(vipFact.Value))
			if parseError != nil {
				portValue = 0
			}
			vipPortByService[serviceName] = portValue
		default:
			vipByService[serviceName] = string(vipFact.Value)
		}
	}

	var networkingEntries []networkStatusEntry
	for serviceName, vipAddress := range vipByService {
		dnsName := serviceName + "." + network.DefaultDNSDomain
		networkingEntries = append(networkingEntries, networkStatusEntry{
			ServiceName: serviceName,
			VIP:         vipAddress,
			Port:        vipPortByService[serviceName],
			DNS:         dnsName,
		})
	}
	sort.Slice(networkingEntries, func(i, j int) bool {
		return networkingEntries[i].ServiceName < networkingEntries[j].ServiceName
	})
	return networkingEntries
}

// collectVolumeStatusEntries lists all observed volumes from the store and
// builds status entries with name, size, state, and attachment information.
func collectVolumeStatusEntries(ctx context.Context, factStore store.StateStore) []volumeStatusEntry {
	allVolumes, _ := types.ListObservedVolumes(ctx, factStore)
	sort.Slice(allVolumes, func(i, j int) bool { return allVolumes[i].Name < allVolumes[j].Name })

	var volumeEntries []volumeStatusEntry
	for _, volume := range allVolumes {
		attachedNodeIDs, attachedInstanceIDs, attachedMountPaths := volume.AttachmentSummary()
		volumeEntries = append(volumeEntries, volumeStatusEntry{
			Name:      volume.Name,
			Size:      volume.Size,
			State:     string(volume.State),
			Access:    string(volume.Access),
			Node:      strings.Join(attachedNodeIDs, ","),
			Instance:  strings.Join(attachedInstanceIDs, ","),
			MountPath: strings.Join(attachedMountPaths, ","),
		})
	}
	return volumeEntries
}

// collectNodeStatusEntries lists all registered nodes from the store and builds
// status entries with capacity, availability, and placed instance counts.
func collectNodeStatusEntries(ctx context.Context, factStore store.StateStore, allInstances []types.Instance) []nodeStatusEntry {
	allNodes, _ := types.ListNodes(ctx, factStore)
	sort.Slice(allNodes, func(i, j int) bool { return allNodes[i].ID < allNodes[j].ID })

	var nodeEntries []nodeStatusEntry
	for _, node := range allNodes {
		placedInstanceCount := 0
		for _, instance := range allInstances {
			if instance.State == types.InstanceStopped {
				continue
			}
			if placementFact, err := factStore.Get(ctx, types.KeyPlacementInstance(instance.ID)); err == nil && string(placementFact.Value) == node.ID {
				placedInstanceCount++
			}
		}
		nodeEntries = append(nodeEntries, nodeStatusEntry{
			ID: node.ID, State: string(node.State), PlacedInstances: placedInstanceCount,
			AdministrativeState: readAdministrativeState(ctx, factStore, node.ID),
			AvailableCPU:        node.AvailableCPU, CapacityCPU: node.CapacityCPU,
			AvailableMemory: node.AvailableMemory, CapacityMemory: node.CapacityMemory,
		})
	}
	return nodeEntries
}

// readAdministrativeState returns the node's administrative state for the local status text,
// empty without one.
func readAdministrativeState(ctx context.Context, factStore store.StateStore, nodeID string) string {
	stateFact, getError := factStore.Get(ctx, types.KeyDesiredNodeAdministrativeState(nodeID))
	if getError != nil {
		return ""
	}
	return string(stateFact.Value)
}

// buildStatusTextOutput renders the status of an in-process store (local
// simulation, cca run, demo modes) as text. A running cluster's status goes
// through GET /api/status instead (executeStatusCommand).
func buildStatusTextOutput(ctx context.Context, factStore store.StateStore) string {
	allInstances, _ := types.ListInstances(ctx, factStore)
	instanceStates := make([]string, 0, len(allInstances))
	for _, instance := range allInstances {
		instanceStates = append(instanceStates, string(instance.State))
	}
	return renderStatusText(buildClusterStatusJSON(ctx, factStore), instanceStates)
}

// renderStatusText formats a cluster status as human-readable text.
// instanceStates holds the state of every instance including stopped ones, for
// the runtime health summary.
func renderStatusText(statusData clusterStatusResponse, instanceStates []string) string {
	var textBuilder strings.Builder
	textBuilder.WriteString("=== CLUSTER STATUS ===\n\n")

	// Render services section.
	for _, service := range statusData.Services {
		fmt.Fprintf(&textBuilder, "SERVICE  %-12s  image=%-16s  desired=%d  running=%d",
			service.Name, service.Image, service.DesiredCount, service.RunningCount)
		if len(service.ExposedPorts) > 0 {
			fmt.Fprintf(&textBuilder, "  ports=%v", service.ExposedPorts)
		}
		textBuilder.WriteByte('\n')
	}

	// Render instances section with IP addresses.
	textBuilder.WriteByte('\n')
	fmt.Fprintf(&textBuilder, "INSTANCES (%d active)\n", len(statusData.Instances))
	for _, instance := range statusData.Instances {
		containerName := instance.ServiceName + "-" + instance.ID
		fmt.Fprintf(&textBuilder, "  %-28s  state=%-8s  node=%-8s  ip=%-16s  health=%-8s\n",
			containerName, instance.State, instance.NodeID, instance.IPAddress, instance.HealthState)
	}

	// Render nodes section.
	textBuilder.WriteByte('\n')
	fmt.Fprintf(&textBuilder, "NODES (%d)\n", len(statusData.Nodes))
	for _, node := range statusData.Nodes {
		fmt.Fprintf(&textBuilder, "  %-12s  state=%-12s  instances=%d  cpu=%d/%d  memory=%d/%d\n",
			node.ID, types.DescribeNodeState(node.State, node.AdministrativeState), node.PlacedInstances, node.AvailableCPU, node.CapacityCPU,
			node.AvailableMemory, node.CapacityMemory)
	}

	renderRuntimeHealthSummary(&textBuilder, instanceStates)
	renderRolloutHealthLines(&textBuilder, statusData.Services)
	renderInvalidResourceRequestLines(&textBuilder, statusData.Services)

	// Render networking section if VIPs exist.
	if len(statusData.Networking) > 0 {
		textBuilder.WriteByte('\n')
		fmt.Fprintf(&textBuilder, "NETWORKING (%d services)\n", len(statusData.Networking))
		for _, networkEntry := range statusData.Networking {
			fmt.Fprintf(&textBuilder, "  %-12s  vip=%s:%d  dns=%s\n",
				networkEntry.ServiceName, networkEntry.VIP, networkEntry.Port, networkEntry.DNS)
		}
	}

	// Render volumes section if volumes exist.
	if len(statusData.Volumes) > 0 {
		textBuilder.WriteByte('\n')
		fmt.Fprintf(&textBuilder, "VOLUMES (%d)\n", len(statusData.Volumes))
		for _, volumeEntry := range statusData.Volumes {
			nodeDisplay := volumeEntry.Node
			if nodeDisplay == "" {
				nodeDisplay = "-"
			}
			instanceDisplay := volumeEntry.Instance
			if instanceDisplay == "" {
				instanceDisplay = "-"
			}
			mountPathDisplay := volumeEntry.MountPath
			if mountPathDisplay == "" {
				mountPathDisplay = "-"
			}
			fmt.Fprintf(&textBuilder, "  %-12s  size=%-8s  access=%-9s  state=%-10s  node=%-8s  instance=%-8s  mount=%s\n",
				volumeEntry.Name, volumeEntry.Size, volumeEntry.Access, volumeEntry.State, nodeDisplay, instanceDisplay, mountPathDisplay)
		}
	}

	return textBuilder.String()
}

// rolloutHealthReasonMaxLength cuts the reason of a Rollouts: line so the line
// fits a terminal (M241 D8).
const rolloutHealthReasonMaxLength = 100

// renderRolloutHealthLines adds a Rollouts: line to RUNTIME HEALTH for every
// service whose rollout is stalled (with its reason) or rolled back (with the
// rollback reason), so neither stays unnoticed (M241 D8).
func renderRolloutHealthLines(textBuilder *strings.Builder, services []serviceStatusEntry) {
	for _, service := range services {
		var reason string
		switch types.RolloutState(service.RolloutState) {
		case types.RolloutStalled:
			reason = service.RolloutReason
		case types.RolloutRolledBack:
			reason = service.RolloutRollbackReason
		default:
			continue
		}
		if len(reason) > rolloutHealthReasonMaxLength {
			reason = strings.ToValidUTF8(reason[:rolloutHealthReasonMaxLength], "") + "..."
		}
		fmt.Fprintf(textBuilder, "  Rollouts:    %s %s: %s\n", service.Name, service.RolloutState, reason)
	}
}

// renderInvalidResourceRequestLines writes one line per service whose stored
// resource request the scheduler cannot read: its new instances stay unplaced
// until the configuration is applied again (M243 D5).
func renderInvalidResourceRequestLines(textBuilder *strings.Builder, services []serviceStatusEntry) {
	for _, service := range services {
		if service.InvalidResourceRequest == "" {
			continue
		}
		fmt.Fprintf(textBuilder, "  Resources:   %s: unreadable request %s; new instances stay unplaced, re-apply to fix\n",
			service.Name, service.InvalidResourceRequest)
	}
}

// renderRuntimeHealthSummary writes the RUNTIME HEALTH section, counting all
// instances including stopped ones. Crash-looping instances are unhealthy but
// not failed, so they have their own count (Flow 33, M238 D6).
func renderRuntimeHealthSummary(textBuilder *strings.Builder, instanceStates []string) {
	var runningTotal, pendingTotal, failedTotal, crashLoopTotal, stoppedTotal int
	for _, instanceState := range instanceStates {
		switch types.InstanceState(instanceState) {
		case types.InstanceRunning:
			runningTotal++
		case types.InstancePending:
			pendingTotal++
		case types.InstanceFailed:
			failedTotal++
		case types.InstanceCrashLoopBackoff:
			crashLoopTotal++
		case types.InstanceStopped:
			stoppedTotal++
		}
	}
	textBuilder.WriteByte('\n')
	textBuilder.WriteString("RUNTIME HEALTH\n")
	fmt.Fprintf(textBuilder, "  Containers:  %d running, %d pending, %d failed, %d crash-loop-backoff, %d stopped\n",
		runningTotal, pendingTotal, failedTotal, crashLoopTotal, stoppedTotal)
}
