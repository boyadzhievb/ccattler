## MODIFIED Requirements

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
