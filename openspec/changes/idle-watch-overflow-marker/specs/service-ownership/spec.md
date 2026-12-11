## MODIFIED Requirements

### Requirement: A forced end of a team watch is reported to the client
When a team watch ends because it may have missed an event, could not read what decides an event's visibility, or
found that an instance it delivered now belongs elsewhere, the server SHALL send a close frame with a reason before
closing, and `cca watch` SHALL print the reason and exit non-zero. Such an end SHALL never look like a normal end. A
missed event SHALL end the stream also when nothing is written after it.

#### Scenario: The server reports why a team watch ended
- **GIVEN** a `team/payments` watch on `observed/instance/`
- **WHEN** the stream ends because an event was missed, and in a second case because a visibility lookup failed
- **THEN** each response ends with an `event: closed` frame whose reason says events may have been missed and the client should reconnect
- Test: `api/TestForcedTeamWatchEndSendsCloseFrame`

#### Scenario: A team watch that missed events on an idle store ends
- **GIVEN** a `team/payments` watch on `desired/service/` whose reader stalls while more of `checkout`'s facts are
  committed than the stream's store watch holds, and nothing is written after them
- **WHEN** the reader resumes
- **THEN** after the facts the store watch held, the response ends with the `event: closed` frame saying events may
  have been missed, within 2 seconds and with no further write to the store
- Test: `api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents`

#### Scenario: cca watch exits non-zero on a forced end
- **GIVEN** `cca watch` reading a stream that ends with that close frame
- **WHEN** the stream closes
- **THEN** `cca watch` prints the reason and exits non-zero
- Test: `cmd/cca/TestWatchReportsForcedTeamStreamEnd`
