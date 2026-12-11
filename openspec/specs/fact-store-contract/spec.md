# fact-store-contract Specification

## Purpose
States the guarantees every fact store backend gives its callers, and requires that each backend the server and
agent can select is proven against them by one suite, so the test store and etcd cannot drift apart unnoticed.

## Requirements

### Requirement: Every selectable store backend runs the contract suite
The store contract suite SHALL run every case against each backend `cca server` and `cca agent` accept for
`--store`, taken from the same list the daemons read; a lease case runs on the backends whose declared lease support
it covers. A listed backend without a contract harness, or a harness for
a backend the daemons do not accept, SHALL fail the suite. The etcd backend SHALL run against a real etcd in the
required CI `test` job.

#### Scenario: Both backends are covered in CI
- **GIVEN** `--store` accepts `memory` and `etcd`
- **WHEN** the `test` job runs the suite with the `etcd_integration` tag
- **THEN** every case runs once on `memory` and once on a real single-member etcd, and the job fails if any case
  fails
- Test: `TestStoreContract`; CI job `test` in `.github/workflows/test.yml`

#### Scenario: A backend without a harness
- **GIVEN** the backend list names a backend that has no contract harness
- **WHEN** the coverage check runs
- **THEN** it fails and names that backend
- Test: `TestStoreContractCoversEveryBackend` (sub-case `backend without harness`)

#### Scenario: A harness without a backend
- **GIVEN** a contract harness for a name the daemons do not accept
- **WHEN** the coverage check runs
- **THEN** it fails and names that harness
- Test: `TestStoreContractCoversEveryBackend` (sub-case `harness without backend`)

#### Scenario: An unknown backend is refused
- **WHEN** `cca server --store sqlite` or `cca agent --store sqlite` starts
- **THEN** it exits 1, and the message names `sqlite` and lists the accepted backends `memory, etcd`
- Test: `TestDaemonsRefuseUnknownStoreBackend`

#### Scenario: No etcd binary
- **GIVEN** the `etcd_integration` tag, no `ETCD_BIN` and no `etcd` on `PATH`
- **WHEN** a test asks the harness for an etcd
- **THEN** the test fails with a message naming `ETCD_BIN`; it is never skipped
- Test: `TestEtcdHarnessRefusesMissingBinary`

### Requirement: Reads and plain writes behave the same on every backend
On every backend a missing key SHALL be `ErrKeyNotFound` for Get and Delete; a scan SHALL return only the keys under
its prefix, sorted by key; a put SHALL return a revision higher than any before it; a plain put of an unchanged value
SHALL keep the fact's revision and deliver no event; and a value returned to or passed by a caller SHALL be a copy
the store does not share.

#### Scenario: Missing key
- **WHEN** Get or Delete names a key that does not exist
- **THEN** each returns `ErrKeyNotFound` and the revision does not change
- Test: `TestStoreContract`, case `MissingKeyIsNotFound`, on every backend

#### Scenario: Scan by prefix
- **GIVEN** `/a/2`, `/a/1`, `/ab/1` and `/b/1` stored
- **WHEN** the store scans `/a/`
- **THEN** it returns `/a/1` then `/a/2`, and nothing else
- Test: `TestStoreContract`, case `ScanReturnsPrefixSortedByKey`, on every backend

#### Scenario: Unchanged plain put
- **GIVEN** `k = v` at revision R and a watch on `k`
- **WHEN** `Put(k, v)` is called
- **THEN** it returns R, `k`'s revision stays R, and the watch receives no event
- Test: `TestStoreContract`, case `UnchangedPlainPutIsSkipped`, on every backend

#### Scenario: Values are copies
- **WHEN** a caller changes the byte slice it put, or the one Get or Scan returned
- **THEN** a later Get returns the stored value unchanged
- Test: `TestStoreContract`, case `ValuesAreCopies`, on every backend

### Requirement: The store revision is one counter shared by all writes
Each committed write SHALL advance one store-wide revision, and all operations of one transaction SHALL share one
revision. A transaction that writes nothing SHALL NOT advance it. A scan's revision SHALL be at least the revision of
every fact it returns, and a read of several prefixes at one revision SHALL see one revision while another writer
commits.

#### Scenario: A transaction's operations share one revision
- **WHEN** a transaction puts `k1` and `k2` and deletes `k3`
- **THEN** `k1` and `k2` carry the same revision, which is the store revision afterwards, and the delete event for
  `k3` carries it too
- Test: `TestStoreContract`, case `TransactionSharesOneRevision`, on every backend

#### Scenario: A failed compare without failure operations
- **GIVEN** the store at revision R
- **WHEN** a transaction's compare fails and it has no failure operations
- **THEN** the store revision stays R
- Test: `TestStoreContract`, case `FailedCompareWritesNothing`, on every backend

#### Scenario: Snapshot read under a concurrent writer
- **GIVEN** a writer that keeps updating keys under two prefixes in single transactions
- **WHEN** the store reads both prefixes at one revision, many times
- **THEN** every read reports one revision and never mixes facts from two revisions
- Test: `TestStoreContract`, case `SnapshotReadSeesOneRevision`, on every backend

### Requirement: Transactions apply all or nothing
A transaction SHALL apply its success operations only when every compare holds, where revision 0 means the key is
absent, and otherwise SHALL apply only its failure operations; never a mix. A transaction over the store's operation
limit SHALL be refused with `ErrTransactionTooLarge` and nothing written; one at the limit SHALL succeed.

#### Scenario: Compare holds
- **GIVEN** `k` at revision R
- **WHEN** a transaction compares `k` at R and puts `k = v2`
- **THEN** it reports success and `k = v2`
- Test: `TestStoreContract`, case `TransactionAppliesSuccessOps`, on every backend

#### Scenario: Compare fails
- **GIVEN** `k` at revision R
- **WHEN** a transaction compares `k` at R - 1, puts `k = v2` on success and `f = 1` on failure
- **THEN** it reports failure, `k` is unchanged and `f = 1`
- Test: `TestStoreContract`, case `TransactionAppliesFailureOps`, on every backend

#### Scenario: Create only if absent
- **WHEN** two transactions each compare `k` at revision 0 and put `k`
- **THEN** exactly one succeeds
- Test: `TestStoreContract`, case `TransactionCreateIfAbsent`, on every backend

#### Scenario: Operation limit
- **WHEN** a transaction has one operation more than the limit, and another exactly the limit
- **THEN** the first returns `ErrTransactionTooLarge` and writes nothing, and the second succeeds
- Test: `TestStoreContract`, case `TransactionOperationLimit`, on every backend

### Requirement: Concurrent compare-and-swap loses no update
When several writers update the same key at once by reading it and committing a transaction that compares its
revision, at most one SHALL succeed for each revision read, and every successful update SHALL be in the final value.

#### Scenario: Eight writers increment one counter
- **GIVEN** a counter key at 0
- **WHEN** eight writers each add 1 fifty times, each retrying on a failed compare
- **THEN** the counter ends at 400, and no two successful transactions carry the same revision
- Test: `TestStoreContract`, case `ConcurrentCompareAndSwapLosesNoUpdate`, on every backend

### Requirement: A put in a transaction is written even when its value is unchanged
A put inside a transaction SHALL get a new revision and deliver a watch event even when the value is unchanged, as
etcd does, on every backend. A plain put of an unchanged value SHALL keep being skipped.

#### Scenario: Unchanged put in a transaction
- **GIVEN** `k = v` at revision R and a watch on `k`
- **WHEN** a transaction puts `k = v`
- **THEN** `k`'s revision is greater than R and the watch receives a put event for `k`
- Test: `TestStoreContract`, case `TransactionUnchangedPutIsWritten`, on every backend

### Requirement: Watches deliver every change in revision order
A watch SHALL deliver each committed change to the watched key, or under the watched prefix, exactly once and in
ascending revision order, also while several writers commit at once. A put event SHALL carry the previous value when
there was one. Cancelling the watch's context SHALL close its channel.

#### Scenario: Exact key and prefix
- **GIVEN** a watch on key `/a` and a prefix watch on `/a/`
- **WHEN** `/a`, `/a/1` and `/ab` are written
- **THEN** the key watch gets only `/a`, and the prefix watch gets only `/a/1`
- Test: `TestStoreContract`, case `WatchMatchesKeyOrPrefix`, on every backend

#### Scenario: Concurrent writers
- **GIVEN** a prefix watch on `/w/`
- **WHEN** four writers commit 100 puts and deletes each under `/w/` at the same time
- **THEN** the watch receives all 400 changes once each, in strictly ascending revision order
- Test: `TestStoreContract`, case `WatchOrdersConcurrentWriters`, on every backend

#### Scenario: Update and delete
- **WHEN** `k = v1`, then `k = v2`, then `k` is deleted
- **THEN** the watch receives a put with no previous value, a put whose previous value is `v1`, and a delete of `k`
- Test: `TestStoreContract`, case `WatchCarriesPreviousValueAndDeletes`, on every backend

#### Scenario: Cancelled watch
- **WHEN** the watch's context is cancelled
- **THEN** its channel is closed and later writes are not delivered to it
- Test: `TestStoreContract`, case `WatchClosesOnCancel`, on every backend

### Requirement: A watch from a revision replays what it missed
A watch with a start revision SHALL first deliver every change committed at or after that revision, then live
changes, with no change missed or repeated between them. A consumer that scans and then watches from the scan's
revision + 1 SHALL see every change committed after its scan exactly once.

#### Scenario: Scan, writes, then watch
- **GIVEN** a scan of `/s/` at revision R
- **WHEN** three puts and a delete under `/s/` are committed, then a watch on `/s/` starts at R + 1, then one more
  put is committed
- **THEN** the watch receives the five changes once each, in order
- Test: `TestStoreContract`, case `WatchFromRevisionReplaysTheGap`, on every backend

#### Scenario: Start revision in the future
- **WHEN** a watch starts at the current revision + 1
- **THEN** it receives nothing until the next write, then that write
- Test: `TestStoreContract`, case `WatchFromNextRevisionWaits`, on every backend

### Requirement: A watcher that falls behind learns of it before any later event
When changes for a watcher are dropped because it did not keep up, the watcher SHALL receive `EventOverflow` before
any change committed after a dropped one. The marker SHALL arrive within 2 seconds after the watcher has read the
changes its channel held, also when nothing is committed after the dropped ones. Each gap SHALL get exactly one
marker, also when a later change arrives first.

#### Scenario: Slow consumer, then a further write
- **GIVEN** a watch whose consumer reads nothing while more changes are committed than its channel holds
- **WHEN** one more change is committed and the consumer then reads
- **THEN** after the changes the channel held, it reads `EventOverflow` before any later change
- Test: `TestStoreContract`, case `OverflowMarkerPrecedesLaterChanges`, on every backend

#### Scenario: Slow consumer on an idle store
- **GIVEN** the same watch, with no change committed after the dropped ones
- **WHEN** the consumer reads
- **THEN** after the changes the channel held, it reads `EventOverflow` within 2 seconds, with no further write to
  the store
- Test: `TestStoreContract`, case `OverflowMarkerReachesIdleWatcher`, on every backend

#### Scenario: Two gaps on the same watch, with an idle interval between them
- **GIVEN** a watch whose consumer stalled while more changes were committed than its channel holds, with nothing
  committed afterwards, and then read the held changes and the first gap's `EventOverflow`
- **WHEN** the store stays idle for at least 1 second while the consumer keeps reading the same channel, the consumer
  then stalls again while more changes are committed than its channel holds, nothing is committed afterwards, the
  consumer reads, and then one more change is committed
- **THEN** the consumer reads, in this order: the first gap's held changes, one `EventOverflow`, nothing during the
  idle interval, the second gap's held changes, one `EventOverflow` within 2 seconds with no further write, and the
  last change
- Test: `TestStoreContract`, case `OverflowMarkerReachesIdleWatcherAgain`, on every backend

#### Scenario: A later change arriving while the marker is owed
- **GIVEN** a watch whose consumer stalled while more changes were committed than its channel holds
- **WHEN** the consumer frees two slots by reading two held changes, and one more change is committed while the
  store may be retrying the marker, repeated over several rounds
- **THEN** in every round the consumer reads the rest of the held changes, exactly one `EventOverflow`, then the
  later change, and nothing else within 2 seconds: never a second marker for the gap, and never the later change
  without the marker in front of it
- Test: `TestStoreContract`, case `OverflowMarkerSentOncePerGap`, on every backend

### Requirement: Compaction ends a watch, and a rescan recovers
A watch whose start revision has been compacted SHALL receive `EventCompacted` and then have its channel closed. A
consumer that then scans and watches from the scan's revision + 1 SHALL end with exactly the store's facts, including
changes committed while it resynced (M269 guarantee C8).

#### Scenario: Watch from a compacted revision
- **GIVEN** the store's history up to revision R compacted
- **WHEN** a watch starts at a revision at or below R
- **THEN** it receives `EventCompacted` and its channel is closed
- Test: `TestStoreContract`, case `WatchFromCompactedRevisionIsCompacted`, on every backend

#### Scenario: Resync after compaction converges
- **GIVEN** a consumer whose watch received `EventCompacted`, and a writer still committing under its prefix as fast
  as it can, with no limit on the changes the consumer has not read yet
- **WHEN** the consumer rescans, watches from the scan's revision + 1, rescans again on every `EventOverflow` or
  `EventCompacted`, and the writer stops
- **THEN** the consumer's copy equals a final scan of the prefix
- Test: `TestStoreContract`, case `ResyncAfterCompactionConverges`, on every backend

### Requirement: One transaction's changes reach a caught-up watcher whole
A watcher that has read every earlier event SHALL receive all changes of one transaction of up to
`TransactionOperationLimit` operations under its key or prefix, in order and without `EventOverflow`, on every
backend. This covers one transaction reaching a caught-up watcher only. Concurrent writes or a consumer that does not
keep up can still overflow the watch, and the watcher then learns of it by `EventOverflow`.

#### Scenario: Transaction at the operation limit
- **GIVEN** a prefix watch on `/t/` whose consumer has read every earlier event, including a first change written to
  confirm that it is caught up
- **WHEN** exactly one transaction puts `TransactionOperationLimit` (128) keys under `/t/`, and the consumer then
  reads
- **THEN** it receives all 128 puts, in revision order, and no `EventOverflow`
- Test: `TestStoreContract`, case `TransactionAtLimitReachesCaughtUpWatcher`, on every backend

### Requirement: A store supports leases fully or reports that it has none
A backend SHALL either support leases or report that it has none, and the suite SHALL check which one each backend
declares. With leases, a key put with a lease SHALL report it, be deleted with a delete event when the lease expires
unrenewed or is revoked, and stay while it is renewed. Without leases, `GrantLease` SHALL return 0 without advancing
the revision, and a put with lease 0 SHALL be a plain put. A lease ID the store did not grant SHALL be refused.

#### Scenario: Declared lease support matches the store
- **GIVEN** each backend's harness declares whether it supports leases (`etcd`: yes, `memory`: no)
- **WHEN** the suite grants a lease on that backend
- **THEN** a backend declared with leases returns a lease ID other than 0, and one declared without returns 0; any
  other answer fails the case
- Test: `TestStoreContract`, case `LeaseSupportMatchesDeclaration`, on every backend

#### Scenario: Lease expires
- **GIVEN** a backend with leases, `k` put with a lease of the shortest TTL it allows, and a watch on `k`
- **WHEN** the lease is not renewed for longer than its TTL
- **THEN** `k` is gone and the watch receives a delete of `k`
- Test: `TestStoreContract`, case `LeaseExpiryDeletesKeys`, on backends with leases

#### Scenario: Lease renewed
- **GIVEN** the same backend and key
- **WHEN** the lease is renewed within each TTL for three TTLs
- **THEN** `k` is still stored and reports the lease
- Test: `TestStoreContract`, case `LeaseRenewalKeepsKeys`, on backends with leases

#### Scenario: Lease revoked
- **GIVEN** the same backend and key
- **WHEN** the lease is revoked
- **THEN** `k` is gone at once and the watch receives a delete of `k`
- Test: `TestStoreContract`, case `LeaseRevokeDeletesKeys`, on backends with leases

#### Scenario: A store without leases says so
- **GIVEN** a backend without leases at revision R
- **WHEN** `GrantLease` is called, then `PutWithLease(k, v, 0)`
- **THEN** `GrantLease` returns 0 with no error and the revision is still R; `k = v` is stored with no lease, as a
  plain put would store it
- Test: `TestStoreContract`, case `NoLeaseSupportIsReported`, on backends without leases

#### Scenario: A lease the store did not grant
- **WHEN** `RenewLease` or `PutWithLease` is called with a lease ID the store never granted
- **THEN** each returns an error, and nothing is written
- Test: `TestStoreContract`, case `UngrantedLeaseIsRefused`, on every backend

### Requirement: A closed store refuses work
After `Close`, every read, write, transaction and new watch SHALL return `ErrStoreClosed`, and every watch channel
that was open SHALL be closed.

#### Scenario: Operations after close
- **GIVEN** a store with an open watch
- **WHEN** the store is closed and then Get, Put, Delete, Scan, Transaction and Watch are called
- **THEN** each returns `ErrStoreClosed`, and the open watch's channel is closed
- Test: `TestStoreContract`, case `ClosedStoreRefusesWork`, on every backend

### Requirement: A known gap is explicit and strict
A case that a backend does not yet meet SHALL be listed as a known gap that names the backend, the case and the
milestone that fixes it. The case SHALL still run and SHALL be required to fail. If it passes, the suite SHALL fail
until the entry is removed; an entry without a milestone, or naming an unknown case or backend, SHALL fail the suite.

#### Scenario: Gap still open
- **GIVEN** a known gap entry for a case that fails on its backend, naming the milestone that fixes it
- **WHEN** the suite runs and the case fails on that backend
- **THEN** the suite passes and its output names the gap and its milestone
- Test: `TestStoreContractKnownGapsAreStrict` (sub-case `open gap passes`)

#### Scenario: Gap closed but still listed
- **GIVEN** a known gap entry for a case that passes on its backend
- **WHEN** the suite runs
- **THEN** it fails and says to remove the entry
- Test: `TestStoreContractKnownGapsAreStrict` (sub-case `closed gap fails`)

#### Scenario: Malformed entry
- **GIVEN** a known gap entry with no milestone, or naming a case or backend that does not exist
- **WHEN** the suite runs
- **THEN** it fails and names the entry
- Test: `TestStoreContractKnownGapsAreStrict` (sub-case `malformed entry fails`)
