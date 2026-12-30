# service-scaling Specification Delta

## ADDED Requirements

### Requirement: A restarting instance does not end a warm-zero service
A warm-zero service SHALL become inactive for lack of instances only when none of its instances runs or waits to be started. (M379.)

#### Scenario: The only instance's agent is restarted
- **GIVEN** an active warm-zero service with one instance, used within its idle time
- **WHEN** the instance is `pending` because its agent is restarted
- **THEN** the service stays active, and the instance is started again without a new request
- Test: `TestWarmZeroStaysActiveDuringRestart`

#### Scenario: Idle or without instances
- **GIVEN** an active warm-zero service that is idle for longer than its limit, or has no instance left
- **WHEN** the controller looks at it
- **THEN** it becomes inactive, as before
- Test: `TestWarmZeroStillBecomesInactive/*`
