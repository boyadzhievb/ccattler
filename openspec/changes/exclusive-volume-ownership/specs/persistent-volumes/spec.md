# persistent-volumes Specification Delta

## ADDED Requirements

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
- **GIVEN** a random-ID Redis with an exclusive local volume on a real cluster
- **WHEN** `cca restart` replaces it with `redis-0`
- **THEN** the runtime's end time of the old container is before the start time of the new one, and a marker file is still there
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
- **AND** once A is gone, B starts
- Test: `TestAgentWaitsForVolumeUntilOldContainerIsGone/stop_fails`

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

#### Scenario: Upgrade with two containers already running
- **GIVEN** two running containers that an earlier version started on one exclusive volume
- **WHEN** the new agent starts, and later one of the two is restarted
- **THEN** it stops neither at its start and logs one warning naming both; the restarted one then waits for the other
- Test: `TestUpgradeKeepsContainersThatShareAnExclusiveVolume`

### Requirement: The image is fetched before the old container is stopped
When an instance waits for its predecessor's exclusive volume on the same node, the agent SHALL have its image available before it stops
the predecessor's container, so that a slow download does not lengthen the interval without a container. (M358.)

#### Scenario: A slow and a failing download
- **GIVEN** a replacement on the same node whose image is not cached and, in turn, takes long and cannot be downloaded
- **WHEN** the agent reconciles
- **THEN** the old container's stop begins only after the download, and with a failing download the old container is still removed when
  the instance is no longer wanted, while the new one shows the download error
- Test: `TestReplacementFetchesImageBeforeStoppingPredecessor/slow`, `/fails`

## REMOVED Requirements

### Requirement: An exclusive volume belongs to one node, and every instance on that node may mount it
**Reason**: It allowed two running containers on one exclusive volume, also an instance and its replacement. The user's invariant of
2026-12-25 is one running container (M358).

**Migration**: `TestAgentTwoInstancesOnOneNodeMountExclusiveVolume` is replaced by `TestAgentSecondInstanceWaitsForExclusiveVolume`; the
scenario "Two nodes" moves to "An exclusive volume has at most one running container". Setups that share a local volume: design.md D6.
