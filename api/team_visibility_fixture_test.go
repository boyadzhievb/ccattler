// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// team_visibility_fixture_test.go holds the M296 fixture: an API server wired
// like production (audited fact store, raw store for lookups, watch
// multiplexer), seeded with three services, their instances, a job instance
// named like a service, an instance without a mapping and facts that belong
// to no service.

// errInjectedStoreFailure is the error a scriptedStore returns for a read or
// write the test chose to fail.
var errInjectedStoreFailure = errors.New("injected store failure")

// The readers of the M296 tests: workload.read at team/payments, at
// team/frontend and at cluster scope.
const (
	paymentsReader = "pat"
	frontendReader = "fran"
	clusterReader  = "clara"
)

// The instances of the fixture.
const (
	checkoutInstanceID = "checkout-a1" // checkoutInstanceID is a service instance of checkout (owner payments)
	webInstanceID      = "web-b2"      // webInstanceID is a service instance of web (owner frontend)
	jobInstanceID      = "checkout-j1" // jobInstanceID is the instance of a job named checkout
	orphanInstanceID   = "orphan-o1"   // orphanInstanceID has no service mapping
	fixtureNodeID      = "node-1"      // fixtureNodeID is the node every instance is placed on
)

// scriptedStore wraps a store and fails or watches it as a test scripts:
// chosen Gets, scans, compares and deletes fail; a hook runs after a chosen
// scan; and missed-event signals can be injected into its watches.
type scriptedStore struct {
	store.StateStore                         // StateStore is the store every call goes to
	mutex            sync.Mutex              // mutex guards the fields below
	failingKeys      map[string]bool         // failingKeys fail on Get, in a compare and in a delete
	failingPrefixes  map[string]bool         // failingPrefixes fail on Scan and ScanWithRevision
	afterScanHooks   map[string]func()       // afterScanHooks run once after a scan of their prefix
	injectChannels   []chan struct{}         // injectChannels reach every watch relay opened so far
	watchedPrefixes  []string                // watchedPrefixes are the prefixes Watch was called with
	startRevisions   []int64                 // startRevisions are the StartRevision of each Watch call
	watchContexts    []context.Context       // watchContexts are the contexts of each Watch call (M298 D5)
	compareCallCount int                     // compareCallCount counts compare-only transactions
	scannedPrefixes  map[string]int          // scannedPrefixes counts scans per prefix
	deleteCallKeys   []string                // deleteCallKeys lists keys passed to Delete
	transactionCalls []scriptedTransactionOp // transactionCalls lists the write transactions
}

// scriptedTransactionOp is one write transaction a scriptedStore saw.
type scriptedTransactionOp struct {
	compares   []store.Compare // compares are the transaction's guards
	operations []store.Op      // operations are its success branch
}

// newScriptedStore wraps innerStore with nothing scripted.
func newScriptedStore(innerStore store.StateStore) *scriptedStore {
	return &scriptedStore{StateStore: innerStore, failingKeys: make(map[string]bool), failingPrefixes: make(map[string]bool),
		afterScanHooks: make(map[string]func()), scannedPrefixes: make(map[string]int)}
}

// failKey makes Get, compares and deletes of key fail (or work again).
func (scripted *scriptedStore) failKey(key string, failing bool) {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	scripted.failingKeys[key] = failing
}

// failPrefix makes scans of prefix fail (or work again).
func (scripted *scriptedStore) failPrefix(prefix string, failing bool) {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	scripted.failingPrefixes[prefix] = failing
}

// runAfterScan runs hook once, right after the next scan of prefix.
func (scripted *scriptedStore) runAfterScan(prefix string, hook func()) {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	scripted.afterScanHooks[prefix] = hook
}

// isKeyFailing reports whether key is scripted to fail.
func (scripted *scriptedStore) isKeyFailing(key string) bool {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	return scripted.failingKeys[key]
}

// afterScan counts the scan, fails it when scripted and runs its hook once.
func (scripted *scriptedStore) afterScan(prefix string) error {
	scripted.mutex.Lock()
	scripted.scannedPrefixes[prefix]++
	failing := scripted.failingPrefixes[prefix]
	hook := scripted.afterScanHooks[prefix]
	delete(scripted.afterScanHooks, prefix)
	scripted.mutex.Unlock()
	if hook != nil {
		hook()
	}
	if failing {
		return errInjectedStoreFailure
	}
	return nil
}

// Get fails for a scripted key.
func (scripted *scriptedStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if scripted.isKeyFailing(key) {
		return nil, errInjectedStoreFailure
	}
	return scripted.StateStore.Get(ctx, key)
}

// Scan fails for a scripted prefix and runs its hook.
func (scripted *scriptedStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	facts, scanError := scripted.StateStore.Scan(ctx, prefix)
	if hookError := scripted.afterScan(prefix); hookError != nil {
		return nil, hookError
	}
	return facts, scanError
}

// ScanWithRevision fails for a scripted prefix and runs its hook.
func (scripted *scriptedStore) ScanWithRevision(ctx context.Context, prefix string) (*store.ScanResult, error) {
	scanResult, scanError := scripted.StateStore.ScanWithRevision(ctx, prefix)
	if hookError := scripted.afterScan(prefix); hookError != nil {
		return nil, hookError
	}
	return scanResult, scanError
}

// Delete fails for a scripted key.
func (scripted *scriptedStore) Delete(ctx context.Context, key string) error {
	scripted.mutex.Lock()
	scripted.deleteCallKeys = append(scripted.deleteCallKeys, key)
	scripted.mutex.Unlock()
	if scripted.isKeyFailing(key) {
		return errInjectedStoreFailure
	}
	return scripted.StateStore.Delete(ctx, key)
}

// Transaction fails, without applying anything, when a compare or an
// operation names a scripted key.
func (scripted *scriptedStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	scripted.mutex.Lock()
	if len(onSuccess) == 0 && len(onFailure) == 0 {
		scripted.compareCallCount++
	} else {
		scripted.transactionCalls = append(scripted.transactionCalls, scriptedTransactionOp{compares: compares, operations: onSuccess})
	}
	scripted.mutex.Unlock()
	for _, compare := range compares {
		if scripted.isKeyFailing(compare.Key) {
			return false, errInjectedStoreFailure
		}
	}
	for _, operation := range onSuccess {
		if scripted.isKeyFailing(operation.Key) {
			return false, errInjectedStoreFailure
		}
	}
	return scripted.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// Watch relays the store watch so injectMissedEvent can add an overflow
// signal after every event already sent to it.
func (scripted *scriptedStore) Watch(ctx context.Context, key string, options store.WatchOption) (<-chan store.Event, error) {
	innerChannel, watchError := scripted.StateStore.Watch(ctx, key, options)
	if watchError != nil {
		return nil, watchError
	}
	injectChannel := make(chan struct{}, 1)
	scripted.mutex.Lock()
	scripted.injectChannels = append(scripted.injectChannels, injectChannel)
	scripted.watchedPrefixes = append(scripted.watchedPrefixes, key)
	scripted.startRevisions = append(scripted.startRevisions, options.StartRevision)
	scripted.watchContexts = append(scripted.watchContexts, ctx)
	scripted.mutex.Unlock()
	relayChannel := make(chan store.Event, 4*defaultWatchSubscriberBuffer)
	go relayScriptedWatch(innerChannel, relayChannel, injectChannel)
	return relayChannel, nil
}

// relayScriptedWatch forwards innerChannel to relayChannel; on an inject
// request it first forwards every event already buffered, then an overflow.
func relayScriptedWatch(innerChannel <-chan store.Event, relayChannel chan<- store.Event, injectChannel <-chan struct{}) {
	defer close(relayChannel)
	for {
		select {
		case event, open := <-innerChannel:
			if !open {
				return
			}
			relayChannel <- event
		case <-injectChannel:
			for drained := false; !drained; {
				select {
				case event, open := <-innerChannel:
					if !open {
						return
					}
					relayChannel <- event
				default:
					drained = true
				}
			}
			relayChannel <- store.Event{Type: store.EventOverflow}
		}
	}
}

// injectMissedEvent sends an overflow signal into every watch opened so far,
// after the events already committed.
func (scripted *scriptedStore) injectMissedEvent() {
	scripted.mutex.Lock()
	defer scripted.mutex.Unlock()
	for _, injectChannel := range scripted.injectChannels {
		select {
		case injectChannel <- struct{}{}:
		default:
		}
	}
}

// teamVisibilityServer is the production-wired M296 fixture.
type teamVisibilityServer struct {
	apiServer     *Server                       // apiServer is the server under test
	apiAuthorizer *security.APIAuthorizer       // apiAuthorizer holds the readers' grants
	rawStore      store.StateStore              // rawStore is the memory store under everything
	lookupStore   *scriptedStore                // lookupStore is the server's unaudited owner and attribution store
	auditLog      *security.StoreBackedAuditLog // auditLog records the audited store's reads
}

// newTeamVisibilityServer wires an API server like configureAndStartAPIServer
// over seeded facts, with the payments, frontend and cluster readers granted.
func newTeamVisibilityServer(t *testing.T) *teamVisibilityServer {
	t.Helper()
	rawStore := store.NewMemoryStore()
	t.Cleanup(func() { rawStore.Close() })
	seedTeamVisibilityFacts(t, rawStore)
	return wireTeamVisibilityServer(rawStore, rawStore)
}

// wireTeamVisibilityServer builds the production wiring: the fact store is an
// AuthorizedStore over factInnerStore with a store-backed audit log; lookups
// go to a scriptedStore over rawStore; audit and multiplexer use rawStore.
func wireTeamVisibilityServer(rawStore store.StateStore, factInnerStore store.StateStore) *teamVisibilityServer {
	rbacAuthorizer := security.NewRBACAuthorizer()
	for _, builtinRole := range security.BuiltinRoles() {
		rbacAuthorizer.AddRole(builtinRole)
	}
	rbacAuthorizer.BindRole(security.RoleBinding{Principal: security.APIServerPrincipal, RoleName: "api-server"})
	auditLog := security.NewStoreBackedAuditLog(rawStore, auditedServerMaxEntries)
	authorizedStore := security.NewAuthorizedStore(factInnerStore, rbacAuthorizer, auditLog)
	authorizedStore.SetServicePrincipal(security.APIServerPrincipal)
	lookupStore := newScriptedStore(rawStore)

	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:"+paymentsReader, security.CapabilityWorkloadRead, security.TeamScope("payments"))
	apiAuthorizer.Grant("user:"+frontendReader, security.CapabilityWorkloadRead, security.TeamScope("frontend"))
	apiAuthorizer.Grant("user:"+clusterReader, security.CapabilityWorkloadRead, security.ScopeCluster)
	apiServer := NewServer(authorizedStore)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	apiServer.SetServiceOwnerStore(lookupStore)
	apiServer.SetAuditStore(rawStore)
	apiServer.SetWatchMultiplexer(NewWatchMultiplexer(rawStore))
	return &teamVisibilityServer{apiServer: apiServer, apiAuthorizer: apiAuthorizer, rawStore: rawStore, lookupStore: lookupStore, auditLog: auditLog}
}

// fixtureServiceOwners are the fixture's services and owners ("" = none).
var fixtureServiceOwners = map[string]string{"checkout": "payments", "web": "frontend", "admin": ""}

// serviceFamilyKeys returns one key of each service-keyed family for serviceName.
func serviceFamilyKeys(serviceName string) []string {
	return []string{
		types.KeyDesiredServiceImage(serviceName),
		types.KeyEffectiveServiceInstances(serviceName),
		types.KeyObservedServiceLastRequestTime(serviceName),
		types.KeyEndpoint(serviceName, serviceName+"-e1", 8080),
		types.KeyIntentUserServiceInstances(serviceName),
		types.KeyIntentAutoscalerServiceInstances(serviceName),
		types.KeyNetworkVIPService(serviceName),
		types.KeyNetworkVIPServicePort(serviceName),
		types.KeyDerivedServiceRolloutState(serviceName),
	}
}

// instanceFamilyKeys returns one key of each instance-keyed family for
// instanceID, its mapping included.
func instanceFamilyKeys(instanceID string) []string {
	return []string{
		types.KeyObservedInstance(instanceID),
		types.KeyObservedInstanceService(instanceID),
		types.KeyObservedInstanceState(instanceID),
		types.KeyPlacementInstance(instanceID),
		types.KeyPlacementNodeInstance(fixtureNodeID, instanceID),
		types.KeyDerivedInstanceInitPhase(instanceID),
		types.KeyNetworkAllocation(instanceID),
		types.KeyObservedInstanceCPU(instanceID),
	}
}

// unattributedFamilyKeys are facts that belong to no service, by the
// prefix a team reader scans and watches them under.
var unattributedFamilyKeys = map[string]string{
	types.ScanObservedNodes:             types.KeyObservedNodeState(fixtureNodeID),
	types.PrefixEvent + "/":             types.PrefixEvent + "/evt-0001",
	types.ScanDesiredRoutes:             types.KeyDesiredRoute("shop"),
	types.ScanDesiredVolumes:            types.KeyDesiredVolume("data"),
	types.PrefixDesired + "/job/":       types.KeyDesiredJob("checkout"),
	types.PrefixDesiredTenant:           types.KeyDesiredTenant("payments"),
	types.PrefixObserved + "/cloud/":    types.KeyObservedCloudLoadBalancerAddress("checkout"),
	types.PrefixDerived + "/scheduler/": types.KeyDerivedSchedulerUnplacedReason(checkoutInstanceID),
	types.ScanNetworkNodeSubnets:        types.KeyNetworkNodeSubnet(fixtureNodeID),
	types.ScanNetworkDNS:                types.KeyNetworkDNSInstance(checkoutInstanceID),
}

// seedTeamVisibilityFacts writes the fixture's facts.
func seedTeamVisibilityFacts(t *testing.T, rawStore store.StateStore) {
	t.Helper()
	seedFacts := make(map[string]string)
	for serviceName, ownerTenant := range fixtureServiceOwners {
		seedFacts[types.KeyDesiredService(serviceName)] = ""
		if ownerTenant != "" {
			seedFacts[types.KeyDesiredServiceOwner(serviceName)] = ownerTenant
		}
		for _, familyKey := range serviceFamilyKeys(serviceName) {
			seedFacts[familyKey] = "1"
		}
	}
	for instanceID, serviceName := range map[string]string{checkoutInstanceID: "checkout", webInstanceID: "web", jobInstanceID: "checkout", orphanInstanceID: ""} {
		for _, familyKey := range instanceFamilyKeys(instanceID) {
			seedFacts[familyKey] = "1"
		}
		seedFacts[types.KeyObservedInstance(instanceID)] = ""
		seedFacts[types.KeyObservedInstanceState(instanceID)] = string(types.InstanceRunning)
		seedFacts[types.KeyPlacementInstance(instanceID)] = fixtureNodeID
		seedFacts[types.KeyObservedInstanceService(instanceID)] = serviceName
		if serviceName == "" {
			delete(seedFacts, types.KeyObservedInstanceService(instanceID))
		}
	}
	seedFacts[types.KeyDerivedJobInstanceOwner(jobInstanceID)] = "checkout"
	for _, unattributedKey := range unattributedFamilyKeys {
		seedFacts[unattributedKey] = "1"
	}
	seedFacts[types.KeyObservedNode(fixtureNodeID)+"/images"] = "nginx:1.28"
	putFacts(t, rawStore, seedFacts)
}

// putFacts writes every key and value, failing the test on an error.
func putFacts(t *testing.T, factStore store.StateStore, facts map[string]string) {
	t.Helper()
	for factKey, factValue := range facts {
		if _, putError := factStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
}

// readerPrincipal returns the user principal of a reader name.
func readerPrincipal(readerName string) security.Principal {
	return security.Principal{Kind: security.PrincipalKindUser, Name: readerName}
}

// readStateKeys reads /api/state?prefix= as readerName and returns the HTTP
// status and the returned keys, sorted.
func readStateKeys(t *testing.T, apiServer *Server, readerName string, prefix string) (int, []string) {
	t.Helper()
	response := httptest.NewRecorder()
	principalHandler(apiServer, readerPrincipal(readerName)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/state?prefix="+prefix, nil))
	var facts []factResponse
	_ = json.Unmarshal(response.Body.Bytes(), &facts)
	var returnedKeys []string
	for _, fact := range facts {
		returnedKeys = append(returnedKeys, fact.Key)
	}
	slices.Sort(returnedKeys)
	return response.Code, returnedKeys
}

// readStateKeyCode reads /api/state?key= as readerName and returns the HTTP status.
func readStateKeyCode(apiServer *Server, readerName string, factKey string) int {
	response := httptest.NewRecorder()
	principalHandler(apiServer, readerPrincipal(readerName)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/state?key="+factKey, nil))
	return response.Code
}

// keysUnder returns, sorted, the keys of candidateKeys that start with prefix.
func keysUnder(prefix string, candidateKeys ...[]string) []string {
	var matchingKeys []string
	for _, keyList := range candidateKeys {
		for _, candidateKey := range keyList {
			if strings.HasPrefix(candidateKey, prefix) && !slices.Contains(matchingKeys, candidateKey) {
				matchingKeys = append(matchingKeys, candidateKey)
			}
		}
	}
	slices.Sort(matchingKeys)
	return matchingKeys
}

// sseWatchEvent is one event of a watch stream: a fact event or the close frame.
type sseWatchEvent struct {
	Type        string // Type is "put", "delete" or "closed"
	Key         string // Key is the fact key
	Value       string // Value is the fact value
	CloseReason string // CloseReason is the close frame's reason
}

// openWatchStream opens /api/watch?prefix= as readerName and returns the
// HTTP status and a channel of its events, closed at the end of the stream.
func openWatchStream(t *testing.T, ctx context.Context, apiServer *Server, readerName string, prefix string) (int, <-chan sseWatchEvent) {
	t.Helper()
	testServer := httptest.NewServer(principalHandler(apiServer, readerPrincipal(readerName)))
	t.Cleanup(testServer.Close)
	watchRequest, _ := http.NewRequestWithContext(ctx, http.MethodGet, testServer.URL+"/api/watch?prefix="+prefix, nil)
	watchResponse, watchError := http.DefaultClient.Do(watchRequest)
	if watchError != nil {
		t.Fatal(watchError)
	}
	events := make(chan sseWatchEvent, auditedServerMaxEntries)
	go func() {
		defer watchResponse.Body.Close()
		defer close(events)
		eventScanner := bufio.NewScanner(watchResponse.Body)
		closeFramePending := false
		for eventScanner.Scan() {
			line := eventScanner.Text()
			if line == "event: closed" {
				closeFramePending = true
				continue
			}
			eventData, isData := strings.CutPrefix(line, "data: ")
			if !isData {
				continue
			}
			var decoded struct {
				Type   string `json:"type"`   // the event type
				Key    string `json:"key"`    // the fact key
				Value  string `json:"value"`  // the fact value
				Reason string `json:"reason"` // the close reason
			}
			_ = json.Unmarshal([]byte(eventData), &decoded)
			if closeFramePending {
				events <- sseWatchEvent{Type: "closed", CloseReason: decoded.Reason}
				closeFramePending = false
				continue
			}
			events <- sseWatchEvent{Type: decoded.Type, Key: decoded.Key, Value: decoded.Value}
		}
	}()
	return watchResponse.StatusCode, events
}

// collectUntil reads events until stop returns true for one (included), the
// stream ends, or ctx ends; reachedStop reports whether stop matched.
func collectUntil(ctx context.Context, events <-chan sseWatchEvent, stop func(sseWatchEvent) bool) (collected []sseWatchEvent, reachedStop bool) {
	for {
		select {
		case <-ctx.Done():
			return collected, false
		case event, open := <-events:
			if !open {
				return collected, false
			}
			collected = append(collected, event)
			if stop(event) {
				return collected, true
			}
		}
	}
}

// isStopEvent matches a put of stopValue on stopKey.
func isStopEvent(stopKey string, stopValue string) func(sseWatchEvent) bool {
	return func(event sseWatchEvent) bool {
		return event.Type == "put" && event.Key == stopKey && event.Value == stopValue
	}
}

// eventKeys returns "type key" for each fact event.
func eventKeys(events []sseWatchEvent) []string {
	var keyLines []string
	for _, event := range events {
		if event.Type != "closed" {
			keyLines = append(keyLines, event.Type+" "+event.Key)
		}
	}
	return keyLines
}

// closeReasonOf returns the close frame's reason, or "" when there is none.
func closeReasonOf(events []sseWatchEvent) string {
	for _, event := range events {
		if event.Type == "closed" {
			return event.CloseReason
		}
	}
	return ""
}

// forcedTeamStreamEndReason is the close reason of a forced team stream end (D5).
const forcedTeamStreamEndReason = "events may have been missed; reconnect"
