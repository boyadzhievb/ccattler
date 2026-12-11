## ADDED Requirements

### Requirement: A trigger-only consumer runs a full cycle on every overflow marker
A component that uses watch events only as wake-ups, and reads the full state it acts on from the store in every
cycle, SHALL run such a cycle after every `EventOverflow`, and MAY keep reading the same stream. It SHALL discard what
it buffered from event contents before the marker. A component that applies event contents to state it holds SHALL
instead drop the stream and resync, as M298's consumer requirement states.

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
- **GIVEN** the gate key syncer's TLS fact forwarding, whose route watch channels the test controls
- **WHEN** either channel delivers `EventOverflow`, twice with an idle interval between
- **THEN** each marker signals a gate key change, as a TLS fact event does
- Test: `agent/TestGateKeySyncerSignalsOnOverflowMarker`

#### Scenario: Keyring codec
- **GIVEN** a keyring codec running its keyring watch over a memory store, whose watch channel the test controls
- **WHEN** a keyring fact is committed with no event for it and the channel delivers `EventOverflow`; then, after an
  idle interval of at least 1 second, the same happens with a second keyring fact
- **THEN** after each marker the codec refreshes its keyring and its state includes that fact
- Test: `security/TestKeyringWatchRefreshesOnOverflowMarker`
