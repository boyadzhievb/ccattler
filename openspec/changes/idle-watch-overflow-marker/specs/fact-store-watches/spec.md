## ADDED Requirements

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
behavioural test, or only the owning milestone while its handling is deferred. Found by Go AST analysis, an unlisted
point, a missing test or a graph index that differs SHALL fail the suite.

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

#### Scenario: The graph index drifts from the inventory
- **GIVEN** the "Watch consumers" table in `design/graphs/CALL_GRAPH.md` with a row missing, an extra row, or a
  different classification, test or owner than the inventory
- **WHEN** the suite runs
- **THEN** it fails and names the row
- Test: `store/TestEveryProductionWatchConsumerIsClassified` (sub-case `graph index matches inventory`)
