# container-network Specification Delta

## ADDED Requirements

### Requirement: A container that never started does not block its instance
A process that an interrupted start left behind SHALL be removed, with the runtime's state for it, before the instance starts again. The instance SHALL then start under the same ID and
with the same address, and SHALL NOT be marked `failed`. (M374.)

#### Scenario: The agent was killed while it started a container
- **GIVEN** an instance whose agent was killed while it created the container, and a process, runtime state and network namespace left by it
- **WHEN** the agent runs again
- **THEN** all three are removed after the proof, and the instance runs under the same ID and with the same address; it was never `failed`
- Test: `TestInstanceStartsAfterInterruptedStart/killed`, and repeated agent kills on cca-iso (recorded in tasks.md)

#### Scenario: Only the runtime's state is left
- **GIVEN** the mark, and runtime state of the marked container, whose process has ended
- **WHEN** the instance starts
- **THEN** the state is removed first and the start succeeds
- Test: `TestStartRemovesStateOfDeadLeftover`

#### Scenario: The removal fails
- **GIVEN** a leftover that cannot be removed
- **WHEN** the agent tries
- **THEN** the instance stays `pending` with the reason, other instances of the node start, and the next attempt follows the existing pauses
- Test: `TestFailedLeftoverRemovalWaits`

### Requirement: A container is marked until its workload is started
Before it creates a container the agent SHALL durably mark it as created and not started. It SHALL withdraw the mark durably before it asks for the workload's start; if that fails, the workload
SHALL NOT be started. (M374.)

#### Scenario: The workload may have started
- **GIVEN** an agent killed at each point between the withdrawal of the mark and the end of the workload's start
- **WHEN** the agent runs again
- **THEN** the container is adopted when the runtime lists it as running, else kept and reported; its process is never ended as a leftover
- Test: `TestMarkIsGoneBeforeWorkloadStarts`

#### Scenario: The mark cannot be withdrawn
- **GIVEN** a mark that cannot be removed durably
- **WHEN** the agent is about to start the workload
- **THEN** the workload is not started, and the instance waits with the reason
- Test: `TestStartNeedsMarkWithdrawn`

### Requirement: A left process is ended only on proof
The agent SHALL end a left process, or remove the runtime's state, only for a container whose valid mark proves that its workload never started, and only the runtime's own waiting process, never a workload. The
runtime's state or a missing process SHALL NOT replace the mark. A mark that is missing, invalid, unreadable or contradicted by another reading SHALL count as unknown: the container is kept and reported. (M374.)

#### Scenario: Something is not proven
- **GIVEN** a leftover of an interrupted start and, in turn: no mark, as after an earlier version; a damaged mark; a mark for another container; a container of another start under the same ID; no runtime state; runtime state that says running, or stopped without a mark; a process that is no longer the
  runtime's own init; a second process in the namespace that is not the container's; a container with a similar name; another container that uses the namespace; and each of these readings failing
- **WHEN** the agent wants to start the instance
- **THEN** no process is ended and nothing is removed; the instance stays `pending` with the reason, and starts once the cause is gone
- Test: `TestUnprovenLeftoverIsKept`, one case for each

#### Scenario: The runtime may still be cleaning up
- **GIVEN** a leftover that is younger than 15 seconds
- **WHEN** the agent wants to start the instance
- **THEN** it waits, and removes the leftover only afterwards, so that the runtime's own late cleanup never meets the new container of the same ID
- Test: `TestYoungLeftoverIsNotTouched`

### Requirement: A cleanup never overlaps the start of a workload
The agent SHALL read the mark and act on it only while no start on the machine can be between its mark and its settled end. A mark that was read earlier SHALL NOT be used. (M374.)

#### Scenario: A start in another process
- **GIVEN** another CCattler process that is held, in turn, before and after the mark is withdrawn and while the workload is being started
- **WHEN** the agent wants to clean up under the same ID
- **THEN** it ends and removes nothing, and judges anew once the other start has settled; a workload that was started runs on
- Test: `TestCleanupNeverActsOnStaleMark`, with two processes and one case for each point

#### Scenario: The starting process dies
- **GIVEN** a process that is killed while it holds a start open
- **WHEN** the next agent runs
- **THEN** the cleanup is not blocked by the dead process
- Test: `TestCleanupNeverActsOnStaleMark/killed_holder`

## MODIFIED Requirements

### Requirement: Nothing is removed without proof of absence
The agent SHALL release a leftover only when a complete reading of every containerd namespace shows no container of that ID and none that uses that
network namespace, and when no process lives in it. A container that exists, running or not, is never absent. The only process the agent ends for this is one that
"A left process is ended only on proof" allows. (M360, M374.)

#### Scenario: The container exists
- **GIVEN** a container of an earlier agent that runs, one that has exited, and one in another containerd namespace that uses the same network namespace
- **WHEN** the agent looks for leftovers
- **THEN** nothing of the three is released, and the running one keeps its address and its connections
- Test: `TestSweepKeepsNetworkOfExistingContainers`

#### Scenario: Another instance's container has a similar name
- **GIVEN** service `web` with `web-0`, whose container is named `web-web-0`, and service `web-web` with `web-web-0` on one node
- **WHEN** the instance `web-web-0` is restarted
- **THEN** it runs again, and nothing of `web-0` is touched
- Test: `TestSimilarContainerNameClaimsNothing`

#### Scenario: The agent itself is in no container's namespace
- **GIVEN** a namespace creation that begins on the agent's main thread
- **WHEN** it has finished
- **THEN** the main thread is in the machine's own namespace, and the network can be released
- Test: `TestNamespaceIsNeverCreatedOnMainThread` (as root), and repeated agent starts on cca-iso (recorded in tasks.md)

#### Scenario: Only a process is left
- **GIVEN** a network namespace with a record and without a container, in which a process still lives that is not a proven never-started container's
- **WHEN** the agent looks for leftovers
- **THEN** it stays until the process is gone
- Test: `TestSweepKeepsNamespaceWithProcess`

#### Scenario: Seen between two steps of a start
- **GIVEN** another CCattler process that has created a namespace and not yet its container
- **WHEN** the agent looks for leftovers at that moment
- **THEN** nothing is released
- Test: `TestSweepDuringConcurrentStart`
