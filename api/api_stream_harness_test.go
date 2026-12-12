// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// streamCloseAfterHeldEventsBound is how long an API stream may take to end
// with the close frame after its reader has taken the held events (spec
// api-watch-streams: 2 seconds, M310).
const streamCloseAfterHeldEventsBound = 2 * time.Second

// multiplexedStreamHeldEvents is how many events a stalled stream served by
// the watch multiplexer holds: one subscriber buffer.
const multiplexedStreamHeldEvents = store.WatchChannelCapacity

// auditStreamHeldEvents is the small watch channel of the audit store in the
// audit-follow tests, so a few entries overflow it.
const auditStreamHeldEvents = 4

// controlledWatchOpenCapacity is how many opened watches a controlled store
// queues for the test before Watch waits.
const controlledWatchOpenCapacity = 4

// streamBodyTailBytes is how much of a stream's body a failure message shows.
const streamBodyTailBytes = 600

// numberedFactTokenFormat names numbered fact n; the fixed width keeps one
// number from matching inside another.
const numberedFactTokenFormat = "numbered-fact-%04d"

// numberedFactPattern finds the number of the first numbered fact on an SSE
// data line (the token is always followed by a closing quote).
var numberedFactPattern = regexp.MustCompile(`numbered-fact-(\d+)"`)

// streamReaderPrincipal reads every stream: workload.read and cluster.admin
// at cluster scope (cluster watch, event stream, every tenant's audit).
var streamReaderPrincipal = security.Principal{Kind: security.PrincipalKindUser, Name: "stream-reader"}

// numberedFactToken returns the token that identifies numbered fact factIndex.
func numberedFactToken(factIndex int) string {
	return fmt.Sprintf(numberedFactTokenFormat, factIndex)
}

// apiStreamKind is one API event stream under test and the numbered fact it
// delivers.
type apiStreamKind struct {
	name              string                         // name is the sub-case name
	route             string                         // route is the request path and query
	watchPrefix       string                         // watchPrefix is the store prefix the stream watches
	watchesAuditStore bool                           // watchesAuditStore is set for audit follow (own watch on the audit store); the others use the multiplexer
	heldEvents        int                            // heldEvents is how many events the stream holds while its reader stalls
	numberedFact      func(factIndex int) store.Fact // numberedFact builds numbered fact factIndex under watchPrefix
}

// clusterWatchStreamKind is the cluster-scope /api/watch on desired/service/;
// its numbered fact is a service image whose value is the token.
func clusterWatchStreamKind() apiStreamKind {
	return apiStreamKind{name: "watch", route: "/api/watch?prefix=" + types.ScanDesiredServices, watchPrefix: types.ScanDesiredServices,
		heldEvents: multiplexedStreamHeldEvents, numberedFact: func(factIndex int) store.Fact {
			token := numberedFactToken(factIndex)
			return store.Fact{Key: types.KeyDesiredServiceImage(token), Value: []byte(token)}
		}}
}

// eventStreamKind is /api/events/stream; its numbered fact is a system event
// whose target is the token.
func eventStreamKind() apiStreamKind {
	return apiStreamKind{name: "events", route: "/api/events/stream", watchPrefix: types.PrefixEvent + "/",
		heldEvents: multiplexedStreamHeldEvents, numberedFact: func(factIndex int) store.Fact {
			token := numberedFactToken(factIndex)
			eventValue, _ := json.Marshal(types.SystemEvent{ID: token, Kind: "instance.created", Target: token, Source: "test"})
			return store.Fact{Key: types.PrefixEvent + "/" + token, Value: eventValue}
		}}
}

// auditFollowStreamKind is /api/audit?follow=true; its numbered fact is an
// audit entry whose target is the token.
func auditFollowStreamKind() apiStreamKind {
	return apiStreamKind{name: "audit", route: "/api/audit?follow=true", watchPrefix: types.PrefixAudit + "/", watchesAuditStore: true,
		heldEvents: auditStreamHeldEvents, numberedFact: func(factIndex int) store.Fact {
			token := numberedFactToken(factIndex)
			entryValue, _ := json.Marshal(security.AuditEntry{Principal: "user:alice", Action: "get", Target: token, Decision: "allow"})
			return store.Fact{Key: types.PrefixAudit + "/" + token, Value: entryValue}
		}}
}

// apiStreamKinds returns the three streams M310 covers, in sub-case order.
func apiStreamKinds() []apiStreamKind {
	return []apiStreamKind{clusterWatchStreamKind(), eventStreamKind(), auditFollowStreamKind()}
}

// apiStreamHarness is an API server wired like production for the three
// streams: a watch multiplexer on the fact store and audit follow on the
// audit store, served as streamReaderPrincipal.
type apiStreamHarness struct {
	apiServer     *Server          // apiServer serves the streams
	factStore     store.StateStore // factStore holds facts and events; the multiplexer watches it
	auditStore    store.StateStore // auditStore holds audit entries
	streamHandler http.Handler     // streamHandler serves the API as streamReaderPrincipal
}

// newAPIStreamHarness wires a server on the given stores; serviceOwnerStore
// answers the owner lookups the stream filters make.
func newAPIStreamHarness(factStore, auditStore, serviceOwnerStore store.StateStore) *apiStreamHarness {
	apiAuthorizer := security.NewAPIAuthorizer()
	readerName := string(streamReaderPrincipal.Kind) + ":" + streamReaderPrincipal.Name
	apiAuthorizer.Grant(readerName, security.CapabilityWorkloadRead, security.ScopeCluster)
	apiAuthorizer.Grant(readerName, security.CapabilityClusterAdmin, security.ScopeCluster)
	apiServer := NewServer(factStore)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	apiServer.SetServiceOwnerStore(serviceOwnerStore)
	apiServer.SetAuditStore(auditStore)
	apiServer.SetWatchMultiplexer(NewWatchMultiplexer(factStore))
	return &apiStreamHarness{apiServer: apiServer, factStore: factStore, auditStore: auditStore,
		streamHandler: principalHandler(apiServer, streamReaderPrincipal)}
}

// newIdleStoreStreamHarness wires a server on memory stores; the audit
// store's watch channel holds auditStreamHeldEvents entries.
func newIdleStoreStreamHarness(t *testing.T) *apiStreamHarness {
	t.Helper()
	factStore := store.NewMemoryStore()
	t.Cleanup(func() { factStore.Close() })
	auditStore := store.NewMemoryStore()
	t.Cleanup(func() { auditStore.Close() })
	auditStore.SetWatchChannelBufferSize(auditStreamHeldEvents)
	return newAPIStreamHarness(factStore, auditStore, factStore)
}

// storeFor returns the store the stream kind watches.
func (harness *apiStreamHarness) storeFor(streamKind apiStreamKind) store.StateStore {
	if streamKind.watchesAuditStore {
		return harness.auditStore
	}
	return harness.factStore
}

// subscribeFanOutProbe subscribes a probe that shares the multiplexed
// stream's store watch (putAndAwaitFanOut drains it); nil for audit follow,
// whose memory store watch is offered each event inside Put.
func (harness *apiStreamHarness) subscribeFanOutProbe(ctx context.Context, t *testing.T, streamKind apiStreamKind) <-chan store.Event {
	t.Helper()
	if streamKind.watchesAuditStore {
		return nil
	}
	probeChannel, subscribeError := harness.apiServer.watchMultiplexer.Subscribe(ctx, streamKind.watchPrefix)
	if subscribeError != nil {
		t.Fatal(subscribeError)
	}
	return probeChannel
}

// commitNumberedFact writes numbered fact factIndex; with a fan-out probe it
// returns only after the multiplexer offered it to every subscriber.
func (harness *apiStreamHarness) commitNumberedFact(ctx context.Context, t *testing.T, streamKind apiStreamKind, factIndex int, probeChannel <-chan store.Event) {
	t.Helper()
	numberedFact := streamKind.numberedFact(factIndex)
	if probeChannel != nil {
		putAndAwaitFanOut(ctx, t, harness.factStore, probeChannel, numberedFact.Key, string(numberedFact.Value), probeSkipsToKey)
		return
	}
	if _, putError := harness.storeFor(streamKind).Put(ctx, numberedFact.Key, numberedFact.Value); putError != nil {
		t.Fatalf("put %s: %v", numberedFact.Key, putError)
	}
}

// stallableStreamWriter is a streamCaptureWriter whose flushes can be held,
// so the handler stops reading its watch: a stalled HTTP reader. The header
// flush is held like any other but never counted in flushed.
type stallableStreamWriter struct {
	*streamCaptureWriter                 // streamCaptureWriter captures the body and counts released flushes
	requestContext       context.Context // requestContext releases a held flush when the request ends
	gateMutex            sync.Mutex      // gateMutex guards flushGate
	flushGate            chan struct{}   // flushGate, when set, holds every flush until it is closed
	flushHeld            chan struct{}   // flushHeld gets a value when a flush is held
	headerFlushed        bool            // headerFlushed is set after the handler's first flush (handler goroutine only)
}

// newStallableStreamWriter returns a writer whose flushes are held from the
// start, so the handler stops at its header flush, after its watch is open.
func newStallableStreamWriter(requestContext context.Context) *stallableStreamWriter {
	return &stallableStreamWriter{streamCaptureWriter: newStreamCaptureWriter(), requestContext: requestContext,
		flushGate: make(chan struct{}), flushHeld: make(chan struct{}, 1)}
}

// holdFlushes makes every later flush wait until releaseFlushes.
func (writer *stallableStreamWriter) holdFlushes() {
	writer.gateMutex.Lock()
	defer writer.gateMutex.Unlock()
	if writer.flushGate == nil {
		writer.flushGate = make(chan struct{})
	}
}

// releaseFlushes lets the held flush and every later one through.
func (writer *stallableStreamWriter) releaseFlushes() {
	writer.gateMutex.Lock()
	defer writer.gateMutex.Unlock()
	if writer.flushGate != nil {
		close(writer.flushGate)
		writer.flushGate = nil
	}
}

// Flush waits while flushes are held (or the request ends), then signals one
// written event, except for the header flush.
func (writer *stallableStreamWriter) Flush() {
	writer.gateMutex.Lock()
	flushGate := writer.flushGate
	writer.gateMutex.Unlock()
	if flushGate != nil {
		select {
		case writer.flushHeld <- struct{}{}:
		default:
		}
		select {
		case <-flushGate:
		case <-writer.requestContext.Done():
		}
	}
	if !writer.headerFlushed {
		writer.headerFlushed = true
		return
	}
	writer.streamCaptureWriter.Flush()
}

// openedAPIStream is one stream request served in its own goroutine.
type openedAPIStream struct {
	route       string                 // route is the request path and query
	writer      *stallableStreamWriter // writer captures the response
	streamEnded chan struct{}          // streamEnded is closed when the handler returned
}

// openStream starts a request on route and returns once the handler opened
// its watch (it is held at its header flush). A stalled stream stays held
// until releaseFlushes; the request ends when the test ends.
func (harness *apiStreamHarness) openStream(ctx context.Context, t *testing.T, route string, stalled bool) *openedAPIStream {
	t.Helper()
	requestContext, cancelRequest := context.WithCancel(ctx)
	stream := &openedAPIStream{route: route, writer: newStallableStreamWriter(requestContext), streamEnded: make(chan struct{})}
	request := httptest.NewRequest(http.MethodGet, route, nil).WithContext(requestContext)
	go func() {
		defer close(stream.streamEnded)
		harness.streamHandler.ServeHTTP(stream.writer, request)
	}()
	t.Cleanup(func() {
		cancelRequest()
		<-stream.streamEnded
	})
	select {
	case <-stream.writer.flushHeld:
	case <-stream.streamEnded:
		t.Fatalf("%s ended before its stream opened; body:\n%s", route, stream.writer.capturedBody())
	case <-ctx.Done():
		t.Fatalf("%s did not open its stream", route)
	}
	if !stalled {
		stream.writer.releaseFlushes()
	}
	return stream
}

// receiveFlushes waits up to bound for wantFlushes written events and
// returns how many came; it stops early when the stream ended.
func (stream *openedAPIStream) receiveFlushes(wantFlushes int, bound time.Duration) int {
	deadline := time.NewTimer(bound)
	defer deadline.Stop()
	for receivedFlushes := 0; receivedFlushes < wantFlushes; receivedFlushes++ {
		select {
		case <-stream.writer.flushed:
		case <-stream.streamEnded:
			select {
			case <-stream.writer.flushed:
			default:
				return receivedFlushes
			}
		case <-deadline.C:
			return receivedFlushes
		}
	}
	return wantFlushes
}

// requireFlushes fails the test unless wantFlushes events are written within
// ownershipWatchTimeout.
func (stream *openedAPIStream) requireFlushes(t *testing.T, wantFlushes int, description string) {
	t.Helper()
	if receivedFlushes := stream.receiveFlushes(wantFlushes, ownershipWatchTimeout); receivedFlushes != wantFlushes {
		t.Fatalf("%s: %s wrote %d of %d events; body tail:\n%s", stream.route, description, receivedFlushes, wantFlushes, stream.bodyTail())
	}
}

// endsWithin reports whether the handler returns within bound; written
// events are drained meanwhile so the handler never waits on the test.
func (stream *openedAPIStream) endsWithin(bound time.Duration) bool {
	deadline := time.NewTimer(bound)
	defer deadline.Stop()
	for {
		select {
		case <-stream.streamEnded:
			return true
		case <-stream.writer.flushed:
		case <-deadline.C:
			return false
		}
	}
}

// hasEnded reports whether the handler has returned.
func (stream *openedAPIStream) hasEnded() bool {
	select {
	case <-stream.streamEnded:
		return true
	default:
		return false
	}
}

// bodyTail returns the end of the body for failure messages.
func (stream *openedAPIStream) bodyTail() string {
	body := stream.writer.capturedBody()
	if len(body) > streamBodyTailBytes {
		return "..." + body[len(body)-streamBodyTailBytes:]
	}
	return body
}

// endsWithMissedEventsCloseFrame reports whether the body ends with the
// close frame "events may have been missed; reconnect".
func (stream *openedAPIStream) endsWithMissedEventsCloseFrame() bool {
	return strings.HasSuffix(stream.writer.capturedBody(), missedEventsCloseFrame())
}

// deliveredFactNumbers returns the number of the numbered fact on each SSE
// data line, in the order the stream wrote them.
func (stream *openedAPIStream) deliveredFactNumbers(t *testing.T) []int {
	t.Helper()
	var factNumbers []int
	for _, bodyLine := range strings.Split(stream.writer.capturedBody(), "\n") {
		dataLine, isData := strings.CutPrefix(bodyLine, "data: ")
		if !isData {
			continue
		}
		if factMatch := numberedFactPattern.FindStringSubmatch(dataLine); factMatch != nil {
			factNumber, parseError := strconv.Atoi(factMatch[1])
			if parseError != nil {
				t.Fatal(parseError)
			}
			factNumbers = append(factNumbers, factNumber)
		}
	}
	return factNumbers
}

// missedEventsCloseFrame is the SSE close frame "events may have been
// missed; reconnect" as writeSSECloseFrame writes it.
func missedEventsCloseFrame() string {
	return "event: closed\ndata: {\"reason\":\"" + string(streamClosedEventsMayBeMissed) + "\"}\n\n"
}

// consecutiveFactNumbers returns 0 .. count-1.
func consecutiveFactNumbers(count int) []int {
	factNumbers := make([]int, count)
	for factIndex := range factNumbers {
		factNumbers[factIndex] = factIndex
	}
	return factNumbers
}

// controlledWatchStore is a StateStore whose watches the test controls: each
// Watch forwards the inner store's events, and the test can inject events
// (store markers) or end the watch, as etcd compaction or cancellation would.
type controlledWatchStore struct {
	store.StateStore                       // StateStore serves every method but Watch
	openedWatches    chan *controlledWatch // openedWatches receives every watch opened, in order
}

// newControlledWatchStore wraps innerStore.
func newControlledWatchStore(innerStore store.StateStore) *controlledWatchStore {
	return &controlledWatchStore{StateStore: innerStore, openedWatches: make(chan *controlledWatch, controlledWatchOpenCapacity)}
}

// controlledWatch is one watch of a controlledWatchStore.
type controlledWatch struct {
	injectedEvents chan store.Event // injectedEvents are forwarded in order with the inner store's
	endRequested   chan struct{}    // endRequested is closed by end
	forwarderDone  chan struct{}    // forwarderDone is closed when forwardEvents returns, on every exit
	endOnce        sync.Once        // endOnce guards closing endRequested
}

// Watch opens the inner watch and returns a channel the test controls; the
// watch is queued on openedWatches.
func (watchStore *controlledWatchStore) Watch(ctx context.Context, key string, option store.WatchOption) (<-chan store.Event, error) {
	innerContext, cancelInner := context.WithCancel(ctx)
	innerChannel, watchError := watchStore.StateStore.Watch(innerContext, key, option)
	if watchError != nil {
		cancelInner()
		return nil, watchError
	}
	watch := &controlledWatch{injectedEvents: make(chan store.Event), endRequested: make(chan struct{}), forwarderDone: make(chan struct{})}
	forwardedChannel := make(chan store.Event)
	go watch.forwardEvents(ctx, innerChannel, forwardedChannel, cancelInner)
	select {
	case watchStore.openedWatches <- watch:
	case <-ctx.Done():
	}
	return forwardedChannel, nil
}

// awaitOpenedWatch returns the next watch the store opened.
func (watchStore *controlledWatchStore) awaitOpenedWatch(ctx context.Context, t *testing.T) *controlledWatch {
	t.Helper()
	select {
	case watch := <-watchStore.openedWatches:
		return watch
	case <-ctx.Done():
		t.Fatal("the stream opened no store watch")
		return nil
	}
}

// forwardEvents hands the inner store's and the injected events on, and
// closes forwardedChannel and then forwarderDone when the watch ends, its
// context ends or the inner channel closes.
func (watch *controlledWatch) forwardEvents(ctx context.Context, innerChannel <-chan store.Event, forwardedChannel chan<- store.Event,
	cancelInner context.CancelFunc) {
	defer close(watch.forwarderDone)
	defer close(forwardedChannel)
	defer cancelInner()
	for {
		var event store.Event
		select {
		case <-ctx.Done():
			return
		case <-watch.endRequested:
			return
		case event = <-watch.injectedEvents:
		case innerEvent, innerOpen := <-innerChannel:
			if !innerOpen {
				return
			}
			event = innerEvent
		}
		select {
		case forwardedChannel <- event:
		case <-ctx.Done():
			return
		case <-watch.endRequested:
			return
		}
	}
}

// inject hands event to the watch's reader after every earlier event; the
// watch must still be open.
func (watch *controlledWatch) inject(ctx context.Context, t *testing.T, event store.Event) {
	t.Helper()
	if !watch.injectUnlessEnded(ctx, t, event) {
		t.Fatalf("the store watch ended before it took injected event type %d", event.Type)
	}
}

// injectUnlessEnded hands event to the watch's reader and reports whether
// the forwarder took it. A watch whose forwarder has returned (the stream
// cancelled its store watch) takes nothing: false, never a delivery.
func (watch *controlledWatch) injectUnlessEnded(ctx context.Context, t *testing.T, event store.Event) bool {
	t.Helper()
	select {
	case watch.injectedEvents <- event:
		return true
	case <-watch.forwarderDone:
		return false
	case <-ctx.Done():
		t.Fatalf("the store watch did not take injected event type %d", event.Type)
		return false
	}
}

// end closes the watch channel, as a store watch that ends by itself.
func (watch *controlledWatch) end() {
	watch.endOnce.Do(func() { close(watch.endRequested) })
}

// newControlledStreamHarness wires a server whose fact and audit stores are
// one controlledWatchStore over a memory store; owner lookups read the
// memory store.
func newControlledStreamHarness(t *testing.T) (*apiStreamHarness, *controlledWatchStore) {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { memoryStore.Close() })
	watchStore := newControlledWatchStore(memoryStore)
	return newAPIStreamHarness(watchStore, watchStore, memoryStore), watchStore
}
