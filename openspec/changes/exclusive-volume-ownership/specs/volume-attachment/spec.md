# volume-attachment Specification Delta

## ADDED Requirements

### Requirement: An unreachable machine keeps its exclusive volumes
An exclusive volume SHALL stay claimed by a node that is only unreachable, whatever its storage provider: the node may still run the container
and write. It SHALL be moved only after the node's loss is confirmed (M356), in a write that fails if the node has reported again. The
waiting instance's reason SHALL name the node. (M358.)

#### Scenario: Unreachable, then back
- **GIVEN** a network-backed exclusive volume (the simulator provider) attached to node X
- **WHEN** X is unreachable for longer than the limit and then returns
- **THEN** every key of the volume's record keeps its value, and no other node attaches it
- Test: `TestUnreachableNodeKeepsExclusiveVolume/returns`

#### Scenario: A volume on the machine's own disk
- **GIVEN** a `local` volume attached to node X, and X unreachable
- **WHEN** the controllers run for much longer than the limit, and the loss is then confirmed
- **THEN** the claim stays before the confirmation, and after it no other node starts the instance: its data is on X
- Test: `TestUnreachableNodeKeepsExclusiveVolume/local`

#### Scenario: The node reports while the loss is confirmed
- **GIVEN** a confirmed loss of X whose volume has not moved yet
- **WHEN** X reports again before the move is written
- **THEN** the move is refused, and the record keeps X
- Test: `TestUnreachableNodeKeepsExclusiveVolume/returns_before_move`

#### Scenario: The loss is confirmed
- **GIVEN** the same volume, X unreachable
- **WHEN** the loss of X is confirmed
- **THEN** the volume becomes `migrating` with migration source X, and another node attaches it and starts the instance
- Test: `TestUnreachableNodeKeepsExclusiveVolume/loss_confirmed`

### Requirement: A starting instance claims the attachment once the volume is free
When an exclusive volume's record is attached to this node with a host path, or `detaching` here, and names another instance or none,
an instance placed here that declares it SHALL claim it before it starts, once no other container here has it mounted. The claim is one
transaction (state `attached` and the instance) under the record-wide compare and the placement guard. A refused or failed claim SHALL
keep the instance from starting in that cycle. (M358.)

#### Scenario: The replacement claims after the old instance stopped
- **GIVEN** instance A running on node N with the exclusive local volume V, recorded `attached` to N with A and a
  host path
- **WHEN** A's replacement B is placed on N and N's agent reconciles while A's container still runs
- **THEN** B does not start and the record does not name B
- **AND** after A's container is confirmed gone, one transaction saves state `attached` and instance B; node, host path, home node
  and locality keep their values, and B starts with V mounted at the recorded host path
- Test: `TestAgentReplacementClaimsAttachmentAfterOldStops`

#### Scenario: The claim conflicts with another writer
- **GIVEN** an agent that read a record `attached` to its node naming another instance
- **WHEN** another writer changes a key of the record before the claim commits
- **THEN** the claim is refused, the record keeps the other writer's values, and the instance does not start in that
  cycle
- **AND** the next cycle reads the record again and decides on the new values
- Test: `TestAgentClaimRetriesAfterConflict`

#### Scenario: A consumer starts while a release is unfinished
- **GIVEN** a record `detaching` on node N naming the stopped instance A, whose container is gone
- **WHEN** instance B, placed on N and declaring the volume, starts
- **THEN** the record says `attached`, node N, instance B, and B starts with the volume mounted
- **AND** no later cycle detaches the volume at the provider or saves `available` for A
- Test: `TestAgentStartClaimsDetachingRecordOnSameNode`

## MODIFIED Requirements

### Requirement: A volume still used on the node is handed over, not detached
When a release is due and another instance placed on this node, with a container that has the volume mounted, declares
the volume, the agent SHALL hand the record to that instance instead. If there are several, the agent SHALL NOT choose one: no
instance is named, the volume is not detached or released, and the conflict is stored with an unknown owner. The hand-over
is one transaction saving state `attached` and that instance. It is made under the record-wide compare, with that
instance's placement on this node and its service's declaration of the volume at the revisions read. The provider
SHALL NOT be detached.

#### Scenario: Hand-over to an instance on the same node
- **GIVEN** instances A and C on node N, with running containers that an earlier version started, whose services declare the exclusive volume V, and
  a record `attached` to N naming A
- **WHEN** N's agent removes A
- **THEN** one transaction saves state `attached` and instance C; node, host path and home node keep their values
- **AND** the volume is not detached at the provider, and C keeps running with the mount
- Test: `TestAgentHandsOverAttachmentToInstanceOnSameNode`

#### Scenario: Two other containers remain
- **GIVEN** instances A, B and C on node N, with running containers that an earlier version started on the exclusive volume V, and a
  record `attached` to N naming A
- **WHEN** N's agent removes A, and afterwards the agent restarts and finds none of the containers running
- **THEN** the record names neither B nor C, the volume is neither detached nor `available`, and neither B nor C starts
- **AND** the conflict ends only when at most one of them is still wanted, and that one may then start
- Test: `TestAgentHandOverNeverChoosesAmongSeveral`

#### Scenario: The other instance stops qualifying before the commit
- **GIVEN** an agent that read C's placement on N and its service's declaration of V
- **WHEN** before the hand-over commits, in turn, C is placed on another node, and the declaration of V is deleted
- **THEN** the hand-over is refused, the record keeps its values, and A's container is not removed in that cycle
- **AND** the next cycle decides on fresh facts: with no instance left to take the volume, it releases it, but only after the runtime shows no
  container with the volume mounted; while C's container has it, the record stays `detaching` and nothing is detached
- **AND** a refused hand-over from `detaching` undoes only a provider attach it made itself, and only while no container has the volume
  mounted: a volume the provider already held on N stays held, and when the provider cannot say whether it held it, nothing is detached
- Test: `TestAgentHandOverRefusedWhenTargetChanged/placement_moved`,
  `TestAgentHandOverRefusedWhenTargetChanged/declaration_removed`,
  `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach`

### Requirement: The storage controller migrates a `detaching` volume like an attached one
For a volume whose node is confirmed lost, the storage controller SHALL treat an exclusive `detaching` record exactly as
an `attached` one, the home-node safeguard included.

#### Scenario: A detaching network volume on an unreachable node
- **GIVEN** an exclusive volume `detaching` on node X with locality `network`
- **WHEN** the loss of X is confirmed
- **THEN** the controller migrates it: state `migrating`, migration source X, node, instance and host path removed
- Test: `TestStorageControllerMigratesDetachingLikeAttached/network`

#### Scenario: A detaching node-local volume without home node
- **GIVEN** an exclusive volume `detaching` on node X without home node, with locality `node`
- **WHEN** the loss of X is confirmed and the controller reconciles over several cycles
- **THEN** it proposes no change to the volume
- Test: `TestStorageControllerMigratesDetachingLikeAttached/no_home_node`

## REMOVED Requirements

### Requirement: A starting instance claims the attachment on its node
**Reason**: Its scenario "The replacement starts before the old instance stops" required two running containers on one exclusive
volume (M358).

**Migration**: Replaced by "A starting instance claims the attachment once the volume is free". The claim itself and its other two scenarios
are unchanged. `TestAgentReplacementClaimsAttachmentBeforeOldStops` becomes `TestAgentReplacementClaimsAttachmentAfterOldStops`.
