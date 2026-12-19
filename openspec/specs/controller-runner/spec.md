# controller-runner Specification

## Purpose

States when the controller runner runs a controller besides on watch events and the periodic resync: at a deadline
the controller reports. It also covers how such deadlines are replaced, cleared, handled once passed and stopped at
shutdown, so that time-based decisions do not wait for the resync, and so that controllers which report no
deadline keep running exactly as before.

## Requirements

### Requirement: A controller is reconciled at the deadline it reports
After every reconcile cycle of a controller that reports deadlines, the runner SHALL ask it for its next deadline
and SHALL run a full reconcile cycle of that controller at that time, without a store change and without waiting
for the resync. A watched change SHALL still start a cycle at once, after the usual debounce. A controller that
does not report deadlines SHALL run only on watch events and the resync, as before.

#### Scenario: Unchanged store reaches the deadline
- **GIVEN** a runner with a resync interval of 1 h and a test controller that reports a deadline 300 ms after its
  first cycle, then none
- **WHEN** the runner runs and nothing in the store changes
- **THEN** the controller runs a second cycle 300 ms after the first (within 200 ms), and no third cycle within the
  next 2 s
- Test: `TestRunnerReconcilesControllerAtReportedDeadline`

#### Scenario: A watched change before the deadline
- **GIVEN** the same controller with a deadline 1 s away
- **WHEN** a fact under its watched prefix changes 200 ms after the first cycle
- **THEN** a cycle runs within 200 ms of the change, and the controller's report after that cycle decides the next
  deadline: when it reports the same deadline, one more cycle runs there
- Test: `TestRunnerWatchedChangeBeforeDeadlineRunsAtOnceAndKeepsReportedDeadline`

#### Scenario: A controller without deadlines is unchanged
- **GIVEN** a controller that does not implement deadline reporting, and a resync interval of 1 h
- **WHEN** the runner runs and nothing in the store changes for 2 s
- **THEN** the controller runs only its first cycle
- Test: `TestRunnerControllerWithoutDeadlinesRunsOnlyOnEventsAndResync`

### Requirement: Each controller has one registered deadline
The runner SHALL keep one registered deadline per controller. A controller's report SHALL replace only its own
deadline, and a report of no deadline SHALL clear it; one controller's report SHALL NOT change another's. The runner
SHALL wake each controller at its own deadline, so the earliest registered deadline across all controllers is the
first deadline wake, and a deadline wake SHALL run only the controller whose deadline it is.

#### Scenario: Two controllers keep separate deadlines
- **GIVEN** controller A reports a deadline 600 ms away and controller B one 300 ms away after their first cycles,
  and A's next report, after a watched change of A's 100 ms later, moves A's deadline to 900 ms
- **WHEN** the runner runs both on an otherwise unchanged store
- **THEN** B runs its deadline cycle at about 300 ms and A at about 900 ms (each within 200 ms), A runs no cycle at
  600 ms, and neither runs a cycle at the other's deadline
- Test: `TestRunnerKeepsEachControllerDeadlineSeparately`

#### Scenario: A newer report replaces or cancels the deadline
- **GIVEN** a controller that reports a deadline 2 s away after its first cycle, then 300 ms away after its second
  cycle (started by a watched change), and in a second run reports no deadline after its second cycle
- **WHEN** the runner runs each case
- **THEN** in the first case the third cycle runs about 300 ms after the second, and none runs at the 2 s mark; in
  the second case no cycle runs at the 2 s mark
- Test: `TestRunnerReplacesDeadlineWithNewestReport`

### Requirement: An overdue deadline is throttled, and wakes are not queued twice
A deadline at or before the time it is reported SHALL start a cycle no sooner than a minimum delay, a named
constant, after the cycle that reported it. The runner SHALL hold at most one pending deadline wake per controller,
so reporting the same deadline again adds no wake. The throttle bounds how often deadline wakes run; it does not
stop a controller from asking again.

#### Scenario: A controller keeps reporting a passed deadline
- **GIVEN** a controller that reports a deadline 1 s in the past after every cycle
- **WHEN** the runner runs it for 1 s on an unchanged store
- **THEN** no two consecutive cycles start less than the minimum delay apart, and the controller runs no more than
  1 s divided by the minimum delay, plus one cycles
- Test: `TestRunnerPassedDeadlineIsRateLimited`

#### Scenario: A deadline that passes during a running cycle is not lost
- **GIVEN** a controller with a deadline 300 ms after its first cycle, which evaluates the deadline at the start of
  each cycle and then works for 200 ms, and reports the deadline again whenever it evaluated it as not yet passed
- **WHEN** a watched change starts a cycle 200 ms after the first, so the deadline passes while that cycle runs
- **THEN** another cycle starts within the minimum delay plus 200 ms after that cycle ends, and in it the
  controller evaluates the deadline as passed
- Test: `TestRunnerDeadlinePassedDuringRunningCycleIsNotLost`

#### Scenario: The same deadline reported after several cycles wakes once
- **GIVEN** a controller that reports the same deadline, 500 ms after its first cycle, after every cycle until that
  deadline has passed, and none after
- **WHEN** three watched changes before the deadline each start a cycle
- **THEN** exactly one cycle runs at the deadline (within 200 ms), and none runs after it within the next 1 s
- Test: `TestRunnerSameDeadlineReportedRepeatedlyWakesOnce`

### Requirement: A deadline cycle writes only what the controller proposes
A cycle started by a deadline SHALL be an ordinary full reconcile: the same snapshot read, the same transaction and
guards, and the same retry on conflict as any cycle. When the controller proposes no change, it SHALL commit
nothing.

#### Scenario: A deadline cycle with nothing to do
- **GIVEN** a controller that proposes no change and reports a deadline 300 ms away once
- **WHEN** the deadline passes
- **THEN** the controller runs a second cycle, and the store revision is the same before and after it
- Test: `TestRunnerDeadlineCycleWithoutChangesCommitsNothing`

### Requirement: Shutdown stops a pending deadline
When the runner's context is cancelled, a pending deadline SHALL NOT start a cycle, and the runner SHALL return.
A deadline exists only in the running runner. A restarted runner learns the next deadline from the controller's
first cycle.

#### Scenario: Cancel before the deadline
- **GIVEN** a controller with a deadline 500 ms away
- **WHEN** the runner's context is cancelled 100 ms after the first cycle
- **THEN** `Run` returns within 200 ms, and the controller runs no cycle at or after the 500 ms mark
- Test: `TestRunnerShutdownStopsPendingDeadline`
