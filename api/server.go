// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package api implements the CCattler HTTP API server. It provides endpoints
// for reading and querying facts, applying DSL configurations, watching for
// changes via Server-Sent Events, and managing cluster state.
package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/metrics"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/tracing"
	"github.com/boyadzhievb/ccattler/types"
)

var (
	apiRequestsTotal = metrics.DefaultRegistry.RegisterCounter(
		"ccattler_api_requests_total",
		"Total API requests by endpoint and status",
		"endpoint", "method", "status",
	)
	apiRequestDuration = metrics.DefaultRegistry.RegisterHistogram(
		"ccattler_api_request_duration_seconds",
		"API request latency by endpoint",
		metrics.DurationBuckets(),
		"endpoint",
	)
	activeWatches = metrics.DefaultRegistry.RegisterGauge(
		"ccattler_active_watches",
		"Number of active SSE watch/event stream connections",
	)
	instancesByState = metrics.DefaultRegistry.RegisterGauge(
		"ccattler_instances",
		"Current instance count by state",
		"state",
	)
	serviceCount = metrics.DefaultRegistry.RegisterGauge(
		"ccattler_services",
		"Total number of registered services",
	)
	nodeCount = metrics.DefaultRegistry.RegisterGauge(
		"ccattler_nodes",
		"Total number of registered nodes",
	)
)

// defaultStatusCacheTTL is how long the /api/status JSON response is cached
// before being recomputed from the fact store.
const defaultStatusCacheTTL = 2 * time.Second

// maxConfigRequestBodyBytes is the maximum size of a request body for DSL config
// endpoints (/api/apply, /api/diff, /api/secret). Limits memory consumption from
// oversized or malicious payloads.
const maxConfigRequestBodyBytes = 1 << 20 // 1 MiB

// maxSmallRequestBodyBytes is the maximum size of a request body for small JSON
// command endpoints (/api/scale, /api/node/drain, /api/node/disable, /api/node/enable,
// /api/enroll). These payloads are short JSON objects.
const maxSmallRequestBodyBytes = 64 << 10 // 64 KiB

// maxConcurrentWatchConnections is the maximum number of simultaneous SSE watch
// and event stream connections the server will accept. Connections beyond this
// limit receive HTTP 503.
const maxConcurrentWatchConnections = 1000

// ServerMode controls which components the API server expects to be available,
// affecting health checks and operational behavior.
type ServerMode string

const (
	// ServerModeFull indicates both API and controllers run in this process.
	// Health checks verify store connectivity and controller leader lease.
	ServerModeFull ServerMode = "full"
	// ServerModeAPIOnly indicates this process runs only the stateless API.
	// Health checks verify store connectivity only — no controller lease check.
	ServerModeAPIOnly ServerMode = "api-only"
)

// Server is the CCattler HTTP API server that provides endpoints for reading,
// querying, and modifying the fact store.
type Server struct {
	factStore                     store.StateStore
	eventLog                      *types.EventLog // eventLog is the optional event log for the /api/logs endpoint.
	enrollmentService             *security.EnrollmentService
	workloadTokenIssuer           *security.WorkloadTokenIssuer // workloadTokenIssuer signs workload identity JWTs and serves OIDC discovery.
	userTokenIssuer               *security.UserTokenIssuer     // userTokenIssuer mints user authentication JWTs for the login flow.
	maxUserTokenTTL               time.Duration                 // maxUserTokenTTL is the longest lifetime POST /api/user/token mints; 0 means security.DefaultMaxUserTokenTTL.
	watchMultiplexer              *WatchMultiplexer
	secretStore                   *security.SecretStore            // secretStore handles encrypted secret CRUD.
	keyringAdministration         KeyringAdministration            // keyringAdministration runs the legacy key migration and retirement gates (Flow 29).
	buildVersion                  string                           // buildVersion is this server's cca version, compared with replica reports.
	secretDeliveryService         *security.SecretDeliveryService  // secretDeliveryService serves POST /api/node/secrets (Flow 27); nil disables it.
	gateKeyDeliveryService        *security.GateKeyDeliveryService // gateKeyDeliveryService serves POST /api/node/gate-keys (Flow 28); nil disables it.
	policyGate                    *tenant.PolicyGate               // policyGate is the optional admission pipeline for /api/apply.
	authenticatorChain            *security.AuthenticatorChain     // authenticatorChain maps requests to principals.
	apiAuthorizer                 *security.APIAuthorizer          // apiAuthorizer checks capability-based API permissions.
	tenantAuditView               *tenant.TenantAuditView          // tenantAuditView provides scoped audit log views per tenant.
	auditStore                    store.StateStore                 // auditStore is the raw store for querying persisted audit entries.
	serviceOwnerStore             store.StateStore                 // serviceOwnerStore is read for the service owners that decide what a reader sees; unaudited (M230 group 13).
	serverMode                    ServerMode
	requirePrincipal              bool // requirePrincipal enables 401 on requests without a principal in context.
	mux                           *http.ServeMux
	rateLimiter                   *RateLimiter
	statusCache                   *ResponseCache
	listener                      net.Listener
	streamSlots                   *streamSlotRegistry      // streamSlots counts open streams in total and per principal (M225).
	streamReauthorizationInterval time.Duration            // streamReauthorizationInterval is how often open streams re-check access (M216).
	streamMaximumLifetime         time.Duration            // streamMaximumLifetime ends streams whose credential has no real expiry (M216).
	streamWriteTimeout            time.Duration            // streamWriteTimeout bounds one stream write; a failed write ends the stream (M216).
	externalOIDCConfig            *ExternalOIDCLoginConfig // externalOIDCConfig holds external IdP parameters for browser login.
	agentDebugClientTLS           *tls.Config              // agentDebugClientTLS is the mTLS client config for the agent debug proxy; nil allows loopback only.
}

// ExternalOIDCLoginConfig holds the external identity provider parameters that
// the CLI needs to initiate an OIDC browser login flow.
type ExternalOIDCLoginConfig struct {
	IssuerURL string // IdP issuer URL for OIDC discovery
	ClientID  string // OAuth2 client ID for PKCE flow
}

// SetEventLog attaches an event log to the server, enabling the /api/logs endpoint.
func (apiServer *Server) SetEventLog(eventLog *types.EventLog) {
	apiServer.eventLog = eventLog
}

// SetSecretStore attaches a secret store to the server, enabling the
// /api/secret endpoint for encrypted secret CRUD.
func (apiServer *Server) SetSecretStore(secretStore *security.SecretStore) {
	apiServer.secretStore = secretStore
}

// SetTenantAuditView attaches a tenant-scoped audit view to the server.
func (apiServer *Server) SetTenantAuditView(auditView *tenant.TenantAuditView) {
	apiServer.tenantAuditView = auditView
}

// SetAuditStore attaches the raw fact store for querying persisted audit
// entries via the /api/audit endpoint.
func (apiServer *Server) SetAuditStore(auditStore store.StateStore) {
	apiServer.auditStore = auditStore
}

// SetServiceOwnerStore sets the store the owner lookups for visibility read.
// Production passes the raw store: an owner read through the audited store
// writes an entry the audit stream filters again (M230 group 13). Defaults to
// the fact store, which is the raw store in tests that build a server on one.
func (apiServer *Server) SetServiceOwnerStore(serviceOwnerStore store.StateStore) {
	apiServer.serviceOwnerStore = serviceOwnerStore
}

// SetEnrollmentService attaches the enrollment service to the server, enabling
// the POST /api/enroll endpoint for node enrollment via join tokens.
func (apiServer *Server) SetEnrollmentService(enrollmentService *security.EnrollmentService) {
	apiServer.enrollmentService = enrollmentService
	apiServer.mux.HandleFunc("/api/enroll", apiServer.handleEnroll)
}

// SetWorkloadTokenIssuer attaches the OIDC workload token issuer to the server,
// enabling the /.well-known/openid-configuration and /oidc/jwks endpoints.
func (apiServer *Server) SetWorkloadTokenIssuer(workloadTokenIssuer *security.WorkloadTokenIssuer) {
	apiServer.workloadTokenIssuer = workloadTokenIssuer
	apiServer.mux.HandleFunc("/.well-known/openid-configuration", apiServer.handleOIDCDiscovery)
	apiServer.mux.HandleFunc("/oidc/jwks", apiServer.handleOIDCJWKS)
}

// SetUserTokenIssuer attaches the user token issuer to the server, enabling
// the user management endpoints for minting user authentication JWTs.
func (apiServer *Server) SetUserTokenIssuer(userTokenIssuer *security.UserTokenIssuer) {
	apiServer.userTokenIssuer = userTokenIssuer
}

// SetMaxUserTokenTTL sets the longest token lifetime POST /api/user/token
// mints (cca server --max-user-token-ttl, M283 D5).
func (apiServer *Server) SetMaxUserTokenTTL(maximumTTL time.Duration) {
	apiServer.maxUserTokenTTL = maximumTTL
}

// SetServerMode configures the operational mode, which affects health check
// behavior. API-only replicas skip the controller lease check.
func (apiServer *Server) SetServerMode(mode ServerMode) {
	apiServer.serverMode = mode
}

// SetWatchMultiplexer attaches a watch multiplexer to the server. When set,
// watch and event-stream endpoints share underlying store watches instead of
// each opening their own, reducing etcd load as API replicas scale.
func (apiServer *Server) SetWatchMultiplexer(multiplexer *WatchMultiplexer) {
	apiServer.watchMultiplexer = multiplexer
}

// SetExternalOIDCConfig stores the external identity provider parameters so
// the /api/auth/oidc-config endpoint can advertise them to the CLI for
// browser-based login.
func (apiServer *Server) SetExternalOIDCConfig(issuerURL string, clientID string) {
	apiServer.externalOIDCConfig = &ExternalOIDCLoginConfig{
		IssuerURL: issuerURL,
		ClientID:  clientID,
	}
}

// SetRequirePrincipal enables principal enforcement. When enabled, API requests
// (except /healthz, /metrics, /api/enroll) that lack a principal in context are
// rejected with 401. Used by the server command; local run/demo modes leave it off.
func (apiServer *Server) SetRequirePrincipal(enabled bool) {
	apiServer.requirePrincipal = enabled
}

// SetPolicyGate attaches the admission pipeline to the server. When set,
// /api/apply routes through syntax validation, schema validation, authorization,
// and quota checks before committing facts to the store.
func (apiServer *Server) SetPolicyGate(policyGate *tenant.PolicyGate) {
	apiServer.policyGate = policyGate
}

// SetAuthenticatorChain attaches the authentication chain to the server. When
// set, the authentication middleware extracts credentials from each request via
// the chain and injects the resulting principal into the request context. This
// replaces the earlier approach of requiring an external middleware to set the
// principal before the request reaches the API server.
func (apiServer *Server) SetAuthenticatorChain(chain *security.AuthenticatorChain) {
	apiServer.authenticatorChain = chain
}

// SetAPIAuthorizer attaches the capability-based authorizer to the server.
// When set, each handler checks the caller's capabilities before proceeding.
func (apiServer *Server) SetAPIAuthorizer(apiAuthorizer *security.APIAuthorizer) {
	apiServer.apiAuthorizer = apiAuthorizer
}

// NewServer creates a new API server backed by the given fact store.
func NewServer(factStore store.StateStore) *Server {
	apiServer := &Server{
		factStore:         factStore,
		serviceOwnerStore: factStore,
		serverMode:        ServerModeFull,
		mux:               http.NewServeMux(),
		rateLimiter:       NewRateLimiter(),
		streamSlots:       newStreamSlotRegistry(),
		statusCache:       NewResponseCache(defaultStatusCacheTTL),

		streamReauthorizationInterval: defaultStreamReauthorizationInterval,
		streamMaximumLifetime:         defaultStreamMaximumLifetime,
		streamWriteTimeout:            defaultStreamWriteTimeout,
	}
	apiServer.registerRoutes()
	return apiServer
}

// Start begins listening on the given address. It returns the actual address
// the server bound to, which is useful when binding to ":0" for tests.
func (apiServer *Server) Start(listenAddress string) (string, error) {
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return "", fmt.Errorf("listen %s: %w", listenAddress, err)
	}
	apiServer.listener = listener
	httpServer := &http.Server{
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: types.DefaultReadHeaderTimeout,
	}
	go func() {
		if serveError := httpServer.Serve(listener); serveError != nil && !errors.Is(serveError, net.ErrClosed) {
			logging.Default().Error("api server error", "error", serveError.Error())
		}
	}()
	return listener.Addr().String(), nil
}

// Close shuts down the API server.
func (apiServer *Server) Close() error {
	if apiServer.listener != nil {
		return apiServer.listener.Close()
	}
	return nil
}

// Handler returns the HTTP handler for use in tests or custom servers.
// The returned handler includes tracing, rate limiting, optional authentication
// via the authenticator chain, and optional principal enforcement middleware.
func (apiServer *Server) Handler() http.Handler {
	var handler http.Handler = apiServer.mux
	if apiServer.requirePrincipal {
		handler = requirePrincipalMiddleware(handler)
	}
	if apiServer.authenticatorChain != nil {
		handler = authenticationMiddleware(apiServer.authenticatorChain, handler)
	}
	return tracing.Middleware(apiServer.rateLimiter.Wrap(handler))
}

// writeJSONError writes a JSON error response with the given status code.
// All API errors use this instead of http.Error to ensure clients can always
// JSON-decode the response body.
func writeJSONError(responseWriter http.ResponseWriter, message string, statusCode int) {
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.WriteHeader(statusCode)
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": message})
}

// requirePrincipalMiddleware rejects requests that lack a principal in context
// with 401 Unauthorized. Exempt paths (/healthz, /metrics, /api/enroll) are
// passed through without checking.
func requirePrincipalMiddleware(wrappedHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/healthz", "/metrics", "/api/enroll":
			wrappedHandler.ServeHTTP(responseWriter, request)
			return
		}
		principal := security.PrincipalFromContext(request.Context())
		if principal == "" {
			writeJSONError(responseWriter, "authentication required", http.StatusUnauthorized)
			return
		}
		wrappedHandler.ServeHTTP(responseWriter, request)
	})
}

// authenticationMiddleware runs the authenticator chain on each request and
// injects the resulting principal into the context. Exempt paths (/healthz,
// /metrics, /api/enroll) are passed through without authentication. If the
// chain returns nil (no credentials recognised), the request proceeds without
// a principal — the downstream requirePrincipalMiddleware will reject it if
// enforcement is enabled.
func authenticationMiddleware(chain *security.AuthenticatorChain, wrappedHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/healthz", "/metrics", "/api/enroll":
			wrappedHandler.ServeHTTP(responseWriter, request)
			return
		}
		result, authError := chain.Authenticate(request)
		if authError != nil {
			// The reason (expired, bad signature, unknown issuer) is logged, not
			// returned, so callers cannot probe which credentials are valid.
			logging.Default().Info("authentication failed", "path", request.URL.Path, "remote", request.RemoteAddr, "reason", authError.Error())
			writeJSONError(responseWriter, "authentication failed", http.StatusUnauthorized)
			return
		}
		if result != nil {
			request = request.WithContext(contextWithAuthenticationResult(request.Context(), result))
		}
		wrappedHandler.ServeHTTP(responseWriter, request)
	})
}

// authenticationResultContextKey is the context key of the request's full
// authentication result (expiry, method), read by the stream wrapper.
type authenticationResultContextKey struct{}

// contextWithAuthenticationResult stores the principal (string and typed),
// the authentication method and the full result in ctx, so a stream is
// guarded by the same authentication that admitted the request.
func contextWithAuthenticationResult(ctx context.Context, result *security.AuthenticationResult) context.Context {
	enrichedContext := security.WithPrincipal(ctx, result.Principal)
	enrichedContext = security.WithAuthMethod(enrichedContext, result.AuthMethod)
	enrichedContext = context.WithValue(enrichedContext, authenticationResultContextKey{}, result)
	return security.WithPrincipalStruct(enrichedContext, principalFromAuthenticationResult(result))
}

// authenticationResultFromContext returns the result the authentication
// middleware stored, or nil when the request was not authenticated.
func authenticationResultFromContext(ctx context.Context) *security.AuthenticationResult {
	result, _ := ctx.Value(authenticationResultContextKey{}).(*security.AuthenticationResult)
	return result
}

// principalFromAuthenticationResult builds the typed principal of result.
func principalFromAuthenticationResult(result *security.AuthenticationResult) security.Principal {
	return security.Principal{
		Kind:       result.PrincipalKind,
		Name:       security.PrincipalFromKindAndName(result.Principal).Name,
		Groups:     result.Groups,
		Attributes: result.Attributes,
	}
}

// requireCapability checks whether the request's principal has the given
// capability at the given scope. Returns true if the check passes (caller may
// proceed). Returns false and writes a 403/500 response if the caller lacks
// the capability or the authorizer is not configured.
func (apiServer *Server) requireCapability(responseWriter http.ResponseWriter, request *http.Request, capability security.Capability, scope security.Scope) bool {
	if apiServer.apiAuthorizer == nil {
		writeJSONError(responseWriter, "authorization not configured", http.StatusInternalServerError)
		return false
	}
	principal := security.PrincipalStructFromContext(request.Context())
	if authError := apiServer.apiAuthorizer.AuthorizeAPI(principal, capability, scope, nil); authError != nil {
		writeJSONError(responseWriter, "forbidden: "+authError.Error(), http.StatusForbidden)
		return false
	}
	return true
}

// registerRoutes sets up all API endpoint handlers.
func (apiServer *Server) registerRoutes() {
	apiServer.mux.HandleFunc("/api/state", apiServer.instrumentedHandler("state", apiServer.handleState))
	apiServer.mux.HandleFunc("/api/apply", apiServer.instrumentedHandler("apply", apiServer.handleApply))
	apiServer.mux.HandleFunc("/api/watch", apiServer.withStreamReauthorization(watchStreamAccess, apiServer.handleWatch))
	apiServer.mux.HandleFunc("/api/scale", apiServer.instrumentedHandler("scale", apiServer.handleScale))
	apiServer.mux.HandleFunc("/api/restart", apiServer.instrumentedHandler("restart", apiServer.handleRestart))
	apiServer.mux.HandleFunc("/api/rollout/restart", apiServer.instrumentedHandler("rollout-restart", apiServer.handleRolloutRestart))
	apiServer.mux.HandleFunc("/api/status", apiServer.instrumentedHandler("status", apiServer.handleStatus))
	apiServer.mux.HandleFunc("/api/logs", apiServer.instrumentedHandler("logs", apiServer.handleLogs))
	apiServer.mux.HandleFunc("/api/describe", apiServer.instrumentedHandler("describe", apiServer.handleDescribe))
	apiServer.mux.HandleFunc("/api/events/stream", apiServer.withStreamReauthorization(eventStreamAccess, apiServer.handleEventStream))
	apiServer.mux.HandleFunc("/api/diff", apiServer.instrumentedHandler("diff", apiServer.handleDiff))
	apiServer.mux.HandleFunc("/api/metric", apiServer.instrumentedHandler("metric", apiServer.handleMetric))
	apiServer.mux.HandleFunc("/api/activate", apiServer.instrumentedHandler("activate", apiServer.handleActivate))
	apiServer.mux.HandleFunc("/api/secret/rotate", apiServer.instrumentedHandler("secret-rotate", apiServer.handleSecretRotate))
	apiServer.mux.HandleFunc("/api/secret/migrate-keys", apiServer.instrumentedHandler("secret-migrate-keys", apiServer.handleSecretMigrateKeys))
	apiServer.mux.HandleFunc("/api/secret/retire-legacy-key", apiServer.instrumentedHandler("secret-retire-legacy-key", apiServer.handleSecretRetireLegacyKey))
	apiServer.mux.HandleFunc("/api/secret", apiServer.instrumentedHandler("secret", apiServer.handleSecret))
	apiServer.mux.HandleFunc("/api/node/drain", apiServer.instrumentedHandler("node-drain", apiServer.handleNodeDrain))
	apiServer.mux.HandleFunc("/api/node/disable", apiServer.instrumentedHandler("node-disable", apiServer.handleNodeDisable))
	apiServer.mux.HandleFunc("/api/node/enable", apiServer.instrumentedHandler("node-enable", apiServer.handleNodeEnable))
	apiServer.mux.HandleFunc(NodeSecretDeliveryPath, apiServer.instrumentedHandler("node-secrets", apiServer.handleNodeSecretDelivery))
	apiServer.mux.HandleFunc(NodeGateKeyDeliveryPath, apiServer.instrumentedHandler("node-gate-keys", apiServer.handleNodeGateKeyDelivery))
	apiServer.mux.HandleFunc(GateKeyPath, apiServer.instrumentedHandler("gate-key", apiServer.handleGateKey))
	apiServer.mux.HandleFunc(JoinTokenPath, apiServer.instrumentedHandler("join-token", apiServer.handleJoinToken))
	apiServer.mux.HandleFunc(nodeDebugPathPrefix, apiServer.handleNodeDebugProxy)
	apiServer.mux.HandleFunc("/api/user", apiServer.instrumentedHandler("user", apiServer.handleUser))
	apiServer.mux.HandleFunc("/api/user/token", apiServer.instrumentedHandler("user-token", apiServer.handleUserToken))
	apiServer.mux.HandleFunc("/api/role", apiServer.instrumentedHandler("role", apiServer.handleRole))
	apiServer.mux.HandleFunc("/api/role/check", apiServer.instrumentedHandler("role-check", apiServer.handleRoleCheck))
	apiServer.mux.HandleFunc("/api/gc", apiServer.instrumentedHandler("gc", apiServer.handleGC))
	apiServer.mux.HandleFunc("/api/audit", apiServer.withStreamReauthorization(auditFollowAccess, apiServer.handleAudit))
	apiServer.mux.HandleFunc("/api/streams", apiServer.instrumentedHandler("streams", apiServer.handleStreams))
	apiServer.mux.HandleFunc("/api/auth/whoami", apiServer.instrumentedHandler("whoami", apiServer.handleAuthWhoami))
	apiServer.mux.HandleFunc("/api/auth/oidc-config", apiServer.instrumentedHandler("oidc-config", apiServer.handleAuthOIDCConfig))
	apiServer.mux.HandleFunc("/healthz", apiServer.handleHealthz)
	apiServer.mux.HandleFunc("/metrics", apiServer.handleMetrics)
}

// handleMetrics serves Prometheus-format metrics. Before emitting the
// registry, it snapshots cluster state into gauges so scrapers see current
// instance/service/node counts without a separate status query.
func (apiServer *Server) handleMetrics(responseWriter http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	status, statusError := buildStatusFromStore(ctx, apiServer.factStore, apiServer.serviceOwnerStore, nil, false)
	if statusError != nil {
		writeJSONError(responseWriter, "metrics: "+statusError.Error(), http.StatusServiceUnavailable)
		return
	}

	for _, knownState := range types.AllInstanceStates() {
		instancesByState.Set(0, string(knownState))
	}
	for _, instance := range status.Instances {
		instancesByState.Inc(instance.State)
	}
	serviceCount.Set(int64(len(status.Services)))
	nodeCount.Set(int64(len(status.Nodes)))

	metrics.DefaultRegistry.Handler().ServeHTTP(responseWriter, request)
}

// healthCheckResult describes the health status of a single component.
type healthCheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// handleHealthz returns the health of the control plane. In full mode it
// checks store connectivity and controller leader presence. In api-only mode
// it checks only store connectivity — the critical signal for load-balancer
// readiness. Returns 200 when healthy, 503 when any critical check fails.
func (apiServer *Server) handleHealthz(responseWriter http.ResponseWriter, request *http.Request) {
	ctx := request.Context()
	checks := []healthCheckResult{}
	healthy := true

	_, revisionError := apiServer.factStore.Revision(ctx)
	if revisionError != nil {
		checks = append(checks, healthCheckResult{
			Name:    "store",
			Status:  "unhealthy",
			Message: revisionError.Error(),
		})
		healthy = false
	} else {
		checks = append(checks, healthCheckResult{
			Name:   "store",
			Status: "healthy",
		})
	}

	if apiServer.serverMode == ServerModeFull {
		controllerFacts, _ := apiServer.factStore.Scan(ctx, "leader/")
		if len(controllerFacts) > 0 {
			checks = append(checks, healthCheckResult{
				Name:   "controllers",
				Status: "healthy",
			})
		} else {
			checks = append(checks, healthCheckResult{
				Name:    "controllers",
				Status:  "unknown",
				Message: "no leader lease found",
			})
		}
	}

	serverModeLabel := string(apiServer.serverMode)
	responseWriter.Header().Set("Content-Type", "application/json")
	if !healthy {
		responseWriter.WriteHeader(http.StatusServiceUnavailable)
	}
	result := struct {
		Status string              `json:"status"`
		Mode   string              `json:"mode"`
		Checks []healthCheckResult `json:"checks"`
	}{
		Mode:   serverModeLabel,
		Checks: checks,
	}
	if healthy {
		result.Status = "healthy"
	} else {
		result.Status = "unhealthy"
	}
	_ = json.NewEncoder(responseWriter).Encode(result)
}

// instrumentedHandler wraps an HTTP handler to record request count and duration
// metrics, and clears the status cache after every write (non-GET) so a
// client reads its own change. Watch and event stream endpoints are not
// wrapped because they are long-lived SSE connections.
func (apiServer *Server) instrumentedHandler(endpointName string, handler http.HandlerFunc) http.HandlerFunc {
	return func(responseWriter http.ResponseWriter, request *http.Request) {
		startTime := metrics.Timer()
		wrappedWriter := &statusCapturingWriter{ResponseWriter: responseWriter, statusCode: 200}
		handler(wrappedWriter, request)
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			apiServer.statusCache.InvalidateAll()
		}
		apiRequestDuration.ObserveSince(startTime, endpointName)
		apiRequestsTotal.Inc(endpointName, request.Method, strconv.Itoa(wrappedWriter.statusCode))
	}
}

// statusCapturingWriter wraps http.ResponseWriter to capture the status code
// for metrics recording.
type statusCapturingWriter struct {
	http.ResponseWriter
	statusCode int
}

func (writer *statusCapturingWriter) WriteHeader(statusCode int) {
	writer.statusCode = statusCode
	writer.ResponseWriter.WriteHeader(statusCode)
}

// factResponse is a single fact in JSON API responses.
type factResponse struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Revision int64  `json:"revision"`
}

// handleState serves GET /api/state?prefix=... to read facts by prefix, or
// GET /api/state?key=... to read a single fact.
func (apiServer *Server) handleState(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	visibility, visible := apiServer.requireWorkloadVisibility(responseWriter, request)
	if !visible {
		return
	}

	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	if singleKey := request.URL.Query().Get("key"); singleKey != "" {
		if !isReadableFactKey(singleKey) {
			writeJSONError(responseWriter, "access denied: key is not readable through the state API", http.StatusForbidden)
			return
		}
		// A key outside the caller's teams answers like a missing key, so the
		// response does not reveal which other teams' facts exist.
		fact, err := apiServer.factStore.Get(requestContext, singleKey)
		visible, lookupError := visibility.allowsFactKey(requestContext, singleKey,
			tenant.NewServiceOwnerMemo(apiServer.serviceOwnerStore), tenant.NewInstanceAttributionMemo(apiServer.serviceOwnerStore))
		if err != nil || lookupError != nil || !visible {
			writeJSONError(responseWriter, fmt.Sprintf("key not found: %s", singleKey), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(responseWriter).Encode(factResponse{
			Key: fact.Key, Value: string(fact.Value), Revision: fact.Revision,
		})
		return
	}

	prefix := request.URL.Query().Get("prefix")
	if prefix == "" {
		writeJSONError(responseWriter, "prefix or key parameter required", http.StatusBadRequest)
		return
	}

	if !isReadableStatePrefix(prefix) {
		writeJSONError(responseWriter, "access denied: prefix is not readable through the state API", http.StatusForbidden)
		return
	}

	var facts []store.Fact
	var err error
	if visibility.allTeams {
		facts, err = apiServer.factStore.Scan(requestContext, prefix)
	} else {
		facts, err = tenant.ScanVisibleToTeams(requestContext, apiServer.factStore, tenant.NewServiceOwnerMemo(apiServer.serviceOwnerStore),
			tenant.NewInstanceAttributionMemo(apiServer.serviceOwnerStore), prefix, visibility.teams)
	}
	if err != nil {
		writeJSONError(responseWriter, err.Error(), http.StatusInternalServerError)
		return
	}

	readableFacts := filterReadableFacts(facts)
	result := make([]factResponse, 0, len(readableFacts))
	for _, fact := range readableFacts {
		result = append(result, factResponse{
			Key: fact.Key, Value: string(fact.Value), Revision: fact.Revision,
		})
	}
	_ = json.NewEncoder(responseWriter).Encode(result)
}

// applyRequest is the JSON body for POST /api/apply and POST /api/diff.
type applyRequest struct {
	Config            string            `json:"config"`                       // DSL configuration text
	Files             map[string]string `json:"files,omitempty"`              // declared path → contents of files the config references (gate tls cert, config "from")
	ApprovedInstances int               `json:"approved_instances,omitempty"` // approves services whose count above the limit equals it (M217)
}

// applyResponse is the JSON response for POST /api/apply.
type applyResponse struct {
	OK       bool     `json:"ok"`
	FactsSet int      `json:"facts_set,omitempty"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"` // instance count warnings (M217) and rolled-back image warnings (M241), one per service each
}

// handleApply serves POST /api/apply to submit DSL configuration. The request
// body can be raw DSL text (Content-Type: text/plain) or JSON with a "config"
// field (Content-Type: application/json).
func (apiServer *Server) handleApply(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadCreate, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxConfigRequestBodyBytes)
	responseWriter.Header().Set("Content-Type", "application/json")

	configRequest, readError, readStatus := readDSLRequestBody(request)
	if readError != "" {
		responseWriter.WriteHeader(readStatus)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: readError})
		return
	}

	limitCheck := &applyInstanceLimitCheck{apiServer: apiServer, requestContext: request.Context(), approvedCount: configRequest.ApprovedInstances}
	if apiServer.policyGate != nil {
		apiServer.applyViaPolicyGate(responseWriter, request.Context(), configRequest, limitCheck)
		return
	}

	apiServer.applyDirect(responseWriter, request.Context(), configRequest, limitCheck)
}

// readDSLRequestBody extracts the configuration from the request body: JSON
// {config, files} or raw DSL text (no files). Returns the request, or an error
// message with its HTTP status (413 over maxConfigRequestBodyBytes, else 400).
func readDSLRequestBody(request *http.Request) (applyRequest, string, int) {
	contentType := request.Header.Get("Content-Type")
	if strings.Contains(contentType, "application/json") {
		var body applyRequest
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			errorMessage, statusCode := describeBodyReadError("invalid JSON", err)
			return applyRequest{}, errorMessage, statusCode
		}
		if body.Config == "" {
			return applyRequest{}, "empty config", http.StatusBadRequest
		}
		return body, "", http.StatusOK
	}
	rawBody, err := io.ReadAll(request.Body)
	if err != nil {
		errorMessage, statusCode := describeBodyReadError("read body", err)
		return applyRequest{}, errorMessage, statusCode
	}
	if len(rawBody) == 0 {
		return applyRequest{}, "empty config", http.StatusBadRequest
	}
	return applyRequest{Config: string(rawBody)}, "", http.StatusOK
}

// describeBodyReadError turns a body read error into a message and status: a
// body over the limit is 413 and names it, anything else is 400 with prefix.
func describeBodyReadError(prefix string, readError error) (string, int) {
	var tooLargeError *http.MaxBytesError
	if errors.As(readError, &tooLargeError) {
		return fmt.Sprintf("configuration and referenced files exceed the %d KiB request limit", tooLargeError.Limit>>10), http.StatusRequestEntityTooLarge
	}
	return prefix + ": " + readError.Error(), http.StatusBadRequest
}

// applyViaPolicyGate routes DSL through the full admission pipeline
// (syntax, schema, authorization, quota, instance limit, commit).
func (apiServer *Server) applyViaPolicyGate(responseWriter http.ResponseWriter, requestContext context.Context, configRequest applyRequest, limitCheck *applyInstanceLimitCheck) {
	principal := security.PrincipalFromContext(requestContext)
	result, evaluateError := apiServer.policyGate.EvaluateAndCommit(requestContext, principal, configRequest.Config, configRequest.Files, limitCheck.inspect)
	if evaluateError != nil {
		responseWriter.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: "policy: " + evaluateError.Error()})
		return
	}
	if !result.Allowed {
		responseWriter.WriteHeader(limitCheck.refusalStatusOr(policyGateDenialStatus(result.Stage)))
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: string(result.Stage) + ": " + result.Reason})
		return
	}
	limitCheck.recordCommittedApprovals()
	_ = json.NewEncoder(responseWriter).Encode(applyResponse{OK: true, FactsSet: len(result.Facts), Warnings: limitCheck.warnings})
}

// policyGateInputStages are the policy gate stages that refuse the
// configuration itself rather than the principal.
var policyGateInputStages = map[tenant.PolicyGateStage]bool{tenant.PolicyGateStageSyntax: true, tenant.PolicyGateStageSchema: true}

// policyGateDenialStatus answers a configuration the gate cannot parse or
// compile with 400, as the direct path does (M230: an invalid service name is
// refused the same on both paths); every other denial stays 403.
func policyGateDenialStatus(denialStage tenant.PolicyGateStage) int {
	if policyGateInputStages[denialStage] {
		return http.StatusBadRequest
	}
	return http.StatusForbidden
}

// applyDirect parses, compiles, and writes facts without policy evaluation.
// Used in local/demo modes without a policy gate.
func (apiServer *Server) applyDirect(responseWriter http.ResponseWriter, requestContext context.Context, configRequest applyRequest, limitCheck *applyInstanceLimitCheck) {
	file, err := lang.Parse(configRequest.Config)
	if err != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: "parse: " + err.Error()})
		return
	}
	// The server never reads the client's file paths: referenced files come
	// only from the request; a tls key file is declared but never read (the
	// key goes to PUT /api/gate-key).
	file.ProvidedFiles = lang.NonNilProvidedFiles(configRequest.Files)
	err = lang.ValidateNoLocalFileReferences(file)
	var facts []lang.Fact
	if err == nil {
		facts, err = lang.Compile(file)
	}
	if err != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: "compile: " + err.Error()})
		return
	}
	principal := security.PrincipalStructFromContext(requestContext)
	if authError := apiServer.authorizeCompiledFacts(principal, facts); authError != nil {
		responseWriter.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: "authorization: " + authError.Error()})
		return
	}
	if limitError := limitCheck.inspect(facts); limitError != nil {
		responseWriter.WriteHeader(limitCheck.refusalStatus)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: "admission: " + limitError.Error()})
		return
	}
	authorizeRemoval := func(factKey string) error { return apiServer.authorizeFactKeyWrite(principal, factKey) }
	if writeError := lang.WriteCompiledFacts(requestContext, apiServer.factStore, file, facts, authorizeRemoval); writeError != nil {
		statusCode, errorPrefix := http.StatusInternalServerError, "store: "
		if errors.Is(writeError, lang.ErrRemovalNotAuthorized) {
			statusCode, errorPrefix = http.StatusForbidden, "authorization: "
		}
		responseWriter.WriteHeader(statusCode)
		_ = json.NewEncoder(responseWriter).Encode(applyResponse{Error: errorPrefix + writeError.Error()})
		return
	}
	limitCheck.recordCommittedApprovals()
	_ = json.NewEncoder(responseWriter).Encode(applyResponse{OK: true, FactsSet: len(facts), Warnings: limitCheck.warnings})
}

// authorizeCompiledFacts checks the capability each compiled fact needs
// (security.RequiredCapabilityForFactWrite), so a workload.create principal
// cannot write auth/ grants or bind secrets. Returns the first denial.
func (apiServer *Server) authorizeCompiledFacts(principal security.Principal, facts []lang.Fact) error {
	for _, fact := range facts {
		if authError := apiServer.authorizeFactKeyWrite(principal, fact.Key); authError != nil {
			return fmt.Errorf("not authorized to write %q: %w", fact.Key, authError)
		}
	}
	return nil
}

// authorizeFactKeyWrite checks the capability needed to write or delete
// factKey through apply (security.RequiredCapabilityForFactWrite).
func (apiServer *Server) authorizeFactKeyWrite(principal security.Principal, factKey string) error {
	return apiServer.apiAuthorizer.AuthorizeAPI(principal, security.RequiredCapabilityForFactWrite(factKey), security.ScopeCluster, nil)
}

// handleWatch serves GET /api/watch?prefix=... as a Server-Sent Events stream.
// Each store change under the prefix is sent as a JSON-encoded SSE data line.
func (apiServer *Server) handleWatch(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	visibility, visible := apiServer.requireWorkloadVisibility(responseWriter, request)
	if !visible {
		return
	}

	releaseStreamSlot, reserved := apiServer.reserveStreamSlot(responseWriter, request)
	if !reserved {
		return
	}
	defer releaseStreamSlot()
	prefix, flusher, validRequest := validateWatchRequest(responseWriter, request)
	if !validRequest {
		return
	}
	watchContext, cancelWatch := context.WithCancel(request.Context())
	defer cancelWatch()
	eventChannel, streamFilter, watchError := apiServer.openWatchStream(watchContext, prefix, visibility)
	if watchError != nil {
		writeJSONError(responseWriter, "watch: "+watchError.Error(), http.StatusInternalServerError)
		return
	}

	activeWatches.Inc()
	defer activeWatches.Dec()

	responseWriter.Header().Set("Content-Type", "text/event-stream")
	responseWriter.Header().Set("Cache-Control", "no-cache")
	responseWriter.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	streamWatchEventsAsSSE(watchContext, eventChannel, responseWriter, flusher, streamFilter)
}

// validateWatchRequest checks the watch prefix and that the writer can
// stream. Returns the prefix, the flusher and true, or writes an error
// response and returns false.
func validateWatchRequest(responseWriter http.ResponseWriter, request *http.Request) (string, http.Flusher, bool) {
	prefix := request.URL.Query().Get("prefix")
	if prefix == "" {
		writeJSONError(responseWriter, "prefix parameter required", http.StatusBadRequest)
		return "", nil, false
	}
	if !isReadableStatePrefix(prefix) {
		writeJSONError(responseWriter, "access denied: prefix is not readable through the watch API", http.StatusForbidden)
		return "", nil, false
	}
	flusher, ok := responseWriter.(http.Flusher)
	if !ok {
		writeJSONError(responseWriter, "streaming not supported", http.StatusInternalServerError)
		return "", nil, false
	}
	return prefix, flusher, true
}

// openWatchStream subscribes the watch. A cluster-scope stream uses the
// shared watch multiplexer (or the store) and needs no filter. A team stream
// takes its snapshot and opens its own store watch from the snapshot's next
// revision on the unaudited lookup store (M296 D4); its filter is returned.
func (apiServer *Server) openWatchStream(watchContext context.Context, prefix string, visibility workloadVisibility) (<-chan store.Event, *tenant.TeamStreamFilter, error) {
	if !visibility.allTeams {
		return tenant.OpenTeamFactStream(watchContext, apiServer.serviceOwnerStore, prefix, visibility.teams)
	}
	if apiServer.watchMultiplexer != nil {
		eventChannel, subscribeError := apiServer.watchMultiplexer.Subscribe(watchContext, prefix)
		return eventChannel, nil, subscribeError
	}
	eventChannel, watchError := apiServer.factStore.Watch(watchContext, prefix, store.WatchOption{Prefix: true})
	return eventChannel, nil, watchError
}

// isMissedEventsSignal reports whether event says the watch lost events: the
// store's overflow or compaction, or the multiplexer's missedEventsSignal.
func isMissedEventsSignal(event store.Event) bool {
	return event.Type == store.EventOverflow || event.Type == store.EventCompacted
}

// errTeamWatchChannelClosed ends a team stream whose store watch closed
// while the request was still open: later events would be lost.
var errTeamWatchChannelClosed = errors.New("the store watch closed")

// streamWatchEventsAsSSE reads events from the watch channel and writes them
// as Server-Sent Events until the channel closes or the request context ends.
// A nil streamFilter is a cluster-scope stream: it skips missed-event
// signals. A team stream asks its filter for every event (owner changes move
// visibility from the next event on, D12) and ends with the close frame when
// events may have been missed or a lookup failed (M296 D5).
func streamWatchEventsAsSSE(requestContext context.Context, eventChannel <-chan store.Event, responseWriter http.ResponseWriter, flusher http.Flusher,
	streamFilter *tenant.TeamStreamFilter) {
	for {
		select {
		case <-requestContext.Done():
			return
		case event, open := <-eventChannel:
			if !open {
				if streamFilter != nil && requestContext.Err() == nil {
					endTeamWatchStream(responseWriter, flusher, errTeamWatchChannelClosed)
				}
				return
			}
			deliver, admitError := admitWatchEvent(requestContext, event, streamFilter)
			if admitError != nil {
				endTeamWatchStream(responseWriter, flusher, admitError)
				return
			}
			if deliver {
				writeWatchEventAsSSE(responseWriter, flusher, event)
			}
		}
	}
}

// admitWatchEvent decides whether event is delivered: a cluster stream
// delivers every readable fact event; a team stream also needs its filter's
// yes, and returns the filter's error when the stream must end.
func admitWatchEvent(requestContext context.Context, event store.Event, streamFilter *tenant.TeamStreamFilter) (bool, error) {
	if streamFilter == nil {
		return !isMissedEventsSignal(event) && isReadableFactKey(event.Fact.Key), nil
	}
	visible, admitError := streamFilter.AdmitEvent(requestContext, event)
	return visible && isReadableFactKey(event.Fact.Key), admitError
}

// endTeamWatchStream logs why a team stream ends and sends the close frame,
// so the client sees a forced end, never a normal end of stream: "visibility
// changed" for a changed instance attribution (M296 D9), otherwise "events
// may have been missed" (D5).
func endTeamWatchStream(responseWriter http.ResponseWriter, flusher http.Flusher, endCause error) {
	closeReason := streamClosedEventsMayBeMissed
	if errors.Is(endCause, tenant.ErrTeamStreamVisibilityChanged) {
		closeReason = streamClosedVisibilityChanged
	}
	logging.Default().Info("team watch stream ended", "reason", string(closeReason), "detail", endCause.Error())
	writeSSECloseFrame(responseWriter, flusher, closeReason)
}

// writeWatchEventAsSSE writes one fact event as an SSE data line.
func writeWatchEventAsSSE(responseWriter http.ResponseWriter, flusher http.Flusher, event store.Event) {
	eventType := "put"
	if event.Type == store.EventDelete {
		eventType = "delete"
	}
	watchEvent := struct {
		Type     string `json:"type"`
		Key      string `json:"key"`
		Value    string `json:"value"`
		Revision int64  `json:"revision"`
	}{
		Type:     eventType,
		Key:      event.Fact.Key,
		Value:    string(event.Fact.Value),
		Revision: event.Fact.Revision,
	}
	eventBytes, _ := json.Marshal(watchEvent)
	_, _ = fmt.Fprintf(responseWriter, "data: %s\n\n", eventBytes)
	flusher.Flush()
}

// restartInstanceRequest is the JSON body for POST /api/restart.
type restartInstanceRequest struct {
	InstanceID string `json:"instance_id"`
}

// handleRestart stops a single instance by setting its observed state to
// "stopped". The instance controller will detect the deficit and create a
// replacement to meet the desired count.
func (apiServer *Server) handleRestart(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadUpdate, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	var body restartInstanceRequest
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		writeJSONError(responseWriter, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.InstanceID == "" {
		writeJSONError(responseWriter, "instance_id required", http.StatusBadRequest)
		return
	}

	stateKey := types.KeyObservedInstanceState(body.InstanceID)
	currentState, getError := apiServer.factStore.Get(requestContext, stateKey)
	if getError != nil || currentState.Value == nil {
		writeJSONError(responseWriter, fmt.Sprintf("instance %q not found", body.InstanceID), http.StatusNotFound)
		return
	}

	if _, putError := apiServer.factStore.Put(requestContext, stateKey, []byte(string(types.InstanceStopped))); putError != nil {
		writeJSONError(responseWriter, "failed to stop instance", http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(responseWriter).Encode(map[string]any{
		"ok":         true,
		"instance":   body.InstanceID,
		"restarting": true,
	})
}

// rolloutRestartRequest is the JSON body for POST /api/rollout/restart.
type rolloutRestartRequest struct {
	Service string `json:"service"`
}

// handleRolloutRestart triggers a rolling restart of all instances belonging
// to a service. It sets each running instance's state to "stopped" so the
// instance controller recreates them to meet the desired count.
func (apiServer *Server) handleRolloutRestart(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadUpdate, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	var body rolloutRestartRequest
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		writeJSONError(responseWriter, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Service == "" {
		writeJSONError(responseWriter, "service required", http.StatusBadRequest)
		return
	}

	instanceFacts, scanError := apiServer.factStore.Scan(requestContext, types.ScanObservedInstances)
	if scanError != nil {
		writeJSONError(responseWriter, "failed to scan instances", http.StatusInternalServerError)
		return
	}

	serviceInstances := make(map[string]bool)
	instanceStates := make(map[string]string)
	for _, fact := range instanceFacts {
		factKey := string(fact.Key)
		if strings.HasSuffix(factKey, "/service") && string(fact.Value) == body.Service {
			instanceID := strings.TrimPrefix(factKey, types.ScanObservedInstances)
			instanceID = strings.TrimSuffix(instanceID, "/service")
			serviceInstances[instanceID] = true
		}
		if strings.HasSuffix(factKey, "/state") {
			instanceID := strings.TrimPrefix(factKey, types.ScanObservedInstances)
			instanceID = strings.TrimSuffix(instanceID, "/state")
			instanceStates[instanceID] = string(fact.Value)
		}
	}

	var restartedCount int
	for instanceID := range serviceInstances {
		if instanceStates[instanceID] == string(types.InstanceRunning) || instanceStates[instanceID] == string(types.InstanceStarting) ||
			instanceStates[instanceID] == string(types.InstanceCrashLoopBackoff) {
			stateKey := types.KeyObservedInstanceState(instanceID)
			if _, putError := apiServer.factStore.Put(requestContext, stateKey, []byte(string(types.InstanceStopped))); putError == nil {
				restartedCount++
			}
		}
	}

	if restartedCount == 0 {
		writeJSONError(responseWriter, fmt.Sprintf("no running instances found for service %q", body.Service), http.StatusNotFound)
		return
	}

	_ = json.NewEncoder(responseWriter).Encode(map[string]any{
		"ok":        true,
		"service":   body.Service,
		"restarted": restartedCount,
	})
}

// nodeDrainRequest is the JSON body for POST /api/node/drain.
type nodeDrainRequest struct {
	// NodeID is the identifier of the node to drain.
	NodeID string `json:"node_id"`
	// GracePeriod is the drain grace period in seconds (0 uses default).
	GracePeriod int `json:"grace_period"`
}

// nodeDisableEnableRequest is the JSON body for POST /api/node/disable and /api/node/enable.
type nodeDisableEnableRequest struct {
	// NodeID is the identifier of the node to disable or enable.
	NodeID string `json:"node_id"`
}

// handleNodeDrain serves POST /api/node/drain to initiate graceful drain of a
// node. It sets the node state to draining and records drain metadata.
func (apiServer *Server) handleNodeDrain(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityNodeManage, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)

	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	var body nodeDrainRequest
	if decodeError := json.NewDecoder(request.Body).Decode(&body); decodeError != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "invalid JSON"})
		return
	}
	if body.NodeID == "" {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node_id required"})
		return
	}

	if !apiServer.nodeExists(requestContext, body.NodeID) {
		responseWriter.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node not found"})
		return
	}

	apiServer.writeNodeDrainFacts(requestContext, body.NodeID)
	_ = json.NewEncoder(responseWriter).Encode(map[string]any{"ok": true})
}

// handleNodeDisable serves POST /api/node/disable to exclude a node from new
// placements while keeping existing workloads running.
func (apiServer *Server) handleNodeDisable(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityNodeManage, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)

	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	var body nodeDisableEnableRequest
	if decodeError := json.NewDecoder(request.Body).Decode(&body); decodeError != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "invalid JSON"})
		return
	}
	if body.NodeID == "" {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node_id required"})
		return
	}

	if !apiServer.nodeExists(requestContext, body.NodeID) {
		responseWriter.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node not found"})
		return
	}

	if _, putError := apiServer.factStore.Put(requestContext, types.KeyObservedNodeState(body.NodeID), []byte(string(types.NodeDisabled))); putError != nil {
		logging.Default().Error("failed to disable node", "node", body.NodeID, "error", putError.Error())
	}
	_ = json.NewEncoder(responseWriter).Encode(map[string]any{"ok": true})
}

// handleNodeEnable serves POST /api/node/enable to return a disabled node
// to the alive state, making it eligible for new placements again.
func (apiServer *Server) handleNodeEnable(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityNodeManage, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)

	requestContext := request.Context()
	responseWriter.Header().Set("Content-Type", "application/json")

	var body nodeDisableEnableRequest
	if decodeError := json.NewDecoder(request.Body).Decode(&body); decodeError != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "invalid JSON"})
		return
	}
	if body.NodeID == "" {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node_id required"})
		return
	}

	if !apiServer.nodeExists(requestContext, body.NodeID) {
		responseWriter.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "node not found"})
		return
	}

	if _, putError := apiServer.factStore.Put(requestContext, types.KeyObservedNodeState(body.NodeID), []byte(string(types.NodeAlive))); putError != nil {
		logging.Default().Error("failed to enable node", "node", body.NodeID, "error", putError.Error())
	}
	_ = json.NewEncoder(responseWriter).Encode(map[string]any{"ok": true})
}

// nodeExists checks if a node's observed state key exists in the fact store.
// Returns true if the node is registered, false otherwise.
func (apiServer *Server) nodeExists(requestContext context.Context, nodeID string) bool {
	nodeStateFact, getError := apiServer.factStore.Get(requestContext, types.KeyObservedNodeState(nodeID))
	return getError == nil && nodeStateFact.Value != nil
}

// writeNodeDrainFacts writes the draining state and drain metadata facts for a
// node. Separated from the handler to keep the handler under the line limit.
func (apiServer *Server) writeNodeDrainFacts(requestContext context.Context, nodeID string) {
	drainStartedMillis := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if _, putError := apiServer.factStore.Put(requestContext, types.KeyObservedNodeState(nodeID), []byte(string(types.NodeDraining))); putError != nil {
		logging.Default().Error("failed to set node draining", "node", nodeID, "error", putError.Error())
	}
	if _, putError := apiServer.factStore.Put(requestContext, types.KeyDerivedNodeDrainStarted(nodeID), []byte(drainStartedMillis)); putError != nil {
		logging.Default().Error("failed to write drain start", "node", nodeID, "error", putError.Error())
	}
	if _, putError := apiServer.factStore.Put(requestContext, types.KeyDerivedNodeDrainInitiator(nodeID), []byte("user:cli")); putError != nil {
		logging.Default().Error("failed to write drain initiator", "node", nodeID, "error", putError.Error())
	}
}

// handleStatus serves GET /api/status returning the full cluster status as JSON.
func (apiServer *Server) handleStatus(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	visibility, visible := apiServer.requireWorkloadVisibility(responseWriter, request)
	if !visible {
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")

	requestContext := request.Context()
	includeAllInstances := request.URL.Query().Get("all") == "true"
	if visibility.allTeams && !includeAllInstances {
		if cached := apiServer.statusCache.Get("status"); cached != nil {
			_, _ = responseWriter.Write(cached)
			return
		}
	}

	cacheGeneration := apiServer.statusCache.Generation()
	status, statusError := buildStatusFromStore(requestContext, apiServer.factStore, apiServer.serviceOwnerStore, &visibility, includeAllInstances)
	if statusError != nil {
		writeJSONError(responseWriter, "status: "+statusError.Error(), http.StatusInternalServerError)
		return
	}
	encoded, encodeError := json.Marshal(status)
	if encodeError != nil {
		_ = json.NewEncoder(responseWriter).Encode(status)
		return
	}

	if visibility.allTeams && !includeAllInstances {
		apiServer.statusCache.Set("status", encoded, cacheGeneration)
	}
	_, _ = responseWriter.Write(encoded)
}

// handleLogs serves GET /api/logs to query the cluster event log. Supports
// optional query parameters: target (filter by affected resource), kind (filter
// by event kind), and limit (maximum number of events, default 50).
func (apiServer *Server) handleLogs(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadRead, security.ScopeCluster) {
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")

	if apiServer.eventLog == nil {
		_ = json.NewEncoder(responseWriter).Encode([]types.SystemEvent{})
		return
	}

	requestContext := request.Context()
	targetFilter := request.URL.Query().Get("target")
	kindFilter := request.URL.Query().Get("kind")
	limitParam := request.URL.Query().Get("limit")

	eventLimit := 50
	if limitParam != "" {
		if parsedLimit, err := strconv.Atoi(limitParam); err == nil && parsedLimit > 0 {
			eventLimit = parsedLimit
		}
	}

	var events []types.SystemEvent
	var queryError error

	switch {
	case targetFilter != "":
		events, queryError = apiServer.eventLog.ForTarget(requestContext, targetFilter, eventLimit)
	case kindFilter != "":
		events, queryError = apiServer.eventLog.Query(requestContext, kindFilter, eventLimit)
	default:
		events, queryError = apiServer.eventLog.Query(requestContext, "", eventLimit)
	}

	if queryError != nil {
		writeJSONError(responseWriter, queryError.Error(), http.StatusInternalServerError)
		return
	}

	if events == nil {
		events = []types.SystemEvent{}
	}
	_ = json.NewEncoder(responseWriter).Encode(events)
}

// handleAudit serves GET /api/audit returning persistent authorization audit
// entries from the store. Supports query parameters: principal, action, since
// (RFC3339), limit (default 100), denied (true/false), follow (true for SSE).
func (apiServer *Server) handleAudit(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadRead, security.ScopeCluster) {
		return
	}
	if apiServer.auditStore == nil {
		responseWriter.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(responseWriter).Encode([]security.AuditEntry{})
		return
	}

	queryParams := request.URL.Query()
	filterPrincipal := queryParams.Get("principal")
	filterAction := queryParams.Get("action")
	filterSince := queryParams.Get("since")
	filterDenied := queryParams.Get("denied") == "true"
	followMode := queryParams.Get("follow") == "true"
	limitString := queryParams.Get("limit")

	maxEntries := security.DefaultAuditQueryLimit
	if limitString != "" {
		if parsedLimit, parseErr := strconv.Atoi(limitString); parseErr == nil && parsedLimit > 0 {
			maxEntries = parsedLimit
		}
	}
	if maxEntries > security.MaxAuditQueryLimit {
		maxEntries = security.MaxAuditQueryLimit
	}

	var sinceTime time.Time
	if filterSince != "" {
		if parsed, parseErr := time.Parse(time.RFC3339, filterSince); parseErr == nil {
			sinceTime = parsed
		}
	}

	if followMode {
		apiServer.handleAuditFollow(responseWriter, request, filterPrincipal, filterAction, sinceTime, filterDenied)
		return
	}

	facts, scanError := apiServer.auditStore.Scan(request.Context(), types.PrefixAudit+"/")
	if scanError != nil {
		writeJSONError(responseWriter, "scan audit log: "+scanError.Error(), http.StatusInternalServerError)
		return
	}

	tenantName, tenantAllowed := apiServer.resolveAuditTenantFilter(request)
	if !tenantAllowed {
		writeJSONError(responseWriter, "audit log: a team or platform membership is required", http.StatusForbidden)
		return
	}
	tenantFilter := newAuditTenantFilter(tenantName, tenant.NewServiceOwnerMemo(apiServer.serviceOwnerStore))

	// Capacity is a constant, not the request's limit, so a client cannot size
	// the allocation; append grows it up to maxEntries (capped above).
	filtered := make([]security.AuditEntry, 0, security.DefaultAuditQueryLimit)
	for entryIndex := len(facts) - 1; entryIndex >= 0 && len(filtered) < maxEntries; entryIndex-- {
		var entry security.AuditEntry
		if unmarshalErr := json.Unmarshal(facts[entryIndex].Value, &entry); unmarshalErr != nil {
			continue
		}
		if !matchesAuditFilter(request.Context(), entry, filterPrincipal, filterAction, sinceTime, filterDenied, tenantFilter) {
			continue
		}
		filtered = append(filtered, entry)
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(filtered)
}

// handleAuditFollow streams new audit entries as Server-Sent Events.
func (apiServer *Server) handleAuditFollow(responseWriter http.ResponseWriter, request *http.Request, filterPrincipal, filterAction string, sinceTime time.Time, filterDenied bool) {
	flusher, flusherOK := responseWriter.(http.Flusher)
	if !flusherOK {
		writeJSONError(responseWriter, "streaming not supported", http.StatusInternalServerError)
		return
	}

	// Audit-follow shares the stream cap with watch and events (M216 review F6).
	releaseStreamSlot, reserved := apiServer.reserveStreamSlot(responseWriter, request)
	if !reserved {
		return
	}
	defer releaseStreamSlot()

	watchContext, cancelWatch := context.WithCancel(request.Context())
	defer cancelWatch()

	auditPrefix := types.PrefixAudit + "/"
	eventChannel, watchError := apiServer.auditStore.Watch(watchContext, auditPrefix, store.WatchOption{Prefix: true})
	if watchError != nil {
		writeJSONError(responseWriter, "watch audit log: "+watchError.Error(), http.StatusInternalServerError)
		return
	}

	tenantName, tenantAllowed := apiServer.resolveAuditTenantFilter(request)
	if !tenantAllowed {
		writeJSONError(responseWriter, "audit log: a team or platform membership is required", http.StatusForbidden)
		return
	}
	// The audit stream carries no owner events: the memo keeps no owner and
	// reads each one when an entry needs it.
	ownerMemo, memoError := tenant.NewStreamServiceOwnerMemo(request.Context(), apiServer.serviceOwnerStore, auditPrefix)
	if memoError != nil {
		writeJSONError(responseWriter, "audit log: "+memoError.Error(), http.StatusInternalServerError)
		return
	}
	tenantFilter := newAuditTenantFilter(tenantName, ownerMemo)

	responseWriter.Header().Set("Content-Type", "text/event-stream")
	responseWriter.Header().Set("Cache-Control", "no-cache")
	responseWriter.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case event, open := <-eventChannel:
			if !open {
				return
			}
			if event.Type == store.EventDelete {
				continue
			}
			var entry security.AuditEntry
			if unmarshalErr := json.Unmarshal(event.Fact.Value, &entry); unmarshalErr != nil {
				continue
			}
			if !matchesAuditFilter(request.Context(), entry, filterPrincipal, filterAction, sinceTime, filterDenied, tenantFilter) {
				continue
			}
			entryBytes, _ := json.Marshal(entry)
			_, _ = fmt.Fprintf(responseWriter, "data: %s\n\n", entryBytes)
			flusher.Flush()
		}
	}
}

// resolveAuditTenantFilter returns the tenant the requesting principal may
// read audit entries for ("" = all, for platform principals and cluster
// admins) and false when anyone else has no team: nothing (M216, fail closed).
func (apiServer *Server) resolveAuditTenantFilter(request *http.Request) (string, bool) {
	requestPrincipal := security.PrincipalStructFromContext(request.Context())
	if requestPrincipal.Name == "" {
		return "", false
	}
	if tenant.IsPlatformPrincipal(requestPrincipal) {
		return "", true
	}
	if apiServer.apiAuthorizer.AuthorizeAPI(requestPrincipal, security.CapabilityClusterAdmin, security.ScopeCluster, nil) == nil {
		return "", true
	}
	principalTenant := tenant.ResolvePrincipalTenant(requestPrincipal)
	return principalTenant, principalTenant != ""
}

// matchesAuditFilter returns true when the entry passes all active filters;
// a nil tenantFilter lets every tenant's entries through.
func matchesAuditFilter(ctx context.Context, entry security.AuditEntry, filterPrincipal, filterAction string, sinceTime time.Time, filterDenied bool,
	tenantFilter *auditTenantFilter) bool {
	if filterPrincipal != "" && entry.Principal != filterPrincipal {
		return false
	}
	if filterAction != "" && entry.Action != filterAction {
		return false
	}
	if !sinceTime.IsZero() && entry.Timestamp.Before(sinceTime) {
		return false
	}
	if filterDenied && !strings.EqualFold(entry.Decision, security.AuditDecisionDeny) {
		return false
	}
	if tenantFilter != nil && !tenantFilter.allowsEntry(ctx, entry) {
		return false
	}
	return true
}

// handleDescribe serves GET /api/describe returning a detailed single-resource
// view aggregating all related facts, health state, placement, and recent events.
// Query parameters: type (service, node, instance) and name (resource identifier).
func (apiServer *Server) handleDescribe(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadRead, security.ScopeCluster) {
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	requestContext := request.Context()

	resourceType := request.URL.Query().Get("type")
	resourceName := request.URL.Query().Get("name")
	if resourceType == "" || resourceName == "" {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "type and name query parameters required"})
		return
	}
	if validateError := types.ValidateResourceName(resourceName); validateError != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": validateError.Error()})
		return
	}

	var result interface{}
	var describeError error

	switch resourceType {
	case "service", "svc":
		result, describeError = buildServiceDescribe(requestContext, apiServer.factStore, apiServer.eventLog, resourceName)
	case "node":
		result, describeError = buildNodeDescribe(requestContext, apiServer.factStore, apiServer.eventLog, resourceName)
	case "instance", "inst":
		result, describeError = buildInstanceDescribe(requestContext, apiServer.factStore, apiServer.eventLog, resourceName)
	case "gate":
		result, describeError = buildGateDescribe(requestContext, apiServer.factStore, resourceName)
	default:
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": "type must be service, node, instance, or gate"})
		return
	}

	if describeError != nil {
		responseWriter.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": describeError.Error()})
		return
	}

	_ = json.NewEncoder(responseWriter).Encode(result)
}

// handleEventStream serves GET /api/events/stream as a Server-Sent Events
// stream of cluster events. New events written to the event log are sent as
// JSON-encoded SSE data lines in real time. Supports optional service query
// parameter to filter events whose target contains the service name.
func (apiServer *Server) handleEventStream(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadRead, security.ScopeCluster) {
		return
	}

	releaseStreamSlot, reserved := apiServer.reserveStreamSlot(responseWriter, request)
	if !reserved {
		return
	}
	defer releaseStreamSlot()

	flusher, ok := responseWriter.(http.Flusher)
	if !ok {
		writeJSONError(responseWriter, "streaming not supported", http.StatusInternalServerError)
		return
	}

	serviceFilter := request.URL.Query().Get("service")

	watchContext, cancelWatch := context.WithCancel(request.Context())
	defer cancelWatch()

	eventPrefix := types.PrefixEvent + "/"
	var eventChannel <-chan store.Event
	var watchError error

	if apiServer.watchMultiplexer != nil {
		eventChannel, watchError = apiServer.watchMultiplexer.Subscribe(watchContext, eventPrefix)
	} else {
		eventChannel, watchError = apiServer.factStore.Watch(watchContext, eventPrefix, store.WatchOption{Prefix: true})
	}
	if watchError != nil {
		writeJSONError(responseWriter, "watch: "+watchError.Error(), http.StatusInternalServerError)
		return
	}

	activeWatches.Inc()
	defer activeWatches.Dec()

	responseWriter.Header().Set("Content-Type", "text/event-stream")
	responseWriter.Header().Set("Cache-Control", "no-cache")
	responseWriter.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case storeEvent, open := <-eventChannel:
			if !open {
				return
			}
			if storeEvent.Type == store.EventDelete {
				continue
			}
			var systemEvent types.SystemEvent
			if err := json.Unmarshal(storeEvent.Fact.Value, &systemEvent); err != nil {
				continue
			}
			if serviceFilter != "" && !strings.Contains(systemEvent.Target, serviceFilter) {
				continue
			}
			eventBytes, _ := json.Marshal(systemEvent)
			_, _ = fmt.Fprintf(responseWriter, "data: %s\n\n", eventBytes)
			flusher.Flush()
		}
	}
}

// handleDiff serves POST /api/diff, accepting DSL configuration and returning
// the list of facts that would be added, modified, or unchanged — without
// writing anything to the store.
func (apiServer *Server) handleDiff(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadRead, security.ScopeCluster) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxConfigRequestBodyBytes)

	responseWriter.Header().Set("Content-Type", "application/json")
	requestContext := request.Context()

	configRequest, readError, readStatus := readDSLRequestBody(request)
	if readError != "" {
		responseWriter.WriteHeader(readStatus)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": readError})
		return
	}

	changes, diffError := lang.DiffWithProvidedFiles(requestContext, apiServer.factStore, configRequest.Config, configRequest.Files)
	if diffError != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(map[string]string{"error": diffError.Error()})
		return
	}

	principal := security.PrincipalStructFromContext(requestContext)
	_ = json.NewEncoder(responseWriter).Encode(apiServer.hideUnreadableChanges(principal, changes))
}

// hideUnreadableChanges reports, as lang.FactChangeHidden without an old
// value, every key /api/state would not return (isReadableFactKey) unless the
// caller may write it, and private keys (tls/key) always; a diff never reveals
// state the caller cannot read (review SEC-M3). Deleted hidden keys are dropped.
func (apiServer *Server) hideUnreadableChanges(principal security.Principal, changes []lang.FactChange) []lang.FactChange {
	visibleChanges := make([]lang.FactChange, 0, len(changes))
	for _, change := range changes {
		hasPrivateSuffix := isReadableStatePrefix(change.Key) && !isReadableFactKey(change.Key)
		if hasPrivateSuffix || (!isReadableFactKey(change.Key) && apiServer.authorizeFactKeyWrite(principal, change.Key) != nil) {
			if change.Type == "delete" {
				continue
			}
			change = lang.FactChange{Key: change.Key, NewValue: change.NewValue, Type: lang.FactChangeHidden}
		}
		visibleChanges = append(visibleChanges, change)
	}
	return visibleChanges
}

// enrollmentRequestBody is the JSON body for POST /api/enroll.
type enrollmentRequestBody struct {
	Token       string   `json:"token"`
	NodeID      string   `json:"node_id"`
	IPAddresses []string `json:"ip_addresses"`
	CSRPEM      string   `json:"csr_pem,omitempty"`      // PEM-encoded CSR for CSR-based enrollment
	EtcdCSRPEM  string   `json:"etcd_csr_pem,omitempty"` // PEM-encoded CSR for the node's etcd client certificate (M280)
}

// enrollmentResponseBody is the JSON response for POST /api/enroll.
type enrollmentResponseBody struct {
	CertificatePEM string `json:"certificate_pem,omitempty"`
	PrivateKeyPEM  string `json:"private_key_pem,omitempty"`
	CACertPEM      string `json:"ca_cert_pem,omitempty"`
	Principal      string `json:"principal,omitempty"`
	Error          string `json:"error,omitempty"`
	// EtcdCertificatePEM is the node's etcd client certificate (M280 D4); empty on a server without an etcd access CA.
	EtcdCertificatePEM string `json:"etcd_certificate_pem,omitempty"`
	EtcdCACertPEM      string `json:"etcd_ca_cert_pem,omitempty"` // the etcd access CA, with EtcdCertificatePEM
}

// handleEnroll serves POST /api/enroll for node enrollment. The joining node
// presents a join token and node ID; the server validates the token, issues a
// certificate, binds the node-agent RBAC role, and returns the credentials.
func (apiServer *Server) handleEnroll(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)

	responseWriter.Header().Set("Content-Type", "application/json")

	if apiServer.enrollmentService == nil {
		responseWriter.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(responseWriter).Encode(enrollmentResponseBody{Error: "enrollment not available"})
		return
	}

	var requestBody enrollmentRequestBody
	if err := json.NewDecoder(request.Body).Decode(&requestBody); err != nil {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(enrollmentResponseBody{Error: "invalid JSON"})
		return
	}

	if requestBody.Token == "" || requestBody.NodeID == "" {
		responseWriter.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(responseWriter).Encode(enrollmentResponseBody{Error: "token and node_id required"})
		return
	}

	csrPresentString := "false"
	if requestBody.CSRPEM != "" {
		csrPresentString = "true"
	}
	logging.Default().Info("enrollment request",
		"node_id", requestBody.NodeID,
		"source_ip", request.RemoteAddr,
		"csr_present", csrPresentString,
	)

	var parsedIPAddresses []net.IP
	for _, ipString := range requestBody.IPAddresses {
		if parsedIP := net.ParseIP(ipString); parsedIP != nil {
			parsedIPAddresses = append(parsedIPAddresses, parsedIP)
		}
	}

	enrollmentResponse, enrollmentError := apiServer.enrollmentService.EnrollNode(request.Context(), security.EnrollmentRequest{
		Token:       requestBody.Token,
		NodeID:      requestBody.NodeID,
		IPAddresses: parsedIPAddresses,
		CSRPEM:      []byte(requestBody.CSRPEM),
		EtcdCSRPEM:  []byte(requestBody.EtcdCSRPEM),
	})
	if enrollmentError != nil {
		enrollmentRefusal := enrollmentError.Error()
		if errors.Is(enrollmentError, security.ErrEtcdClientCSRRequired) {
			enrollmentRefusal += "; install cca " + apiServer.buildVersion + " (the server's version) on this node and run cca join again"
		}
		responseWriter.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(responseWriter).Encode(enrollmentResponseBody{Error: enrollmentRefusal})
		return
	}

	_ = json.NewEncoder(responseWriter).Encode(enrollmentResponseBody{
		CertificatePEM:     string(enrollmentResponse.CertificatePEM),
		PrivateKeyPEM:      string(enrollmentResponse.PrivateKeyPEM),
		CACertPEM:          string(enrollmentResponse.CACertPEM),
		Principal:          enrollmentResponse.Principal,
		EtcdCertificatePEM: string(enrollmentResponse.EtcdCertificatePEM),
		EtcdCACertPEM:      string(enrollmentResponse.EtcdCACertPEM),
	})
}

// handleMetric serves POST /api/metric to inject a simulated metric value.
func (apiServer *Server) handleMetric(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadUpdate, security.ScopeCluster) {
		return
	}

	serviceName := request.URL.Query().Get("service")
	metricName := request.URL.Query().Get("metric")
	metricValue := request.URL.Query().Get("value")
	if serviceName == "" || metricName == "" || metricValue == "" {
		writeJSONError(responseWriter, "service, metric, and value required", http.StatusBadRequest)
		return
	}
	if validateError := types.ValidateResourceName(serviceName); validateError != nil {
		writeJSONError(responseWriter, validateError.Error(), http.StatusBadRequest)
		return
	}

	requestContext := request.Context()
	metricKey := types.KeyObservedMetric(serviceName, metricName)
	if _, putError := apiServer.factStore.Put(requestContext, metricKey, []byte(metricValue)); putError != nil {
		logging.Default().Error("failed to store fact", "key", metricKey, "error", putError.Error())
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":      "true",
		"service": serviceName,
		"metric":  metricName,
		"value":   metricValue,
	})
}

// handleActivate serves POST /api/activate?service={name} to manually trigger
// activation for a warm-zero service. This enables non-HTTP activation signals
// (webhooks, CI pipelines, cron jobs) to wake a scaled-to-zero service.
func (apiServer *Server) handleActivate(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityWorkloadUpdate, security.ScopeCluster) {
		return
	}

	serviceName := request.URL.Query().Get("service")
	if serviceName == "" {
		writeJSONError(responseWriter, "service parameter required", http.StatusBadRequest)
		return
	}
	if validateError := types.ValidateResourceName(serviceName); validateError != nil {
		writeJSONError(responseWriter, validateError.Error(), http.StatusBadRequest)
		return
	}

	requestContext := request.Context()
	activationKey := types.KeyDerivedServiceActivationState(serviceName)
	if _, putError := apiServer.factStore.Put(requestContext, activationKey, []byte("activating")); putError != nil {
		logging.Default().Error("failed to store fact", "key", activationKey, "error", putError.Error())
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":      "true",
		"service": serviceName,
		"state":   "activating",
	})
}

// handleOIDCDiscovery serves the OpenID Connect discovery document at
// /.well-known/openid-configuration. Cloud providers fetch this to locate
// the JWKS endpoint for verifying workload identity tokens.
func (apiServer *Server) handleOIDCDiscovery(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}

	discoveryDocument := apiServer.workloadTokenIssuer.OIDCDiscoveryDocument()
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(discoveryDocument)
}

// handleOIDCJWKS serves the JSON Web Key Set at /oidc/jwks containing the
// public signing key. Cloud providers use this to verify workload token
// signatures during credential exchange.
func (apiServer *Server) handleOIDCJWKS(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}

	jwksDocument := apiServer.workloadTokenIssuer.JWKSDocument()
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(jwksDocument)
}

// handleSecret serves /api/secret for secret CRUD operations.
// GET /api/secret?name=X returns the decrypted value.
// POST /api/secret?name=X with body = plaintext stores the secret.
// DELETE /api/secret?name=X removes the secret.
// GET /api/secret (no name) lists all secret names.
func (apiServer *Server) handleSecret(responseWriter http.ResponseWriter, request *http.Request) {
	secretName := request.URL.Query().Get("name")

	if secretName != "" {
		if validateError := types.ValidateSecretName(secretName); validateError != nil {
			writeJSONError(responseWriter, "invalid secret name: "+validateError.Error(), http.StatusBadRequest)
			return
		}
		if types.IsSystemOwnedSecretName(secretName) {
			writeJSONError(responseWriter, "forbidden: "+secretName+" is a system-owned gate TLS key (managed through gates)", http.StatusForbidden)
			return
		}
	}

	switch request.Method {
	case http.MethodGet:
		apiServer.handleSecretGet(responseWriter, request, secretName)
	case http.MethodPost:
		apiServer.handleSecretPut(responseWriter, request, secretName)
	case http.MethodDelete:
		apiServer.handleSecretDelete(responseWriter, request, secretName)
	default:
		writeJSONError(responseWriter, "GET, POST, or DELETE", http.StatusMethodNotAllowed)
	}
}

// requireSecretStoreCapability checks the capability at cluster scope first,
// then that a secret store is configured, so an unauthorized caller learns
// nothing about the server's configuration (M216 route sweep: deny first).
func (apiServer *Server) requireSecretStoreCapability(responseWriter http.ResponseWriter, request *http.Request, capability security.Capability) bool {
	if !apiServer.requireCapability(responseWriter, request, capability, security.ScopeCluster) {
		return false
	}
	if apiServer.secretStore == nil {
		writeJSONError(responseWriter, "secret store not configured", http.StatusServiceUnavailable)
		return false
	}
	return true
}

// handleSecretGet returns a secret value or lists secret names.
func (apiServer *Server) handleSecretGet(responseWriter http.ResponseWriter, request *http.Request, secretName string) {
	requestContext := request.Context()
	if secretName == "" {
		if !apiServer.requireSecretStoreCapability(responseWriter, request, security.CapabilitySecretMetadataRead) {
			return
		}
		secretNames, listErr := apiServer.secretStore.ListSecrets(requestContext)
		if listErr != nil {
			writeJSONError(responseWriter, listErr.Error(), http.StatusInternalServerError)
			return
		}
		userSecretNames := make([]string, 0, len(secretNames))
		for _, listedName := range secretNames {
			if !types.IsSystemOwnedSecretName(listedName) {
				userSecretNames = append(userSecretNames, listedName)
			}
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(responseWriter).Encode(map[string]interface{}{"secrets": userSecretNames})
		return
	}

	if !apiServer.requireSecretStoreCapability(responseWriter, request, security.CapabilitySecretRead) {
		return
	}
	plaintext, getErr := apiServer.secretStore.GetSecret(requestContext, secretName)
	if getErr != nil {
		writeJSONError(responseWriter, getErr.Error(), http.StatusNotFound)
		return
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"name":  secretName,
		"value": string(plaintext),
	})
}

// handleSecretPut stores an encrypted secret value.
func (apiServer *Server) handleSecretPut(responseWriter http.ResponseWriter, request *http.Request, secretName string) {
	if !apiServer.requireSecretStoreCapability(responseWriter, request, security.CapabilitySecretWrite) {
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxConfigRequestBodyBytes)
	if secretName == "" {
		writeJSONError(responseWriter, "name parameter required", http.StatusBadRequest)
		return
	}

	body, readErr := io.ReadAll(request.Body)
	if readErr != nil {
		writeJSONError(responseWriter, "read body", http.StatusBadRequest)
		return
	}
	if len(body) == 0 {
		writeJSONError(responseWriter, "empty body", http.StatusBadRequest)
		return
	}

	requestContext := request.Context()
	if putErr := apiServer.secretStore.PutSecret(requestContext, secretName, body); putErr != nil {
		if errors.Is(putErr, security.ErrSecretChangedConcurrently) {
			writeJSONError(responseWriter, security.ErrSecretChangedConcurrently.Error(), http.StatusConflict)
			return
		}
		writeJSONError(responseWriter, putErr.Error(), http.StatusInternalServerError)
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":   "true",
		"name": secretName,
	})
}

// handleSecretDelete removes an encrypted secret.
func (apiServer *Server) handleSecretDelete(responseWriter http.ResponseWriter, request *http.Request, secretName string) {
	if !apiServer.requireSecretStoreCapability(responseWriter, request, security.CapabilitySecretWrite) {
		return
	}
	if secretName == "" {
		writeJSONError(responseWriter, "name parameter required", http.StatusBadRequest)
		return
	}

	requestContext := request.Context()
	if deleteErr := apiServer.secretStore.DeleteSecret(requestContext, secretName); deleteErr != nil {
		writeJSONError(responseWriter, deleteErr.Error(), http.StatusInternalServerError)
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":   "true",
		"name": secretName,
	})
}

// handleUser dispatches /api/user requests for user account CRUD.
// POST creates a user, GET lists users, DELETE removes a user.
func (apiServer *Server) handleUser(responseWriter http.ResponseWriter, request *http.Request) {
	userName := request.URL.Query().Get("name")

	if userName != "" {
		if validateError := types.ValidateResourceName(userName); validateError != nil {
			writeJSONError(responseWriter, "invalid user name: "+validateError.Error(), http.StatusBadRequest)
			return
		}
	}

	switch request.Method {
	case http.MethodPost:
		apiServer.handleUserCreate(responseWriter, request, userName)
	case http.MethodGet:
		apiServer.handleUserList(responseWriter, request, userName)
	case http.MethodDelete:
		apiServer.handleUserDelete(responseWriter, request, userName)
	default:
		writeJSONError(responseWriter, "GET, POST, or DELETE", http.StatusMethodNotAllowed)
	}
}

// handleUserCreate stores a user account in the fact store.
func (apiServer *Server) handleUserCreate(responseWriter http.ResponseWriter, request *http.Request, userName string) {
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityClusterAdmin, security.ScopeCluster) {
		return
	}
	if userName == "" {
		writeJSONError(responseWriter, "name parameter required", http.StatusBadRequest)
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	body, readError := io.ReadAll(request.Body)
	if readError != nil {
		writeJSONError(responseWriter, "read body", http.StatusBadRequest)
		return
	}
	var userDefinition struct {
		Team   string   `json:"team"`   // team name for the user account
		Groups []string `json:"groups"` // group memberships for authorization
	}
	if len(body) > 0 {
		if unmarshalError := json.Unmarshal(body, &userDefinition); unmarshalError != nil {
			writeJSONError(responseWriter, "invalid JSON: "+unmarshalError.Error(), http.StatusBadRequest)
			return
		}
	}
	userRecord := map[string]interface{}{
		"team":    userDefinition.Team,
		"groups":  userDefinition.Groups,
		"created": time.Now().UTC().Format(time.RFC3339),
	}
	userJSON, marshalError := json.Marshal(userRecord)
	if marshalError != nil {
		writeJSONError(responseWriter, "marshal user: "+marshalError.Error(), http.StatusInternalServerError)
		return
	}
	requestContext := request.Context()
	if _, putError := apiServer.factStore.Put(requestContext, types.KeyAuthUser(userName), userJSON); putError != nil {
		writeJSONError(responseWriter, "store user: "+putError.Error(), http.StatusInternalServerError)
		return
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":   "true",
		"user": userName,
	})
}

// handleUserList returns a single user or all user accounts.
func (apiServer *Server) handleUserList(responseWriter http.ResponseWriter, request *http.Request, userName string) {
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityClusterAdmin, security.ScopeCluster) {
		return
	}
	requestContext := request.Context()
	if userName != "" {
		fact, getError := apiServer.factStore.Get(requestContext, types.KeyAuthUser(userName))
		if getError != nil {
			writeJSONError(responseWriter, "user not found: "+userName, http.StatusNotFound)
			return
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		_, _ = responseWriter.Write(fact.Value) //nolint:gosec // fact.Value is JSON from the trusted fact store, not user input
		return
	}
	facts, scanError := apiServer.factStore.Scan(requestContext, types.ScanAuthUsers)
	if scanError != nil {
		writeJSONError(responseWriter, "scan users: "+scanError.Error(), http.StatusInternalServerError)
		return
	}
	userNames := make([]string, 0, len(facts))
	for _, fact := range facts {
		extractedName := strings.TrimPrefix(fact.Key, types.ScanAuthUsers)
		if extractedName != "" {
			userNames = append(userNames, extractedName)
		}
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]interface{}{"users": userNames})
}

// maxUserDeleteOperations caps the facts one user deletion removes in its
// single transaction (etcd allows 128 operations per transaction).
const maxUserDeleteOperations = 128

// handleUserDelete removes a user account together with every role grant it
// holds and its inline capability role, in one transaction, so a user
// re-created with the same name inherits nothing (M216).
func (apiServer *Server) handleUserDelete(responseWriter http.ResponseWriter, request *http.Request, userName string) {
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityClusterAdmin, security.ScopeCluster) {
		return
	}
	if userName == "" {
		writeJSONError(responseWriter, "name parameter required", http.StatusBadRequest)
		return
	}
	deleteOperations, collectError := apiServer.collectUserDeleteOperations(request.Context(), userName)
	if collectError != nil {
		writeJSONError(responseWriter, "delete user: "+collectError.Error(), http.StatusInternalServerError)
		return
	}
	if _, transactionError := apiServer.factStore.Transaction(request.Context(), nil, deleteOperations, nil); transactionError != nil {
		writeJSONError(responseWriter, "delete user: "+transactionError.Error(), http.StatusInternalServerError)
		return
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"ok":   "true",
		"user": userName,
	})
}

// collectUserDeleteOperations returns the delete operations for a user record,
// its grants (auth/grant/user/{name}/) and its inline role
// (auth/role/inline-user-{name}/); refuses more than one transaction holds.
func (apiServer *Server) collectUserDeleteOperations(ctx context.Context, userName string) ([]store.Op, error) {
	deleteOperations := []store.Op{{Type: store.OpDelete, Key: types.KeyAuthUser(userName)}}
	for _, ownedPrefix := range []string{types.ScanAuthGrantsForPrincipal("user", userName), types.ScanAuthRoles + "inline-user-" + userName + "/"} {
		ownedFacts, scanError := apiServer.factStore.Scan(ctx, ownedPrefix)
		if scanError != nil {
			return nil, fmt.Errorf("scan %s: %w", ownedPrefix, scanError)
		}
		for _, ownedFact := range ownedFacts {
			deleteOperations = append(deleteOperations, store.Op{Type: store.OpDelete, Key: ownedFact.Key})
		}
	}
	if len(deleteOperations) > maxUserDeleteOperations {
		return nil, fmt.Errorf("user %s owns %d facts, more than one transaction holds (%d): revoke some grants first", userName, len(deleteOperations), maxUserDeleteOperations)
	}
	return deleteOperations, nil
}

// handleUserToken mints a JWT for the named user. Requires cluster.admin.
func (apiServer *Server) handleUserToken(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityClusterAdmin, security.ScopeCluster) {
		return
	}
	if apiServer.userTokenIssuer == nil {
		writeJSONError(responseWriter, "user token issuer not configured", http.StatusServiceUnavailable)
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	body, readError := io.ReadAll(request.Body)
	if readError != nil {
		writeJSONError(responseWriter, "read body", http.StatusBadRequest)
		return
	}
	var tokenRequest struct {
		Username string `json:"username"` // name of the user to mint a token for
		TTL      string `json:"ttl"`      // token lifetime as a Go duration string (e.g. "8h")
	}
	if unmarshalError := json.Unmarshal(body, &tokenRequest); unmarshalError != nil {
		writeJSONError(responseWriter, "invalid JSON: "+unmarshalError.Error(), http.StatusBadRequest)
		return
	}
	if tokenRequest.Username == "" {
		writeJSONError(responseWriter, "username required", http.StatusBadRequest)
		return
	}

	requestContext := request.Context()
	userFact, getError := apiServer.factStore.Get(requestContext, types.KeyAuthUser(tokenRequest.Username))
	if getError != nil {
		writeJSONError(responseWriter, "user not found: "+tokenRequest.Username, http.StatusNotFound)
		return
	}

	var userRecord struct {
		Team   string   `json:"team"`   // team membership from user account
		Groups []string `json:"groups"` // group memberships from user account
	}
	_ = json.Unmarshal(userFact.Value, &userRecord)

	tokenTTL, ttlError := apiServer.parseUserTokenTTL(tokenRequest.TTL)
	if ttlError != nil {
		writeJSONError(responseWriter, ttlError.Error(), http.StatusBadRequest)
		return
	}

	tokenString, mintError := apiServer.userTokenIssuer.MintUserToken(
		tokenRequest.Username, userRecord.Team, userRecord.Groups, tokenTTL, userFact.Revision)
	if mintError != nil {
		writeJSONError(responseWriter, "mint token: "+mintError.Error(), http.StatusInternalServerError)
		return
	}

	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(map[string]string{
		"token":    tokenString,
		"username": tokenRequest.Username,
	})
}

// parseUserTokenTTL parses a requested token lifetime: "" is the default
// (security.DefaultUserTokenTTL); above the maximum (--max-user-token-ttl)
// it is refused, naming the maximum (M283 D5).
func (apiServer *Server) parseUserTokenTTL(requestedTTL string) (time.Duration, error) {
	if requestedTTL == "" {
		return 0, nil
	}
	tokenTTL, parseError := time.ParseDuration(requestedTTL)
	if parseError != nil {
		return 0, fmt.Errorf("invalid ttl: %w", parseError)
	}
	maximumTTL := apiServer.maxUserTokenTTL
	if maximumTTL == 0 {
		maximumTTL = security.DefaultMaxUserTokenTTL
	}
	if tokenTTL > maximumTTL {
		return 0, fmt.Errorf("ttl %s is above the maximum user token lifetime %s (cca server --max-user-token-ttl)", tokenTTL, maximumTTL)
	}
	return tokenTTL, nil
}

// handleAuthWhoami returns the identity of the currently authenticated user.
func (apiServer *Server) handleAuthWhoami(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	principal := security.PrincipalFromContext(request.Context())
	if principal == "" {
		writeJSONError(responseWriter, "not authenticated", http.StatusUnauthorized)
		return
	}
	principalStruct := security.PrincipalStructFromContext(request.Context())
	result := map[string]interface{}{
		"principal": principal,
	}
	for _, attribute := range principalStruct.Attributes {
		if attribute.Key == "team" && attribute.Value != "" {
			result["team"] = attribute.Value
		}
	}
	if len(principalStruct.Groups) > 0 {
		result["groups"] = principalStruct.Groups
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(result)
}

// handleAuthOIDCConfig returns the server's OIDC login parameters for the CLI.
// This endpoint is unauthenticated so `cca login` can discover the IdP before
// the user has a token.
func (apiServer *Server) handleAuthOIDCConfig(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSONError(responseWriter, "GET only", http.StatusMethodNotAllowed)
		return
	}
	result := map[string]interface{}{ //nolint:gosec // these are API path strings, not credentials
		"token_endpoint": "/api/user/token",
		"whoami":         "/api/auth/whoami",
	}
	if apiServer.workloadTokenIssuer != nil {
		result["issuer"] = apiServer.workloadTokenIssuer.IssuerURL()
	}
	if apiServer.externalOIDCConfig != nil {
		result["external_oidc_issuer"] = apiServer.externalOIDCConfig.IssuerURL
		result["external_oidc_client_id"] = apiServer.externalOIDCConfig.ClientID
	}
	responseWriter.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(responseWriter).Encode(result)
}
