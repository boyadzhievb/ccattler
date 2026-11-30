# Design

Test-only change (see proposal.md); no runtime flow in design/runtime-invariant-flows.md changes.

## Decisions

### D1: The warm-zero case gets clock-dependent facts (2026-11-30, lead-developer; confirmed by the user 2026-11-30)

The warm-zero case's original facts (`idle_timeout` and one endpoint) never reach the clock:
`WarmZeroController.computeDesiredState` reads the time only for an `active` service with a running instance and a
`last_request_time`. No clock, ticking or frozen, could change that case's output, so task 1.2 (record warm-zero
failing under a ticking default clock) could not go red.

The case now also holds a running instance, activation state `active`, and a last request one second past the idle
timeout at the frozen time. With the frozen clock it yields `activation/state=inactive` every reconcile; under the
1.2 mutation (a clock that starts one second before the frozen time and ticks one second per call) the first
reconcile yields no change and the second yields `inactive`. The proposal's goal is unchanged; the case only gains
the facts that make its clock matter.

### D2: Guard form

`TestDeterministicPlanCasesFreezeClocks` builds every case's controller and inspects each `func() time.Time` field by
reflection: it must be non-nil and not `time.Now` (compared by function pointer). It covers any future case whose
controller has such a field, without a hand-kept list. It does not catch a wrapper closure around `time.Now`; every
constructor in the package defaults to `time.Now` directly. Accepted by the user (2026-11-30) as a documented limit;
the reviewer verifies the direct-use assumption against the code.
