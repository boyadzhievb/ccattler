# reconciliation-consistency Specification

## Purpose

Defines what a controller may rely on when it reconciles: which store state its decision is based on and when that
decision may commit. M265 adds the first guarantee (one snapshot at one store revision); the consistency contract
(M269) adds the others.

## Requirements

### Requirement: A reconcile reads all watched prefixes at one store revision
Each reconcile SHALL base its decision on the facts of every prefix the controller watches as they were at a single
store revision, so a change committed in one store transaction is seen either whole or not at all. The revision the
read reports SHALL be the revision of the whole read, not of one prefix.

#### Scenario: An atomic change across two prefixes is never seen half-applied
- **GIVEN** a controller watching `alpha/` and `beta/`, with `alpha/item = 1` and `beta/item = 1`
- **WHEN** a writer commits `alpha/item = 2` and `beta/item = 2` in one transaction while the runner reads the controller's facts, at every point of that read
- **THEN** every reconcile sees both values equal (both 1 or both 2), never one of each
- Test: `controllers/TestReconcileNeverSeesHalfOfAnAtomicChange`

#### Scenario: The scheduler never acts on an instance that instance GC removed
- **GIVEN** a stopped instance with its `derived/instance/{id}/controller_stopped` marker, and the scheduler reconciling
- **WHEN** instance GC deletes the instance's facts and the marker in one transaction while the scheduler reads its facts
- **THEN** the scheduler writes no `derived/scheduler/unplaced/{id}/` fact and no placement for that instance
- Test: `integration/TestSchedulerNeverActsOnInstanceRemovedDuringItsRead`

#### Scenario: Each store serves several prefixes at one revision under a concurrent writer
- **GIVEN** a memory store, and in a second case an etcd store, with a writer that keeps committing transactions that set `alpha/counter` and `beta/counter` to the same new value, recording each commit's revision
- **WHEN** a reader reads both prefixes together many times while the writer runs
- **THEN** every read returns either the complete state before a commit or the complete state after it, never a mixture: both counters are equal
- **AND** the counter equals the value of the writer's last commit at or before the read's reported revision, so that revision is the one the facts were read at
- Test: `store/TestScanPrefixesSeesOneRevisionUnderConcurrentWriter`, `store/TestEtcdScanPrefixesSeesOneRevisionUnderConcurrentWriter`

### Requirement: A snapshot read fails whole and is never split
When any part of a reconcile's snapshot read fails, the whole read SHALL fail and return no facts, and the reconcile
SHALL commit nothing. A read covering more prefixes than the store serves at one revision, or whose response the
store can't deliver at once, SHALL fail with an error. The store SHALL NOT fall back to one read per prefix.

#### Scenario: A response too large to deliver fails the whole read
- **GIVEN** an etcd store whose client accepts responses up to a small limit, and two prefixes whose facts each fit that limit but together exceed it
- **WHEN** both prefixes are read together
- **THEN** the read returns an error and no facts, and the store makes no further read (no fall-back to one read per prefix)
- Test: `store/TestEtcdScanPrefixesFailsWholeWhenResponseTooLarge`

#### Scenario: A read over too many prefixes is refused
- **GIVEN** a memory store and an etcd store
- **WHEN** a read asks for 129 prefixes, one more than etcd serves in one transaction; and when it asks for none
- **THEN** the first is refused with an error naming the count and the limit, and nothing is read; the second returns no facts
- Test: `store/TestScanPrefixesRefusesMoreThanTheOperationLimit`, `store/TestEtcdScanPrefixesRefusesMoreThanTheOperationLimit`

#### Scenario: Every server controller fits one read
- **GIVEN** every controller the server runs, the optional ones included
- **WHEN** its watched prefixes are counted
- **THEN** each list fits the one-read limit; a controller added later with more prefixes fails the test
- Test: `cmd/cca/TestEveryServerControllerWatchFitsOneSnapshotRead`

#### Scenario: A failed read commits nothing
- **GIVEN** a controller that would write a fact, and a store whose read of its watched prefixes fails with an error
- **WHEN** the runner reconciles it
- **THEN** no fact is written, the reconcile reports the error, and the controller reconciles again once the store answers
- Test: `controllers/TestReconcileCommitsNothingWhenSnapshotReadFails`

#### Scenario: An authorized read checks every prefix
- **GIVEN** a principal allowed to read `desired/` and not `auth/`
- **WHEN** it reads `desired/` and `auth/` together through the authorized store, and then `desired/` alone
- **THEN** the first read is refused whole, returns no facts and audits the denied prefix; the second returns the facts and audits an allowed read
- Test: `security/TestAuthorizedStoreScanPrefixesChecksEveryPrefix`
