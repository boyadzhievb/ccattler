# secret-keyring Specification

## Purpose
States how control-plane replicas create and load the secret keyring at first start, so that simultaneous starts
converge on one keyring and only a truly damaged keyring is refused.

## Requirements

### Requirement: Simultaneous first starts converge on one keyring
When several replicas start on a store without a keyring, exactly one keyring SHALL be created. Every replica SHALL
load it and start, including a replica that read `keyring/active` as absent just before another replica committed
the keyring.

#### Scenario: Another replica commits between the check and the scan
- **GIVEN** a replica that has read `keyring/active` as absent
- **WHEN** another replica commits its bootstrap transaction before this replica scans `keyring/`
- **THEN** this replica starts with the committed keyring, and no "keyring is incomplete" error is reported
- Test: `TestKeyringBootstrapToleratesConcurrentWinner`

#### Scenario: Four replicas at once
- **GIVEN** an empty store
- **WHEN** four replicas start at the same time
- **THEN** all four start, and each opens the others' envelopes
- Test: `TestKeyringConcurrentBootstrapAgrees`, under `-race -count=200`

### Requirement: A damaged keyring is still refused
A replica SHALL still refuse to start when keyring keys exist and `keyring/active` is missing in the same read, or
when v2 envelopes exist without a keyring. It SHALL never create a new keyring over existing data.

#### Scenario: Keys without an active version
- **GIVEN** a store with `keyring/kek/1` but no `keyring/active`
- **WHEN** a replica starts
- **THEN** it refuses with "keyring is incomplete", and the store is unchanged
- Test: `TestKeyringRefusesRebootstrapOverExistingData`
