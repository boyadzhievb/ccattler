## ADDED Requirements

### Requirement: An exclusive volume belongs to one node, and every instance on that node may mount it
An exclusive volume SHALL be attached to at most one node at a time. Every instance placed on that node whose service
declares the volume MAY mount it, at the same host path, including an instance and its replacement during
start-new-then-stop-old. The record's instance is bookkeeping of the claim, not a per-instance lock.

#### Scenario: Two instances on the same node
- **GIVEN** an exclusive local volume V, and instances A and B on node N whose services declare V
- **WHEN** N's agent reconciles both
- **THEN** both containers are started, and both specs mount V's recorded host path
- **AND** the record says `attached`, node N, naming one of them
- Test: `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume`

#### Scenario: Two nodes
- **GIVEN** a network-backed exclusive volume (the simulator provider), and instances that declare it placed on
  nodes N and M
- **WHEN** both agents reconcile, in either order and concurrently
- **THEN** exactly one node attaches and starts its instance; the other writes nothing to the record, starts
  nothing, and its reason names the first node
- Test: `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`

## MODIFIED Requirements

### Requirement: An instance with volumes starts only with every volume mounted
The agent SHALL ask the runtime to start an instance whose service declares one or more volumes only when all of
these hold:
- the agent has a storage backend;
- the volume declarations were read from the store;
- every declared volume has a host path on this node.

Otherwise the runtime SHALL NOT be asked to start the container. A failed read SHALL never count as "no volumes",
and a declared volume SHALL never be left out of the container.

#### Scenario: Agent without a storage backend
- **GIVEN** an agent started without `--storage-backend`, and an instance placed on it whose service declares
  `volume data /data`
- **WHEN** the agent runs several reconciliation cycles
- **THEN** the runtime's start is called zero times for that instance
- **AND** `observed/instance/{id}/state` is not `running`, `failed` or `stopped`
- Test: `TestAgentRefusesVolumeInstanceWithoutStorageBackend`

#### Scenario: The volume declarations cannot be read
- **GIVEN** an agent with a storage backend, and an instance whose service declares a volume
- **AND** the store fails every read under `desired/service/{service}/volume/`
- **WHEN** the agent runs several reconciliation cycles
- **THEN** the runtime's start is called zero times
- **AND** once the reads succeed again, the next cycle starts the instance with the volume mounted
- Test: `TestAgentRefusesStartWhenVolumeDeclarationReadFails`

#### Scenario: A declared volume's host path is not recorded or cannot be read
- **GIVEN** an agent with a storage backend, and an instance whose service declares two volumes
- **AND** one of them was attached, but its host path is missing from the store or its read fails
- **WHEN** the agent reaches the start
- **THEN** the runtime's start is called zero times; no container starts with only the other volume
- Test: `TestAgentRefusesStartWhenVolumeMountPathUnresolved` (subcases: path missing, read error)

#### Scenario: With a backend, every declared volume is mounted
- **GIVEN** an agent with a storage backend, and an instance whose service declares a volume
- **WHEN** the volume is available and the agent starts the instance
- **THEN** the container is started once, and its spec mounts the volume's host path at the declared path
- Test: `TestAgentAttachesVolumeBeforeStart`; `TestAgentSharedVolumePerInstanceAttachments` (shared volume)

#### Scenario: On the deploy cluster, the bind mount and data survive recreation
- **GIVEN** airflow's `redis` instance on the deploy cluster, whose exclusive local volume `redisdata` is mounted at
  `/data`
- **WHEN** a marker file is written into `/data` and the user runs `cca restart` on the instance
- **THEN** before and after the restart, the container's `/data` is a bind mount whose source is the volume's
  recorded host path; afterwards a different container runs the service, and it reads the marker back
- **AND** after the restart, the volume's record says `attached`, on the replacement's node, and names the
  replacement instance
- Check: `deploy-run:volume-survives-recreation`

#### Scenario: The restart of an exited container is refused
- **GIVEN** an agent without a storage backend, and a running container of an instance whose service declares a
  volume (started before the upgrade)
- **WHEN** the container exits and its crash-loop back-off has passed
- **THEN** the runtime's start is not called again, and `observed/instance/{id}/restarts` is unchanged
- Test: `TestAgentRefusedVolumeRestartIsNotCounted`
