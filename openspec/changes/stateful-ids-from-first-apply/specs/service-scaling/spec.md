# Spec Delta

## ADDED Requirements

### Requirement: A newly applied service gets instances only once it is completely stored
When an apply creates a service, the system SHALL NOT create an instance of it before every fact the apply stores for that service is
stored. At every store revision during the apply, a service that is declared and wants instances SHALL have all its other facts.
The declaration, the instance counts and the service's kind (stateful, per-node) SHALL become visible in one revision, and every
component that writes an instance count SHALL keep the count and the kind coherent.

#### Scenario: First apply of a stateful service
- **GIVEN** running controllers and a configuration with a service declared `stateful` with one instance
- **WHEN** the configuration is applied, and the controllers reconcile after every single stored fact
- **THEN** the only instance ever created is `{service}-0`
- Test: `TestStatefulFirstApplyAlwaysCreatesOrdinalInstance`

#### Scenario: Every service kind, every revision
- **GIVEN** a configuration with a stateless, a stateful and a per-node service, with volumes, probes and scaling limits
- **WHEN** it is applied to an empty store
- **THEN** at every revision, a service whose declaration and instance count are both stored has all its other applied facts
- Test: `TestApplyStoresServiceStartFactsLast`

#### Scenario: A deleted service is applied again
- **GIVEN** a service that is no longer declared, whose earlier instance counts are still stored
- **WHEN** it is applied again, now `stateful`
- **THEN** the only instances created are ordinal ones
- Test: `TestStatefulReapplyAfterDeletionCreatesOrdinalInstance`

#### Scenario: Both writers of the count
- **GIVEN** a new stateful and a new per-node service
- **WHEN** the count the instances are created from is written by the apply in one case, and by the intent resolver in the other
- **THEN** no revision shows the count without the kind, and every instance has the ID and the placement of its kind
- Test: `TestInstanceCountNeverVisibleWithoutServiceKind`

#### Scenario: An existing service is updated
- **GIVEN** a running stateful service with one instance
- **WHEN** it is applied with three instances and another image
- **THEN** the new instances are `{service}-1` and `{service}-2`, created with the new image, and `{service}-0` keeps its ID
- Test: `TestStatefulUpdateKeepsOrdinalInstances`

#### Scenario: The apply fails halfway
- **GIVEN** a store that fails before the last facts of a new service are stored
- **WHEN** the configuration is applied
- **THEN** the apply reports the error and no instance of the service is created; applying again completes it
- Test: `TestFailedApplyStartsNoInstance`

#### Scenario: An existing service with a random ID
- **GIVEN** a stateful service whose running instance has a random ID from an earlier version
- **WHEN** the same configuration is applied again
- **THEN** the instance is neither stopped nor replaced
- Test: `TestReapplyKeepsExistingStatefulInstance`
