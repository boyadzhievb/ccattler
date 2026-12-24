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

### Requirement: Stopping the agent shuts these containers down gracefully too
When the agent process is asked to stop, it SHALL shut down the containers with an exclusive volume as gracefully as in a replacement,
in parallel, and SHALL end within the service manager's stop limit. (M358.)

#### Scenario: The agent service is stopped
- **GIVEN** an agent with three containers with an exclusive volume that each need 5 s, and ten without
- **WHEN** the agent is asked to stop
- **THEN** none of the three is killed, and the agent has ended after less than 10 s
- Test: `TestAgentStopIsGracefulForExclusiveVolumes`
