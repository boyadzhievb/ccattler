# Spec Delta

## ADDED Requirements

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
