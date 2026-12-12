# api-watch-streams Specification

## Purpose

States what the API event streams (`/api/watch`, `/api/events/stream`, `/api/audit?follow`) and the CLI commands
that read them do when events may have been lost, so a client always learns of a gap and never reads past it.

## Requirements

### Requirement: A stream that may have missed events ends with the close frame
When an API event stream may have lost an event, because its reader fell behind or the store reported an overflow
or a compaction, the server SHALL send the events it already held and then end the stream with the close frame
"events may have been missed; reconnect". This SHALL happen within 2 seconds of the reader taking the held events,
also when nothing is written afterwards. No event committed after the gap SHALL be sent.

#### Scenario: Cluster-scope watch on an idle store
- **GIVEN** a cluster-scope `/api/watch` on `desired/service/` whose reader stalls while more facts are committed
  under it than the stream holds, and nothing is written after them
- **WHEN** the reader resumes
- **THEN** after the facts the stream held, the response ends with the close frame "events may have been missed;
  reconnect", within 2 seconds and with no further write to the store
- Test: `api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents`

#### Scenario: Event stream on an idle store
- **GIVEN** a `/api/events/stream` reader that stalls while more `event/` facts are committed than the stream
  holds, and nothing is written after them
- **WHEN** the reader resumes
- **THEN** after the events the stream held, the response ends with the same close frame within 2 seconds, with no
  further write
- Test: `api/TestEventStreamEndsOnIdleStoreAfterMissedEvents`

#### Scenario: Audit follow on an idle store
- **GIVEN** a `/api/audit?follow=true` reader that stalls while more audit entries are committed than its store
  watch holds, and nothing is written after them
- **WHEN** the reader resumes
- **THEN** after the entries the stream held, the response ends with the same close frame within 2 seconds, with no
  further write
- Test: `api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents`

#### Scenario: Writes continue after the gap
- **GIVEN** each of the three streams, with a stalled reader that missed events while a writer keeps committing
  numbered facts under its prefix
- **WHEN** the reader resumes and the writer stops after the stream has ended
- **THEN** the response holds the facts the stream held, in order, then the close frame, and no fact committed after
  the first one it missed
- Test: `api/TestEventStreamsSendNothingAfterMissedEvents` (sub-cases `watch`, `events`, `audit`)

#### Scenario: The store reports an overflow or a compaction
- **GIVEN** each of the three streams, whose store watch delivers `EventOverflow` or `EventCompacted`
- **WHEN** the stream reads that marker
- **THEN** the response ends with the close frame "events may have been missed; reconnect"
- Test: `api/TestEventStreamsEndOnStoreMarker` (sub-cases per stream and marker)

### Requirement: A stream whose store watch ends is never ended like a normal stream
When the store watch behind an API event stream ends while the request is still open, the server SHALL end the stream
with the close frame "events may have been missed; reconnect". When the shared watch behind the cluster-scope streams
ends, every stream on that prefix SHALL end this way, and a stream opened afterwards SHALL receive later events.

#### Scenario: The watch channel closes
- **GIVEN** each of the three streams, whose store watch channel closes while the client is still reading
- **WHEN** the stream sees the channel closed
- **THEN** the response ends with the close frame, not with a bare end of stream
- Test: `api/TestEventStreamsEndWhenTheirWatchCloses` (sub-cases `watch`, `events`, `audit`)

#### Scenario: The shared watch of a prefix ends
- **GIVEN** two cluster-scope `/api/watch` streams on `desired/service/`, served by one shared store watch that then
  ends by itself
- **WHEN** a third stream on `desired/service/` is opened and a fact is committed under it
- **THEN** both earlier streams end with the close frame, and the third stream receives the fact
- Test: `api/TestClusterWatchesRecoverWhenTheSharedWatchEnds`

### Requirement: A lagging stream does not affect other streams on the same prefix
When one cluster-scope stream falls behind and ends, every other stream served by the same shared watch SHALL keep
receiving every event in revision order and SHALL stay open.

#### Scenario: One reader stalls, another keeps reading
- **GIVEN** two cluster-scope `/api/watch` streams on `desired/service/`, one whose reader stalls and one that keeps
  reading
- **WHEN** more facts are committed than a stream holds, and then one more
- **THEN** the stalled stream ends with the close frame, and the other receives every fact in revision order and
  stays open
- Test: `api/TestClusterWatchLaggingReaderDoesNotAffectOthers`

### Requirement: One transaction reaches a caught-up stream whole
A cluster-scope `/api/watch` whose reader has taken every earlier event SHALL receive all changes of one transaction
of up to `TransactionOperationLimit` operations under its prefix, in order, and SHALL stay open.

#### Scenario: Transaction at the operation limit
- **GIVEN** a cluster-scope `/api/watch` on `desired/service/` whose reader has read a first fact written to confirm
  it is caught up
- **WHEN** one transaction puts `TransactionOperationLimit` (128) keys under `desired/service/`
- **THEN** the reader receives all 128 puts in revision order, and the stream has no close frame
- Test: `api/TestClusterWatchReceivesTransactionAtLimitWhole`

### Requirement: A stream that ends without a close frame is reported by the CLI
`cca watch`, `cca events --follow` and `cca audit --follow` SHALL exit non-zero when the server ends their stream.
With a close frame, they SHALL print its reason. When the stream ends remotely without one (connection lost, server
stopped), they SHALL print every event received before the end and then "stream ended unexpectedly without a close
frame; reconnect". Ending the command locally, such as with Ctrl-C, is not such an end.

#### Scenario: The server sends a close frame
- **GIVEN** each of the three commands reading a stream that ends with the close frame "events may have been missed;
  reconnect"
- **WHEN** the stream ends
- **THEN** the command prints "stream ended by the server: events may have been missed; reconnect" and exits 1
- Test: `cmd/cca/TestStreamCommandsReportServerClose`

#### Scenario: The stream ends without a close frame
- **GIVEN** each of the three commands reading a stream that sends one event and then ends with no close frame, while
  the command is still reading
- **WHEN** the stream ends
- **THEN** the command prints the event, then "stream ended unexpectedly without a close frame; reconnect" on stderr,
  and exits 1
- Test: `cmd/cca/TestStreamCommandsReportEndWithoutCloseFrame` (sub-cases `watch`, `events --follow`,
  `audit --follow`)
