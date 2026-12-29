# instance-stop Specification Delta

## ADDED Requirements

### Requirement: A stopping agent leaves no half-started container
When the agent is asked to stop while it starts a container, it SHALL let the step under way end, for at most 5 seconds, and SHALL then remove what this start created.
If the step does not end in that time, the agent SHALL remove nothing of it and leave it to the next agent. It SHALL NOT start the workload after it was asked to stop. The instance SHALL NOT be marked `failed` because of the stop. (M374.)

#### Scenario: Stopped while the container is created
- **GIVEN** an instance whose container is being created
- **WHEN** the agent is asked to stop at that moment
- **THEN** no container, process, network namespace or runtime state of the instance is left, its workload never ran, and its address stays reserved for it
- Test: `TestStopDuringStartLeavesNothing`, one case for each step of a start

#### Scenario: The next agent starts it
- **GIVEN** an agent that was stopped while it started an instance
- **WHEN** the agent runs again
- **THEN** the instance runs at the first attempt, under the same ID and with the same address
- Test: `TestInstanceStartsAfterInterruptedStart/stopped`, and repeated agent stops on cca-iso (recorded in tasks.md)

#### Scenario: The step does not end
- **GIVEN** a container runtime that does not answer while it creates the container
- **WHEN** the agent is asked to stop
- **THEN** the agent gives up after 5 seconds and deletes nothing of this container; it says so once in its log, and stops its other containers with their grace periods as before
- Test: `TestStopDoesNotRaceAnUnsettledStart`

#### Scenario: A start without a stop is not limited
- **GIVEN** a container whose creation takes longer than 5 seconds
- **WHEN** nobody asks the agent to stop
- **THEN** the start goes on and the instance runs
- Test: `TestSlowStartIsNotCutOff`

### Requirement: A leftover keeps its exclusive volume until it is gone
When the runtime reports a container without a process, or the container is marked as not started, a stop SHALL report success only after it is verified that no process of the container is left, that the
container is removed, and that its exclusive volume is mounted nowhere but on the machine itself. Until then, or while one of these cannot be read, the volume SHALL stay claimed and no other instance SHALL
start on it. The end of the left process alone SHALL NOT count as a release. (M374.)

#### Scenario: The runtime has forgotten a live process
- **GIVEN** an instance with an exclusive volume, whose container the runtime lists without a process or not at all, while a process of it lives and nothing proves that it never started
- **WHEN** the instance is stopped, replaced or scaled to 0
- **THEN** the process is not ended, the stop is reported as failed with the reason, no other instance starts on the volume, and all this ends once the process, the container and the mount are gone
- Test: `TestLeftoverKeepsVolumeClaimed/forgotten_process`

#### Scenario: The process is ended and something is still there
- **GIVEN** a proven never-started container with an exclusive volume, whose left process has been ended and, in turn: the container cannot be removed; the volume is still mounted in another mount namespace
- **WHEN** another instance wants the volume
- **THEN** it waits with the reason, and starts only after both are gone
- Test: `TestLeftoverKeepsVolumeClaimed/container_remains`, `/still_mounted`

#### Scenario: It cannot be read
- **GIVEN** a leftover and, in turn, unreadable processes, container and mounts
- **WHEN** the instance is stopped
- **THEN** the stop is reported as failed and the volume stays claimed
- Test: `TestLeftoverKeepsVolumeClaimed/unreadable`
