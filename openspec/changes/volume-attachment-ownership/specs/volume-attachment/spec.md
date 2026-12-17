## ADDED Requirements

### Requirement: A starting instance claims the attachment on its node
When an exclusive volume is attached to this node with a host path, or is `detaching` on this node, and its record
names another instance or none, an instance placed on this node that declares the volume SHALL claim it before it
starts. The claim is one transaction under the record-wide compare and the placement guard. It saves state `attached`
and the instance. A refused or failed claim SHALL keep the instance from starting in that cycle.

#### Scenario: The replacement starts before the old instance stops
- **GIVEN** instance A running on node N with the exclusive local volume V, recorded `attached` to N with A and a
  host path
- **WHEN** A's replacement B is placed on N and N's agent reconciles while A's container still runs
- **THEN** one transaction saves state `attached` and instance B; node, host path, home node and locality keep their
  values
- **AND** B starts with V mounted at the recorded host path, while A's container still runs
- **AND** after A is removed in a later cycle, the record still says `attached`, node N, instance B
- Test: `TestAgentReplacementClaimsAttachmentBeforeOldStops`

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

### Requirement: Only a volume's first provisioning creates its directory
A node-local volume whose record names no data node (no home node, node or migration source) is provisioned for the
first time, and the agent MAY create its directory. When the record names a data node, which is then this node, the
agent SHALL NOT create the directory. It SHALL claim only if the directory exists and, when a host path is recorded,
the provider's path equals it. Otherwise the instance SHALL wait with a reason naming the path, and nothing is saved.

#### Scenario: First provisioning
- **GIVEN** a node-local volume as the storage controller creates it: `available`, with no node, home node or
  migration source, and no directory yet
- **WHEN** the agent of node N reconciles an instance placed on N that declares the volume
- **THEN** the directory is created, the record says `attached`, node N, home node N, and the instance starts with it
  mounted
- Test: `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning/first_provisioning`

#### Scenario: The directory is missing
- **GIVEN** a node-local volume recorded `available` with node N, home node N and host path P, and no directory at P
- **WHEN** N's agent reconciles an instance placed on N that declares the volume
- **THEN** no directory is created at P, every key of the record keeps its value, the runtime's start is called zero
  times, and the instance's reason names P
- Test: `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning/missing`

#### Scenario: The provider's path differs from the recorded one
- **GIVEN** a record on node N with host path P, and an agent whose storage directory changed so that the provider's
  path for the volume is Q, an existing directory
- **WHEN** the agent reconciles an instance placed on N that declares the volume
- **THEN** it saves nothing, starts nothing, and the reason names P and Q
- Test: `TestAgentCreatesVolumeDirectoryOnlyOnFirstProvisioning/different_path`

### Requirement: A stopping instance releases only its own attachment
When an instance on this node stops, the agent SHALL change an exclusive volume's record only if the record is
`attached` or `detaching` on this node and names that instance. A record that names another instance, no instance or
another node SHALL keep the value of every key, and the agent SHALL NOT detach that volume at the provider.

#### Scenario: The old instance stops after the replacement claimed
- **GIVEN** a record `attached` to node N naming B, the replacement of A, and A's container still on N
- **WHEN** N's agent removes A
- **THEN** every key of the record keeps its value and no transaction touches it
- **AND** the provider still holds the volume attached to N, and B keeps running with the mount
- Test: `TestAgentStoppedInstanceCannotReleaseOthersAttachment/other_instance`

#### Scenario: The record names another node, or no instance
- **GIVEN** A's container on node N, and in turn a record `attached` to node M naming A, and a record `available` on
  N with no instance
- **WHEN** N's agent removes A
- **THEN** every key of the record keeps its value, and the volume is not detached at the provider
- Test: `TestAgentStoppedInstanceCannotReleaseOthersAttachment/other_node`,
  `TestAgentStoppedInstanceCannotReleaseOthersAttachment/no_instance`

### Requirement: A release keeps the volume on its node until the provider has detached it
A release SHALL save state `detaching`, keeping node and instance, under the record-wide compare, before the container
stops. Only after the instance has no running container and the provider detach succeeded SHALL it save `available`.
That write is made under the record-wide compare of a fresh read, still naming this node and that instance. While a
record is `detaching`, an agent on another node SHALL NOT attach the volume, and SHALL wait with a reason naming the
node.

#### Scenario: The order of a release
- **GIVEN** a record `attached` to node N naming A, and no other instance on N declaring the volume
- **WHEN** N's agent removes A
- **THEN** the record says `detaching`, node N, instance A, when the runtime's stop for A is called
- **AND** the provider detach is called after that stop
- **AND** the record then says `available`, with no instance, and its node, host path, home node and locality keep
  their values
- Test: `TestAgentReleaseDetachesAfterContainerStops`

#### Scenario: The provider detach fails
- **GIVEN** a network-backed exclusive volume (the simulator provider) recorded `attached` to node N naming A, and an
  instance placed on node M that declares it
- **WHEN** N's agent removes A and the provider detach fails
- **THEN** the record stays `detaching`, node N, instance A
- **AND** M's agent writes nothing to the record, the runtime's start on M is called zero times, and the reason on M
  names N
- **AND** once the provider detach succeeds, N's agent saves `available` in a later cycle, and then M attaches and
  starts its instance
- Test: `TestAgentReleaseRetriedAfterProviderDetachFails`

#### Scenario: The agent crashes after removing the container
- **GIVEN** the persisted state a crash of N's agent leaves after A's container was removed, in turn before and after
  the provider detach: a network-backed volume recorded `detaching` on node N naming A, no container of A, and an
  instance placed on node M that declares the volume
- **WHEN** M's agent reconciles while N's agent is down
- **THEN** M writes nothing to the record, the runtime's start on M is called zero times, and the reason on M names N
- **WHEN** a new agent process on N runs its first cycle
- **THEN** it detaches the volume at the provider (a provider that already detached it reports success) and saves
  `available` with no instance, and afterwards M attaches and starts its instance
- **AND** the test plants this persisted state; it does not reproduce the crash itself
- Test: `TestAgentFinishesInterruptedReleaseAfterRestart/before_provider_detach`,
  `TestAgentFinishesInterruptedReleaseAfterRestart/after_provider_detach`

#### Scenario: A crash leaves the release unfinished while a consumer runs on the node
- **GIVEN** a record `detaching` on node N naming A, no container of A, and instance C on N with a container, whose
  service declares the volume
- **WHEN** a new agent process on N runs its first cycle
- **THEN** the record says `attached`, node N, instance C, and C keeps running with the mount
- **AND** `available` is never saved
- Test: `TestAgentFinishesInterruptedReleaseAfterRestart/consumer_running`

#### Scenario: The container keeps running after the stop
- **GIVEN** a release of A on node N whose runtime stop fails, so that A's container keeps running
- **WHEN** the agent runs several cycles
- **THEN** the record stays `detaching` naming A, and `available` is never saved while A's container runs
- **AND** once the stop succeeds, the release finishes with `available`
- Test: `TestAgentKeepsDetachingWhileContainerRuns`

#### Scenario: The record changes during the release
- **GIVEN** a release of A on node N
- **WHEN** another writer changes a key of the record, in turn before the `detaching` write and before the
  `available` write
- **THEN** the release's write is refused, the record keeps the other writer's values, and no later write of this
  release overwrites them
- Test: `TestAgentReleaseRefusedWhenRecordChanged/before_detaching`,
  `TestAgentReleaseRefusedWhenRecordChanged/before_available`

#### Scenario: A key outside the ownership changes before the release is saved
- **GIVEN** a release of A on node N whose container is gone and whose provider detach succeeded
- **WHEN** another writer changes only a key that is not an ownership key, such as the volume's `size`, just before
  the `available` write
- **THEN** that write is refused, and no other write of `available` happens in the same cycle
- **AND** a later cycle reads the whole record again and saves `available` with a new transaction that compares every
  record key at its current revision, so nothing is resent
- **AND** the record ends `available` with no instance, node, host path, home node and locality unchanged, and the
  new size, and the provider no longer holds the volume
- **AND** when the fresh record shows another owner or state, the release ends with no provider detach and no write
  (`before_available`)
- Test: `TestAgentReleaseRefusedWhenRecordChanged/size_before_available`,
  `TestAgentReleaseRefusedWhenRecordChanged/before_available`

#### Scenario: The store fails the release
- **GIVEN** a record `attached` to node N naming A
- **WHEN** the store fails the transaction that saves `detaching`
- **THEN** every key of the record keeps its value, and the runtime's stop for A is not called in that cycle
- **AND** a later cycle saves `detaching`, removes A and finishes the release
- Test: `TestAgentReleaseTransactionFailureStopsTeardown`

### Requirement: A volume still used on the node is handed over, not detached
When a release is due and another instance placed on this node, with a container, declares the volume, the agent
SHALL hand the record to that instance instead. If there are several, the lowest instance ID is chosen. The hand-over
is one transaction saving state `attached` and that instance. It is made under the record-wide compare, with that
instance's placement on this node and its service's declaration of the volume at the revisions read. The provider
SHALL NOT be detached.

#### Scenario: Hand-over to an instance on the same node
- **GIVEN** instances A and C on node N, with running containers, whose services declare the exclusive volume V, and
  a record `attached` to N naming A
- **WHEN** N's agent removes A
- **THEN** one transaction saves state `attached` and instance C; node, host path and home node keep their values
- **AND** the volume is not detached at the provider, and C keeps running with the mount
- Test: `TestAgentHandsOverAttachmentToInstanceOnSameNode`

#### Scenario: The other instance stops qualifying before the commit
- **GIVEN** an agent that read C's placement on N and its service's declaration of V
- **WHEN** before the hand-over commits, in turn, C is placed on another node, and the declaration of V is deleted
- **THEN** the hand-over is refused, the record keeps its values, and A's container is not removed in that cycle
- **AND** the next cycle decides on fresh facts: with no instance left to take the volume, it releases it
- **AND** a refused hand-over from `detaching` undoes only a provider attach it made itself: a volume the provider
  already held on N stays held, and when the provider cannot say whether it held the volume, nothing is detached
- Test: `TestAgentHandOverRefusedWhenTargetChanged/placement_moved`,
  `TestAgentHandOverRefusedWhenTargetChanged/declaration_removed`,
  `TestAgentRefusedHandOverUndoesOnlyItsOwnAttach`

### Requirement: The volumes to release are found from the volume records
The agent SHALL find the volumes a stopping instance holds by reading the volume records in one read at one revision.
These are the exclusive records whose node is this node and whose instance is the stopping instance, and the shared
attachments of this node and that instance. It SHALL NOT depend on the instance's observed facts. A failed read SHALL
stop the teardown before the container is touched, and the next cycle SHALL retry.

#### Scenario: Instance GC deleted the instance's service fact first
- **GIVEN** instance A on node N holding the exclusive volume V and an attachment of the shared volume S, and
  `observed/instance/{A}/service` deleted
- **WHEN** N's agent removes A
- **THEN** V is released to `available` with no instance, and `observed/volume/{S}/attachment/{N}/{A}` is deleted
- Test: `TestAgentReleaseFindsVolumesWithoutInstanceServiceKey`

#### Scenario: The volume records cannot be read
- **GIVEN** instance A on node N holding V, and a store that fails every read under `observed/volume/`
- **WHEN** A is no longer placed on N and the agent runs several cycles
- **THEN** the runtime's stop for A is called zero times and nothing is written to V's record
- **AND** once reads succeed, A is removed and V released
- Test: `TestAgentVolumeReadFailureStopsTeardown`

### Requirement: An old record is reclaimed by the instance placed with its data
An instance placed on this node that declares an exclusive volume SHALL claim a record showing the data on this node
but naming no current claimant: `available` with node and host path here, or `attached` here naming an instance not
placed on this node. A running instance SHALL do this once per agent process, without a restart. The agent SHALL NOT
claim a record `attached` or `detaching` on another node.

#### Scenario: A running instance after an upgrade
- **GIVEN** the persisted state an older agent leaves after a replacement, with B running on node N with V mounted,
  in turn:
  - a record `available` with node N, host path, home node N, naming the stopped instance A;
  - a record `attached` to N naming an instance that is not placed on N
- **WHEN** an agent of this version starts on N
- **THEN** the record says `attached`, node N, instance B, with the host path unchanged
- **AND** the runtime's stop and start for B are called zero times, and later cycles write nothing to the record
- **AND** the test plants this persisted state; it does not reproduce how the older agent wrote it
- Test: `TestAgentReclaimsLegacyRecordOfRunningInstance/available_naming_stopped`,
  `TestAgentReclaimsLegacyRecordOfRunningInstance/attached_naming_unplaced`

#### Scenario: A record on another node naming a stopped instance
- **GIVEN** a network-backed volume recorded `attached` to node M naming a stopped instance, and instance B placed on
  node N that declares it
- **WHEN** N's agent reconciles B
- **THEN** it writes nothing to the record, the runtime's start is called zero times, and the reason names M
- Test: `TestAgentNeverReclaimsRecordOfAnotherNode`

#### Scenario: A stale record with no consumer on its node is left alone
- **GIVEN** the persisted state an older agent leaves: a node-local volume with its data on node N, recorded
  `available` naming a stopped instance, or `attached` naming an instance not placed on N; no instance on N declares
  the volume, and an instance on node M does
- **WHEN** N's agent starts a new process and runs several cycles, and M's agent reconciles
- **THEN** every key of the record keeps its value, and no write touches it
- **AND** N's provider is never detached
- **AND** M starts nothing, and its reason names N
- Test: `TestAgentLeavesStaleRecordWithoutConsumer/available_naming_stopped`,
  `TestAgentLeavesStaleRecordWithoutConsumer/attached_naming_unplaced`

#### Scenario: Two agents attempt the recovery
- **GIVEN** the persisted state an older agent leaves after a replacement:
  - a network-backed volume (the simulator provider) recorded `available` with node A and its host path, naming a
    stopped instance;
  - instance R running on node A with the volume mounted;
  - instance S of another service that declares the volume, placed on node B
- **WHEN** A's agent, newly started, reclaims the record for R while B's agent attaches the volume for S, both read
  the record and then both commit: A first, B first, and concurrently
- **THEN** exactly one transaction commits
- **AND** when A's commit wins:
  - the record says `attached`, node A, instance R;
  - B is refused, undoes its provider attach, saves nothing and starts no container;
  - in later cycles, B waits with a reason naming A
- **AND** when B's commit wins:
  - the record says `attached`, node B, instance S;
  - A's reclaim is refused, and in later cycles A writes nothing to the record
- **AND** the B-wins case shows only that the store decides between the two record writes:
  - it shows nothing about R's mount, and is no proof that two nodes may mount the volume;
  - the limitation is specific to the simulator, the only provider of network-backed exclusive volumes;
  - a node-local volume makes B wait for node A instead
- **AND** the test runs on every store backend, etcd included, and plants the persisted state
- Test: `TestAgentConcurrentReclaimOneWins`

### Requirement: The storage controller migrates a `detaching` volume like an attached one
For a volume whose node is unreachable, the storage controller SHALL treat an exclusive `detaching` record exactly as
an `attached` one, the home-node safeguard included.

#### Scenario: A detaching network volume on an unreachable node
- **GIVEN** an exclusive volume `detaching` on node X with locality `network`
- **WHEN** X becomes unreachable
- **THEN** the controller migrates it: state `migrating`, migration source X, node, instance and host path removed
- Test: `TestStorageControllerMigratesDetachingLikeAttached/network`

#### Scenario: A detaching node-local volume without home node
- **GIVEN** an exclusive volume `detaching` on node X without home node, with locality `node`
- **WHEN** X becomes unreachable and the controller reconciles over several cycles
- **THEN** it proposes no change to the volume
- Test: `TestStorageControllerMigratesDetachingLikeAttached/no_home_node`

### Requirement: An agent waits on a volume state it does not use
The agent SHALL treat an exclusive record whose state it does not use as unavailable: it SHALL wait with a reason
naming the state, write nothing to the record and start nothing. Agents of the previous release, which do not know
`detaching`, SHALL behave the same way on a `detaching` record, so that a mixed-version cluster never attaches a
volume that is being released.

#### Scenario: A state the agent does not use
- **GIVEN** an exclusive volume recorded with state `resizing` on node X, and an instance placed on node Y that
  declares it
- **WHEN** Y's agent reconciles over several cycles
- **THEN** every key of the record keeps its value, the runtime's start is called zero times, and the reason names
  the state
- Test: `TestAgentWaitsOnUnknownVolumeState/unknown`

#### Scenario: An agent of the previous release meets `detaching`
- **GIVEN** the agent built from the base commit of this change (v1.118.0-beta), and an exclusive volume recorded
  `detaching`, in turn on another node and on its own node, naming a stopped instance
- **WHEN** it reconciles an instance placed on its node that declares the volume
- **THEN** every key of the record keeps its value and the runtime's start is called zero times
- **AND** the test is written with the literal state value, so that it compiles and runs on the base commit
- Test: `TestAgentWaitsOnUnknownVolumeState/detaching_other_node` (on this change and on the base commit),
  `TestAgentWaitsOnUnknownVolumeState/detaching_released_agent_own_node` (on the base commit only)

### Requirement: A released volume is shown with its node and without an instance
`cca get volumes` SHALL show a released exclusive volume as `available` with its node and no instance, and a volume
being released with the state `detaching`.

#### Scenario: Status output of released and detaching volumes
- **GIVEN** one volume `available` with node N and no instance, and one `detaching` on N naming A
- **WHEN** the volume status is rendered as text and as JSON
- **THEN** the text shows the first with `state=available`, `node=N` and `instance=-`, and the second with
  `state=detaching`, `node=N` and `instance=A`
- **AND** the JSON entry of the first has an empty or missing instance
- Test: `TestVolumeStatusShowsReleasedAndDetachingVolumes`

## MODIFIED Requirements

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
- **GIVEN** a node-local volume `available` with no home node whose record names node X, the volume's directory
  existing on X, and the instance placed on X
- **WHEN** X's agent reconciles the instance
- **THEN** it attaches the volume and saves home node X in the same transaction
- **AND** without the directory, it waits instead (requirement "Only a volume's first provisioning creates its
  directory")
- Test: `TestAgentNodeLocalAttachFollowsDataNode/data_here`

## REMOVED Requirements

### Requirement: A detach is saved in one unconditional write
**Reason**: Superseded by M326 (user decision 2026-12-17, D2). An unconditional `available` overwrote the record of
a replacement that had claimed the volume, and made the volume free for another node before the provider had
detached it. M320 kept the detach unconditional on purpose and left this to M326. The archived M320 change is not
edited.
**Migration**: The release is now conditional and goes through `detaching`. See the requirements "A stopping
instance releases only its own attachment", "A release keeps the volume on its node until the provider has detached
it" and "A volume still used on the node is handed over, not detached". `TestAgentDetachSavesRecordInOneTransaction`
(`committed`, `failed`) is replaced by `TestAgentReleaseDetachesAfterContainerStops` and
`TestAgentReleaseTransactionFailureStopsTeardown`.
