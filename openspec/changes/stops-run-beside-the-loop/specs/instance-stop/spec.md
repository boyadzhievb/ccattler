# instance-stop Delta

## ADDED Requirements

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
