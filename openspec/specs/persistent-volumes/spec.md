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

### Requirement: An exclusive volume has at most one running container
At most one running container SHALL have an exclusive volume mounted, regardless of instance name, incarnation, node failure or
replacement path. A volume whose storage supports concurrent access (shared) is not limited by this. (M358.)

#### Scenario: Every way to a new container
- **GIVEN** an instance with an exclusive volume and a recorder of every container's start and confirmed end
- **WHEN** it is replaced, in turn, by a restart under the same ID, a restart that changes the ID, a rollout, its rollback, a
  replacement after a failed start, after a failed startup probe and after a failed liveness probe, and a scale to 0 and back to 1
- **THEN** in each case no two containers with the volume mounted run at the same time, and the last one runs at the end
- Test: `TestExclusiveVolumeNeverHasTwoRunningContainers` (one case per path)

#### Scenario: The machine is lost and returns
- **GIVEN** the same instance on a machine that stops reporting while its container keeps running, or whose agent stopped its containers
- **WHEN** the machine is unreachable for longer than the limit and then returns
- **THEN** no two containers with the volume mounted run at the same time, neither on one machine nor on two
- Test: `TestExclusiveVolumeAcrossNodeLoss/containers_kept`, `/containers_stopped`

#### Scenario: Measured on a real container runtime
- **GIVEN** a real cluster whose container runtime is watched on every node, and a database with an exclusive local volume
- **WHEN** it is replaced by a restart, a rollout, a rollback and after a kill, beside the testbed's other checks
- **THEN** by the runtime's own times no exclusive volume ever had two running containers
- Test: `deploy-run:exclusive-volume-no-overlap`

#### Scenario: Shared storage
- **GIVEN** two instances on one node that declare a volume on NFS
- **WHEN** the agent reconciles
- **THEN** both run with the volume mounted
- Test: `TestSharedVolumeKeepsSeveralRunningContainers`

#### Scenario: Two nodes
- **GIVEN** a network-backed exclusive volume (the simulator provider), and instances that declare it placed on
  nodes N and M
- **WHEN** both agents reconcile, in either order and concurrently
- **THEN** exactly one node attaches and starts its instance; the other writes nothing to the record, starts
  nothing, and its reason names the first node
- Test: `TestAgentExclusiveVolumeAttachesOnOneNodeOnly`

### Requirement: An instance waits while another container has its exclusive volume
The agent SHALL decide from the mounts the container runtime reports, not from names or recorded facts. While another container that
has not exited mounts the volume, or the mounts cannot be read, the instance SHALL NOT start, and its reason SHALL name the volume and
that container. It SHALL NOT start after a time limit. (M358.)

#### Scenario: The old container cannot be stopped
- **GIVEN** instance A, no longer wanted on node N, whose stop fails, and its replacement B placed on N
- **WHEN** the agent runs several cycles
- **THEN** it tries to stop A in each, never starts B, and B's reason names the volume and A
- **AND** the volume's record names A as holder all the time; once A is gone, B starts
- Test: `TestAgentWaitsForVolumeUntilOldContainerIsGone/stop_fails`

#### Scenario: The stop reports success, but the container is still there
- **GIVEN** the same A and B, and a runtime whose stop returns success while it still lists A's container as running
- **WHEN** the agent runs several cycles
- **THEN** the claim stays with A, and B does not start and is shown as blocked by A
- Test: `TestAgentWaitsForVolumeUntilOldContainerIsGone/false_success`

#### Scenario: Containers the store does not know
- **GIVEN** a running container with the volume mounted and, in turn, no store facts, another service, a paused state, and a mount
  its service no longer declares
- **WHEN** an instance that declares the volume is placed on the node
- **THEN** it does not start while that container exists, and its reason names it
- Test: `TestAgentWaitsForVolumeUntilOldContainerIsGone` (one case each)

#### Scenario: The mounts cannot be read
- **GIVEN** a container runtime that fails to report mounts
- **WHEN** the agent reconciles an instance with an exclusive volume and one without volumes
- **THEN** the first waits with a reason, and the second starts
- Test: `TestAgentWaitsForVolumeUntilOldContainerIsGone/mounts_unreadable`

#### Scenario: Two instances that both belong on the node
- **GIVEN** instances A and B on node N whose services declare the exclusive volume V, A running
- **WHEN** the agent reconciles several times
- **THEN** A keeps running, B waits, and B's reason names V and A
- Test: `TestAgentSecondInstanceWaitsForExclusiveVolume`

### Requirement: Every container of the machine's containerd counts
Every container of the machine's containerd SHALL count, in any namespace, whatever its name, labels or runtime; a name or a label SHALL NOT make it the instance's own.
When the agent cannot establish that it sees all of them, the volume SHALL stay closed. Containers outside this containerd are not covered. (M358.)

#### Scenario: A foreign container in any namespace
- **GIVEN** the containerd or the nerdctl runtime, and a running container with the volume mounted, in the own or another namespace, with a copied name or copied labels
- **WHEN** the instance is to start, restarts under the same ID, takes over, or gives the volume back
- **THEN** no second container runs, the instance waits and names the container with its namespace, and an instance without volumes runs
- Test: `TestForeignContainerIsNeverTheInstancesOwn`, `TestSwitchedRuntimeKeepsTheVolumeClosed`

#### Scenario: The view is not complete
- **GIVEN** a list of namespaces or of one namespace's containers that fails, or a container that cannot be read
- **WHEN** the agent reconciles an instance with an exclusive volume and one without volumes
- **THEN** the first waits, the second runs, and the first starts once the view is complete
- Test: `TestIncompleteViewKeepsTheVolumeClosed`, `TestUnreadableForeignContainerIsReportedAlone`

#### Scenario: The same directory under another path
- **GIVEN** a container that mounts the volume's directory or a parent of it through a symlink or a second bind mount on the host, or a path that does not answer
- **WHEN** an instance that declares the volume is to start
- **THEN** it waits and its reason names the container
- Test: `TestSameDirectoryUnderAnotherPathIsInUse`, `TestSecondBindMountIsTheSameDirectory`, `TestHangingDirectoryClosesTheVolume`

### Requirement: One nerdctl call reads the containers of a namespace
The nerdctl containers of one namespace SHALL be read with one call; those it does not answer about SHALL be asked alone, and none
SHALL be left out without proof that it is gone. (M358.)

#### Scenario: One call per namespace
- **GIVEN** 200 containers in two namespaces, or one that is removed, unreadable or whose ID begins another one's
- **WHEN** the mounts are reported
- **THEN** each namespace takes one inspection, a removed one is left out, an unreadable one alone is unreadable, none twice
- Test: `TestMountReportInspectsANamespaceInOneCall`, `TestBatchInspectionNeverShortensTheReportWithoutProof`,
  `TestBatchInspectionKeepsPrefixIDsApart`, `TestSameIDInTwoNamespacesIsNeverMerged`

### Requirement: Slow looks at the mounts are spaced
After a look that took 0.5 s or more, failed or not, the next SHALL wait four times that long, at most 60 s. Until then nothing SHALL
be decided from an older reading. The agent's own confirmed removal or start of a container with an exclusive volume allows a look at
once. (M358.)

#### Scenario: A slow runtime
- **GIVEN** a waiting instance, looks that take 6 s, and an instance without volumes
- **WHEN** the agent reconciles
- **THEN** the second starts at once, looks are spaced, the reason does not change, and a freed volume is taken at the next look
- Test: `TestSlowScansArePaced`, `TestFailedSlowScansArePaced`, `TestUnrelatedStartsDoNotLiftThePause`

#### Scenario: Release, replacement and stop
- **GIVEN** looks that are slow
- **WHEN** an instance with an exclusive volume is replaced or leaves, or one without volumes is stopped
- **THEN** the replacement starts without waiting, a release that cannot look finishes later, and the stop stays plain
- **AND** a release that would find the volume free asks once more in the same cycle, "mounted" needs no second look, and a look made
  only for a grace period neither waits nor puts off the next one
- Test: `TestReplacementNeedsNoWaiting`, `TestReleaseStaysPendingUntilTheNextLook`, `TestGracePeriodIgnoresThePause`,
  `TestStopsDoNotPutOffTheNextLook`, `TestForeignHolderTakesOneLookPerDueCycle`, `TestFreeVolumeIsLookedAtAgainBeforeARelease`

### Requirement: A waiting instance gets no traffic
An instance that waits for its volume SHALL NOT be recorded as running or starting. (M358.)

#### Scenario: A waiting instance gets no traffic
- **GIVEN** an instance recorded running with endpoints, whose container is gone and whose volume another container has, or whose
  mounts cannot be read
- **WHEN** the agent's first cycle after a restart runs
- **THEN** it is pending, and has no endpoint and no name
- Test: `TestWaitingInstanceGetsNoTraffic`

### Requirement: A mounted volume is neither released nor detached
A volume SHALL NOT be released or detached while the runtime has any container with it mounted, also one without a process.
(M358.)

#### Scenario: A container without a process has the volume mounted
- **GIVEN** an exited container that mounts a local or network exclusive volume whose instance leaves
- **WHEN** the agent reconciles
- **THEN** the volume is not released and the log names the container, a new instance on that node can start, and the release
  finishes once the container is gone; exited containers of instances that left are removed and do not block it
- Test: `TestContainerWithoutAProcessKeepsTheVolumeClaimed`, `TestExitedContainersOfStaleInstancesAreReleased`

### Requirement: A nerdctl agent acts only on its own containers
A nerdctl agent SHALL stop, remove or enter a container only by the ID it got when it started it, or by a recovery in which the node's owner label, the
instance label, the container ID and the name all agree. A second process with the same owner SHALL NOT run. The nerdctl runtime SHALL refuse to start with nerdctl older than 2.4.0. (M358.)

#### Scenario: nerdctl is too old
- **GIVEN** nerdctl older than 2.4.0, or one whose version cannot be read
- **WHEN** `cca agent --runtime container` or `cca run-container` starts
- **THEN** it ends before anything else is touched, and names the found and the needed version and what to do with existing containers before a switch to containerd
- Test: `TestOldNerdctlIsRefusedWhenTheRuntimeIsSelected`, `TestNerdctlVersionIsChecked`

#### Scenario: The agent was killed and its containers still run
- **GIVEN** nerdctl containers of a killed agent, one no longer wanted and replaced, or one still wanted
- **WHEN** the new agent reconciles
- **THEN** the old one is stopped and confirmed gone before the new one starts, and a wanted one is kept running
- Test: `TestKilledAgentsNerdctlContainersAreRecovered`

#### Scenario: Containers of others with crafted metadata
- **GIVEN** containers of another agent, another user or an earlier version, with copied or crafted labels and names
- **WHEN** the agent starts, recovers and stops its own instances
- **THEN** none of the others is adopted, stopped or removed
- Test: `TestCraftedLabelsNeverTouchAForeignContainer`, `TestAnotherAgentsContainersAreLeftAlone`, `TestSecondProcessWithTheSameOwnerActsOnNothing`

### Requirement: Unknown container metadata blocks only exclusive volumes
A container that cannot be read SHALL count as having every exclusive volume of its machine mounted, for start and release, and SHALL NOT hold up instances without one. (M358.)

#### Scenario: One container cannot be inspected
- **GIVEN** a container that cannot be inspected, an instance with an exclusive volume and one without volumes
- **WHEN** the agent reconciles
- **THEN** the first waits with a reason that names the container, no volume is released, and the second starts and stops as usual
- Test: `TestUnreadableContainerBlocksOnlyExclusiveVolumes`, `TestUnreadableContainerKeepsTheVolumeClaimed`

### Requirement: A failed query changes nothing
A question to the container runtime that fails, or an unknown process state, SHALL NOT lead to a stop, a removal, a replacement or a counted exit. The instance SHALL show
why its state is unknown, and its former reason again once it is known. (M358.)

#### Scenario: A query fails for a while
- **GIVEN** a running instance, with and without an exclusive volume, also one whose volume record is being released, or an exited one in its back-off wait
- **WHEN** one or several queries fail and then succeed
- **THEN** the container is kept, its state and endpoint stay, and the exited one shows its exit reason and the rest of its wait again
- Test: `TestFailedLookupNeverRemovesOrReplaces`, `TestFailedStatusStopsNothing`, `TestExitReasonReturnsAfterUnreadable`

### Requirement: An available volume is claimed once
An available exclusive volume SHALL be claimed by exactly one instance, atomically. (M358.)

#### Scenario: One claim of an available volume
- **GIVEN** an available exclusive volume and two instances on two nodes
- **WHEN** both claim it at once
- **THEN** exactly one claim is saved and one instance starts
- Test: `TestAvailableVolumeIsClaimedOnce`

### Requirement: No recovery path bypasses volume ownership
The decision that an instance needs a replacement, the recovery of its ordinal ID, and the confirmation that a node is lost SHALL NOT start a
container by themselves. Each replacement SHALL pass the same ownership check as any other start. (M356, M358.)

#### Scenario: Replacement decided, volume still in use
- **GIVEN** in turn a replacement after a failure, one that takes over an ordinal ID, and one after a confirmed node loss, while the runtime of the target
  node still reports another container with the volume, or the volume's record is still claimed by another node
- **WHEN** the controllers and the agent work through it
- **THEN** the replacement exists and waits with its reason, and starts only after the volume is free
- Test: `TestReplacementNeverBypassesVolumeOwnership` (one case each)

### Requirement: Only storage that states it supports sharing is shared
A volume SHALL count as shared only if its storage backend states that it supports concurrent use. Without that statement, or if it cannot be
read, the volume SHALL count as exclusive. (M358.)

#### Scenario: Each backend
- **GIVEN** in turn a volume on `local`, on NFS, on the simulator, and one whose access mode is not recorded
- **WHEN** a second instance on the node declares it
- **THEN** it starts on NFS only, and waits in the other cases
- Test: `TestOnlyDeclaredSharedStorageIsShared`

### Requirement: An existing overlap is reported and not disrupted
When the agent finds several running containers with one exclusive volume, it SHALL stop none of them for that reason, SHALL start no further one,
and SHALL record a conflict that names them. While it exists, the volume SHALL NOT be shown as exclusively owned. (M358.)

#### Scenario: Two containers outlive the agent
- **GIVEN** two running containers that an earlier version started on one exclusive volume, and an agent that was killed
- **WHEN** the new agent starts and runs several cycles, and a third instance that declares the volume is placed on the node
- **THEN** both keep running, the third waits, and `cca get volumes` and both instances show the conflict with the names
- Test: `TestExistingOverlapIsReportedAndKept/kept`, `/third_waits`

#### Scenario: One of the two ends by itself
- **GIVEN** the same conflict
- **WHEN** the process of one of the two exits
- **THEN** it is not started again while the other runs, and its reason names the other
- Test: `TestExistingOverlapIsReportedAndKept/exited_one_waits`

#### Scenario: Volume wanted by several instances, before the agents are upgraded
- **GIVEN** an upgraded server, agents of the earlier version, and two instances on one node that declare one exclusive volume
- **WHEN** the volumes are listed
- **THEN** the list names the volume and both instances, and says that only one of them will run
- Test: `TestVolumeListNamesContendedExclusiveVolumes`

#### Scenario: The documented upgrade
- **GIVEN** the same two instances, whose containers ended with the old agent, and a record that names one of them
- **WHEN** the new agent starts
- **THEN** it reads the runtime before any start, starts only the recorded instance, and the other waits with a reason
- Test: `TestUpgradeStartsOnlyRecordedVolumeOwner/named`

#### Scenario: No recorded owner
- **GIVEN** the same two instances without containers, and a record `attached` to the node that names no instance
- **WHEN** the new agent runs several cycles, and one of the two is then scaled away
- **THEN** neither starts and the conflict names both, whatever their IDs; after the explicit resolution the remaining one starts
- Test: `TestUpgradeStartsOnlyRecordedVolumeOwner/no_owner`

### Requirement: A conflict ends only when it is really resolved
The conflict SHALL be removed only after the container runtime confirms that at most one container has the volume. An agent restart, a failed
read or elapsed time SHALL NOT remove it. (M358.)

#### Scenario: Not resolved
- **GIVEN** a recorded conflict
- **WHEN**, in turn, the agent restarts, the runtime's mounts cannot be read, and an hour passes
- **THEN** the conflict is still shown
- Test: `TestVolumeConflictIsNotClearedSilently`

#### Scenario: Resolved by the administrator
- **GIVEN** a recorded conflict of A and B
- **WHEN** the administrator, in turn, scales B's service down, removes the volume from it and restarts B, and only restarts B
- **THEN** after B's container is confirmed gone the conflict is removed and its end is logged with the cause, A was not interrupted, and B does not run
  with the volume while A has it
- Test: `TestVolumeConflictResolvedExplicitly`

### Requirement: The image is fetched before the old container is stopped
When an instance waits for its predecessor's exclusive volume on the same node, the agent SHALL have its image available before it stops
the predecessor's container, so that a slow download does not lengthen the interval without a container. (M358.)

#### Scenario: A slow and a failing download
- **GIVEN** a replacement on the same node whose image is not cached and, in turn, takes long and cannot be downloaded
- **WHEN** the agent reconciles
- **THEN** the old container's stop begins only after the download, and with a failing download the old container is still removed when
  the instance is no longer wanted, while the new one shows the download error
- Test: `TestReplacementFetchesImageBeforeStoppingPredecessor/slow`, `/fails`
