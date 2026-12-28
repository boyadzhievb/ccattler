// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leader_shutdown_test.go stops a leading server and checks what it leaves behind: the lease,
// the controllers and the log (M377).
package controllers

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
)

const (
	// shutdownTestDeadline bounds every wait of these tests.
	shutdownTestDeadline = 5 * time.Second
	// quietPeriod is how long a stopped controller is watched for a late reconcile.
	quietPeriod = 200 * time.Millisecond
	// shutdownTestKeyPrefix is the prefix the probe controller watches.
	shutdownTestKeyPrefix = "test/"
)

// cancelRefusingStore refuses every request with a cancelled context, as etcd does.
type cancelRefusingStore struct{ store.StateStore }

// newCancelRefusingStore returns a memory store that refuses cancelled contexts.
func newCancelRefusingStore(t *testing.T) store.StateStore {
	t.Helper()
	memoryStore := store.NewMemoryStore()
	t.Cleanup(func() { _ = memoryStore.Close() })
	return cancelRefusingStore{StateStore: memoryStore}
}

// Get refuses a cancelled context.
func (refusing cancelRefusingStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return refusing.StateStore.Get(ctx, key)
}

// Scan refuses a cancelled context.
func (refusing cancelRefusingStore) Scan(ctx context.Context, prefix string) ([]store.Fact, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return refusing.StateStore.Scan(ctx, prefix)
}

// Put refuses a cancelled context.
func (refusing cancelRefusingStore) Put(ctx context.Context, key string, value []byte) (int64, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return refusing.StateStore.Put(ctx, key, value)
}

// Delete refuses a cancelled context.
func (refusing cancelRefusingStore) Delete(ctx context.Context, key string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return refusing.StateStore.Delete(ctx, key)
}

// Transaction refuses a cancelled context.
func (refusing cancelRefusingStore) Transaction(ctx context.Context, compares []store.Compare, success, failure []store.Op) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return refusing.StateStore.Transaction(ctx, compares, success, failure)
}

// Watch refuses a cancelled context.
func (refusing cancelRefusingStore) Watch(ctx context.Context, key string, option store.WatchOption) (<-chan store.Event, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return refusing.StateStore.Watch(ctx, key, option)
}

// releaseFaultStore injects the failures of a release once a fault is set.
type releaseFaultStore struct {
	store.StateStore
	failHolderRead atomic.Bool // failHolderRead makes reading the holder fail.
	failDelete     atomic.Bool // failDelete makes a transaction that deletes fail.
	refuseDelete   atomic.Bool // refuseDelete makes a transaction that deletes compare unequal.
}

// Get fails for the holder while failHolderRead is set.
func (faulty *releaseFaultStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == leaderLeaseHolderKey && faulty.failHolderRead.Load() {
		return nil, errors.New("injected read error")
	}
	return faulty.StateStore.Get(ctx, key)
}

// Transaction fails or compares unequal for a delete while a fault is set.
func (faulty *releaseFaultStore) Transaction(ctx context.Context, compares []store.Compare, success, failure []store.Op) (bool, error) {
	deletes := slices.ContainsFunc(success, func(operation store.Op) bool { return operation.Type == store.OpDelete })
	if deletes && faulty.failDelete.Load() {
		return false, errors.New("injected delete error")
	}
	if deletes && faulty.refuseDelete.Load() {
		return false, nil
	}
	return faulty.StateStore.Transaction(ctx, compares, success, failure)
}

// unansweringStore answers no read or transaction while frozen, until the request's context ends.
type unansweringStore struct {
	store.StateStore
	frozen       atomic.Bool  // frozen stops the answers.
	liveRequests atomic.Int64 // liveRequests counts frozen requests that had a live context with a deadline.
}

// waitOut blocks until the request's context ends.
func (unanswering *unansweringStore) waitOut(ctx context.Context) error {
	if _, hasDeadline := ctx.Deadline(); hasDeadline && ctx.Err() == nil {
		unanswering.liveRequests.Add(1)
	}
	<-ctx.Done()
	return ctx.Err()
}

// Get does not answer while frozen.
func (unanswering *unansweringStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if unanswering.frozen.Load() {
		return nil, unanswering.waitOut(ctx)
	}
	return unanswering.StateStore.Get(ctx, key)
}

// Transaction does not answer while frozen.
func (unanswering *unansweringStore) Transaction(ctx context.Context, compares []store.Compare, success, failure []store.Op) (bool, error) {
	if unanswering.frozen.Load() {
		return false, unanswering.waitOut(ctx)
	}
	return unanswering.StateStore.Transaction(ctx, compares, success, failure)
}

// lockedLog is a log output that may be written and read at the same time.
type lockedLog struct {
	mutex sync.Mutex      // mutex guards text.
	text  strings.Builder // text is what was logged.
}

// Write appends a log line.
func (output *lockedLog) Write(line []byte) (int, error) {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	return output.text.Write(line)
}

// String returns what was logged.
func (output *lockedLog) String() string {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	return output.text.String()
}

// switchedOutput passes log lines on to a writer that can be replaced while they are written.
type switchedOutput struct {
	mutex  sync.Mutex // mutex guards target.
	target io.Writer  // target receives the lines.
}

// Write passes a log line on.
func (output *switchedOutput) Write(line []byte) (int, error) {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	return output.target.Write(line)
}

// switchTo replaces the target and returns the one before.
func (output *switchedOutput) switchTo(target io.Writer) io.Writer {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	previous := output.target
	output.target = target
	return previous
}

// defaultLogOutput is where this test binary's default logger writes. The logger is set once, before any test:
// a controller that a test leaves running on purpose may read it at any time.
var defaultLogOutput = installSwitchedLogger()

// installSwitchedLogger makes the default logger write to an output that starts as the standard error.
func installSwitchedLogger() *switchedOutput {
	output := &switchedOutput{target: os.Stderr}
	logging.SetDefault(logging.New(output, logging.LevelInfo, logging.FormatHuman))
	return output
}

// captureLogs records what the default logger writes until the test ends. Call it first: its cleanup then
// runs after the cleanups that end the test's controllers.
func captureLogs(t *testing.T) *lockedLog {
	t.Helper()
	output := &lockedLog{}
	previous := defaultLogOutput.switchTo(output)
	t.Cleanup(func() { defaultLogOutput.switchTo(previous) })
	return output
}

// stopProbe is a controller whose end a test can watch and delay.
type stopProbe struct {
	reconciled chan struct{} // reconciled is closed at the first reconcile.
	told       chan struct{} // told is closed when a blocked reconcile sees its context end.
	finish     chan struct{} // finish lets a blocked reconcile return.
	calls      atomic.Int64  // calls counts the reconciles.
	blocks     bool          // blocks makes a reconcile wait for finish.
}

// newStopProbe returns a probe; a blocking one does not end until finishNow.
func newStopProbe(blocks bool) *stopProbe {
	return &stopProbe{reconciled: make(chan struct{}), told: make(chan struct{}), finish: make(chan struct{}), blocks: blocks}
}

// controller returns the probe as a controller.
func (probe *stopProbe) controller() Controller {
	var reconciledOnce, toldOnce sync.Once
	return NewCustomController("stop-probe", []string{shutdownTestKeyPrefix}, func(ctx context.Context, _ *FactMap) ([]Change, error) {
		probe.calls.Add(1)
		reconciledOnce.Do(func() { close(probe.reconciled) })
		if probe.blocks {
			select {
			case <-ctx.Done():
				toldOnce.Do(func() { close(probe.told) })
			case <-probe.finish:
			}
			<-probe.finish
		}
		return nil, nil
	})
}

// finishNow lets a blocked reconcile return; safe to call more than once.
func (probe *stopProbe) finishNow() {
	select {
	case <-probe.finish:
	default:
		close(probe.finish)
	}
}

// stoppingServer is a leading HA runner a test is about to stop.
type stoppingServer struct {
	haRunner   *HARunner          // haRunner is the server's runner.
	stop       context.CancelFunc // stop is the server's stop signal.
	result     chan error         // result receives what Run returned.
	runnerDone <-chan struct{}    // runnerDone is closed when all controllers ended.
}

// startLeader runs a server with probe until its controller reconciles. It never renews.
func startLeader(t *testing.T, factStore store.StateStore, probe *stopProbe, configure func(election *LeaderElection)) *stoppingServer {
	t.Helper()
	haRunner := NewHARunner(factStore, "cp-1", NewMetricsCollector(), noOpLeadershipPrecondition(), probe.controller())
	haRunner.election.renewInterval = time.Hour
	if configure != nil {
		configure(haRunner.election)
	}
	ctx, stop := context.WithCancel(context.Background())
	server := &stoppingServer{haRunner: haRunner, stop: stop, result: make(chan error, 1)}
	go func() { server.result <- haRunner.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		probe.finishNow()
		haRunner.stopControllers()
		if server.runnerDone != nil {
			waitClosed(t, server.runnerDone, "the controllers to end after the test")
		}
	})
	waitClosed(t, probe.reconciled, "the first reconcile")
	haRunner.mutex.Lock()
	server.runnerDone = haRunner.runnerDone
	haRunner.mutex.Unlock()
	return server
}

// waitClosed fails unless channel is closed within the test deadline.
func waitClosed(t *testing.T, channel <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-channel:
	case <-time.After(shutdownTestDeadline):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// stopAndWait stops the server and returns what Run returned, within limit.
func (server *stoppingServer) stopAndWait(t *testing.T, limit time.Duration) error {
	t.Helper()
	server.stop()
	select {
	case runError := <-server.result:
		return runError
	case <-time.After(limit):
		t.Fatalf("the stop did not return within %s", limit)
		return nil
	}
}

// assertLease fails unless the lease and the holder are both there, or both gone.
func assertLease(t *testing.T, factStore store.StateStore, present bool) {
	t.Helper()
	for _, key := range []string{leaderLeaseKey, leaderLeaseHolderKey} {
		_, getError := factStore.Get(context.Background(), key)
		if present != (getError == nil) {
			t.Errorf("%s present = %v, want %v (%v)", key, getError == nil, present, getError)
		}
	}
}

// assertControllersEnded fails unless every controller has ended and none reconciles again.
func assertControllersEnded(t *testing.T, factStore store.StateStore, server *stoppingServer, probe *stopProbe) {
	t.Helper()
	select {
	case <-server.runnerDone:
	default:
		t.Error("the controllers still run after the stop returned")
		return
	}
	calls := probe.calls.Load()
	if _, putError := factStore.Put(context.Background(), shutdownTestKeyPrefix+"after", []byte("x")); putError != nil {
		t.Fatal(putError)
	}
	<-time.After(quietPeriod)
	if probe.calls.Load() != calls {
		t.Error("a controller reconciled after the stop")
	}
}

// ageLease makes the server's last renewal age old, in the store and in the election, and
// returns the time now written in the lease.
func ageLease(t *testing.T, factStore store.StateStore, election *LeaderElection, age time.Duration) time.Time {
	t.Helper()
	election.mutex.Lock()
	defer election.mutex.Unlock()
	return setLeaseAge(t, factStore, election, age)
}

// setLeaseAge is ageLease for a caller that already has the election to itself.
func setLeaseAge(t *testing.T, factStore store.StateStore, election *LeaderElection, age time.Duration) time.Time {
	t.Helper()
	written := time.Now().Add(-age)
	election.lastSuccessfulRenewal = written
	if _, putError := factStore.Put(context.Background(), leaderLeaseKey, []byte(strconv.FormatInt(written.UnixMilli(), 10))); putError != nil {
		t.Fatal(putError)
	}
	return written
}

// onBothStores runs a test against a store that refuses cancelled contexts and against the plain
// memory store, on which the old order of release and stop can be seen.
func onBothStores(t *testing.T, test func(t *testing.T, factStore store.StateStore)) {
	t.Helper()
	t.Run("refusing store", func(t *testing.T) { test(t, newCancelRefusingStore(t)) })
	t.Run("memory store", func(t *testing.T) {
		memoryStore := store.NewMemoryStore()
		t.Cleanup(func() { _ = memoryStore.Close() })
		test(t, memoryStore)
	})
}

// testStoppedLeaderReleases stops a leader and checks the lease, the controllers and the log.
func testStoppedLeaderReleases(t *testing.T, factStore store.StateStore) {
	t.Helper()
	output := captureLogs(t)
	probe := newStopProbe(false)
	server := startLeader(t, factStore, probe, nil)

	if runError := server.stopAndWait(t, shutdownTestDeadline); !errors.Is(runError, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", runError)
	}

	assertLease(t, factStore, false)
	assertControllersEnded(t, factStore, server, probe)
	if !strings.Contains(output.String(), "released leadership") {
		t.Errorf("the log does not say the lease was released:\n%s", output.String())
	}
}

// TestStoppedLeaderReleasesLeaseAndControllers: spec leader-election, "Normal stop".
func TestStoppedLeaderReleasesLeaseAndControllers(t *testing.T) {
	testStoppedLeaderReleases(t, newCancelRefusingStore(t))
}

// TestControllersEndWhenReleaseFails: spec leader-election, "Release fails".
func TestControllersEndWhenReleaseFails(t *testing.T) {
	for name, testCase := range map[string]struct {
		breakStore func(faulty *releaseFaultStore) // breakStore sets the fault.
		reason     string                          // reason is what the log has to name.
	}{
		"read":   {breakStore: func(faulty *releaseFaultStore) { faulty.failHolderRead.Store(true) }, reason: "injected read error"},
		"delete": {breakStore: func(faulty *releaseFaultStore) { faulty.failDelete.Store(true) }, reason: "injected delete error"},
	} {
		t.Run(name, func(t *testing.T) {
			output := captureLogs(t)
			faulty := &releaseFaultStore{StateStore: newCancelRefusingStore(t)}
			probe := newStopProbe(false)
			server := startLeader(t, faulty, probe, nil)
			testCase.breakStore(faulty)

			server.stopAndWait(t, shutdownTestDeadline)

			assertControllersEnded(t, faulty, server, probe)
			logged := output.String()
			if !strings.Contains(logged, "failed to release leader lease") || !strings.Contains(logged, testCase.reason) {
				t.Errorf("the log does not say that the release failed and why:\n%s", logged)
			}
			for _, wrong := range []string{"released leadership", "another server", "no longer holder"} {
				if strings.Contains(logged, wrong) {
					t.Errorf("the log says %q:\n%s", wrong, logged)
				}
			}
		})
	}
}

// TestReleaseLogNamesRealOutcome: design D6, the lease is not removed for another reason than an error.
func TestReleaseLogNamesRealOutcome(t *testing.T) {
	for name, testCase := range map[string]struct {
		prepare func(t *testing.T, faulty *releaseFaultStore) // prepare changes the lease before the stop.
		logged  string                                        // logged is what the log has to say.
	}{
		"another holder": {prepare: func(t *testing.T, faulty *releaseFaultStore) {
			putFactValues(t, faulty, map[string]string{leaderLeaseHolderKey: "cp-2"})
		}, logged: "held by another server node=cp-1 holder=cp-2"},
		"changed during the delete": {prepare: func(_ *testing.T, faulty *releaseFaultStore) { faulty.refuseDelete.Store(true) },
			logged: "it changed during the release"},
		"already gone": {prepare: func(t *testing.T, faulty *releaseFaultStore) {
			if deleteError := faulty.Delete(context.Background(), leaderLeaseHolderKey); deleteError != nil {
				t.Fatal(deleteError)
			}
		}, logged: "leader lease already gone"},
	} {
		t.Run(name, func(t *testing.T) {
			output := captureLogs(t)
			faulty := &releaseFaultStore{StateStore: newCancelRefusingStore(t)}
			server := startLeader(t, faulty, newStopProbe(false), nil)
			testCase.prepare(t, faulty)

			server.stopAndWait(t, shutdownTestDeadline)

			logged := output.String()
			if !strings.Contains(logged, testCase.logged) {
				t.Errorf("the log does not contain %q:\n%s", testCase.logged, logged)
			}
			for _, wrong := range []string{"released leadership", "no longer holder", "failed to release"} {
				if strings.Contains(logged, wrong) {
					t.Errorf("the log says %q:\n%s", wrong, logged)
				}
			}
		})
	}
}

// TestStopEndsWhenStoreDoesNotAnswer: spec leader-election, "Store does not answer".
func TestStopEndsWhenStoreDoesNotAnswer(t *testing.T) {
	output := captureLogs(t)
	unanswering := &unansweringStore{StateStore: newCancelRefusingStore(t)}
	probe := newStopProbe(false)
	server := startLeader(t, unanswering, probe, func(election *LeaderElection) { election.releaseTimeout = 100 * time.Millisecond })
	unanswering.frozen.Store(true)

	server.stopAndWait(t, shutdownTestDeadline)

	if unanswering.liveRequests.Load() == 0 {
		t.Error("the release was not attempted with a live context and a time limit")
	}
	assertLease(t, unanswering.StateStore, true)
	waitClosed(t, server.runnerDone, "the controllers to end")
	if logged := output.String(); !strings.Contains(logged, "failed to release leader lease") {
		t.Errorf("the log does not say that the release failed:\n%s", logged)
	}
}

// TestStopDuringLeadershipPreparation: spec leader-election, "Stopped before the controllers have started".
func TestStopDuringLeadershipPreparation(t *testing.T) {
	captureLogs(t)
	factStore := newCancelRefusingStore(t)
	attempted := make(chan struct{})
	var attemptedOnce sync.Once
	probe := newStopProbe(false)
	haRunner := NewHARunner(factStore, "cp-1", NewMetricsCollector(), ControllerPrecondition{Name: "never ready",
		Check: func(context.Context) error {
			attemptedOnce.Do(func() { close(attempted) })
			return errors.New("not ready")
		}}, probe.controller())
	haRunner.preconditionBackoff = preconditionRetryBackoff{initialDelay: time.Millisecond, maximumDelay: time.Millisecond}
	ctx, stop := context.WithCancel(context.Background())
	server := &stoppingServer{haRunner: haRunner, stop: stop, result: make(chan error, 1)}
	go func() { server.result <- haRunner.Run(ctx) }()
	t.Cleanup(func() { stop(); haRunner.stopControllers() })
	waitClosed(t, attempted, "the first preparation")
	haRunner.mutex.Lock()
	runnerDone := haRunner.runnerDone
	haRunner.mutex.Unlock()

	server.stopAndWait(t, shutdownTestDeadline)

	assertLease(t, factStore, false)
	select {
	case <-runnerDone:
	default:
		t.Error("the preparations still run after the stop returned")
	}
	if probe.calls.Load() != 0 {
		t.Error("a controller started")
	}
}

// TestLeaseIsHeldUntilControllersEnd: spec leader-election, "Controller finishes its work".
func TestLeaseIsHeldUntilControllersEnd(t *testing.T) {
	onBothStores(t, func(t *testing.T, factStore store.StateStore) {
		captureLogs(t)
		probe := newStopProbe(true)
		server := startLeader(t, factStore, probe, nil)

		server.stop()
		waitClosed(t, probe.told, "the controller to be told to end")
		assertLease(t, factStore, true)
		probe.finishNow()

		server.stopAndWait(t, shutdownTestDeadline)
		assertLease(t, factStore, false)
	})
}

// TestHangingControllerKeepsLease: spec leader-election, "Controller hangs".
func TestHangingControllerKeepsLease(t *testing.T) {
	onBothStores(t, func(t *testing.T, factStore store.StateStore) {
		output := captureLogs(t)
		server := startLeader(t, factStore, newStopProbe(true), func(election *LeaderElection) {
			election.controllerStopTimeout = 100 * time.Millisecond
		})

		runError := server.stopAndWait(t, stopControllersTimeout+shutdownTestDeadline)

		if !errors.Is(runError, ErrControllersStillRunning) {
			t.Errorf("Run = %v, want ErrControllersStillRunning", runError)
		}
		assertLease(t, factStore, true)
		if logged := output.String(); !strings.Contains(logged, "leader lease kept") || strings.Contains(logged, "released leadership") {
			t.Errorf("the log does not say that the lease is kept:\n%s", logged)
		}
	})
}

// TestHangingLeaderIsGoneBeforeStandbyLeads: spec leader-election, "Standby waits for the lease".
func TestHangingLeaderIsGoneBeforeStandbyLeads(t *testing.T) {
	const leaseDuration, renewalAge = 2 * time.Second, 500 * time.Millisecond
	onBothStores(t, func(t *testing.T, factStore store.StateStore) {
		captureLogs(t)
		configure := func(election *LeaderElection) {
			election.leaseDuration, election.expirySafetyMargin = leaseDuration, renewalAge
		}
		server := startLeader(t, factStore, newStopProbe(true), configure)
		ageLease(t, factStore, server.haRunner.election, renewalAge)
		leaderStopped := make(chan struct{})
		var runError error
		goneWhenStandbyLed := make(chan bool, 1)
		standby := NewLeaderElection(factStore, LeaderElectionConfig{NodeID: "cp-2", LeaseDuration: leaseDuration,
			RenewInterval: 20 * time.Millisecond, OnAcquired: func() {
				select {
				case <-leaderStopped:
					goneWhenStandbyLed <- true
				default:
					goneWhenStandbyLed <- false
				}
			}})
		standbyContext, stopStandby := context.WithCancel(context.Background())
		standbyEnded := make(chan struct{})
		go func() { defer close(standbyEnded); _ = standby.Run(standbyContext) }()
		t.Cleanup(func() { stopStandby(); waitClosed(t, standbyEnded, "the standby to end") })
		server.stop()
		go func() { runError = <-server.result; close(leaderStopped) }()

		select {
		case gone := <-goneWhenStandbyLed:
			if !gone {
				t.Fatal("the standby led before the leader's stop had returned")
			}
		case <-time.After(stopControllersTimeout + shutdownTestDeadline):
			t.Fatal("the standby never led")
		}
		if !errors.Is(runError, ErrControllersStillRunning) {
			t.Errorf("Run = %v, want ErrControllersStillRunning", runError)
		}
	})
}

// TestStopWaitEndsBeforeLeaseExpiry: spec leader-election, "Renewals failed before the stop".
func TestStopWaitEndsBeforeLeaseExpiry(t *testing.T) {
	const leaseDuration, margin = 4 * time.Second, time.Second
	for name, renewalAge := range map[string]time.Duration{
		"most of the lease is over": 2500 * time.Millisecond,
		"no time is left":           3500 * time.Millisecond,
	} {
		t.Run(name, func(t *testing.T) {
			onBothStores(t, func(t *testing.T, factStore store.StateStore) {
				captureLogs(t)
				probe := newStopProbe(true)
				server := startLeader(t, factStore, probe, func(election *LeaderElection) {
					election.leaseDuration, election.expirySafetyMargin = leaseDuration, margin
				})
				written := ageLease(t, factStore, server.haRunner.election, renewalAge)

				runError := server.stopAndWait(t, stopControllersTimeout+shutdownTestDeadline)

				if expiry := written.Add(leaseDuration); !time.Now().Before(expiry) {
					t.Errorf("the stop returned %s after the lease could expire", time.Since(expiry))
				}
				if !errors.Is(runError, ErrControllersStillRunning) {
					t.Errorf("Run = %v, want ErrControllersStillRunning", runError)
				}
				waitClosed(t, probe.told, "the controller to be told to end")
				assertLease(t, factStore, true)
			})
		})
	}
}

// slowTransactionStore answers a transaction late, so the time before it differs from the time after.
type slowTransactionStore struct{ store.StateStore }

// Transaction waits before it runs.
func (slow slowTransactionStore) Transaction(ctx context.Context, compares []store.Compare, success, failure []store.Op) (bool, error) {
	<-time.After(20 * time.Millisecond)
	return slow.StateStore.Transaction(ctx, compares, success, failure)
}

// TestRenewalTimeIsTheWrittenTimestamp: design D3, the lease's age counts from the time written in it.
func TestRenewalTimeIsTheWrittenTimestamp(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, election *LeaderElection){
		"new lease": func(*testing.T, *LeaderElection) {},
		"expired lease": func(t *testing.T, election *LeaderElection) {
			putLeaderLease(t, election.factStore, "cp-old", time.Hour)
		},
		"renewal": func(t *testing.T, election *LeaderElection) { election.tryAcquireOrRenew(t.Context()) },
	} {
		t.Run(name, func(t *testing.T) {
			captureLogs(t)
			slow := slowTransactionStore{StateStore: newCancelRefusingStore(t)}
			election := NewLeaderElection(slow, LeaderElectionConfig{NodeID: "cp-1"})
			prepare(t, election)

			election.tryAcquireOrRenew(t.Context())

			leaseFact, getError := slow.Get(t.Context(), leaderLeaseKey)
			if getError != nil {
				t.Fatal(getError)
			}
			if remembered := strconv.FormatInt(election.lastSuccessfulRenewal.UnixMilli(), 10); remembered != string(leaseFact.Value) {
				t.Errorf("last renewal = %s, the lease says %s", remembered, leaseFact.Value)
			}
		})
	}
}

// hangingRenewalStore leaves one request of a renewal unanswered until its context ends.
type hangingRenewalStore struct {
	store.StateStore
	hangRead        atomic.Bool   // hangRead makes the next read of the holder hang.
	hangTransaction atomic.Bool   // hangTransaction makes the next transaction hang.
	blocked         chan struct{} // blocked receives once a request hangs.
}

// hang reports that a request hangs and waits for its context to end.
func (hanging *hangingRenewalStore) hang(ctx context.Context) error {
	hanging.blocked <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

// Get hangs once for the holder while hangRead is set.
func (hanging *hangingRenewalStore) Get(ctx context.Context, key string) (*store.Fact, error) {
	if key == leaderLeaseHolderKey && hanging.hangRead.CompareAndSwap(true, false) {
		return nil, hanging.hang(ctx)
	}
	return hanging.StateStore.Get(ctx, key)
}

// Transaction hangs once while hangTransaction is set.
func (hanging *hangingRenewalStore) Transaction(ctx context.Context, compares []store.Compare, success, failure []store.Op) (bool, error) {
	if hanging.hangTransaction.CompareAndSwap(true, false) {
		return false, hanging.hang(ctx)
	}
	return hanging.StateStore.Transaction(ctx, compares, success, failure)
}

// stopDuringHangingRenewal stops a leader whose renewal hangs and whose lease is renewalAge old,
// and returns the server, when the lease was written and what Run returned.
func stopDuringHangingRenewal(t *testing.T, hanging *hangingRenewalStore, probe *stopProbe, arm *atomic.Bool,
	renewalAge time.Duration,
) (*stoppingServer, time.Time, error) {
	t.Helper()
	server := startLeader(t, hanging, probe, func(election *LeaderElection) {
		election.renewInterval = 10 * time.Millisecond
		election.leaseDuration, election.expirySafetyMargin = hungLeaseDuration, hungLeaseMargin
	})
	arm.Store(true)
	select {
	case <-hanging.blocked:
	case <-time.After(shutdownTestDeadline):
		t.Fatal("no renewal reached the store")
	}
	// The election is inside the hanging request and holds its mutex until the stop.
	written := setLeaseAge(t, hanging.StateStore, server.haRunner.election, renewalAge)
	return server, written, server.stopAndWait(t, stopControllersTimeout+shutdownTestDeadline)
}

const (
	// hungLeaseDuration is the lease duration of the hanging renewal tests.
	hungLeaseDuration = 4 * time.Second
	// hungLeaseMargin is their safety margin before the expiry.
	hungLeaseMargin = time.Second
)

// TestStopWaitEndsBeforeLeaseExpiryWithHangingRenewal: spec leader-election, "Renewals failed before
// the stop", with the last renewal still unanswered when the stop arrives.
func TestStopWaitEndsBeforeLeaseExpiryWithHangingRenewal(t *testing.T) {
	for name, testCase := range map[string]struct {
		renewalAge time.Duration // renewalAge is the lease's age at the stop.
		limit      time.Duration // limit is the longest the stop may take.
	}{
		"expired":        {renewalAge: 5 * time.Second, limit: time.Second},
		"nearly expired": {renewalAge: 3500 * time.Millisecond, limit: 500 * time.Millisecond},
		"time left":      {renewalAge: 2500 * time.Millisecond, limit: 1500 * time.Millisecond},
	} {
		for request, armOf := range map[string]func(hanging *hangingRenewalStore) *atomic.Bool{
			"read":        func(hanging *hangingRenewalStore) *atomic.Bool { return &hanging.hangRead },
			"transaction": func(hanging *hangingRenewalStore) *atomic.Bool { return &hanging.hangTransaction },
		} {
			t.Run(name+"/"+request, func(t *testing.T) {
				captureLogs(t)
				hanging := &hangingRenewalStore{StateStore: newCancelRefusingStore(t), blocked: make(chan struct{}, 1)}
				started := time.Now()

				_, _, runError := stopDuringHangingRenewal(t, hanging, newStopProbe(true), armOf(hanging), testCase.renewalAge)

				if took := time.Since(started); took > testCase.limit {
					t.Errorf("the stop took %s, want at most %s", took, testCase.limit)
				}
				if !errors.Is(runError, ErrControllersStillRunning) {
					t.Errorf("Run = %v, want ErrControllersStillRunning", runError)
				}
				assertLease(t, hanging.StateStore, true)
			})
		}
	}
}

// TestControllersAreAwaitedAfterHangingRenewal: the same stop with controllers that end in time.
func TestControllersAreAwaitedAfterHangingRenewal(t *testing.T) {
	captureLogs(t)
	hanging := &hangingRenewalStore{StateStore: newCancelRefusingStore(t), blocked: make(chan struct{}, 1)}
	probe := newStopProbe(false)

	server, _, runError := stopDuringHangingRenewal(t, hanging, probe, &hanging.hangRead, 2500*time.Millisecond)

	if !errors.Is(runError, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", runError)
	}
	assertControllersEnded(t, hanging, server, probe)
	assertLease(t, hanging.StateStore, false)
}

// TestFailedRenewalOfExpiredLeaseLosesLeadership: while the server goes on running, a failed renewal
// of an expired lease still gives up the leadership.
func TestFailedRenewalOfExpiredLeaseLosesLeadership(t *testing.T) {
	captureLogs(t)
	faulty := &releaseFaultStore{StateStore: newCancelRefusingStore(t)}
	var lost atomic.Int64
	election := NewLeaderElection(faulty, LeaderElectionConfig{NodeID: "cp-1", OnLost: func() { lost.Add(1) }})
	election.tryAcquireOrRenew(t.Context())
	ageLease(t, faulty, election, time.Hour)
	faulty.failHolderRead.Store(true)

	election.tryAcquireOrRenew(t.Context())

	if election.IsLeader() || lost.Load() != 1 {
		t.Errorf("leader = %v, lost called %d times", election.IsLeader(), lost.Load())
	}
}
