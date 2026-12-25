# instance-stop Specification Delta

## Purpose

States when stopping an instance's container counts as finished, and how a container that uses an exclusive volume is shut down, so
that nothing follows a stop before the container is really gone.

## ADDED Requirements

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
