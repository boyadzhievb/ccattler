# Spec Delta

## REMOVED Requirements

### Requirement: An interrupted exclusive attach is repaired
**Reason**: M320 saves an exclusive attachment in one transaction (user decision D3, 2026-12-17), so a host path
write and a record write can no longer fail separately. The requirement is replaced by "An exclusive attach saves
the whole record or nothing and is retried", which keeps the guarantee that an instance never starts without a
valid volume mount and adds that a failed attach leaves no partial record.
**Migration**: The scenarios "The host path write fails once" (`TestAgentRetriesExclusiveAttachAfterHostPathWriteFailure`)
and "Saving the attachment fails" (`TestAgentAttachReturnsVolumeRecordWriteError`) become the scenario "An attachment
transaction fails" (`TestAgentAttachTransactionFailureSavesNoPartialRecord`), which replaces both tests. The scenario
"An attachment already recorded without a host path" moves unchanged in substance, with the same test.

## ADDED Requirements

### Requirement: An exclusive attach saves the whole record or nothing and is retried
When an exclusive volume is recorded as attached to this node without a recorded host path, the agent SHALL attach
it again and record its host path before the start. A failed attachment transaction SHALL save no part of the
attachment and SHALL be returned to the start, which waits and tries again in the next cycle. The instance SHALL
never start before every declared volume has a recorded host path and is mounted.

#### Scenario: An attachment transaction fails
- **GIVEN** an agent with the local backend, and an instance whose service declares an exclusive volume
- **WHEN** the transaction that saves the volume's attachment fails
- **THEN** no partial attachment record is saved: every key of the volume's record keeps the value it had before
- **AND** the container is not started in that cycle, and the instance's reason says it waits for volumes
- **AND** a later reconciliation retries the attachment, saves the whole record, and starts the instance with the
  volume mounted at its host path, with the runtime's start called exactly once
- **AND** after the start, later cycles write no status reason
- Test: `TestAgentAttachTransactionFailureSavesNoPartialRecord`

#### Scenario: An attachment already recorded without a host path
- **GIVEN** a store that records the volume as attached to this node without a host path, the persisted state an
  older agent leaves when it stops between its separate writes
- **WHEN** the agent reconciles the instance
- **THEN** it attaches the volume again, saves the whole record in one transaction, and starts the instance with the
  volume mounted
- **AND** the test plants this persisted state; it does not reproduce the interruption itself
- Test: `TestAgentRepairsHalfWrittenExclusiveAttachment`
