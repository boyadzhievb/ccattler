// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/types"
)

// node_debug_instance_scope_test.go: spec service-ownership, "Exec and logs
// follow the instance's owner" and "The instance checked is the instance the
// agent receives" (M311 D1, D2). Requests go through the API handler to the
// proxy fixture's recording agent; "the agent receives no request" is read
// from the agent's record.

// The M311 instance-debug fixture: node, extra instances and principals.
const (
	debugNodeID        = "worker-1" // debugNodeID is the proxy fixture's node, where the instances are placed.
	platformInstanceID = "admin-c3" // platformInstanceID is an instance of the platform-owned service admin.
	unknownInstanceID  = "ghost-u9" // unknownInstanceID is an ID no fact names.
	teamDebugMember    = "paydev"   // teamDebugMember holds workload.read and workload.exec at team/payments.
	clusterDebugUser   = "opsdev"   // clusterDebugUser holds workload.read and workload.exec at cluster scope.
)

// instanceDebugForbiddenFormat is the one 403 message of every instance
// refusal (design D1): capability, then instance ID.
const instanceDebugForbiddenFormat = "forbidden: %s is not granted for instance %s"

// teamDebugFixture is the proxy fixture seeded with the M296 services and
// instances; owner and attribution lookups go to lookupStore.
type teamDebugFixture struct {
	*debugProxyFixture                // debugProxyFixture is the API server and its recording agent.
	lookupStore        *scriptedStore // lookupStore is the server's serviceOwnerStore; a test fails reads on it.
}

// newTeamDebugFixture seeds checkout (payments), web (frontend), admin
// (platform), their instances on worker-1, a job instance named checkout and
// an unmapped instance, and grants the team member and the cluster user.
func newTeamDebugFixture(t *testing.T) *teamDebugFixture {
	t.Helper()
	proxyFixture := newDebugProxyFixture(t, debugNodeID)
	seedTeamVisibilityFacts(t, proxyFixture.factStore)
	debugFacts := map[string]string{
		types.KeyObservedInstance(platformInstanceID):        "",
		types.KeyObservedInstanceService(platformInstanceID): "admin",
		types.KeyObservedInstanceState(platformInstanceID):   string(types.InstanceRunning),
	}
	for _, instanceID := range []string{checkoutInstanceID, webInstanceID, jobInstanceID, orphanInstanceID, platformInstanceID} {
		debugFacts[types.KeyPlacementInstance(instanceID)] = debugNodeID
	}
	putFacts(t, proxyFixture.factStore, debugFacts)
	lookupStore := newScriptedStore(proxyFixture.factStore)
	proxyFixture.apiServer.SetServiceOwnerStore(lookupStore)
	for _, capability := range []security.Capability{security.CapabilityWorkloadRead, security.CapabilityWorkloadExec} {
		proxyFixture.apiAuthorizer.Grant("user:"+teamDebugMember, capability, security.TeamScope("payments"))
		proxyFixture.apiAuthorizer.Grant("user:"+clusterDebugUser, capability, security.ScopeCluster)
	}
	return &teamDebugFixture{debugProxyFixture: proxyFixture, lookupStore: lookupStore}
}

// debugUser returns the user principal name, member of teamName ("" = none).
func debugUser(name string, teamName string) security.Principal {
	principal := security.Principal{Kind: security.PrincipalKindUser, Name: name}
	if teamName != "" {
		principal.Attributes = []security.Attribute{{Key: "team", Value: teamName}}
	}
	return principal
}

// instanceDebugRequest is one exec or logs request of the tests.
type instanceDebugRequest struct {
	name        string              // name is the sub-case name.
	capability  security.Capability // capability is what the endpoint requires.
	method      string              // method is the HTTP method.
	requestPath string              // requestPath is the path with query.
	requestBody string              // requestBody is the exec body ("" for logs).
}

// execDebugRequestWithBody is an exec request on debugNodeID with a raw body.
func execDebugRequestWithBody(requestBody string) instanceDebugRequest {
	return instanceDebugRequest{name: "exec", capability: security.CapabilityWorkloadExec, method: http.MethodPost,
		requestPath: nodeDebugPathPrefix + debugNodeID + "/exec", requestBody: requestBody}
}

// execDebugRequest is the CLI's exec body for instanceID (hostname).
func execDebugRequest(instanceID string) instanceDebugRequest {
	execBody, _ := json.Marshal(map[string]any{"instance_id": instanceID, "args": []string{"hostname"}})
	return execDebugRequestWithBody(string(execBody))
}

// logsDebugRequest is a logs request for instanceID with each flag
// parameter set to true (follow, previous).
func logsDebugRequest(instanceID string, flagParameters ...string) instanceDebugRequest {
	query := url.Values{"instance": {instanceID}}
	requestName := "logs"
	for _, flagParameter := range flagParameters {
		query.Set(flagParameter, "true")
		requestName += " " + flagParameter + "=true"
	}
	return instanceDebugRequest{name: requestName, capability: security.CapabilityWorkloadRead, method: http.MethodGet,
		requestPath: nodeDebugPathPrefix + debugNodeID + "/logs?" + query.Encode()}
}

// execAndLogsRequests returns the exec and the plain logs request for instanceID.
func execAndLogsRequests(instanceID string) []instanceDebugRequest {
	return []instanceDebugRequest{execDebugRequest(instanceID), logsDebugRequest(instanceID)}
}

// send serves debugRequest as principal and returns the response and the
// requests the agent received meanwhile.
func (fixture *teamDebugFixture) send(principal security.Principal, debugRequest instanceDebugRequest) (*httptest.ResponseRecorder, []recordedAgentRequest) {
	requestsBefore := len(fixture.debugAgent.recordedRequests())
	recorder := fixture.serveAsPrincipal(principal, debugRequest.method, debugRequest.requestPath, debugRequest.requestBody)
	return recorder, fixture.debugAgent.recordedRequests()[requestsBefore:]
}

// requireReachedAgentWith fails unless the request was answered 200 by the
// agent, which received it once, for instanceID.
func requireReachedAgentWith(t *testing.T, debugRequest instanceDebugRequest, recorder *httptest.ResponseRecorder,
	agentRequests []recordedAgentRequest, instanceID string) {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s %s: HTTP %d %s, want 200 from the agent", debugRequest.method, debugRequest.requestPath, recorder.Code, recorder.Body.String())
	}
	if len(agentRequests) != 1 || agentRequests[0].instance != instanceID {
		t.Fatalf("%s %s: agent received %+v, want one request for %s", debugRequest.method, debugRequest.requestPath, agentRequests, instanceID)
	}
	if !strings.Contains(recorder.Body.String(), `"instance":"`+instanceID+`"`) {
		t.Errorf("%s %s: the answer is not the agent's: %s", debugRequest.method, debugRequest.requestPath, recorder.Body.String())
	}
}

// requireStatusWithoutAgentRequest fails unless the answer has wantStatus
// and the agent received nothing.
func requireStatusWithoutAgentRequest(t *testing.T, debugRequest instanceDebugRequest, recorder *httptest.ResponseRecorder,
	agentRequests []recordedAgentRequest, wantStatus int) {
	t.Helper()
	if len(agentRequests) != 0 {
		t.Errorf("%s %s: agent received %+v, want no request", debugRequest.method, debugRequest.requestPath, agentRequests)
	}
	if recorder.Code != wantStatus {
		t.Errorf("%s %s: HTTP %d %s, want %d", debugRequest.method, debugRequest.requestPath, recorder.Code, recorder.Body.String(), wantStatus)
	}
}

// requireRefusedAlike fails unless the answer is 403 with exactly the one
// instance refusal message and the agent received nothing.
func requireRefusedAlike(t *testing.T, debugRequest instanceDebugRequest, recorder *httptest.ResponseRecorder,
	agentRequests []recordedAgentRequest, instanceID string) {
	t.Helper()
	requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, http.StatusForbidden)
	wantMessage := fmt.Sprintf(instanceDebugForbiddenFormat, debugRequest.capability, instanceID)
	if gotMessage := jsonErrorMessage(recorder.Body.Bytes()); gotMessage != wantMessage {
		t.Errorf("%s %s: 403 message %q, want %q", debugRequest.method, debugRequest.requestPath, gotMessage, wantMessage)
	}
}

// jsonErrorMessage returns the "error" field of a writeJSONError body.
func jsonErrorMessage(responseBody []byte) string {
	var errorBody struct {
		Error string `json:"error"` // Error is the message writeJSONError sends.
	}
	_ = json.Unmarshal(responseBody, &errorBody)
	return errorBody.Error
}

// TestTeamMemberExecsAndReadsLogsOfOwnInstance: spec "A team member debugs
// its own instance". Exec, logs, logs follow and logs previous for
// checkout-a1 by a payments member reach the agent for checkout-a1.
func TestTeamMemberExecsAndReadsLogsOfOwnInstance(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	member := debugUser(teamDebugMember, "payments")
	ownInstanceRequests := []instanceDebugRequest{
		execDebugRequest(checkoutInstanceID),
		logsDebugRequest(checkoutInstanceID),
		logsDebugRequest(checkoutInstanceID, "follow"),
		logsDebugRequest(checkoutInstanceID, "previous"),
	}
	for _, debugRequest := range ownInstanceRequests {
		t.Run(debugRequest.name, func(t *testing.T) {
			recorder, agentRequests := fixture.send(member, debugRequest)
			requireReachedAgentWith(t, debugRequest, recorder, agentRequests, checkoutInstanceID)
			for _, flagParameter := range []string{"follow", "previous"} {
				if strings.Contains(debugRequest.name, flagParameter) && !strings.Contains(agentRequests[0].rawQuery, flagParameter+"=true") {
					t.Errorf("agent query %q lost %s=true", agentRequests[0].rawQuery, flagParameter)
				}
			}
		})
	}
}

// TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn: spec "Instances the
// team does not own are refused alike". Another team's, a platform-owned,
// a job, an unmapped and an unknown instance get the same 403 and reach no
// agent; the own-instance exec is the positive control.
func TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	member := debugUser(teamDebugMember, "payments")
	t.Run("positive control: own instance", func(t *testing.T) {
		recorder, agentRequests := fixture.send(member, execDebugRequest(checkoutInstanceID))
		requireReachedAgentWith(t, execDebugRequest(checkoutInstanceID), recorder, agentRequests, checkoutInstanceID)
	})
	refusedInstances := []struct {
		name       string // name is the sub-case name.
		instanceID string // instanceID is the refused instance.
	}{
		{"another team's instance", webInstanceID},
		{"platform-owned instance", platformInstanceID},
		{"job instance named checkout", jobInstanceID},
		{"instance without a mapping", orphanInstanceID},
		{"unknown ID", unknownInstanceID},
	}
	for _, refusedInstance := range refusedInstances {
		for _, debugRequest := range execAndLogsRequests(refusedInstance.instanceID) {
			t.Run(refusedInstance.name+" "+debugRequest.name, func(t *testing.T) {
				recorder, agentRequests := fixture.send(member, debugRequest)
				requireRefusedAlike(t, debugRequest, recorder, agentRequests, refusedInstance.instanceID)
			})
		}
	}
}

// TestOnlyAnExactTeamGrantAllowsInstanceDebug: spec "Only an exact team
// grant counts". workload.exec at team/payments/sub, at node/worker-1, or
// only membership of team payments is refused; exactly team/payments is
// allowed (positive control).
func TestOnlyAnExactTeamGrantAllowsInstanceDebug(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	fixture.apiAuthorizer.Grant("user:exact-team", security.CapabilityWorkloadExec, security.TeamScope("payments"))
	fixture.apiAuthorizer.Grant("user:sub-team", security.CapabilityWorkloadExec, security.Scope(string(security.TeamScope("payments"))+"/sub"))
	fixture.apiAuthorizer.Grant("user:node-scope", security.CapabilityWorkloadExec, security.NodeScope(debugNodeID))
	debugRequest := execDebugRequest(checkoutInstanceID)
	t.Run("positive control: exactly team/payments", func(t *testing.T) {
		recorder, agentRequests := fixture.send(debugUser("exact-team", ""), debugRequest)
		requireReachedAgentWith(t, debugRequest, recorder, agentRequests, checkoutInstanceID)
	})
	for _, refusedUser := range []security.Principal{debugUser("sub-team", ""), debugUser("node-scope", ""), debugUser("member-only", "payments")} {
		t.Run(refusedUser.Name, func(t *testing.T) {
			recorder, agentRequests := fixture.send(refusedUser, debugRequest)
			requireRefusedAlike(t, debugRequest, recorder, agentRequests, checkoutInstanceID)
		})
	}
}

// TestInstanceDebugLookupFailureIsRefused: spec "A failed lookup is
// refused". A failing read of checkout-a1's mapping or checkout's owner
// answers the member's exec and logs with 503, reaching no agent.
func TestInstanceDebugLookupFailureIsRefused(t *testing.T) {
	failingReads := []struct {
		name string // name is the sub-case name.
		key  string // key is the store key whose read fails.
	}{
		{"mapping", types.KeyObservedInstanceService(checkoutInstanceID)},
		{"owner", types.KeyDesiredServiceOwner("checkout")},
	}
	for _, failingRead := range failingReads {
		for _, debugRequest := range execAndLogsRequests(checkoutInstanceID) {
			t.Run(failingRead.name+" "+debugRequest.name, func(t *testing.T) {
				fixture := newTeamDebugFixture(t)
				fixture.lookupStore.failKey(failingRead.key, true)
				recorder, agentRequests := fixture.send(debugUser(teamDebugMember, "payments"), debugRequest)
				requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, http.StatusServiceUnavailable)
			})
		}
	}
}

// TestClusterScopeInstanceDebugIsUnchanged: spec "Cluster scope is
// unchanged". A cluster-scope user reaches a platform-owned and an unmapped
// instance while every mapping read fails: the cluster path makes no lookup.
// Passes on the base too; it guards the cluster path.
func TestClusterScopeInstanceDebugIsUnchanged(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	fixture.lookupStore.failPrefix(types.PrefixObserved+"/instance/", true)
	for _, instanceID := range []string{platformInstanceID, orphanInstanceID} {
		fixture.lookupStore.failKey(types.KeyObservedInstanceService(instanceID), true)
	}
	for _, instanceID := range []string{platformInstanceID, orphanInstanceID} {
		for _, debugRequest := range execAndLogsRequests(instanceID) {
			t.Run(instanceID+" "+debugRequest.name, func(t *testing.T) {
				recorder, agentRequests := fixture.send(debugUser(clusterDebugUser, ""), debugRequest)
				requireReachedAgentWith(t, debugRequest, recorder, agentRequests, instanceID)
			})
		}
	}
}

// TestNodeDebugEndpointsRefuseTeamScope: spec "Node-level endpoints refuse
// team scope". Every capability at team/payments does not open containers,
// images, stats or images/pull. Passes on the base too; it guards that the
// node-level endpoints stay cluster-only.
func TestNodeDebugEndpointsRefuseTeamScope(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	for _, capability := range []security.Capability{security.CapabilityNodeRead, security.CapabilityNodeManage,
		security.CapabilityWorkloadRead, security.CapabilityWorkloadExec} {
		fixture.apiAuthorizer.Grant("user:team-operator", capability, security.TeamScope("payments"))
	}
	nodeLevelRequests := []instanceDebugRequest{
		{name: "containers", method: http.MethodGet, requestPath: nodeDebugPathPrefix + debugNodeID + "/containers"},
		{name: "images", method: http.MethodGet, requestPath: nodeDebugPathPrefix + debugNodeID + "/images"},
		{name: "stats", method: http.MethodGet, requestPath: nodeDebugPathPrefix + debugNodeID + "/stats"},
		{name: "images/pull", method: http.MethodPost, requestPath: nodeDebugPathPrefix + debugNodeID + "/images/pull", requestBody: `{"image":"nginx:1.27"}`},
	}
	for _, debugRequest := range nodeLevelRequests {
		t.Run(debugRequest.name, func(t *testing.T) {
			recorder, agentRequests := fixture.send(debugUser("team-operator", "payments"), debugRequest)
			requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, http.StatusForbidden)
		})
	}
}

// instanceIDValuesInBody returns the values of every top-level key of a
// JSON object body that equals instance_id ignoring case, in order.
func instanceIDValuesInBody(t *testing.T, requestBody string) []string {
	t.Helper()
	bodyDecoder := json.NewDecoder(strings.NewReader(requestBody))
	if openToken, tokenError := bodyDecoder.Token(); tokenError != nil || openToken != json.Delim('{') {
		t.Fatalf("agent body %q is not a JSON object", requestBody)
	}
	var instanceIDValues []string
	for bodyDecoder.More() {
		keyToken, keyError := bodyDecoder.Token()
		var keyValue json.RawMessage
		if keyError != nil || bodyDecoder.Decode(&keyValue) != nil {
			t.Fatalf("agent body %q does not decode", requestBody)
		}
		if keyName, isString := keyToken.(string); isString && strings.EqualFold(keyName, "instance_id") {
			var instanceID string
			_ = json.Unmarshal(keyValue, &instanceID)
			instanceIDValues = append(instanceIDValues, instanceID)
		}
	}
	return instanceIDValues
}

// TestProxyForwardsTheInstanceItChecked: spec "Duplicate and case-variant
// exec keys", "A repeated logs parameter" and "An invalid instance ID"
// (design D2).
func TestProxyForwardsTheInstanceItChecked(t *testing.T) {
	fixture := newTeamDebugFixture(t)
	member := debugUser(teamDebugMember, "payments")
	duplicateKeyBodies := []struct {
		name      string // name is the sub-case name.
		execBody  string // execBody names both instances.
		decodesTo string // decodesTo is the instance encoding/json picks (the last matching key).
	}{
		{"two instance_id keys, checkout-a1 first", `{"instance_id":"checkout-a1","instance_id":"web-b2","args":["hostname"]}`, webInstanceID},
		{"two instance_id keys, web-b2 first", `{"instance_id":"web-b2","instance_id":"checkout-a1","args":["hostname"]}`, checkoutInstanceID},
		{"instance_id then INSTANCE_ID", `{"instance_id":"checkout-a1","INSTANCE_ID":"web-b2","args":["hostname"]}`, webInstanceID},
		{"INSTANCE_ID then instance_id", `{"INSTANCE_ID":"web-b2","instance_id":"checkout-a1","args":["hostname"]}`, checkoutInstanceID},
	}
	for _, duplicateKeyBody := range duplicateKeyBodies {
		t.Run(duplicateKeyBody.name, func(t *testing.T) {
			debugRequest := execDebugRequestWithBody(duplicateKeyBody.execBody)
			recorder, agentRequests := fixture.send(member, debugRequest)
			if len(agentRequests) == 0 {
				if duplicateKeyBody.decodesTo == checkoutInstanceID {
					t.Fatalf("a body that decodes to checkout-a1 must be forwarded: HTTP %d %s", recorder.Code, recorder.Body.String())
				}
				if recorder.Code != http.StatusForbidden && recorder.Code != http.StatusBadRequest {
					t.Fatalf("a body not forwarded must be refused: HTTP %d %s", recorder.Code, recorder.Body.String())
				}
				return
			}
			forwardedBody := agentRequests[0].body
			if strings.Contains(forwardedBody, webInstanceID) || agentRequests[0].instance != checkoutInstanceID {
				t.Fatalf("web-b2 reached the agent: agent body %s, agent instance %q", forwardedBody, agentRequests[0].instance)
			}
			if instanceIDValues := instanceIDValuesInBody(t, forwardedBody); len(instanceIDValues) != 1 || instanceIDValues[0] != checkoutInstanceID {
				t.Fatalf("agent body %s holds instance_id keys %v, want exactly [checkout-a1]", forwardedBody, instanceIDValues)
			}
		})
	}

	t.Run("repeated logs instance parameter", func(t *testing.T) {
		debugRequest := instanceDebugRequest{name: "logs", capability: security.CapabilityWorkloadRead, method: http.MethodGet,
			requestPath: nodeDebugPathPrefix + debugNodeID + "/logs?instance=" + checkoutInstanceID + "&instance=" + webInstanceID}
		recorder, agentRequests := fixture.send(member, debugRequest)
		requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, http.StatusBadRequest)
	})

	invalidInstanceIDs := map[string]string{"empty": "", "dot-dot": "../x", "slash": "a/b", "leading dash": "-x"}
	for _, caller := range []security.Principal{member, debugUser(clusterDebugUser, "")} {
		for idLabel, invalidInstanceID := range invalidInstanceIDs {
			for _, debugRequest := range execAndLogsRequests(invalidInstanceID) {
				t.Run(fmt.Sprintf("invalid ID %s, %s by %s", idLabel, debugRequest.name, caller.Name), func(t *testing.T) {
					recorder, agentRequests := fixture.send(caller, debugRequest)
					requireStatusWithoutAgentRequest(t, debugRequest, recorder, agentRequests, http.StatusBadRequest)
				})
			}
		}
	}
}
