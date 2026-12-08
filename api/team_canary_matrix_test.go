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

// Canary name stems: each tenant's (and the platform's) objects carry one,
// so a leak is recognisable in any body.
const (
	canaryPayments = "cnry-pay"   // canaryPayments must appear on team-visible routes
	canaryFrontend = "cnry-front" // canaryFrontend must never reach the payments reader
	canaryPlatform = "cnry-plat"  // canaryPlatform must never reach the payments reader
)

// canaryReader is the team/payments reader of the matrix.
const canaryReader = "cnry-reader"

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
// succeeds, as with any store role that can read it) and the reader's grant
// of workload.read at team/payments, with the team attribute.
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
// matrix over every route" (design D8). Every route registered in server.go
// is classified; a team/payments reader gets 401/403 from cluster-only
// routes, and no frontend or platform canary from any route or stream, while
// payments canaries appear on the team-visible reads.
func TestTeamReaderCanaryMatrixOverEveryRoute(t *testing.T) {
	_, rawStore, readerHandler := newCanaryServer(t)
	testServer := httptest.NewServer(readerHandler)
	defer testServer.Close()

	for _, route := range collectRegisteredRoutes(t) {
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
	assertTeamVisibleReads(t, testServer.URL)
	assertTeamStreams(t, testServer.URL, rawStore)
}

// canaryRequest sends one request as the reader, bounded by the stream
// deadline, and returns the status and the body read so far.
func canaryRequest(t *testing.T, serverURL string, method string, requestPath string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), canaryStreamDeadline)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, method, serverURL+requestPath, strings.NewReader(`{"service":"probe","name":"probe"}`))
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
// marked true must show a payments canary.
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

// assertTeamStreams opens every watch prefix, the event stream and the audit
// follow while the fixtures change, and checks every line they send.
func assertTeamStreams(t *testing.T, serverURL string, rawStore store.StateStore) {
	t.Helper()
	streamPaths := []string{"/api/events/stream", "/api/audit?follow=true"}
	for watchPrefix := range canaryWatchPrefixes {
		streamPaths = append(streamPaths, "/api/watch?prefix="+watchPrefix)
	}
	streamBodies := make(map[string]<-chan string, len(streamPaths))
	for _, streamPath := range streamPaths {
		streamBodies[streamPath] = readCanaryStream(t, serverURL, streamPath)
	}
	changeCanaryFacts(t, rawStore, canaryChangeRevision)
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

// readCanaryStream opens a stream as the reader and returns a channel that
// receives its body once the payments change of its prefix arrived, the
// stream ended, or the deadline passed.
func readCanaryStream(t *testing.T, serverURL string, streamPath string) <-chan string {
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
	stopKey := canaryWatchPrefixes[strings.TrimPrefix(streamPath, "/api/watch?prefix=")]
	go func() {
		defer cancel()
		defer response.Body.Close()
		var body strings.Builder
		fmt.Fprintf(&body, "HTTP %d\n", response.StatusCode)
		lineScanner := bufio.NewScanner(response.Body)
		for lineScanner.Scan() {
			body.WriteString(lineScanner.Text() + "\n")
			if stopKey != "" && strings.Contains(lineScanner.Text(), `"key":"`+stopKey+`"`) &&
				strings.Contains(lineScanner.Text(), canaryChangeRevision+`","revision"`) {
				break // every value written by changeCanaryFacts ends with canaryChangeRevision
			}
		}
		bodyChannel <- body.String()
	}()
	return bodyChannel
}
