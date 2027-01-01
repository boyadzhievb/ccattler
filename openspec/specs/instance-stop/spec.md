# instance-stop Specification

## Purpose
States when stopping an instance's container counts as finished, and how a container that uses an exclusive volume is shut down, so
that nothing follows a stop before the container is really gone.

## Requirements

### Requirement: A stop succeeds only when the container is confirmed gone
A stop SHALL report success only after the container runtime confirms that the container and its process no longer exist. A runtime
error, or a container still present after the kill, SHALL be reported as a failed stop. An unanswered question SHALL never count as
"gone". (M358.)

#### Scenario: The container ends
- **GIVEN** a running container
- **WHEN** it is stopped, and stopped again
- **THEN** both stops succeed, and the runtime lists no such container
- Test: `TestContainerdStopConfirmsRemoval/ends`, `/already_gone`

#### Scenario: The runtime refuses or does not answer
- **GIVEN** a running container and, in turn, a runtime that fails the lookup, the kill, the removal of the task, and the removal of
  the container
- **WHEN** it is stopped
- **THEN** each stop reports an error naming the step, and the instance stays known to the agent as having a container
- Test: `TestContainerdStopConfirmsRemoval/lookup_error`, `/kill_error`, `/task_delete_error`, `/container_delete_error`

#### Scenario: The process survives the kill
- **GIVEN** a container whose process has not ended when the wait after the kill is over
- **WHEN** it is stopped
- **THEN** the stop reports an error, and the next cycle stops it again
- Test: `TestContainerdStopConfirmsRemoval/process_survives`, `TestAgentRetriesUnconfirmedStop`

### Requirement: A container with an exclusive volume is shut down gracefully
The agent SHALL stop such a container with the stop signal its image names, or SIGTERM if it names none, wait for the service's
`termination_grace_period` (30 s if not set), and only then kill it. (M358.)

#### Scenario: The process finishes in time
- **GIVEN** a container with an exclusive volume and no configured grace period, whose image names SIGINT and whose process ends 2 s
  after that signal
- **WHEN** its instance is replaced
- **THEN** the process receives SIGINT once and no SIGKILL, and the volume is free right after it ended
- Test: `TestGracefulStopWithExclusiveVolume/image_signal`

#### Scenario: The process ignores the signal
- **GIVEN** the same container, whose process ignores the signal, and in turn no grace period and one of 5 s
- **WHEN** its instance is replaced
- **THEN** it is killed after 30 s and 5 s
- Test: `TestGracefulStopWithExclusiveVolume/ignored`, `/configured_period`

#### Scenario: PostgreSQL shuts down cleanly
- **GIVEN** the Airflow database on a real cluster with connected clients
- **WHEN** its instance is restarted
- **THEN** its log shows a completed shutdown, and the next start does not run crash recovery
- Test: `deploy-run:database-clean-shutdown`

#### Scenario: A container without an exclusive volume
- **GIVEN** a container without volumes and without a configured grace period
- **WHEN** it is stopped
- **THEN** it is killed at once, as before
- Test: `TestGracefulStopWithExclusiveVolume/no_volume_unchanged`

### Requirement: A graceful stop that cannot be made still ends in the kill
A stop signal that is not a signal SHALL be replaced by SIGTERM with the same grace period. A graceful attempt that fails for any
cause SHALL be followed by the kill in the same attempt. (M358.)

#### Scenario: The image names a signal that does not exist
- **GIVEN** an image whose stop signal is 0, 999, -1 or 65
- **WHEN** its container is stopped gracefully and ignores SIGTERM
- **THEN** it receives SIGTERM, the whole grace period passes, and it is killed
- Test: `TestContainerdInvalidStopSignalBecomesSIGTERM`

#### Scenario: The graceful attempt fails
- **GIVEN** a runtime that refuses the graceful signal, never delivers it, or cannot wait for the process
- **WHEN** the container is stopped
- **THEN** it is killed in the same attempt without the grace period; if the kill fails too, the error names both
- Test: `TestContainerdFailedGracefulStopIsFollowedByTheKill`

### Requirement: A retried stop keeps the first deadline
A failed look-up is no stop attempt and no proof that the container is gone. The first attempt that reached the container SHALL set a
deadline, its start plus the grace period; a retry SHALL get the time left until then, none once it has passed. An attempt that did
not reach the container SHALL not move it. (M358.)

#### Scenario: A retry gets the time left
- **GIVEN** an attempt that reached the container and is not confirmed, also a `nerdctl stop` that ends early before a failed look-up
- **WHEN** the stop is retried before and after the deadline
- **THEN** it gets the rest of the grace period, then none
- Test: `TestStopRetryKillsOnlyAfterAnAttempt`, `TestInterruptedStopKeepsItsDeadline`

#### Scenario: The runtime does not answer before any signal
- **GIVEN** a container or task lookup that fails or is never answered
- **WHEN** the stop is retried
- **THEN** the container gets its stop signal and whole grace period
- Test: `TestContainerdMarksAStopThatNeverReachedTheContainer`, `TestStopRetryKillsOnlyAfterAnAttempt`,
  `TestNerdctlMarksOnlyAStopItCouldNotRun`, `TestGracePeriodAfterFailedLookup`

### Requirement: A negative grace period never reaches the runtime
A negative or unreadable grace period SHALL be refused when a configuration is compiled, and one already stored SHALL count as
unset. (M358.)

#### Scenario: A negative grace period
- **GIVEN** a configuration, or a stored fact, with a negative or unreadable `termination_grace_period`
- **WHEN** it is compiled, or the instance is stopped
- **THEN** the compiler refuses it naming service and value; the agent uses the default, warns once and passes it to no runtime
- Test: `TestCompileRefusesAnInvalidTerminationGracePeriod`, `TestStoredInvalidGracePeriodNeverReachesTheRuntime`

### Requirement: Stopping the agent shuts these containers down gracefully too
When the agent process is asked to stop, it SHALL shut down the containers with an exclusive volume as gracefully as in a replacement,
in parallel, and SHALL end within the service manager's stop limit. Its heartbeats SHALL continue until the whole shutdown has ended. (M358.)

#### Scenario: The agent service is stopped
- **GIVEN** an agent with three containers with an exclusive volume that each need 5 s, and ten without
- **WHEN** the agent is asked to stop
- **THEN** none of the three is killed, and the agent has ended after less than 10 s
- Test: `TestAgentStopIsGracefulForExclusiveVolumes`

#### Scenario: The shutdown takes longer than the node's lease
- **GIVEN** an agent whose data plane cleanup and container stops each take longer than the lease lasts
- **WHEN** the agent is asked to stop
- **THEN** the node is not taken as unreachable and no instance is replaced; after the shutdown the heartbeats end
- Test: `TestShutdownLongerThanTheLeaseIsNotAMachineLoss`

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

### Requirement: A stop holds up no other instance
While an instance is being stopped, the agent SHALL go on starting, stopping, updating and reporting the other instances of its machine. This SHALL hold for every cause of a stop, for the `pre_stop` hook, and for several stops at the same
time. (M381.)

#### Scenario: Others go on during a long stop
- **GIVEN** an instance with a stop period of 600 s that ignores its stop signal, and in turn: it is scaled away, replaced after a failed probe, moved to another machine, restarted for a new configuration, restarted for new resources,
  and replaced by a container of a later incarnation
- **WHEN** a second instance is placed on the machine, and a third is scaled away
- **THEN** the second runs and the third is stopped within 3 s, while the first still has its container
- Test: `TestLongStopHoldsUpNoOtherInstance`, one case for each cause

#### Scenario: Several long stops
- **GIVEN** three instances that each need 5 s to end
- **WHEN** they are scaled away together
- **THEN** all three are gone after less than 10 s, and none was killed
- Test: `TestSeveralLongStopsRunTogether`

#### Scenario: A long hook
- **GIVEN** an instance whose `pre_stop` hook takes 20 s
- **WHEN** it is scaled away and another instance is placed on the machine
- **THEN** the other runs within 3 s, and the first gets its stop signal only after its hook has ended
- Test: `TestLongPreStopHoldsUpNoOtherInstance`

#### Scenario: On a real cluster
- **GIVEN** a service with a long stop period that ignores its stop signal, on a machine with other services
- **WHEN** it is scaled to 0 and another instance is placed on that machine
- **THEN** the other instance runs long before the stop period is over
- Test: `deploy-run:long-stop-holds-up-nothing`

### Requirement: Nothing follows a stop before the container is gone
While a stop is under way, the agent SHALL neither start the same instance nor stop it a second time, and SHALL start no instance that needs an exclusive volume of its container. What follows the stop SHALL happen once, after the container is
confirmed gone. (M381.)

#### Scenario: The volume is still in use
- **GIVEN** an instance with an exclusive volume that needs 10 s to end, and its replacement on the same machine
- **WHEN** the agent runs many cycles meanwhile
- **THEN** the two containers never run at the same time, the volume stays claimed until the first is gone, and the replacement starts within 2 s after that
- Test: `TestReplacementWaitsForARunningStop`

#### Scenario: The instance comes back to the machine
- **GIVEN** an instance that is being stopped
- **WHEN** it is placed on the same machine again under the same ID
- **THEN** it is not recorded as running, it gets one stop signal in all, and it starts again after its container is gone
- Test: `TestInstancePlacedAgainDuringItsStop`

#### Scenario: The instance runs on another machine meanwhile
- **GIVEN** an instance that was moved, and whose stop here ends after the other machine has recorded it as running
- **WHEN** the stop ends
- **THEN** the other machine's state, address and readiness are unchanged
- Test: `TestStopEndsAfterTheMoveIsComplete`

#### Scenario: The stop is not confirmed
- **GIVEN** a stop that ends with an error after a long time
- **WHEN** the agent goes on
- **THEN** it is repeated with the growing pauses and the first deadline as before, and the hook does not run again
- Test: `TestFailedLongStopIsRetried`, and `TestStopRetryKillsOnlyAfterAnAttempt` unchanged

### Requirement: A short stop ends in the same cycle
The agent SHALL wait for the stops of a cycle for at most 1 s in all before it goes on. A stop that ends in that time SHALL have the same result as before, in the same cycle. (M381.)

#### Scenario: A container without a stop period
- **GIVEN** an instance without a stop period and without an exclusive volume
- **WHEN** it is scaled away, or restarted for a new configuration
- **THEN** the cycle that stops it also records the result
- Test: `TestShortStopEndsInItsCycle`

#### Scenario: Many stops that all take long
- **GIVEN** 20 instances that ignore their stop signal
- **WHEN** they are scaled away together
- **THEN** a cycle is held up by at most 1 s, not by 1 s for each
- Test: `TestStopWaitIsSharedByTheCycle`

### Requirement: A stop under way is visible
An instance that is restarted in place SHALL be recorded as `pending` from the beginning of its stop, so that it leaves service. It, and an instance that waits for the volume, SHALL show a reason that names the instance being stopped and
when it is killed at the latest. (M381.)

#### Scenario: Restarted in place
- **GIVEN** an instance in service whose configuration changes and which needs long to end
- **WHEN** its stop begins
- **THEN** it is `pending` with that reason and has no endpoint while its old container runs, no controller replaces it, and it is `running` again after the restart
- Test: `TestRestartInPlaceLeavesServiceFirst`

#### Scenario: Waiting for the volume
- **GIVEN** a replacement that waits for the volume of an instance being stopped
- **WHEN** `cca describe instance` shows it
- **THEN** the reason names the volume, the other instance and the latest time of its end, and it is written once, not in every cycle
- Test: `TestReplacementWaitsForARunningStop`

### Requirement: The agent's own stop includes a stop under way
When the agent is asked to stop while instances are being stopped, it SHALL give up waiting for them, SHALL then stop their containers like all others, and SHALL end within its limit as before. (M381.)

#### Scenario: The agent is stopped during a long stop
- **GIVEN** an instance with a stop period of 600 s that is being stopped and ignores its signal
- **WHEN** the agent is asked to stop
- **THEN** no container is left, and the agent has ended within its limit
- Test: `TestAgentStopDuringALongStop`

#### Scenario: The agent is killed during a long stop
- **GIVEN** the same instance
- **WHEN** the agent is killed and started again
- **THEN** the new agent stops the container again with a whole stop period, as before, and the other instances do not wait for it
- Test: `TestAgentRestartedDuringALongStop`

### Requirement: A container that never started is killed at once
A container whose program provably never started SHALL be ended without its stop signal and stop period, and its stop SHALL hold up no start of another container. The proof SHALL be the valid start mark of exactly this container and start,
confirmed by the runtime's own state. Without that proof the container SHALL be stopped as before. (M381, amendment of 2026-12-31.)

#### Scenario: Proven
- **GIVEN** a container that was created and not started when the agent was killed, with its start mark, a stop period of 600 s, and an image whose stop signal the waiting process ignores
- **WHEN** its instance is stopped and another instance is started on the machine
- **THEN** the container is gone within the time of a kill, it got no stop signal, and the other instance starts without waiting for the start lock's time limit
- Test: `TestNeverStartedContainerIsKilledAtOnce`, `deploy-run:unstarted-container-holds-up-nothing`

#### Scenario: Not proven
- **GIVEN** the same container and, in turn: no mark, a damaged one, one of another start, one that names another container, and a container whose program runs
- **WHEN** its instance is stopped
- **THEN** nothing is killed at once: it is handled as before this change, with its stop signal and its whole stop period, or kept
- Test: `TestUnprovenContainerKeepsItsStopPeriod`, one case for each

#### Scenario: It cannot be ended
- **GIVEN** the proven container with an exclusive volume and, in turn: the kill fails, the removal fails, the volume is still mounted elsewhere
- **WHEN** its instance is stopped
- **THEN** the stop is reported as failed with the cause, the volume stays claimed, and no other instance starts on it until all of it is gone
- Test: `TestNeverStartedContainerKeepsItsVolumeUntilGone`, one case for each
