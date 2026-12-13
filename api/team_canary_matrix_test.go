// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// canaryRouteClass says what a team/payments reader may get from a route.
type canaryRouteClass string

const (
	// canaryClusterOnly routes refuse the team reader (401 or 403).
	canaryClusterOnly canaryRouteClass = "cluster-only"
	// canaryTeamVisible routes answer with the team's own data only.
	canaryTeamVisible canaryRouteClass = "team-visible"
	// canaryPublic routes answer anyone and must hold no canary either.
	canaryPublic canaryRouteClass = "public"
)

// canaryRouteClassification classifies every route registered in server.go
// (design D8). A route missing here fails the matrix until it is classified.
var canaryRouteClassification = map[string]canaryRouteClass{
	"/api/state": canaryTeamVisible, "/api/watch": canaryTeamVisible, "/api/status": canaryTeamVisible,
	"/api/audit": canaryClusterOnly, // a team-scoped workload.read grant is refused (M230)
	"/api/apply": canaryClusterOnly, "/api/scale": canaryClusterOnly, "/api/restart": canaryClusterOnly,
	"/api/rollout/restart": canaryClusterOnly, "/api/logs": canaryClusterOnly, "/api/describe": canaryClusterOnly,
	"/api/events/stream": canaryClusterOnly, "/api/diff": canaryClusterOnly, "/api/metric": canaryClusterOnly,
	"/api/activate": canaryClusterOnly, "/api/secret/rotate": canaryClusterOnly, "/api/secret/migrate-keys": canaryClusterOnly,
	"/api/secret/retire-legacy-key": canaryClusterOnly, "/api/secret": canaryClusterOnly, "/api/node/drain": canaryClusterOnly,
	"/api/node/disable": canaryClusterOnly, "/api/node/enable": canaryClusterOnly, "/api/user": canaryClusterOnly,
	"/api/user/token": canaryClusterOnly, "/api/role": canaryClusterOnly, "/api/role/check": canaryClusterOnly,
	"/api/gc": canaryClusterOnly, "/api/streams": canaryClusterOnly, NodeSecretDeliveryPath: canaryClusterOnly,
	NodeGateKeyDeliveryPath: canaryClusterOnly, GateKeyPath: canaryClusterOnly, JoinTokenPath: canaryClusterOnly,
	nodeDebugPathPrefix: canaryClusterOnly,
	"/healthz":          canaryPublic, "/api/auth/whoami": canaryPublic, "/api/auth/oidc-config": canaryPublic,
	"/api/enroll": canaryPublic, "/.well-known/openid-configuration": canaryPublic, "/oidc/jwks": canaryPublic,
	"/metrics": canaryPublic,
}

// canaryDebugEndpointClassification classifies every endpoint of the agent
// debug proxy (nodeDebugEndpointRules) for the team reader (M311 D5): exec
// and logs follow the instance's owner, the node-level endpoints stay
// cluster-only. An endpoint missing here fails the matrix until classified.
var canaryDebugEndpointClassification = map[string]canaryRouteClass{
	nodeDebugEndpointLogs: canaryTeamVisible, nodeDebugEndpointExec: canaryTeamVisible,
	"containers": canaryClusterOnly, "images": canaryClusterOnly, "stats": canaryClusterOnly, "images/pull": canaryClusterOnly,
}

// canaryDebugNodeID is the node the canary instances are placed on, where
// the matrix's recording agent answers.
const canaryDebugNodeID = "node-1"

// Canary name stems: each tenant's (and the platform's) objects carry one,
// so a leak is recognisable in any body.
const (
	canaryPayments = "cnry-pay"   // canaryPayments must appear on team-visible routes
	canaryFrontend = "cnry-front" // canaryFrontend must never reach the payments reader
	canaryPlatform = "cnry-plat"  // canaryPlatform must never reach the payments reader
)

// canaryReader is the team/payments reader of the matrix.
const canaryReader = "cnry-reader"

// canaryClusterReader holds workload.read at cluster scope: the positive
// control that the canary events exist and the event routes show them.
const canaryClusterReader = "cnry-cluster-reader"

// canaryChangeRevision ends every value the fixture change writes.
const canaryChangeRevision = "7"

// canaryStreamDeadline bounds each stream the matrix opens.
const canaryStreamDeadline = 2 * time.Second

// canaryTenantStems maps each canary stem to its tenant ("" = platform).
var canaryTenantStems = map[string]string{canaryPayments: "payments", canaryFrontend: "frontend", canaryPlatform: ""}

// seedCanaryFacts stores, per stem, a service, its instance, a job instance,
// a secret granted to the service, a volume, a gate, an event, node images
// and an audit entry, all named with the stem.
func seedCanaryFacts(t *testing.T, rawStore store.StateStore) {
	t.Helper()
	canaryFacts := map[string]string{
		types.KeyObservedNodeState("node-1"):        "ready",
		types.KeyObservedNode("node-1") + "/images": canaryFrontend + "-img:1," + canaryPlatform + "-img:1",
	}
	for stem, tenantName := range canaryTenantStems {
		serviceName, instanceID, jobInstanceID := stem+"-svc", stem+"-svc-0", stem+"-job-0"
		canaryFacts[types.KeyDesiredService(serviceName)] = ""
		canaryFacts[types.KeyDesiredServiceImage(serviceName)] = stem + "-image:1"
		if tenantName != "" {
			canaryFacts[types.KeyDesiredServiceOwner(serviceName)] = tenantName
		}
		canaryFacts[types.KeyEffectiveServiceInstances(serviceName)] = "1"
		canaryFacts[types.KeyDesiredServiceSecret(serviceName, stem+"-secret")] = ""
		canaryFacts[security.SecretStorePrefix+stem+"-secret"] = "sealed"
		canaryFacts[types.KeyEndpoint(serviceName, instanceID, 8080)] = "10.100.0.9:8080"
		canaryFacts[types.KeyNetworkVIPService(serviceName)] = "10.200.0.9"
		for _, anyInstanceID := range []string{instanceID, jobInstanceID} {
			canaryFacts[types.KeyObservedInstance(anyInstanceID)] = ""
			canaryFacts[types.KeyObservedInstanceService(anyInstanceID)] = serviceName
			canaryFacts[types.KeyObservedInstanceState(anyInstanceID)] = string(types.InstanceRunning)
			canaryFacts[types.KeyPlacementInstance(anyInstanceID)] = "node-1"
			canaryFacts[types.KeyNetworkAllocation(anyInstanceID)] = "10.100.0.9"
		}
		canaryFacts[types.KeyDerivedJobInstanceOwner(jobInstanceID)] = serviceName
		canaryFacts[types.KeyDesiredJob(stem+"-job")] = ""
		canaryFacts[types.KeyDesiredVolume(stem+"-vol")] = ""
		canaryFacts[types.KeyObservedVolumeState(stem+"-vol")] = "attached"
		canaryFacts[types.KeyDesiredRoute(stem+"-gate")] = ""
		canaryFacts[types.KeyDesiredRouteService(stem+"-gate")] = serviceName
		canaryFacts[types.PrefixEvent+"/"+stem+"-event"] = `{"target":"` + instanceID + `"}`
		canaryFacts[types.ScanIntentUserServices+serviceName+"/instances"] = "1"
	}
	putFacts(t, rawStore, canaryFacts)
	seedCanaryAuditEntries(t, rawStore)
}

// seedCanaryAuditEntries stores one persisted audit entry per stem, about a
// read of its service.
func seedCanaryAuditEntries(t *testing.T, rawStore store.StateStore) {
	t.Helper()
	sequenceNumber := 0
	for _, stem := range []string{canaryPayments, canaryFrontend, canaryPlatform} {
		sequenceNumber++
		entryJSON, _ := json.Marshal(security.AuditEntry{Timestamp: time.Now(), Principal: security.APIServerPrincipal,
			Action: "get", Target: types.KeyDesiredServiceImage(stem + "-svc"), Decision: "allow", OnBehalfOf: "user:" + stem + "-user"})
		putFacts(t, rawStore, map[string]string{fmt.Sprintf("%s/%020d", types.PrefixAudit, sequenceNumber): string(entryJSON)})
	}
}

// changeCanaryFacts writes one change per stem under every readable root,
// payments last, so a stream that delivered payments' last change has
// already been offered every other change.
func changeCanaryFacts(t *testing.T, rawStore store.StateStore, revision string) {
	t.Helper()
	for _, stem := range []string{canaryFrontend, canaryPlatform, canaryPayments} {
		serviceName, instanceID := stem+"-svc", stem+"-svc-0"
		putFacts(t, rawStore, map[string]string{
			types.PrefixEvent + "/" + stem + "-event-" + revision:     `{"target":"` + instanceID + `"}`,
			types.KeyObservedNode("node-1") + "/images":               stem + "-img:" + revision,
			types.KeyObservedVolumeState(stem + "-vol"):               "moving-" + revision,
			types.KeyEffectiveServiceInstances(serviceName):           revision,
			types.ScanIntentUserServices + serviceName + "/instances": revision,
			types.KeyEndpoint(serviceName, instanceID, 8080):          "10.100.0.9:" + revision,
			types.KeyNetworkAllocation(instanceID):                    "10.100.0." + revision,
			types.KeyPlacementInstance(instanceID):                    "node-" + revision,
			types.KeyDerivedInstanceImage(instanceID):                 stem + "-image:" + revision,
			types.KeyObservedInstanceState(instanceID):                "state-" + revision,
			types.KeyDesiredServiceImage(serviceName):                 stem + "-image:" + revision,
		})
	}
}

// newCanaryServer wires a server reading the raw store (so the secrets/ scan
// succeeds, as with any store role that can read it), the reader's grant of
// workload.read at team/payments, with the team attribute, and the cluster
// reader's grant of workload.read at cluster scope.
func newCanaryServer(t *testing.T) (*Server, store.StateStore, http.Handler) {
	t.Helper()
	rawStore := store.NewMemoryStore()
	t.Cleanup(func() { rawStore.Close() })
	seedCanaryFacts(t, rawStore)
	apiServer := NewServer(rawStore)
	apiServer.rateLimiter = &RateLimiter{config: rateLimiterConfig{requestsPerSecond: 10000, burstSize: 10000, cleanupInterval: time.Minute},
		buckets: map[string]*tokenBucket{}, timeNow: time.Now}
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:"+canaryReader, security.CapabilityWorkloadRead, security.TeamScope("payments"))
	apiAuthorizer.Grant("user:"+canaryClusterReader, security.CapabilityWorkloadRead, security.ScopeCluster)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	apiServer.SetAuditStore(rawStore)
	reader := security.Principal{Kind: security.PrincipalKindUser, Name: canaryReader,
		Attributes: []security.Attribute{{Key: "team", Value: "payments"}}}
	return apiServer, rawStore, principalHandler(apiServer, reader)
}

// leakedCanaries returns the frontend or platform canaries body holds.
func leakedCanaries(body string) []string {
	var leaked []string
	for _, stem := range []string{canaryFrontend, canaryPlatform} {
		if strings.Contains(body, stem) {
			leaked = append(leaked, stem)
		}
	}
	return leaked
}

// TestTeamReaderCanaryMatrixOverEveryRoute: spec service-ownership, "A canary
// matrix over every route" (design D8, D15). Every route registered in
// server.go is classified and every classified route is registered; a
// team/payments reader gets 401/403 from cluster-only routes, and no frontend
// or platform canary from any route or stream, while payments canaries appear
// on the team-visible reads. A cluster reader sees the payments event through
// the event routes, so the team reader's empty event/ result means hidden.
func TestTeamReaderCanaryMatrixOverEveryRoute(t *testing.T) {
	apiServer, rawStore, readerHandler := newCanaryServer(t)
	testServer := httptest.NewServer(readerHandler)
	defer testServer.Close()
	clusterReader := security.Principal{Kind: security.PrincipalKindUser, Name: canaryClusterReader}
	clusterReaderServer := httptest.NewServer(principalHandler(apiServer, clusterReader))
	defer clusterReaderServer.Close()

	registeredRoutes := collectRegisteredRoutes(t)
	assertEveryClassifiedRouteIsRegistered(t, registeredRoutes)
	for _, route := range registeredRoutes {
		routeClass, classified := canaryRouteClassification[route]
		if !classified {
			t.Errorf("route %s is not classified in canaryRouteClassification", route)
			continue
		}
		switch routeClass {
		case canaryClusterOnly:
			assertClusterOnlyRoute(t, testServer.URL, route)
		case canaryPublic:
			if code, body := canaryRequest(t, testServer.URL, http.MethodGet, noGrantsProbePath(route)); len(leakedCanaries(body)) > 0 {
				t.Errorf("GET %s (public) answered %d with canaries %v", route, code, leakedCanaries(body))
			}
		}
	}
	assertTeamDebugEndpoints(t, apiServer, rawStore, testServer.URL)
	assertTeamVisibleReads(t, testServer.URL)
	assertClusterReaderSeesPaymentsEvent(t, clusterReaderServer.URL)
	assertTeamStreams(t, testServer.URL, clusterReaderServer.URL, rawStore)
}

// assertEveryClassifiedRouteIsRegistered fails for each classified route
// that server.go no longer registers (the other direction of the matrix, as
// in TestDocCrossCheckAuthzRouteTable).
func assertEveryClassifiedRouteIsRegistered(t *testing.T, registeredRoutes []string) {
	t.Helper()
	isRegistered := make(map[string]bool, len(registeredRoutes))
	for _, registeredRoute := range registeredRoutes {
		isRegistered[registeredRoute] = true
	}
	classifiedRoutes := make([]string, 0, len(canaryRouteClassification))
	for classifiedRoute := range canaryRouteClassification {
		classifiedRoutes = append(classifiedRoutes, classifiedRoute)
	}
	sort.Strings(classifiedRoutes)
	for _, classifiedRoute := range classifiedRoutes {
		if !isRegistered[classifiedRoute] {
			t.Errorf("route %s is classified in canaryRouteClassification but not registered in server.go", classifiedRoute)
		}
	}
}

// assertTeamDebugEndpoints checks every debug proxy endpoint against its
// class, through a recording agent on canaryDebugNodeID that echoes the
// instance it receives, so a leak would carry the canary name.
func assertTeamDebugEndpoints(t *testing.T, apiServer *Server, rawStore store.StateStore, serverURL string) {
	t.Helper()
	debugAgent := &recordingDebugAgent{}
	startLoopbackDebugAgent(t, rawStore, canaryDebugNodeID, debugAgent)
	// Granted only here, after the route sweep, so the sweep's exec probe still meets a reader without it.
	apiServer.apiAuthorizer.Grant("user:"+canaryReader, security.CapabilityWorkloadExec, security.TeamScope("payments"))
	endpointNames := make([]string, 0, len(nodeDebugEndpointRules))
	for endpointName := range nodeDebugEndpointRules {
		endpointNames = append(endpointNames, endpointName)
	}
	sort.Strings(endpointNames)
	for classifiedEndpoint := range canaryDebugEndpointClassification {
		if _, isRule := nodeDebugEndpointRules[classifiedEndpoint]; !isRule {
			t.Errorf("debug endpoint %s is classified in canaryDebugEndpointClassification but not in nodeDebugEndpointRules", classifiedEndpoint)
		}
	}
	for _, endpointName := range endpointNames {
		endpointClass, classified := canaryDebugEndpointClassification[endpointName]
		switch {
		case !classified:
			t.Errorf("debug endpoint %s is not classified in canaryDebugEndpointClassification", endpointName)
		case endpointClass == canaryClusterOnly:
			assertClusterOnlyDebugEndpoint(t, serverURL, endpointName, debugAgent)
		default:
			assertTeamVisibleDebugEndpoint(t, serverURL, endpointName, debugAgent)
		}
	}
}

// assertClusterOnlyDebugEndpoint: the team reader gets 401 or 403, no
// canary, and the agent receives nothing.
func assertClusterOnlyDebugEndpoint(t *testing.T, serverURL string, endpointName string, debugAgent *recordingDebugAgent) {
	t.Helper()
	method := nodeDebugEndpointRules[endpointName].method
	requestsBefore := len(debugAgent.recordedRequests())
	code, body := canaryRequestWithBody(t, serverURL, method, nodeDebugPathPrefix+canaryDebugNodeID+"/"+endpointName, `{"image":"nginx:1.27"}`)
	if code != http.StatusUnauthorized && code != http.StatusForbidden {
		t.Errorf("%s debug endpoint %s (cluster-only) answered the team reader %d, want 401 or 403", method, endpointName, code)
	}
	if agentRequests := debugAgent.recordedRequests()[requestsBefore:]; len(agentRequests) != 0 {
		t.Errorf("debug endpoint %s (cluster-only) reached the agent: %+v", endpointName, agentRequests)
	}
	if leaked := leakedCanaries(body); len(leaked) > 0 {
		t.Errorf("debug endpoint %s answered with canaries %v", endpointName, leaked)
	}
}

// canaryDebugInstances lists every canary instance: each stem's service
// instance and job instance.
func canaryDebugInstances() []string {
	var instanceIDs []string
	for _, stem := range []string{canaryPayments, canaryFrontend, canaryPlatform} {
		instanceIDs = append(instanceIDs, stem+"-svc-0", stem+"-job-0")
	}
	return instanceIDs
}

// canaryDebugRequest returns the path and body of an exec or logs request
// for instanceID on canaryDebugNodeID, as the CLI sends them.
func canaryDebugRequest(endpointName string, instanceID string) (string, string) {
	endpointPath := nodeDebugPathPrefix + canaryDebugNodeID + "/" + endpointName
	if endpointName == nodeDebugEndpointExec {
		execBody, _ := json.Marshal(map[string]any{"instance_id": instanceID, "args": []string{"hostname"}})
		return endpointPath, string(execBody)
	}
	return endpointPath + "?" + url.Values{"instance": {instanceID}}.Encode(), ""
}

// assertTeamVisibleDebugEndpoint: for every canary instance, the payments
// service instance is answered by the agent; every other instance (job
// instances are not attributed, M296) gets 403 and reaches no agent; no
// answer holds a frontend or platform canary.
func assertTeamVisibleDebugEndpoint(t *testing.T, serverURL string, endpointName string, debugAgent *recordingDebugAgent) {
	t.Helper()
	method := nodeDebugEndpointRules[endpointName].method
	for _, instanceID := range canaryDebugInstances() {
		requestPath, requestBody := canaryDebugRequest(endpointName, instanceID)
		requestsBefore := len(debugAgent.recordedRequests())
		code, body := canaryRequestWithBody(t, serverURL, method, requestPath, requestBody)
		agentRequests := debugAgent.recordedRequests()[requestsBefore:]
		if instanceID == canaryPayments+"-svc-0" {
			if code != http.StatusOK || !strings.Contains(body, `"instance":"`+instanceID+`"`) {
				t.Errorf("%s %s: the payments reader got %d %s, want the agent's answer for %s", method, requestPath, code, body, instanceID)
			}
		} else if code != http.StatusForbidden || len(agentRequests) != 0 {
			t.Errorf("%s %s: answered %d (agent requests %+v), want 403 and no agent request", method, requestPath, code, agentRequests)
		}
		// A refused instance is echoed in the 403 message: the reader's own input is no leak.
		if leaked := leakedCanaries(strings.ReplaceAll(body, instanceID, "")); len(leaked) > 0 {
			t.Errorf("%s %s answered with canaries %v: %s", method, requestPath, leaked, body)
		}
	}
}

// assertClusterReaderSeesPaymentsEvent is the event/ positive control for
// plain reads: the cluster reader gets the payments event from the same
// state read that shows the team reader nothing.
func assertClusterReaderSeesPaymentsEvent(t *testing.T, clusterReaderURL string) {
	t.Helper()
	paymentsEventKey := types.PrefixEvent + "/" + canaryPayments + "-event"
	code, body := canaryRequest(t, clusterReaderURL, http.MethodGet, "/api/state?prefix=event/")
	if code != http.StatusOK || !strings.Contains(body, paymentsEventKey) {
		t.Errorf("GET /api/state?prefix=event/ as the cluster reader answered %d without %s: %s", code, paymentsEventKey, body)
	}
}

// canaryRequest sends one request as the reader, bounded by the stream
// deadline, and returns the status and the body read so far.
func canaryRequest(t *testing.T, serverURL string, method string, requestPath string) (int, string) {
	t.Helper()
	return canaryRequestWithBody(t, serverURL, method, requestPath, `{"service":"probe","name":"probe"}`)
}

// canaryRequestWithBody is canaryRequest with the given request body.
func canaryRequestWithBody(t *testing.T, serverURL string, method string, requestPath string, requestBody string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), canaryStreamDeadline)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, method, serverURL+requestPath, strings.NewReader(requestBody))
	response, requestError := http.DefaultClient.Do(request)
	if requestError != nil {
		t.Errorf("%s %s: %v", method, requestPath, requestError)
		return 0, ""
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body) // a stream ends at the deadline: what it sent is checked
	return response.StatusCode, string(body)
}

// assertClusterOnlyRoute: GET and POST answer 401, 403 or 405, at least one
// of them 401 or 403, and no body holds a canary.
func assertClusterOnlyRoute(t *testing.T, serverURL string, route string) {
	t.Helper()
	refused := false
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		code, body := canaryRequest(t, serverURL, method, noGrantsProbePath(route))
		if !refusalStatusCodes[code] {
			t.Errorf("%s %s (cluster-only) answered the team reader %d, want 401, 403 or 405", method, route, code)
		}
		refused = refused || code == http.StatusUnauthorized || code == http.StatusForbidden
		if leaked := leakedCanaries(body); len(leaked) > 0 {
			t.Errorf("%s %s answered with canaries %v", method, route, leaked)
		}
	}
	if !refused {
		t.Errorf("%s (cluster-only) never answered 401 or 403", route)
	}
}

// teamVisibleReads are the team-visible plain reads the matrix sends; each
// marked true must show a payments canary. event/ is hidden from team readers
// by design (user decision 2026-12-08), so it shows none; the cluster reader's
// positive control proves the canary event is there to hide.
var teamVisibleReads = map[string]bool{
	"/api/status": true, "/api/status?all=true": true,
	"/api/state?prefix=desired/": true, "/api/state?prefix=effective/": true, "/api/state?prefix=observed/": true,
	"/api/state?prefix=placement/": true, "/api/state?prefix=endpoint/": true, "/api/state?prefix=intent/": true,
	"/api/state?prefix=network/": true, "/api/state?prefix=derived/": false, "/api/state?prefix=event/": false,
	"/api/state?key=" + types.KeyObservedInstanceState(canaryFrontend+"-svc-0"):   false,
	"/api/state?key=" + types.KeyDerivedJobInstanceOwner(canaryPayments+"-job-0"): false,
}

// assertTeamVisibleReads sends every team-visible read: 200, no foreign
// canary, and the payments canary where marked.
func assertTeamVisibleReads(t *testing.T, serverURL string) {
	t.Helper()
	for requestPath, mustShowPayments := range teamVisibleReads {
		code, body := canaryRequest(t, serverURL, http.MethodGet, requestPath)
		// A refused single key is echoed back in the 404 message: the reader's own input is no leak.
		if requestedKey, isKeyRead := strings.CutPrefix(requestPath, "/api/state?key="); isKeyRead {
			body = strings.ReplaceAll(body, requestedKey, "")
		}
		if leaked := leakedCanaries(body); len(leaked) > 0 {
			t.Errorf("GET %s answered %d with canaries %v: %s", requestPath, code, leaked, body)
		}
		if mustShowPayments && (code != http.StatusOK || !strings.Contains(body, canaryPayments)) {
			t.Errorf("GET %s answered %d without a payments canary: %s", requestPath, code, body)
		}
	}
}

// canaryWatchPrefixes are the watch prefixes the matrix opens, each with the
// payments key whose change ends the read (none for event/).
var canaryWatchPrefixes = map[string]string{
	"desired/": types.KeyDesiredServiceImage(canaryPayments + "-svc"), "effective/": types.KeyEffectiveServiceInstances(canaryPayments + "-svc"),
	"observed/": types.KeyObservedInstanceState(canaryPayments + "-svc-0"), "placement/": types.KeyPlacementInstance(canaryPayments + "-svc-0"),
	"endpoint/": types.KeyEndpoint(canaryPayments+"-svc", canaryPayments+"-svc-0", 8080),
	"intent/":   types.ScanIntentUserServices + canaryPayments + "-svc/instances",
	"network/":  types.KeyNetworkAllocation(canaryPayments + "-svc-0"), "derived/": types.KeyDerivedInstanceImage(canaryPayments + "-svc-0"),
	"event/": "",
}

// clusterEventStreams are the event streams the cluster reader opens as the
// positive control, each with the text of the payments change it must send.
var clusterEventStreams = map[string]string{
	"/api/watch?prefix=event/": `"key":"` + types.PrefixEvent + "/" + canaryPayments + "-event-" + canaryChangeRevision + `"`,
	"/api/events/stream":       `"target":"` + canaryPayments + `-svc-0"`,
}

// assertTeamStreams opens every watch prefix, the event stream and the audit
// follow while the fixtures change, and checks every line they send. The
// cluster reader's event streams, open over the same change, must send the
// payments event (the positive control for event/).
func assertTeamStreams(t *testing.T, serverURL string, clusterReaderURL string, rawStore store.StateStore) {
	t.Helper()
	streamPaths := []string{"/api/events/stream", "/api/audit?follow=true"}
	for watchPrefix := range canaryWatchPrefixes {
		streamPaths = append(streamPaths, "/api/watch?prefix="+watchPrefix)
	}
	streamBodies := make(map[string]<-chan string, len(streamPaths))
	for _, streamPath := range streamPaths {
		streamBodies[streamPath] = readCanaryStream(t, serverURL, streamPath,
			paymentsChangeLine(canaryWatchPrefixes[strings.TrimPrefix(streamPath, "/api/watch?prefix=")]))
	}
	clusterStreamBodies := make(map[string]<-chan string, len(clusterEventStreams))
	for streamPath, paymentsEventText := range clusterEventStreams {
		clusterStreamBodies[streamPath] = readCanaryStream(t, clusterReaderURL, streamPath, lineContaining(paymentsEventText))
	}
	changeCanaryFacts(t, rawStore, canaryChangeRevision)
	for streamPath, paymentsEventText := range clusterEventStreams {
		if body := <-clusterStreamBodies[streamPath]; !strings.Contains(body, paymentsEventText) {
			t.Errorf("stream %s did not send the cluster reader the payments event %s: %s", streamPath, paymentsEventText, body)
		}
	}
	for _, streamPath := range streamPaths {
		body := <-streamBodies[streamPath]
		if leaked := leakedCanaries(body); len(leaked) > 0 {
			t.Errorf("stream %s sent canaries %v: %s", streamPath, leaked, body)
		}
		if lastKey := canaryWatchPrefixes[strings.TrimPrefix(streamPath, "/api/watch?prefix=")]; lastKey != "" && !strings.Contains(body, lastKey) {
			t.Errorf("stream %s did not send the payments change of %s: %s", streamPath, lastKey, body)
		}
	}
}

// paymentsChangeLine returns the stop check for the payments change of
// stopKey (every value written by changeCanaryFacts ends with
// canaryChangeRevision), or nil when the stream has no stop key.
func paymentsChangeLine(stopKey string) func(string) bool {
	if stopKey == "" {
		return nil
	}
	return func(line string) bool {
		return strings.Contains(line, `"key":"`+stopKey+`"`) && strings.Contains(line, canaryChangeRevision+`","revision"`)
	}
}

// lineContaining returns the stop check for a line holding text.
func lineContaining(text string) func(string) bool {
	return func(line string) bool { return strings.Contains(line, text) }
}

// readCanaryStream opens a stream on serverURL and returns a channel that
// receives its body once a line satisfies isStopLine (nil: never), the
// stream ended, or the deadline passed.
func readCanaryStream(t *testing.T, serverURL string, streamPath string, isStopLine func(string) bool) <-chan string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), canaryStreamDeadline)
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+streamPath, nil)
	response, requestError := http.DefaultClient.Do(request)
	bodyChannel := make(chan string, 1)
	if requestError != nil {
		cancel()
		t.Errorf("GET %s: %v", streamPath, requestError)
		bodyChannel <- ""
		return bodyChannel
	}
	go func() {
		defer cancel()
		defer response.Body.Close()
		var body strings.Builder
		fmt.Fprintf(&body, "HTTP %d\n", response.StatusCode)
		lineScanner := bufio.NewScanner(response.Body)
		for lineScanner.Scan() {
			body.WriteString(lineScanner.Text() + "\n")
			if isStopLine != nil && isStopLine(lineScanner.Text()) {
				break
			}
		}
		bodyChannel <- body.String()
	}()
	return bodyChannel
}
