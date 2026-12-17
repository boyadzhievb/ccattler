// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// inProcessDeliveryClient adapts the real server-side SecretDeliveryService to
// the agent's SecretDeliveryClient, so a test runs the production
// authorization checks without HTTP or mTLS.
type inProcessDeliveryClient struct {
	nodeID          string                          // nodeID is the calling node (the certificate CN in production).
	deliveryService *security.SecretDeliveryService // deliveryService is the production delivery service.
}

// FetchInstanceSecrets calls the delivery service and maps a refusal to the
// same SecretDeliveryError the HTTP client returns for 403.
func (deliveryClient *inProcessDeliveryClient) FetchInstanceSecrets(ctx context.Context, instanceID string) (map[string][]byte, error) {
	delivered, deliveryError := deliveryClient.deliveryService.DeliverInstanceSecrets(ctx, deliveryClient.nodeID, instanceID)
	if deliveryError != nil {
		return nil, &SecretDeliveryError{Reason: SecretWaitNotAuthorized, Detail: deliveryError.Error()}
	}
	return delivered.Secrets, nil
}

// newRealDeliveryTestAgent returns an agent on node "test-node" whose secret
// delivery goes through the production SecretDeliveryService (role-bound
// store), with service "web" (legacy secret API on) granted secret db-password.
func newRealDeliveryTestAgent(testContext *testing.T) (*Agent, *SecretMaterialStore, *specRecordingRuntime, store.StateStore) {
	testContext.Helper()
	ctx := context.Background()
	rawStore := store.NewMemoryStore()
	masterKey, keyError := security.GenerateMasterKey()
	if keyError != nil {
		testContext.Fatal(keyError)
	}
	secretStore, secretStoreError := security.NewSecretStoreWithMasterKey(rawStore, masterKey)
	if secretStoreError != nil {
		testContext.Fatal(secretStoreError)
	}
	if putError := secretStore.PutSecret(ctx, "db-password", []byte("s3cret")); putError != nil {
		testContext.Fatal(putError)
	}
	rbacAuthorizer := security.NewRBACAuthorizer()
	for _, builtinRole := range security.BuiltinRoles() {
		rbacAuthorizer.AddRole(builtinRole)
	}
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: security.SecretDeliveryPrincipal, RoleName: "secret-delivery"})
	deliveryStore := security.NewAuthorizedStore(rawStore, rbacAuthorizer, nil)
	deliveryStore.SetServicePrincipal(security.SecretDeliveryPrincipal)
	deliveryService := security.NewSecretDeliveryService(deliveryStore, secretStore, security.NewInMemoryAuditLog(10))

	for factKey, factValue := range map[string]string{
		security.EnrolledNodePrefix + "test-node":           "{}",
		types.KeyObservedNodeState("test-node"):             string(types.NodeAlive),
		types.KeyDesiredService("web"):                      "",
		types.KeyDesiredServiceImage("web"):                 "nginx:1.27",
		types.KeyDesiredServiceSecret("web", "db-password"): "/run/secrets/db-password",
		types.KeyDesiredServiceLegacySecretAPI("web"):       "true",
	} {
		_, _ = rawStore.Put(ctx, factKey, []byte(factValue))
	}

	recordingRuntime := newSpecRecordingRuntime()
	materialStore := NewSecretMaterialStore(testContext.TempDir())
	nodeAgent := New("test-node", rawStore, recordingRuntime)
	nodeAgent.SetSecretDelivery(&inProcessDeliveryClient{nodeID: "test-node", deliveryService: deliveryService}, materialStore)
	return nodeAgent, materialStore, recordingRuntime, rawStore
}

// placeTestInstance writes the facts the instance or job controller writes for
// an instance of service (or job) ownerName placed on test-node.
func placeTestInstance(ctx context.Context, rawStore store.StateStore, instanceID string, ownerName string, isJob bool) {
	_, _ = rawStore.Put(ctx, types.KeyPlacementInstance(instanceID), []byte("test-node"))
	_, _ = rawStore.Put(ctx, types.KeyObservedInstanceService(instanceID), []byte(ownerName))
	if isJob {
		_, _ = rawStore.Put(ctx, types.KeyDerivedJobInstanceOwner(instanceID), []byte(ownerName))
	}
}

// TestLegacySecretAPIRefusesJobNamedLikeService checks the M210 review claim
// that a job named like a legacy-secret-API service still reads that service's
// secrets through the agent's per-instance API. A real instance of "web" is the
// positive control; the job instance gets no material and every read is 403,
// even with a token registered for it directly.
func TestLegacySecretAPIRefusesJobNamedLikeService(testContext *testing.T) {
	ctx := context.Background()
	nodeAgent, materialStore, recordingRuntime, rawStore := newRealDeliveryTestAgent(testContext)
	secretAPIServer, baseURL, cancel := startTestSecretAPIServer(testContext, materialStore, rawStore)
	defer cancel()
	nodeAgent.SetSecretAPIServer(secretAPIServer)

	placeTestInstance(ctx, rawStore, "web-svc-1", "web", false)
	nodeAgent.reconcileDesiredInstance(ctx, placedInstanceInfo{id: "web-svc-1", service: "web"})
	serviceSpec, serviceStarted := recordingRuntime.startedSpec("web-svc-1")
	if !serviceStarted || serviceSpec.Env["CCA_SECRET_TOKEN"] == "" {
		testContext.Fatalf("control: service instance started=%v env=%v", serviceStarted, serviceSpec.Env)
	}
	if statusCode, responseBody := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password?raw=true", serviceSpec.Env["CCA_SECRET_TOKEN"]); statusCode != http.StatusOK || string(responseBody) != "s3cret" {
		testContext.Fatalf("control: service instance read status %d body %q", statusCode, responseBody)
	}

	placeTestInstance(ctx, rawStore, "web-job-1", "web", true)
	nodeAgent.reconcileDesiredInstance(ctx, placedInstanceInfo{id: "web-job-1", service: "web"})
	if _, hasMaterial := materialStore.ReadInstanceSecrets("web-job-1"); hasMaterial {
		testContext.Fatal("job instance received secret material")
	}
	if jobSpec, jobStarted := recordingRuntime.startedSpec("web-job-1"); jobStarted {
		if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password", jobSpec.Env["CCA_SECRET_TOKEN"]); statusCode != http.StatusForbidden {
			testContext.Fatalf("job instance token read status %d, want 403", statusCode)
		}
	}
	directJobToken, registerError := secretAPIServer.RegisterInstanceToken("web-job-1", "web")
	if registerError != nil {
		testContext.Fatal(registerError)
	}
	if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password", directJobToken); statusCode != http.StatusForbidden {
		testContext.Fatalf("job instance with a direct token: status %d, want 403", statusCode)
	}
}

// specRecordingRuntime wraps the simulator and records every started spec so
// tests can inspect env vars and mounts.
type specRecordingRuntime struct {
	*runtime.SimulatorRuntime
	mutex        sync.Mutex              // mutex guards startedSpecs.
	startedSpecs map[string]runtime.Spec // startedSpecs maps instance ID to its last started spec.
}

// newSpecRecordingRuntime returns a recording wrapper around a new simulator.
func newSpecRecordingRuntime() *specRecordingRuntime {
	return &specRecordingRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(), startedSpecs: make(map[string]runtime.Spec)}
}

// Start records the spec, then delegates to the simulator.
func (recordingRuntime *specRecordingRuntime) Start(ctx context.Context, spec runtime.Spec) error {
	recordingRuntime.mutex.Lock()
	recordingRuntime.startedSpecs[spec.ID] = spec
	recordingRuntime.mutex.Unlock()
	return recordingRuntime.SimulatorRuntime.Start(ctx, spec)
}

// startedSpec returns the last spec started for the instance.
func (recordingRuntime *specRecordingRuntime) startedSpec(instanceID string) (runtime.Spec, bool) {
	recordingRuntime.mutex.Lock()
	defer recordingRuntime.mutex.Unlock()
	spec, started := recordingRuntime.startedSpecs[instanceID]
	return spec, started
}

// startTestSecretAPIServer creates a SecretAPIServer on a random port backed
// by materialStore and returns it with its base URL and a cancel function.
func startTestSecretAPIServer(testContext *testing.T, materialStore *SecretMaterialStore, grantStore store.StateStore) (*SecretAPIServer, string, context.CancelFunc) {
	testContext.Helper()
	listener, listenError := net.Listen("tcp", "127.0.0.1:0")
	if listenError != nil {
		testContext.Fatal(listenError)
	}
	listenAddress := listener.Addr().String()
	_ = listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	secretAPIServer := NewSecretAPIServer("test-node", listenAddress, materialStore, grantStore)
	go func() {
		_ = secretAPIServer.Start(ctx)
	}()
	time.Sleep(50 * time.Millisecond)
	return secretAPIServer, "http://" + listenAddress, cancel
}

// getWithBearerToken performs GET url with the bearer token and returns status and body.
func getWithBearerToken(testContext *testing.T, requestURL string, bearerToken string) (int, []byte) {
	testContext.Helper()
	request, _ := http.NewRequest(http.MethodGet, requestURL, nil)
	request.Header.Set("Authorization", "Bearer "+bearerToken)
	response, requestError := http.DefaultClient.Do(request)
	if requestError != nil {
		testContext.Fatal(requestError)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, _ := io.ReadAll(response.Body)
	return response.StatusCode, responseBody
}

func TestSecretAPIServerRegistersAndRevokesTokens(testContext *testing.T) {
	secretAPIServer := NewSecretAPIServer("test-node", "127.0.0.1:0", NewSecretMaterialStore(testContext.TempDir()), nil)
	tokenHex, registerError := secretAPIServer.RegisterInstanceToken("instance-1", "web")
	if registerError != nil {
		testContext.Fatal(registerError)
	}
	if len(tokenHex) != secretTokenLength*2 {
		testContext.Fatalf("expected %d hex chars, got %d", secretTokenLength*2, len(tokenHex))
	}
	secretAPIServer.RevokeInstanceToken("instance-1")
	secretAPIServer.tokenMutex.RLock()
	_, existsAfterRevoke := secretAPIServer.instanceTokens[tokenHex]
	secretAPIServer.tokenMutex.RUnlock()
	if existsAfterRevoke {
		testContext.Fatal("token still present after revocation")
	}
}

func TestSecretAPIServerServesOnlyDeliveredMaterial(testContext *testing.T) {
	materialStore := NewSecretMaterialStore(testContext.TempDir())
	if writeError := materialStore.WriteInstanceSecrets("inst-1", map[string][]byte{"db-password": []byte("s3cret"), "api-key": []byte("k")}); writeError != nil {
		testContext.Fatal(writeError)
	}
	grantStore := store.NewMemoryStore()
	for _, grantedName := range []string{"db-password", "api-key"} {
		_, _ = grantStore.Put(context.Background(), types.KeyDesiredServiceSecret("web", grantedName), []byte(""))
	}
	secretAPIServer, baseURL, cancel := startTestSecretAPIServer(testContext, materialStore, grantStore)
	defer cancel()
	instanceToken, _ := secretAPIServer.RegisterInstanceToken("inst-1", "web")
	otherToken, _ := secretAPIServer.RegisterInstanceToken("inst-2", "web")

	if statusCode, responseBody := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password?raw=true", instanceToken); statusCode != http.StatusOK || string(responseBody) != "s3cret" {
		testContext.Fatalf("delivered secret: status %d body %q", statusCode, responseBody)
	}
	if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/not-delivered", instanceToken); statusCode != http.StatusForbidden {
		testContext.Fatalf("undelivered secret: status %d, want 403", statusCode)
	}
	if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password", otherToken); statusCode != http.StatusForbidden {
		testContext.Fatalf("other instance's secret: status %d, want 403", statusCode)
	}
	_ = grantStore.Delete(context.Background(), types.KeyDesiredServiceSecret("web", "api-key"))
	if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/api-key", instanceToken); statusCode != http.StatusForbidden {
		testContext.Fatalf("revoked grant: status %d, want 403", statusCode)
	}
	if statusCode, _ := getWithBearerToken(testContext, baseURL+"/v1/secrets/db-password", "invalid"); statusCode != http.StatusUnauthorized {
		testContext.Fatalf("invalid token: status %d, want 401", statusCode)
	}
	statusCode, responseBody := getWithBearerToken(testContext, baseURL+"/v1/secrets", instanceToken)
	var listResponse secretListResponse
	_ = json.Unmarshal(responseBody, &listResponse)
	if statusCode != http.StatusOK || len(listResponse.Secrets) != 1 || listResponse.Secrets[0] != "db-password" {
		testContext.Fatalf("list: status %d, %+v", statusCode, listResponse)
	}
}

// newLegacySecretAPITestAgent returns an agent with fake delivery, a secret API
// server and a service "web" with one granted secret.
func newLegacySecretAPITestAgent(testContext *testing.T) (*Agent, *SecretAPIServer, *specRecordingRuntime, store.StateStore) {
	memoryStore := store.NewMemoryStore()
	recordingRuntime := newSpecRecordingRuntime()
	ctx := context.Background()
	materialStore := NewSecretMaterialStore(testContext.TempDir())
	nodeAgent := New("test-node", memoryStore, recordingRuntime)
	nodeAgent.SetSecretDelivery(&fakeSecretDeliveryClient{secretValues: map[string][]byte{"db-password": []byte("s3cret")}}, materialStore)
	secretAPIServer := NewSecretAPIServer("test-node", "127.0.0.1:0", materialStore, memoryStore)
	nodeAgent.SetSecretAPIServer(secretAPIServer)
	_, _ = memoryStore.Put(ctx, types.KeyDesiredServiceImage("web"), []byte("nginx:1.27"))
	_, _ = memoryStore.Put(ctx, types.KeyDesiredServiceSecret("web", "db-password"), []byte("/run/secrets/db-password"))
	return nodeAgent, secretAPIServer, recordingRuntime, memoryStore
}

func TestLegacySecretAPITokenOnlyWithOptIn(testContext *testing.T) {
	nodeAgent, secretAPIServer, recordingRuntime, memoryStore := newLegacySecretAPITestAgent(testContext)
	ctx := context.Background()

	nodeAgent.reconcileDesiredInstance(ctx, placedInstanceInfo{id: "inst-001", service: "web"})
	defaultSpec, started := recordingRuntime.startedSpec("inst-001")
	if !started || defaultSpec.Env["CCA_SECRET_TOKEN"] != "" || len(defaultSpec.SecretMounts) == 0 {
		testContext.Fatalf("without opt-in: started=%v env=%v mounts=%v", started, defaultSpec.Env, defaultSpec.SecretMounts)
	}

	_, _ = memoryStore.Put(ctx, types.KeyDesiredServiceLegacySecretAPI("web"), []byte("true"))
	nodeAgent.reconcileDesiredInstance(ctx, placedInstanceInfo{id: "inst-002", service: "web"})
	legacySpec, _ := recordingRuntime.startedSpec("inst-002")
	if legacySpec.Env["CCA_SECRET_TOKEN"] == "" || legacySpec.Env["CCA_SECRET_URL"] == "" {
		testContext.Fatalf("with opt-in: expected secret API env, got %v", legacySpec.Env)
	}

	nodeAgent.cleanupUndesiredInstance(ctx, "inst-002", cycleView{})
	secretAPIServer.tokenMutex.RLock()
	tokensAfter := len(secretAPIServer.instanceTokens)
	secretAPIServer.tokenMutex.RUnlock()
	if tokensAfter != 0 {
		testContext.Fatalf("expected 0 tokens after cleanup, got %d", tokensAfter)
	}
}
