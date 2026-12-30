# service-traffic Specification Delta

## ADDED Requirements

### Requirement: An instance leaves the service before its agent stops it
When an agent is asked to stop, no service address SHALL lead to an instance of its node by the time the agent removes the node's network rules or stops the instance's container. The agent SHALL wait for this at most
5 s, SHALL log when that time ends the wait early, and SHALL still end within the service manager's stop limit. Known limit: a node with the iptables data plane and many services may take longer than this to follow, and
its new connections can fail until it has (M380). (M379.)

#### Scenario: Agent restarted
- **GIVEN** a service with a readiness probe and one instance on each of two nodes, and new connections made to its address from other nodes all the time
- **WHEN** the agent of one of the two nodes is restarted
- **THEN** no new connection fails; without a readiness probe, only those fail that reach the new container before its application listens
- Test: e2e check `deploy-run:agent-restart-traffic`

#### Scenario: Order of the stop
- **GIVEN** a node with running instances of services that have other instances elsewhere
- **WHEN** its agent is asked to stop
- **THEN** the instances are `pending` with a reason and have no endpoint before the first network rule is removed and the first container is stopped
- Test: `TestStoppingAgentLeavesServicesFirst`

#### Scenario: Nobody removes the endpoints
- **GIVEN** a cluster whose server does not work, or a store that does not answer
- **WHEN** the agent is asked to stop
- **THEN** it goes on after at most 5 s, stops every container, and gives those with an exclusive volume the same time as before
- Test: `TestStoppingAgentDoesNotWaitForever/*`

#### Scenario: Everything takes as long as it may
- **GIVEN** a store that does not answer, a network cleanup that hangs, and a container with an exclusive volume that uses the longest stop period
- **WHEN** the agent is asked to stop
- **THEN** the container gets its whole stop period, and the agent has ended before the service manager's 90 s
- Test: `TestStoppingAgentFitsServiceManagerLimit`

#### Scenario: The only instance of a service
- **GIVEN** a service whose only instance is on the node
- **WHEN** the agent is asked to stop
- **THEN** the instance leaves the service before its container is stopped, like every other
- Test: `TestStoppingAgentLeavesServicesFirst/only_instance`

#### Scenario: The wait is cut short
- **GIVEN** endpoints that disappear so late that the 5 s end before the other nodes had their 4 s
- **WHEN** the agent goes on with its stop
- **THEN** its log says so
- Test: `TestEndpointSettleCutShortIsLogged`

#### Scenario: Nothing to wait for
- **GIVEN** a node none of whose instances has an endpoint
- **WHEN** its agent is asked to stop
- **THEN** it does not wait
- Test: `TestStoppingAgentWithoutEndpointsDoesNotWait`

#### Scenario: The agent is not restarted
- **GIVEN** an agent that was stopped and stays stopped
- **WHEN** its node counts as unreachable
- **THEN** its instances are replaced as before, a stateful one waits for its node as before
- Test: `TestInstancesOfAStoppedAgentAreReplaced`

### Requirement: An instance pending for an agent restart is kept and explained
An instance that is `pending` because its agent stops or found no container SHALL keep its ID and its node, and SHALL NOT be replaced or placed anew because of that state. Its status and an event SHALL name the reason,
and the reason of an intentional stop SHALL differ from that of a container found missing. (M379.)

#### Scenario: Restart within the node's lease
- **GIVEN** a stateless and a stateful instance whose agent is restarted
- **WHEN** they are `pending` and all controllers and the scheduler run
- **THEN** no other instance is created, and both run again with the same ID on the same node
- Test: `TestPendingForAgentRestartIsNotReplaced/*`

#### Scenario: What operators see
- **WHEN** an agent is stopped, or starts and finds an instance's container missing
- **THEN** the status and an `instance.pending` event name the reason `node agent stopping or restarting`, or `no container found after agent start`, also when the instance has started again before the event is written
- Test: `TestAgentRestartReasonIsInTheEvents/*`

### Requirement: An instance without a container is not recorded as running
At the beginning of each cycle, before any container is started, an agent SHALL record as `pending` every instance placed on its node that is recorded as `running` or `starting` and has no container; in the first cycle
after its own start also one whose container has ended. An instance whose container runs or cannot be read SHALL be left as it is, and an evicted one is
ended by the rules of its node's drain (node-drain). (M379.)

#### Scenario: Another instance's init step runs
- **GIVEN** a node whose agent was killed or lost its power, and whose containers are gone
- **WHEN** the agent starts and an init step of one instance takes long
- **THEN** the other instances are `pending` without an endpoint before that step begins, and `running` again after their own start
- Test: `TestInstancesWithoutContainerArePendingBeforeAnyStart`

#### Scenario: Killed agent
- **GIVEN** an agent that was killed while its containers go on running
- **WHEN** the next agent starts
- **THEN** no instance changes its state, and no connection fails
- Test: `TestAdoptedContainersStayInService`; on cca-iso by hand

#### Scenario: Containers cannot be read
- **GIVEN** a runtime that does not answer, or answers for one container that its state is unknown
- **WHEN** a cycle begins
- **THEN** nothing is recorded for the instances concerned
- Test: `TestUnreadableContainersChangeNoState/*`

#### Scenario: Moved or stopped meanwhile
- **GIVEN** an instance that is moved to another node or stopped between the reading and the write
- **WHEN** the agent, stopping or starting, records it
- **THEN** the newer state stays
- Test: `TestOutdatedCorrectionIsRefused/*`
