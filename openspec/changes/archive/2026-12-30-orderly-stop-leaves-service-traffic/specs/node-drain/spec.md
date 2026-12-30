# node-drain Specification Delta

## ADDED Requirements

### Requirement: An agent restart does not hold up a drain
An evicted instance that was started before SHALL leave its node also when its agent was stopped or restarted meanwhile and it is therefore `pending` without a container. (M379.)

#### Scenario: Drain and agent restart at the same time
- **GIVEN** a stateful instance that ran, whose agent was stopped, and whose node is drained while the agent is down
- **WHEN** the agent starts again
- **THEN** the instance becomes `stopped` without being started there, and goes on as after any eviction
- Test: `TestDrainDuringAgentRestartGoesOn/stateful`

#### Scenario: Never started
- **GIVEN** a stateful instance that never had a container, on a drained node whose agent is restarted
- **WHEN** the agent sees the mark
- **THEN** it stays `pending`, as before
- Test: `TestDrainDuringAgentRestartGoesOn/never_started`

#### Scenario: Instance of a job
- **GIVEN** an instance of a job that ran when its agent was stopped, on a node that is drained meanwhile
- **WHEN** the agent starts again
- **THEN** the job is not reported `complete` because of it
- Test: `TestDrainDuringAgentRestartGoesOn/job`
