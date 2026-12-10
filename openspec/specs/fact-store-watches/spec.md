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
