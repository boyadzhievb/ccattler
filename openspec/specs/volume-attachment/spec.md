# volume-attachment Specification

## Purpose

States which node may claim an exclusive volume, how its attachment, locality and home node are recorded, and when
the volume may be attached, migrated or placed elsewhere, so that no instance starts against a directory that does
not hold the volume's data. When ownership or the record is uncertain, the instance stays unavailable.

## Requirements

### Requirement: An exclusive attachment is saved in one write
The agent SHALL save an exclusive volume's attachment in one store transaction: state `attached`, node, instance,
host path, size, usage, the volume's locality (`node` or `network`), and for a node-local volume its home node,
with the migration source removed. Either every key of it is saved or none is.

#### Scenario: A node-local volume is attached
- **GIVEN** an agent with the local backend, and a volume `available` with no node, migration source or home node
- **WHEN** the agent reconciles an instance placed on its node that declares the volume
- **THEN** one transaction saves state `attached`, node = this node, the instance, the host path, home node = this
  node and locality `node`, and no other write changes the record
- **AND** the instance starts with the volume mounted at that host path
- Test: `TestAgentAttachSavesWholeRecordInOneTransaction/node_local`

#### Scenario: A network volume is attached
- **GIVEN** an agent whose storage backend is not node-local (the simulator), and an `available` volume
- **WHEN** the agent attaches it for an instance placed on its node
- **THEN** one transaction saves the attachment with locality `network` and no home node
- Test: `TestAgentAttachSavesWholeRecordInOneTransaction/network`

#### Scenario: The attachment transaction fails
- **GIVEN** an exclusive volume being attached
- **WHEN** the store fails the attachment transaction
- **THEN** every key of the volume's record has the value it had before the attempt, no key is added
- **AND** what the start does is stated in persistent-volumes, "An exclusive attach saves the whole record or
  nothing and is retried"
- Test: `TestAgentAttachTransactionFailureSavesNoPartialRecord`

### Requirement: A claim holds only for the record read and the instance's current placement
The attach transaction SHALL commit only if no key of the volume's record changed since the agent read it, keys that
were absent included, and the instance is still placed on this node as the agent read it. Otherwise the agent SHALL
save nothing, SHALL NOT start the instance in that cycle, and SHALL act on a fresh read in a later cycle. An agent
that cannot show the instance's placement SHALL NOT claim.

#### Scenario: Two agents recover the same record
- **GIVEN** a record `attached` to no node, the instance placed on node A, and an agent on node B whose placement
  read is from before the instance moved from B to A
- **WHEN** both agents read the record and then both commit, in either order and concurrently
- **THEN** the record names node A, the instance and A's host path, and for a node-local volume home node A
- **AND** B's transaction is refused, B saves nothing to the record and starts no container
- **AND** in B's later cycles the record keeps naming A
- **AND** the test runs on every store backend, etcd included
- Test: `TestAgentConcurrentRecoveryOnlyPlacedNodeClaims`

#### Scenario: The record changes between the read and the commit
- **GIVEN** an agent that read a record `attached` to no node
- **WHEN** before its commit another writer changes a key of the record, in turn:
  - writes a node while the state stays `attached`,
  - creates a key that was absent (the home node),
  - changes a key it does not write (the type)
- **THEN** the attach is refused and the record keeps the other writer's values
- **AND** the container is not started in that cycle, and the next cycle acts on the new record: it waits while the
  record names another node
- Test: `TestAgentAttachRefusedWhenRecordChangedAfterRead`

#### Scenario: The instance moved off this node before the commit
- **GIVEN** an agent that read the record and the instance's placement on its node
- **WHEN** the instance is placed on another node before the commit
- **THEN** the attach is refused, nothing is saved, and no container is started
- Test: `TestAgentAttachRefusedAfterPlacementMoved`

### Requirement: A record attached to no node is recovered
When a volume's record says `attached` but names no node, the agent of the node the instance is placed on SHALL
attach the volume, under the checks of the claim requirement and the data-node requirement. A failed read of the
record SHALL keep the instance waiting and SHALL never count as a missing node.

#### Scenario: Legacy record attached to no node
- **GIVEN** the persisted state an older agent leaves when it stops between its separate writes: the root, state
  `attached` and size, with no node, instance or host path; and the instance placed on this node
- **WHEN** an agent of this version reconciles the instance, after a restart
- **THEN** it attaches the volume, saves the whole record in one transaction, and starts the instance with the
  volume mounted at the recorded host path
- **AND** the test plants this persisted state; it does not reproduce the interruption itself
- Test: `TestAgentRecoversLegacyRecordAttachedToNoNode`

#### Scenario: The record cannot be read
- **GIVEN** a record `attached` to no node
- **WHEN** the agent's read of the record fails
- **THEN** it does not attach, writes nothing to the record, does not start the container, and the instance's
  reason names the read failure
- **AND** once reads succeed, the agent recovers the record
- Test: `TestAgentRecordReadFailureIsNotMissingNode`

### Requirement: A node-local volume attaches only on the node that holds its data
For a node-local volume, the agent SHALL attach only on the node holding its data: the recorded home node; without
one, the last recorded attachment node; without one, the migration source. If that is another node, the agent SHALL
NOT attach or start, and SHALL show a reason naming the node. Only when no node holds data MAY the placed node claim.

#### Scenario: Home node missing, data on another node
- **GIVEN** a node-local volume with no home node, whose record names node X (as its node, in turn `available` and
  `attached`, or only as its migration source), and the instance placed on node Y
- **WHEN** Y's agent reconciles the instance
- **THEN** Y does not attach, writes nothing to the record and starts no container
- **AND** the instance's reason names node X
- Test: `TestAgentNodeLocalAttachFollowsDataNode/data_elsewhere`

#### Scenario: Home node missing, data on this node
- **GIVEN** a node-local volume `available` with no home node whose record names node X, and the instance placed on X
- **WHEN** X's agent reconciles the instance
- **THEN** it attaches the volume and saves home node X in the same transaction
- Test: `TestAgentNodeLocalAttachFollowsDataNode/data_here`

### Requirement: A missing home node is restored
When a node-local volume is attached to this node and its record has no home node, the agent SHALL record this node
as its home node, for a running instance as well as at a start. The write SHALL succeed only while the home node is
still absent and the volume is still attached to this node. The agent SHALL record a missing locality the same way.

#### Scenario: A running instance's volume from before this change
- **GIVEN** a running instance whose node-local volume is recorded `attached` to this node with a host path, without
  home node or locality
- **WHEN** the agent checks the running instance
- **THEN** the record gets home node = this node and locality `node`, and the container is not restarted
- **AND** later cycles make no further write to the record
- Test: `TestAgentRestoresMissingHomeNodeOfRunningInstance/node_local`

#### Scenario: A running network volume without locality
- **GIVEN** a running instance whose network volume is recorded `attached` to this node without locality
- **WHEN** the agent checks the running instance
- **THEN** the record gets locality `network` and no home node
- Test: `TestAgentRestoresMissingHomeNodeOfRunningInstance/network`

#### Scenario: The record changed before the repair
- **GIVEN** an agent about to restore the home node
- **WHEN** before its write the home node is recorded by another writer, or the volume's node changes
- **THEN** the agent's write is refused and does not overwrite the other value
- Test: `TestAgentHomeNodeRepairIsConditional`

### Requirement: The storage controller does not move a volume whose home node is missing
The storage controller SHALL NOT migrate an exclusive `attached` volume whose record names a node but no home node,
unless its locality is `network`. A record without locality SHALL count as node-local. If its node becomes
unreachable, the volume SHALL stay `attached` to that node.

#### Scenario: Volume without home node on an unreachable node
- **GIVEN** an exclusive volume `attached` to node X, without home node, in turn without locality and with locality
  `node`
- **WHEN** X becomes unreachable and the storage controller reconciles over several cycles
- **THEN** it proposes no change to the volume: state `attached`, node X, no migration source, no pending snapshot
- Test: `TestStorageControllerKeepsVolumeWithoutHomeNodeOnUnreachableNode`

#### Scenario: Network volume on an unreachable node
- **GIVEN** an exclusive volume `attached` to node X with locality `network`
- **WHEN** X becomes unreachable
- **THEN** the controller migrates it as before: state `migrating`, migration source X, node, instance and host path
  removed
- Test: `TestStorageControllerForceDetachOnUnreachableNode`

### Requirement: The scheduler keeps the instance on the node that holds the data
When an exclusive volume whose locality is not `network` has no home node, the scheduler SHALL treat its recorded
node, else its migration source, as its home node: the instance is placed only there, or stays unplaced with reason
`volume_home_node_unavailable`. A network volume, a shared volume, and a volume with neither SHALL NOT be pinned.

#### Scenario: Home node missing, its node down and back
- **GIVEN** a service mounting a volume without home node or locality, recorded on node X, and X down
- **WHEN** the scheduler places the service's instance
- **THEN** it stays unplaced with reason `volume_home_node_unavailable`
- **AND** once X is alive again the instance is placed on X
- Test: `TestSchedulerPinsToDataNodeWhenHomeNodeMissing/attachment_node`

#### Scenario: Only a migration source
- **GIVEN** a volume `migrating` with migration source X and no home node or locality
- **WHEN** the scheduler places the instance
- **THEN** it is placed only on X
- Test: `TestSchedulerPinsToDataNodeWhenHomeNodeMissing/migration_source`

#### Scenario: Volumes that are not pinned
- **GIVEN** in turn a volume with locality `network` recorded on node X, a shared volume, and a volume with no node
  and no migration source
- **WHEN** the scheduler places the instance
- **THEN** the volume does not restrict the candidate nodes
- Test: `TestSchedulerPinsToDataNodeWhenHomeNodeMissing/not_pinned`

### Requirement: A detach is saved in one unconditional write
The agent SHALL save an exclusive volume's detach, state `available` and size, in one store transaction without
conditions. A failed transaction SHALL save none of it.

#### Scenario: Detach after the instance stops
- **GIVEN** an exclusive volume attached to this node for an instance that stops
- **WHEN** the agent detaches it
- **THEN** one transaction saves state `available` and the size, and the record's other keys keep their values
- Test: `TestAgentDetachSavesRecordInOneTransaction/committed`

#### Scenario: The detach transaction fails
- **GIVEN** an exclusive volume being detached
- **WHEN** the store fails the transaction
- **THEN** every key of the record keeps the value it had before
- Test: `TestAgentDetachSavesRecordInOneTransaction/failed`
