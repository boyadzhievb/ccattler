# fact-store-watches Specification

## Purpose
States what a watch that starts from a past revision delivers, so that a consumer either gets every event since that
revision or learns at once that it must resync, and what the consumer then does.

## Requirements

### Requirement: A watch from a past revision delivers its whole replay or only an overflow marker
When a watch starts from a past revision that the memory store's history still holds, the store SHALL deliver every
matching event, in order, if they fit the watch's channel, and otherwise only one `EventOverflow` and no replay event.
Either SHALL be in the channel when `Watch` returns, without a later write. Live events SHALL follow the marker.

#### Scenario: Replay shorter than the channel
- **GIVEN** a memory store whose watch channel holds N events, and fewer than N writes under prefix `p` after revision R
- **WHEN** a watch on `p` starts from revision R + 1
- **THEN** it receives every one of those writes, in revision order, and no `EventOverflow`
- Test: `TestWatchReplayLongerThanBufferSignalsOverflow` (sub-case `below capacity`)

#### Scenario: Replay exactly as long as the channel
- **GIVEN** the same store with exactly N writes under `p` after revision R
- **WHEN** a watch on `p` starts from revision R + 1 and its consumer reads N events before anything else is written
- **THEN** it receives all N writes, in revision order, and no `EventOverflow`
- Test: `TestWatchReplayLongerThanBufferSignalsOverflow` (sub-case `exactly capacity`)

#### Scenario: Replay longer than the channel, idle store
- **GIVEN** the same store with N + 1 writes under `p` after revision R, and no write after them
- **WHEN** a watch on `p` starts from revision R + 1
- **THEN** its first event is `EventOverflow`, received with no further write to the store, and none of the N + 1
  writes is delivered
- Test: `TestWatchReplayLongerThanBufferSignalsOverflow`

#### Scenario: Live write after an overflowed replay
- **GIVEN** the watch from the previous scenario
- **WHEN** a new fact is written under `p`
- **THEN** the watch delivers `EventOverflow` first and that write after it
- Test: `TestWatchReplayLongerThanBufferSignalsOverflow` (sub-case `live events follow the marker`)

### Requirement: Consumers of a watch from a past revision resync on an overflow marker
A component that watches from a past revision SHALL treat `EventOverflow`, also as its first event, as a broken stream:
it SHALL stop using that stream and release its watch, resync from a fresh snapshot and open a new watch, and SHALL NOT
act on any later event of the old stream.

#### Scenario: Event projector gets the marker as the first event of a re-opened watch
- **GIVEN** the controllers' event projector on a memory store with a small watch channel, whose watch on a prefix is
  re-opened from a past revision with more history under that prefix than the channel holds
- **WHEN** the re-opened watch delivers `EventOverflow` as its first event
- **THEN** the projector resyncs from a scan and opens a new watch, the old watch's context is cancelled, and a fact
  written afterwards reaches the controllers
- Test: `TestEventProjectorResyncsWhenReplayOverflows`

#### Scenario: Team watch whose replay does not fit
- **GIVEN** a team watch on a memory store with a small watch channel, where more facts than the channel holds are
  written under its prefix between its snapshot and its store watch
- **WHEN** the stream starts
- **THEN** it delivers none of those facts, ends with the close frame "events may have been missed; reconnect", and
  its store watch's context is cancelled
- Test: `TestTeamWatchEndsWhenReplayOverflows`

### Requirement: A trigger-only consumer runs a full cycle on every overflow marker
A component that uses watch events only as wake-ups SHALL run a full cycle after every `EventOverflow`, reading fresh
state that includes every change committed before the marker, never a cache or snapshot taken earlier. It MAY keep
the stream, and SHALL discard what it buffered from event contents before the marker. A component that applies event
contents to state it holds SHALL instead drop the stream and resync (M298).

#### Scenario: Controller runner
- **GIVEN** a controller run by the runner over a memory store, whose watch channel the test controls
- **WHEN** a fact under the controller's prefix is committed with no event for it and the channel delivers
  `EventOverflow`; then, after an idle interval of at least 1 second, the same happens with a second fact
- **THEN** after each marker the controller runs a cycle whose facts include that fact, and the runner opens no new
  watch
- Test: `controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker`

#### Scenario: Node agent
- **GIVEN** a node agent over a memory store, whose placement watch channel the test controls
- **WHEN** a placement for the node is committed with no event for it and the channel delivers `EventOverflow`; then,
  after an idle interval of at least 1 second, the same happens with a second placement
- **THEN** after each marker the agent runs a cycle that acts on that placement, and opens no new watch
- Test: `agent/TestAgentRunsFullCycleOnEveryOverflowMarker`

#### Scenario: Gate key syncer
- **GIVEN** a running gate key syncer over a memory store, whose route watch channels the test controls, with a
  fetcher that answers from the store's current gate TLS facts, after its first sync
- **WHEN** a gate's TLS fact changes with no event for it and a route channel delivers `EventOverflow`; then, after
  an idle interval of at least 1 second, the same happens with a second change
- **THEN** after each marker the syncer runs a full key sync whose delivery includes that change, within a few
  seconds and without waiting for the 5-minute fallback fetch, and it opens no new watch
- Test: `agent/TestGateKeySyncerSyncsOnOverflowMarker`

#### Scenario: Keyring codec
- **GIVEN** a keyring codec running its keyring watch over a memory store, whose watch channel the test controls
- **WHEN** a keyring fact is committed with no event for it and the channel delivers `EventOverflow`; then, after an
  idle interval of at least 1 second, the same happens with a second keyring fact
- **THEN** after each marker the codec refreshes its keyring and its state includes that fact
- Test: `security/TestKeyringWatchRefreshesOnOverflowMarker`

### Requirement: Every production watch consumer is classified and tested
Every production point that acquires a store watch, directly or through a helper that hands out a watch channel,
SHALL be listed in one inventory as `incremental`, `trigger-only` or `API stream`, with its owning milestone and its
behavioural test. No kind may be listed without a test. Found by Go AST analysis, an unlisted point, a missing test
or a graph index that differs SHALL fail the suite.

#### Scenario: A new watch consumer without a classification
- **GIVEN** a production store watch call, or a call to a helper that returns a watch channel, that is not in the
  inventory
- **WHEN** the suite runs
- **THEN** it fails and names the file, function and line of the unlisted acquisition point
- Test: `store/TestEveryProductionWatchConsumerIsClassified` (sub-cases `unlisted call fails`, `unlisted helper call
  fails`)

#### Scenario: An entry that names a missing test
- **GIVEN** an inventory entry whose behavioural test function does not exist in the named package
- **WHEN** the suite runs
- **THEN** it fails and names the entry
- Test: `store/TestEveryProductionWatchConsumerIsClassified` (sub-case `missing test fails`)

#### Scenario: An API stream listed without a test
- **GIVEN** an inventory entry of kind `API stream` with an owning milestone and no behavioural test
- **WHEN** the suite runs
- **THEN** it fails and names the entry
- Test: `store/TestEveryProductionWatchConsumerIsClassified` (sub-case `API stream without test fails`)

#### Scenario: The graph index drifts from the inventory
- **GIVEN** the "Watch consumers" table in `design/graphs/CALL_GRAPH.md` with a row missing, an extra row, or a
  different classification, test or owner than the inventory
- **WHEN** the suite runs
- **THEN** it fails and names the row
- Test: `store/TestEveryProductionWatchConsumerIsClassified` (sub-case `graph index matches inventory`)
