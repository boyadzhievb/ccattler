## MODIFIED Requirements

### Requirement: A watcher that falls behind learns of it before any later event
When changes for a watcher are dropped because it did not keep up, the watcher SHALL receive `EventOverflow` before
any change committed after a dropped one, and SHALL never receive a later change after a gap without that marker.
The marker SHALL reach the watcher without a further write: within 2 seconds after it has read the changes its
channel held, also when nothing is committed after the dropped ones. Each gap SHALL get its own marker.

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

#### Scenario: A second gap on the same watch, idle store
- **GIVEN** a watch whose consumer read the held changes and the `EventOverflow` of a first gap, and kept reading
  the same channel
- **WHEN** the consumer again reads nothing while more changes are committed than its channel holds, nothing is
  committed afterwards, and the consumer then reads
- **THEN** after the changes the channel held, it reads a second `EventOverflow` within 2 seconds, with no further
  write to the store
- Test: `TestStoreContract`, case `OverflowMarkerReachesIdleWatcherAgain`, on every backend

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

## ADDED Requirements

### Requirement: One transaction's changes reach a caught-up watcher whole
A watcher that has read every earlier event SHALL receive all changes of one transaction of up to
`TransactionOperationLimit` operations under its key or prefix, in order and without `EventOverflow`, on every
backend.

#### Scenario: Transaction at the operation limit
- **GIVEN** a prefix watch on `/t/` whose consumer has read every earlier event
- **WHEN** one transaction puts `TransactionOperationLimit` keys under `/t/`, and the consumer then reads
- **THEN** it receives all of those puts, in revision order, and no `EventOverflow`
- Test: `TestStoreContract`, case `TransactionAtLimitReachesCaughtUpWatcher`, on every backend
