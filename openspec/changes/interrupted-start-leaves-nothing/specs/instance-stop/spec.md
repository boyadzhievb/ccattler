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

### Requirement: A container whose process still lives is not gone
When the container runtime knows no process of a container, but a process of it still lives or this cannot be read, a stop SHALL NOT report success, and the container's exclusive
volumes SHALL stay claimed. The one process the agent may end here is that of a container proven never started (`container-network`, "A left process is ended only on proof"). (M374.)

#### Scenario: The runtime has forgotten a live process
- **GIVEN** an instance with an exclusive volume, whose container the runtime lists without a process, while a process of it lives and nothing proves that it never started
- **WHEN** the instance is stopped, replaced or scaled to 0
- **THEN** the process is not ended, the stop is reported as failed with the reason, no other instance starts on the volume, and all this ends once the process is gone
- Test: `TestForgottenProcessKeepsVolumeClaimed`

#### Scenario: It cannot be read
- **GIVEN** the same, and the processes of the container cannot be read
- **WHEN** the instance is stopped
- **THEN** the stop is reported as failed
- Test: `TestForgottenProcessKeepsVolumeClaimed/unreadable`
