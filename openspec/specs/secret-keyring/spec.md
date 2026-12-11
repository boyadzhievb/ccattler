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

### Requirement: The keyring replica report relies only on a lease the store granted
A control-plane replica SHALL write its keyring replica report under a lease only when the store granted one, and
renew only that lease. When the store reports no lease support, by granting lease 0, the replica SHALL write the
report as a plain fact and never call `RenewLease` with a lease the store did not grant.

#### Scenario: Store without leases
- **GIVEN** a replica on a store without leases (`--store memory`)
- **WHEN** the replica publishes its report on three ticks
- **THEN** `observed/keyring/replica/{node}` is stored with no lease, `RenewLease` is never called, and no
  `PutWithLease` names a lease other than 0
- Test: `TestKeyringReplicaReportWithoutLeaseSupport`

#### Scenario: Store with leases
- **GIVEN** a replica on a real etcd
- **WHEN** the replica publishes its report on two ticks
- **THEN** the report carries a lease etcd knows, and the second tick renews that same lease rather than granting a
  new one
- Test: `TestKeyringReplicaReportIsLeasedOnEtcd`
