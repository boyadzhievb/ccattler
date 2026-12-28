# leader-election Specification

## Purpose
Decides which of the running servers runs the controllers, and how the leadership passes on when a server stops, so that controllers pause only briefly and never run on two servers because of a normal stop.

## Requirements

### Requirement: A stopped leader gives up the leadership
A leading server that is stopped normally SHALL remove its leadership lease before it exits, although the stop has already cancelled its other work. The attempt SHALL have a time limit of its own. (M377.)

#### Scenario: Normal stop
- **GIVEN** a leading server and a store that refuses requests whose context is cancelled
- **WHEN** the server is stopped
- **THEN** no leadership lease and no holder are left in the store
- Test: `TestStoppedLeaderReleasesLeaseAndControllers`, on etcd `TestStoppedLeaderReleasesLeaseAndControllersOnEtcd`

#### Scenario: Next leader
- **GIVEN** two servers on one etcd with the production lease times
- **WHEN** the leading one is stopped normally
- **THEN** the other one leads within one renewal interval (5 s) of the release
- Test: `TestStandbyLeadsSoonAfterNormalStopOnEtcd`

#### Scenario: Store does not answer
- **WHEN** the leader is stopped while the store answers no request
- **THEN** the attempt ends after its time limit and the server still stops
- **AND** the lease stays and expires as after a crash
- Test: `TestStopEndsWhenStoreDoesNotAnswer`

#### Scenario: Another server holds the lease
- **WHEN** a server is stopped after another one has taken the leadership
- **THEN** the other server's lease is unchanged
- Test: `TestLeaderReleaseDoesNotDeleteOthersLease`

### Requirement: Controllers end whatever happens to the lease
When a leading server is stopped, its controllers SHALL be stopped and the server SHALL wait for them to end, at most 10 seconds and never into the expiry of its lease, whether or not the lease can be released. (M377.)

#### Scenario: Release fails
- **GIVEN** a leading server whose lease cannot be read, or cannot be deleted
- **WHEN** it is stopped
- **THEN** every controller has ended when the stop returns, and none changes a fact afterwards
- **AND** the log says that the release failed and why; it says neither that the lease was released nor that another server holds it
- Test: `TestControllersEndWhenReleaseFails/*`

#### Scenario: Stopped before the controllers have started
- **GIVEN** a server that has just become leader and whose preparations still fail and are retried
- **WHEN** it is stopped
- **THEN** the preparations end, no controller starts, and the lease is removed
- Test: `TestStopDuringLeadershipPreparation`

### Requirement: The lease is kept until the controllers have ended
A stopping leader SHALL NOT release the lease before its controllers have ended. If they do not end within the time limit, it SHALL leave the lease to expire. (M377.)

#### Scenario: Controller finishes its work
- **GIVEN** a controller that needs a moment to end
- **WHEN** the leader is stopped
- **THEN** the lease is still in the store when the controller ends, and is removed after that
- Test: `TestLeaseIsHeldUntilControllersEnd`

#### Scenario: Controller hangs
- **GIVEN** a controller that does not end
- **WHEN** the leader is stopped and the time limit passes
- **THEN** the lease stays in the store and the stop returns
- Test: `TestHangingControllerKeepsLease`

### Requirement: No overlap after a controller hangs
When the controllers of a stopping leader do not end, the server process SHALL have exited before its lease can expire, with a margin of 2 seconds. The time SHALL count from the last renewal that succeeded, not from the stop. (M377, user decision 2026-12-28.)

#### Scenario: Standby waits for the lease
- **GIVEN** a leader with a hanging controller whose last renewal is one renewal interval old, and a standby server
- **WHEN** the leader is stopped
- **THEN** the leader's stop has returned before the standby leads
- Test: `TestHangingLeaderIsGoneBeforeStandbyLeads`

#### Scenario: Renewals failed before the stop
- **GIVEN** a leader with a hanging controller whose renewals have failed for most of the lease's duration
- **WHEN** it is stopped
- **THEN** the stop returns before the lease can expire, without waiting the full 10 seconds
- Test: `TestStopWaitEndsBeforeLeaseExpiry/*`

#### Scenario: Process exit
- **WHEN** the handover has ended with controllers still running
- **THEN** the process exits at once, without closing the store or waiting for anything else
- Test: `TestServerExitsAtOnceWhenControllersHang`

### Requirement: The server process waits for the handover
A server process that receives SIGTERM or SIGINT SHALL exit only after its controllers have ended and the lease has been handled, at most 20 seconds later. A second signal SHALL end it at once. (M377.)

#### Scenario: Process stopped by its service manager
- **GIVEN** a leading server process on etcd
- **WHEN** it receives SIGTERM
- **THEN** no leadership lease is left in etcd when the process has exited
- **AND** a server started after it leads at once, without waiting for an expiry
- Test: `TestServerProcessReleasesLeadershipOnSIGTERM` (etcd tier)

#### Scenario: Second signal
- **GIVEN** a stopping server that still waits
- **WHEN** it receives a second signal
- **THEN** it exits without waiting further
- Test: `TestSecondSignalEndsWaitingServer` (etcd tier)

#### Scenario: Server without controllers
- **WHEN** a server that runs only the API is stopped
- **THEN** it waits for no handover
- Test: `TestAPIOnlyServerStopsWithoutHandover`
