// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// instance_debug_access.go authorizes the debug proxy's exec and logs
// endpoints at the instance's team (M311 D1) and binds the checked instance
// to the request the agent receives (D2).
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// logsInstanceParameter is the logs query parameter naming the instance.
	logsInstanceParameter = "instance"
	// logsFollowParameter is the logs query parameter that keeps the stream open.
	logsFollowParameter = "follow"
	// instanceDebugClusterFingerprint is D1's answer for a cluster-scope caller.
	instanceDebugClusterFingerprint = "cluster"
	// instanceDebugTeamFingerprintPrefix precedes the owner in D1's answer for a team caller.
	instanceDebugTeamFingerprintPrefix = "team:"
	// authorizationNotConfiguredMessage is the 500 body when the server has no authorizer.
	authorizationNotConfiguredMessage = "authorization not configured"
	// instanceDebugLookupFailedMessage is the 503 body of a failed mapping or owner read.
	instanceDebugLookupFailedMessage = "instance ownership could not be checked"
)

// instanceDebugRefusal ends an exec or logs request before the agent with
// one status and message. The stream re-authorization wrapper writes it
// unchanged when it refuses a log follow at open (D3).
type instanceDebugRefusal struct {
	statusCode int    // statusCode is the HTTP status of the answer.
	message    string // message is the JSON error body's text.
}

// Error returns the refusal's message.
func (refusal *instanceDebugRefusal) Error() string {
	return refusal.message
}

// write answers the request with the refusal.
func (refusal *instanceDebugRefusal) write(responseWriter http.ResponseWriter) {
	writeJSONError(responseWriter, refusal.message, refusal.statusCode)
}

// newInstanceDebugForbidden is D1's one 403 for every refused instance: it
// does not say whether the instance exists.
func newInstanceDebugForbidden(capability security.Capability, instanceID string) *instanceDebugRefusal {
	return &instanceDebugRefusal{statusCode: http.StatusForbidden,
		message: fmt.Sprintf("forbidden: %s is not granted for instance %s", capability, instanceID)}
}

// newInstanceDebugBadRequest refuses a request that names no valid instance.
func newInstanceDebugBadRequest(message string) *instanceDebugRefusal {
	return &instanceDebugRefusal{statusCode: http.StatusBadRequest, message: message}
}

// newAuthorizationNotConfigured is the 500 refusal of a server without an authorizer.
func newAuthorizationNotConfigured() *instanceDebugRefusal {
	return &instanceDebugRefusal{statusCode: http.StatusInternalServerError, message: authorizationNotConfiguredMessage}
}

// resolveInstanceDebugGrants returns whether principal holds capability at
// cluster scope and the teams it holds it for; the one place that reads both.
// The authorizer must not be nil.
func (apiServer *Server) resolveInstanceDebugGrants(principal security.Principal, capability security.Capability) (bool, workloadVisibility) {
	holdsClusterGrant := apiServer.apiAuthorizer.AuthorizeAPI(principal, capability, security.ScopeCluster, nil) == nil
	return holdsClusterGrant, resolveCapabilityTeams(apiServer.apiAuthorizer, principal, capability)
}

// authorizeInstanceDebug is D1: may principal use capability on instanceID.
// A cluster grant answers "cluster" without a lookup; otherwise the instance
// must be a service instance whose owner is one of the capability's exact
// team grants ("team:<owner>"). Refusals are 403, a failed lookup 503.
func (apiServer *Server) authorizeInstanceDebug(ctx context.Context, principal security.Principal, capability security.Capability,
	instanceID string) (string, *instanceDebugRefusal) {
	if apiServer.apiAuthorizer == nil {
		return "", newAuthorizationNotConfigured()
	}
	holdsClusterGrant, grantedTeams := apiServer.resolveInstanceDebugGrants(principal, capability)
	if holdsClusterGrant {
		return instanceDebugClusterFingerprint, nil
	}
	if grantedTeams.isEmpty() {
		return "", newInstanceDebugForbidden(capability, instanceID)
	}
	serviceName, isServiceInstance, attributionError := tenant.NewInstanceAttributionMemo(apiServer.serviceOwnerStore).ServiceOf(ctx, instanceID)
	if attributionError != nil {
		return "", instanceDebugLookupFailure(instanceID, attributionError)
	}
	if !isServiceInstance {
		return "", newInstanceDebugForbidden(capability, instanceID)
	}
	owner, ownerError := tenant.NewServiceOwnerMemo(apiServer.serviceOwnerStore).OwnerOf(ctx, serviceName)
	if ownerError != nil {
		return "", instanceDebugLookupFailure(instanceID, ownerError)
	}
	if !grantedTeams.allowsOwner(owner) {
		return "", newInstanceDebugForbidden(capability, instanceID)
	}
	return instanceDebugTeamFingerprintPrefix + owner, nil
}

// instanceDebugLookupFailure logs a failed mapping or owner read and returns
// the 503 refusal, which names no store detail.
func instanceDebugLookupFailure(instanceID string, lookupError error) *instanceDebugRefusal {
	logging.Default().Warn("instance debug ownership lookup failed", "instance", instanceID, "error", lookupError.Error())
	return &instanceDebugRefusal{statusCode: http.StatusServiceUnavailable, message: instanceDebugLookupFailedMessage}
}

// decideInstanceDebugAccess answers one exec or logs request. A request
// naming no valid instance (bindError) is 400 for a caller holding capability
// at cluster or team scope and 403 for anyone else, so a caller without the
// grant learns nothing from parsing; a valid one goes through D1.
func (apiServer *Server) decideInstanceDebugAccess(ctx context.Context, principal security.Principal, capability security.Capability,
	instanceID string, bindError *instanceDebugRefusal) (string, *instanceDebugRefusal) {
	if bindError == nil {
		return apiServer.authorizeInstanceDebug(ctx, principal, capability, instanceID)
	}
	if apiServer.apiAuthorizer == nil {
		return "", newAuthorizationNotConfigured()
	}
	if holdsClusterGrant, grantedTeams := apiServer.resolveInstanceDebugGrants(principal, capability); holdsClusterGrant || !grantedTeams.isEmpty() {
		return "", bindError
	}
	return "", &instanceDebugRefusal{statusCode: http.StatusForbidden, message: fmt.Sprintf("forbidden: %s is not granted at any scope", capability)}
}

// requireInstanceDebugAccess binds the exec or logs request to its instance
// (D2), then decides it (D1); a refusal is written. Returns false when the
// request must stop before anything else is read.
func (apiServer *Server) requireInstanceDebugAccess(responseWriter http.ResponseWriter, request *http.Request, endpointName string,
	capability security.Capability) bool {
	instanceID, bindError := bindInstanceDebugRequest(responseWriter, request, endpointName)
	principal := security.PrincipalStructFromContext(request.Context())
	if _, refusal := apiServer.decideInstanceDebugAccess(request.Context(), principal, capability, instanceID, bindError); refusal != nil {
		refusal.write(responseWriter)
		return false
	}
	return true
}

// bindInstanceDebugRequest returns the instance an exec or logs request names
// and rewrites the request so the agent parses exactly that instance (D2): the
// exec body is decoded once and re-encoded, the logs query re-encoded.
func bindInstanceDebugRequest(responseWriter http.ResponseWriter, request *http.Request, endpointName string) (string, *instanceDebugRefusal) {
	if endpointName == nodeDebugEndpointExec {
		return bindExecRequestBody(responseWriter, request)
	}
	query := request.URL.Query()
	instanceID, parseError := parseLogsInstance(query)
	if parseError != nil {
		return "", parseError
	}
	request.URL.RawQuery = query.Encode()
	return instanceID, nil
}

// bindExecRequestBody decodes the exec body within the small-body limit,
// applies the agent's "required" rule and the instance ID pattern, and
// replaces the body with the re-encoded request (ContentLength set).
func bindExecRequestBody(responseWriter http.ResponseWriter, request *http.Request) (string, *instanceDebugRefusal) {
	var execRequest types.DebugExecRequest
	limitedBody := http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	if decodeError := json.NewDecoder(limitedBody).Decode(&execRequest); decodeError != nil {
		return "", newInstanceDebugBadRequest("invalid exec request body: " + decodeError.Error())
	}
	if execRequest.InstanceID == "" || len(execRequest.Args) == 0 || execRequest.Args[0] == "" {
		return "", newInstanceDebugBadRequest("instance_id and args are required")
	}
	if !runtime.InstanceIDPattern.MatchString(execRequest.InstanceID) {
		return "", newInstanceDebugBadRequest("invalid instance_id")
	}
	encodedBody, encodeError := json.Marshal(execRequest)
	if encodeError != nil {
		return "", newInstanceDebugBadRequest("exec request cannot be encoded: " + encodeError.Error())
	}
	request.Body = io.NopCloser(bytes.NewReader(encodedBody))
	request.ContentLength = int64(len(encodedBody))
	request.TransferEncoding = nil
	request.Header.Del("Content-Length")
	return execRequest.InstanceID, nil
}

// parseLogsInstance returns the one instance a logs query names. A missing or
// repeated instance parameter, or an ID outside the runtime's instance ID
// pattern, is a 400 refusal. It reads the query only.
func parseLogsInstance(query url.Values) (string, *instanceDebugRefusal) {
	instanceValues := query[logsInstanceParameter]
	if len(instanceValues) != 1 {
		return "", newInstanceDebugBadRequest("exactly one instance query parameter is required")
	}
	if !runtime.InstanceIDPattern.MatchString(instanceValues[0]) {
		return "", newInstanceDebugBadRequest("invalid instance query parameter")
	}
	return instanceValues[0], nil
}

// isLogFollowRequest reports whether a debug proxy request is a logs GET
// with follow=true, the one debug request that is a stream (M311 D3). It
// reads follow as the agent does (first value equal to "true").
func isLogFollowRequest(request *http.Request) bool {
	_, endpointName, pathValid := parseNodeDebugPath(request.URL.Path)
	return pathValid && endpointName == nodeDebugEndpointLogs && request.Method == http.MethodGet &&
		request.URL.Query().Get(logsFollowParameter) == "true"
}

// instanceLogStreamAccess is the access check of a log follow: D1 for the
// logs capability on the request's one instance, re-resolving the mapping
// and owner at every re-check. A refusal is an instanceDebugRefusal, which
// the wrapper writes unchanged at open. It does not change the request.
func instanceLogStreamAccess(apiServer *Server, request *http.Request, principal security.Principal) (string, error) {
	instanceID, parseRefusal := parseLogsInstance(request.URL.Query())
	scopeFingerprint, refusal := apiServer.decideInstanceDebugAccess(request.Context(), principal,
		nodeDebugEndpointRules[nodeDebugEndpointLogs].capability, instanceID, parseRefusal)
	if refusal != nil {
		return "", refusal
	}
	return scopeFingerprint, nil
}
