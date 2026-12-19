# persistent-volumes Specification

## Purpose

States when the node agent may start an instance whose service declares persistent volumes, what the operator sees
when it may not, and how an agent's storage backend is configured, so that no instance runs without the volumes it
declares.

## Requirements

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

### Requirement: A refused start is retryable and says why
A refused start SHALL never set the instance's state to `failed` or `stopped`, so it is not replaced, and SHALL
leave the state as it was, except a recorded `running` or `starting` (next requirement). It
SHALL set `observed/instance/{id}/status_reason` to the cause. The no-backend reason SHALL name `--storage-backend`
and `--storage-dir`, and a mount reason SHALL name the volume. The agent SHALL log a warning, and write the reason,
only when the reason changes. Every cycle SHALL try again.

#### Scenario: Reason, log and writes over many cycles
- **GIVEN** an agent without a storage backend, and an instance placed on it whose service declares a volume
- **WHEN** the agent runs ten reconciliation cycles
- **THEN** the instance's status reason names `--storage-backend` and `--storage-dir`
- **AND** its state is the one it had before (`pending` for a new instance)
- **AND** the agent logged exactly one warning naming the instance, its service and the volume
- **AND** the status reason was written exactly once
- Test: `TestAgentVolumeRefusalReasonWrittenOnce`

#### Scenario: The cause goes away
- **GIVEN** an instance refused by an agent without a storage backend
- **WHEN** the agent is restarted on the same store with `--storage-backend local` and a storage directory
- **THEN** the instance starts with its volume mounted, and its status reason no longer names the missing backend
- Test: `TestAgentStartsRefusedVolumeInstanceAfterBackendConfigured`

#### Scenario: Seen by an operator on a fresh host
- **GIVEN** a host set up only with `cca init` and its `setup.sh`, without storage flags
- **WHEN** a configuration with a service that declares a volume and one without volumes is applied
- **THEN** `cca get instances` shows the instance with a volume as not running, with the reason
- **AND** the agent's journal shows the warning, and the service without volumes is `running`
- Check: `install-host:volume-refusal` (by hand, on the docs test host)

### Requirement: A refused start never shows the instance as running
A start is refused only for an instance without a running container. When the state recorded at the refusal is
`running` or `starting`, the agent SHALL set it to `pending`, in the same guarded write as the reason. Any other
recorded state SHALL stay, including a `pulling` written earlier in the same cycle. A container that is still
running SHALL keep the state `running` (requirement "Running instances keep running and are named").

#### Scenario: Agent restarted without a backend after its containers were stopped
- **GIVEN** an agent without a storage backend, an instance placed on it whose service declares a volume, its
  recorded state `running` (and, as a second case, `starting`), and no container of it
- **WHEN** the agent runs ten reconciliation cycles
- **THEN** the runtime's start is called zero times
- **AND** the state is `pending`, and the status reason names `--storage-backend` and `--storage-dir`
- **AND** the state was written exactly once
- Test: `TestAgentRefusalTurnsRecordedRunningIntoPending`

#### Scenario: A pull earlier in the same cycle
- **GIVEN** an agent with a storage backend, an instance with the recorded state `running` and no container, an
  image the cycle pulls (which writes `pulling`), and a declared volume whose host path cannot be resolved
- **WHEN** the agent runs a reconciliation cycle
- **THEN** the runtime's start is called zero times, and the state stays `pulling`
- Test: `TestAgentMountRefusalAfterPullKeepsPulling`

#### Scenario: A container that is still running
- **GIVEN** an agent without a storage backend, and a running container of an instance whose service declares a
  volume
- **WHEN** the agent runs ten reconciliation cycles
- **THEN** the instance's state stays `running`
- Test: `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend`

#### Scenario: Seen by an operator after an agent restart
- **GIVEN** a host whose volume instance runs with storage configured
- **WHEN** the storage flags are removed from the agent unit and the agent is restarted
- **THEN** `cca get instances` shows the instance as `pending` with the storage reason, and no container of it runs
- **AND** after the flags are put back and the agent is restarted, the instance runs with its volume mounted
- Check: `install-host:volume-restart-refusal` (by hand, on the docs test host)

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

### Requirement: Instances without volumes are unaffected
An instance whose service declares no volume SHALL start on an agent without a storage backend, and a failed read of
volume state facts SHALL NOT delay it. Only the read of the declarations themselves applies to every instance: until
it succeeds, the agent cannot tell an instance without volumes from one with volumes, so it SHALL wait, as it already
does for a failed config read.

#### Scenario: No backend, no volumes
- **GIVEN** an agent without a storage backend, and an instance whose service declares no volume
- **WHEN** the agent runs a reconciliation cycle
- **THEN** the instance is started and reaches `running`
- Test: `TestAgentWithoutStorageBackendStartsServiceWithoutVolumes` (renamed from
  `TestAgentWithoutStorageProviderIgnoresVolumes`, which never declared a volume)

#### Scenario: Volume state reads fail, no volumes declared
- **GIVEN** an agent with a storage backend, and an instance whose service declares no volume
- **AND** every read under `observed/volume/` fails
- **WHEN** the agent runs a reconciliation cycle
- **THEN** the instance is started
- Test: `TestAgentStartsServiceWithoutVolumesWhenVolumeFactsFail`

#### Scenario: The declaration read fails for a service without volumes
- **GIVEN** an instance whose service declares no volume, and the store fails every read under
  `desired/service/{service}/volume/`
- **WHEN** the agent runs several reconciliation cycles
- **THEN** the runtime's start is called zero times and the status reason says the declarations cannot be read
- **AND** the instance starts on the first cycle after the reads succeed
- Test: `TestAgentRefusesStartWhenVolumeDeclarationReadFails` (subcase without volumes)

### Requirement: Running instances keep running and are named
The agent SHALL NOT stop or restart a running instance because it has no storage backend. For each running instance
whose service declares a volume, it SHALL log one warning naming the instance, its service and the volumes, and
SHALL leave the instance's state `running`. At startup, an agent without a backend SHALL print one line saying that
instances with volumes do not start on this node.

#### Scenario: A running instance on an agent without a backend
- **GIVEN** an agent without a storage backend, and a running container of an instance whose service declares a
  volume
- **WHEN** the agent runs ten reconciliation cycles
- **THEN** the runtime's stop is called zero times, and the instance's state stays `running`
- **AND** the agent logged exactly one warning for it, naming the instance, its service and the volume
- Test: `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend`

#### Scenario: Startup line
- **WHEN** `cca agent` starts without `--storage-backend`
- **THEN** it prints one line saying that instances whose service declares a volume do not start on this node,
  naming `--storage-backend` and `--storage-dir`
- **AND** with a backend it prints the existing "storage enabled" line instead
- Test: `TestAgentStorageStartupLine`

### Requirement: The agent's storage flags work as a pair
`cca agent` SHALL refuse to start when it is given only one of `--storage-backend` and `--storage-dir`, or a
backend other than `local` or `nfs`, and the error SHALL name the missing or invalid flag.

#### Scenario: Directory without backend
- **WHEN** `cca agent` is given `--storage-dir /var/lib/cca/volumes` without `--storage-backend`
- **THEN** it exits with an error naming `--storage-backend`, before it connects to the store
- Test: `TestAgentRejectsIncompleteStorageFlags` (subcases: directory only, backend only, unknown backend)

### Requirement: `cca join` names the storage flags
After enrolment, `cca join` SHALL print, below the agent command it prints, a note that names
`--storage-backend local|nfs` and `--storage-dir`, for nodes that will run services with volumes.

#### Scenario: Join output
- **WHEN** `cca join` enrols a node
- **THEN** its output names `--storage-backend` and `--storage-dir` after the agent start command
- Test: `TestJoinOutputNamesStorageFlags`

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
