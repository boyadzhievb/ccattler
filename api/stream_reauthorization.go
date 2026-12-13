// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// stream_reauthorization.go keeps the long-lived streams (/api/watch,
// /api/events/stream, /api/audit?follow=true, the debug proxy's
// logs?follow=true since M311) authorized while open (M216, Flow 25,
// design/plans/plan-stream-reauthorization.md).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/security"
)

const (
	// defaultStreamReauthorizationInterval is how often an open stream re-runs
	// authentication and its access check.
	defaultStreamReauthorizationInterval = 30 * time.Second
	// streamReauthorizationJitterFraction spreads re-checks (±20 %) so streams
	// opened together do not re-check together.
	streamReauthorizationJitterFraction = 0.2
	// defaultStreamMaximumLifetime ends streams whose credential has no real expiry
	// (local token, webhook) as a backstop.
	defaultStreamMaximumLifetime = time.Hour
	// streamMaxConsecutiveUnavailable is how many re-checks in a row may fail on
	// ErrAuthenticationUnavailable (store or webhook outage) before the stream ends.
	streamMaxConsecutiveUnavailable = 3
	// defaultStreamWriteTimeout bounds one write, so a client that stops reading
	// cannot hold a handler forever.
	defaultStreamWriteTimeout = 30 * time.Second
	// streamCloseAuditAction is the audit action of a forced stream end.
	streamCloseAuditAction = "stream.close"
)

// streamCloseReason is the generic reason sent to the client in the close
// frame; the detailed cause is only logged.
type streamCloseReason string

const (
	streamClosedCredentials     streamCloseReason = "credentials no longer valid"         // token expired or refused, user deleted
	streamClosedAccess          streamCloseReason = "access changed"                      // grant revoked or filter narrowed
	streamClosedUnavailable     streamCloseReason = "credentials could not be re-checked" // store or IdP outage outlasted the tolerance
	streamClosedLifetimeReached streamCloseReason = "stream lifetime reached"             // credential without expiry hit the lifetime cap
	// streamClosedEventsMayBeMissed ends a team watch that missed an event or
	// could not decide one's visibility (M296 D5).
	streamClosedEventsMayBeMissed streamCloseReason = "events may have been missed; reconnect"
	// streamClosedVisibilityChanged ends a team watch when an instance's
	// attribution changed under it, so the client lists again (M296 D9).
	streamClosedVisibilityChanged streamCloseReason = "visibility changed; reconnect"
)

// expiringAuthMethods carry a real credential expiry in ExpiresAt (JWT exp,
// certificate NotAfter); other methods set a cache or synthetic value.
var expiringAuthMethods = map[string]bool{"oidc": true, "mtls": true}

// auditFollowParameter is the /api/audit query parameter that keeps the stream open.
const auditFollowParameter = "follow"

// streamEndStyle is how a stream route tells the client that a re-check
// ended its stream.
type streamEndStyle string

const (
	// streamEndsWithCloseFrame sends the SSE close frame with the reason (event streams).
	streamEndsWithCloseFrame streamEndStyle = "close-frame"
	// streamEndsByCut aborts the response without a frame (plain-text log streams,
	// M311 D3): a frame would be printed as a log line.
	streamEndsByCut streamEndStyle = "cut"
)

// streamAccessCheck returns a fingerprint of what principal may see on a
// stream route (its filter), or an error when it may see nothing. A changed
// fingerprint ends the stream so the reconnect gets the new filter.
type streamAccessCheck func(apiServer *Server, request *http.Request, principal security.Principal) (string, error)

// withStreamReauthorization wraps a stream handler: every interval it re-runs
// the authentication chain and accessCheck, and a refusal or change ends the
// stream (endStyle, audit). A stream without access is refused, never run
// unguarded; only a server without a chain skips this.
func (apiServer *Server) withStreamReauthorization(accessCheck streamAccessCheck, endStyle streamEndStyle, streamHandler http.HandlerFunc) http.HandlerFunc {
	return func(responseWriter http.ResponseWriter, request *http.Request) {
		if apiServer.authenticatorChain == nil || !isStreamRequest(request) {
			streamHandler(responseWriter, request)
			return
		}
		openResult := authenticationResultFromContext(request.Context())
		if openResult == nil {
			writeJSONError(responseWriter, "authentication required", http.StatusUnauthorized)
			return
		}
		openAccess, accessError := accessCheck(apiServer, request, principalFromAuthenticationResult(openResult))
		if accessError != nil {
			writeStreamOpenRefusal(responseWriter, accessError)
			return
		}
		streamContext, cancelStream := context.WithCancel(request.Context())
		defer cancelStream()
		reauthorizer := &streamReauthorizer{
			apiServer:   apiServer,
			request:     request,
			accessCheck: accessCheck,
			openResult:  openResult,
			openAccess:  openAccess,
		}
		go reauthorizer.watch(streamContext, cancelStream)
		trackingWriter := &streamResponseWriter{ResponseWriter: responseWriter, writeTimeout: apiServer.streamWriteTimeout}
		streamHandler(trackingWriter, request.WithContext(streamContext))
		endReauthorizedStream(trackingWriter, endStyle, reauthorizer.reason())
	}
}

// endReauthorizedStream tells the client that a re-check ended the stream:
// the close frame once the stream started, or for streamEndsByCut an aborted
// response (no frame, no chunked terminator). No reason: nothing to do.
func endReauthorizedStream(trackingWriter *streamResponseWriter, endStyle streamEndStyle, closeReason streamCloseReason) {
	if closeReason == "" {
		return
	}
	if endStyle == streamEndsByCut {
		panic(http.ErrAbortHandler) // net/http closes the connection without logging
	}
	if trackingWriter.started {
		trackingWriter.writeCloseFrame(closeReason)
	}
}

// writeStreamOpenRefusal answers a stream refused at open: an instance debug
// refusal unchanged (the D1 403 or 503 of a log follow, M311 D3), any other
// access error as 403 "access denied: …".
func writeStreamOpenRefusal(responseWriter http.ResponseWriter, accessError error) {
	var instanceRefusal *instanceDebugRefusal
	if errors.As(accessError, &instanceRefusal) {
		instanceRefusal.write(responseWriter)
		return
	}
	writeJSONError(responseWriter, "access denied: "+accessError.Error(), http.StatusForbidden)
}

// isStreamRequest reports whether request opens a stream: every request on
// the watch and event routes, /api/audit only with follow=true, and on the
// debug proxy only a logs request with follow=true (M311 D3).
func isStreamRequest(request *http.Request) bool {
	switch {
	case request.URL.Path == "/api/audit":
		return request.URL.Query().Get(auditFollowParameter) == "true"
	case strings.HasPrefix(request.URL.Path, nodeDebugPathPrefix):
		return isLogFollowRequest(request)
	default:
		return true
	}
}

// streamReauthorizer holds one open stream's credential and access at open.
type streamReauthorizer struct {
	apiServer         *Server                        // apiServer holds the chain and authorizer.
	request           *http.Request                  // request is the original request (headers, TLS state).
	accessCheck       streamAccessCheck              // accessCheck is the route's filter fingerprint.
	openResult        *security.AuthenticationResult // openResult is the authentication at open.
	openAccess        string                         // openAccess is the fingerprint at open.
	unavailableInARow int                            // unavailableInARow counts consecutive unavailable re-checks.
	mutex             sync.Mutex                     // mutex guards closeReason.
	closeReason       streamCloseReason              // closeReason is set when the stream was ended.
}

// watch re-checks at a jittered interval and at the credential's deadline,
// ending the stream on the first refusal. Returns when the stream ends.
func (reauthorizer *streamReauthorizer) watch(streamContext context.Context, cancelStream context.CancelFunc) {
	deadlineTimer := time.NewTimer(time.Until(reauthorizer.deadline()))
	defer deadlineTimer.Stop()
	recheckTimer := time.NewTimer(reauthorizer.jitteredInterval())
	defer recheckTimer.Stop()
	for {
		select {
		case <-streamContext.Done():
			return
		case <-deadlineTimer.C:
			reauthorizer.end(cancelStream, reauthorizer.deadlineReason(), "credential deadline reached")
			return
		case <-recheckTimer.C:
			if closeReason, detail := reauthorizer.recheck(); closeReason != "" {
				reauthorizer.end(cancelStream, closeReason, detail)
				return
			}
			recheckTimer.Reset(reauthorizer.jitteredInterval())
		}
	}
}

// recheck re-authenticates the original request at its source (no cached
// webhook answer) and re-runs the access check. Returns the close reason and
// a detail for the log, or "" to go on.
func (reauthorizer *streamReauthorizer) recheck() (streamCloseReason, string) {
	recheckRequest := reauthorizer.request.WithContext(security.WithFreshAuthentication(reauthorizer.request.Context()))
	result, authError := reauthorizer.apiServer.authenticatorChain.Authenticate(recheckRequest)
	if errors.Is(authError, security.ErrAuthenticationUnavailable) {
		reauthorizer.unavailableInARow++
		if reauthorizer.unavailableInARow >= streamMaxConsecutiveUnavailable {
			return streamClosedUnavailable, authError.Error()
		}
		return "", ""
	}
	reauthorizer.unavailableInARow = 0
	if authError != nil || result == nil {
		return streamClosedCredentials, fmt.Sprintf("re-authentication refused: %v", authError)
	}
	if result.Principal != reauthorizer.openResult.Principal {
		return streamClosedCredentials, "principal changed from " + reauthorizer.openResult.Principal + " to " + result.Principal
	}
	access, accessError := reauthorizer.accessCheck(reauthorizer.apiServer, reauthorizer.request, principalFromAuthenticationResult(result))
	if accessError != nil {
		return streamClosedAccess, accessError.Error()
	}
	if access != reauthorizer.openAccess {
		return streamClosedAccess, "filter changed from " + reauthorizer.openAccess + " to " + access
	}
	return "", ""
}

// deadline is the credential's real expiry for JWT and mTLS, otherwise the
// maximum stream lifetime; a zero or later expiry is capped by neither.
func (reauthorizer *streamReauthorizer) deadline() time.Time {
	expiresAt := reauthorizer.openResult.ExpiresAt
	if expiringAuthMethods[reauthorizer.openResult.AuthMethod] && !expiresAt.IsZero() {
		return expiresAt
	}
	return time.Now().Add(reauthorizer.apiServer.streamMaximumLifetime)
}

// deadlineReason names why the deadline ended the stream.
func (reauthorizer *streamReauthorizer) deadlineReason() streamCloseReason {
	if expiringAuthMethods[reauthorizer.openResult.AuthMethod] && !reauthorizer.openResult.ExpiresAt.IsZero() {
		return streamClosedCredentials
	}
	return streamClosedLifetimeReached
}

// jitteredInterval is the server's interval ±streamReauthorizationJitterFraction.
func (reauthorizer *streamReauthorizer) jitteredInterval() time.Duration {
	baseInterval := reauthorizer.apiServer.streamReauthorizationInterval
	jitterFactor := 1 + streamReauthorizationJitterFraction*(2*rand.Float64()-1) //nolint:gosec // timing jitter, not security
	return time.Duration(float64(baseInterval) * jitterFactor)
}

// end records the reason, logs and audits the forced end, and cancels the
// stream context, which every stream handler stops on.
func (reauthorizer *streamReauthorizer) end(cancelStream context.CancelFunc, closeReason streamCloseReason, detail string) {
	reauthorizer.mutex.Lock()
	reauthorizer.closeReason = closeReason
	reauthorizer.mutex.Unlock()
	logging.Default().Info("stream closed", "path", reauthorizer.request.URL.Path,
		"principal", reauthorizer.openResult.Principal, "reason", string(closeReason), "detail", detail)
	if reauthorizer.apiServer.apiAuthorizer != nil {
		reauthorizer.apiServer.apiAuthorizer.RecordAuditEntry(security.AuditEntry{
			Timestamp: time.Now(), Principal: reauthorizer.openResult.Principal, Action: streamCloseAuditAction,
			Target: reauthorizer.request.URL.Path, Decision: security.AuditDecisionDeny,
			AuthMethod: reauthorizer.openResult.AuthMethod, Policy: string(closeReason),
		})
	}
	cancelStream()
}

// reason returns the close reason, or "" when the stream was not ended.
func (reauthorizer *streamReauthorizer) reason() streamCloseReason {
	reauthorizer.mutex.Lock()
	defer reauthorizer.mutex.Unlock()
	return reauthorizer.closeReason
}

// streamResponseWriter records whether the stream started (200 sent) and
// bounds every write with streamWriteTimeout.
type streamResponseWriter struct {
	http.ResponseWriter               // ResponseWriter is the server's writer.
	started             bool          // started is true once a 200 response began.
	writeTimeout        time.Duration // writeTimeout bounds one write.
}

// WriteHeader records whether the stream started.
func (trackingWriter *streamResponseWriter) WriteHeader(statusCode int) {
	trackingWriter.started = statusCode == http.StatusOK
	trackingWriter.ResponseWriter.WriteHeader(statusCode)
}

// Write sets the write deadline and records an implicit 200.
func (trackingWriter *streamResponseWriter) Write(data []byte) (int, error) {
	_ = http.NewResponseController(trackingWriter.ResponseWriter).SetWriteDeadline(time.Now().Add(trackingWriter.writeTimeout))
	if !trackingWriter.started {
		trackingWriter.started = true
	}
	return trackingWriter.ResponseWriter.Write(data)
}

// Flush passes flushes through (the SSE handlers require http.Flusher).
func (trackingWriter *streamResponseWriter) Flush() {
	if !trackingWriter.started {
		trackingWriter.started = true
	}
	if flusher, isFlusher := trackingWriter.ResponseWriter.(http.Flusher); isFlusher {
		flusher.Flush()
	}
}

// Unwrap lets http.ResponseController reach the server's writer.
func (trackingWriter *streamResponseWriter) Unwrap() http.ResponseWriter {
	return trackingWriter.ResponseWriter
}

// writeCloseFrame sends the final SSE event that tells the client why the
// stream ended; the CLI prints it and exits non-zero.
func (trackingWriter *streamResponseWriter) writeCloseFrame(closeReason streamCloseReason) {
	writeSSECloseFrame(trackingWriter, trackingWriter, closeReason)
}

// writeSSECloseFrame writes the close frame ("event: closed" with the
// reason) and flushes it: the one frame format every stream end uses.
func writeSSECloseFrame(responseWriter io.Writer, flusher http.Flusher, closeReason streamCloseReason) {
	closeFrameData, _ := json.Marshal(struct {
		Reason streamCloseReason `json:"reason"` // Reason is the generic close reason.
	}{Reason: closeReason})
	_, _ = fmt.Fprintf(responseWriter, "event: closed\ndata: %s\n\n", closeFrameData)
	flusher.Flush()
}

// watchStreamAccess is the access check of /api/watch: the workload
// visibility (cluster-wide or the sorted team list).
func watchStreamAccess(apiServer *Server, _ *http.Request, principal security.Principal) (string, error) {
	visibility := resolveCapabilityTeams(apiServer.apiAuthorizer, principal, security.CapabilityWorkloadRead)
	if visibility.isEmpty() {
		return "", errors.New("no workload.read grant at any scope")
	}
	if visibility.allTeams {
		return "teams:*", nil
	}
	return "teams:" + strings.Join(visibility.teams, ","), nil
}

// eventStreamAccess is the access check of /api/events/stream: workload.read
// at cluster scope.
func eventStreamAccess(apiServer *Server, _ *http.Request, principal security.Principal) (string, error) {
	if authError := apiServer.apiAuthorizer.AuthorizeAPI(principal, security.CapabilityWorkloadRead, security.ScopeCluster, nil); authError != nil {
		return "", authError
	}
	return "cluster", nil
}

// auditFollowAccess is the access check of /api/audit?follow=true:
// workload.read at cluster scope and the tenant filter.
func auditFollowAccess(apiServer *Server, request *http.Request, principal security.Principal) (string, error) {
	if _, capabilityError := eventStreamAccess(apiServer, request, principal); capabilityError != nil {
		return "", capabilityError
	}
	principalRequest := request.WithContext(security.WithPrincipalStruct(request.Context(), principal))
	tenantFilter, tenantAllowed := apiServer.resolveAuditTenantFilter(principalRequest)
	if !tenantAllowed {
		return "", errors.New("no team or platform membership")
	}
	return "tenant:" + tenantFilter, nil
}
