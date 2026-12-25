# container-network Specification Delta

## Purpose
States what a container holds in its machine's network, when that is released, and the proof needed before anything is removed.

## ADDED Requirements

### Requirement: An instance starts again under its own ID
After an agent crash, a container process crash or a machine power loss, the agent SHALL start the instance again under the same instance ID at the
first attempt after the back-off, whatever the earlier container left in the network. The instance SHALL NOT be marked `failed` because of
such leftovers. (M360.)

#### Scenario: The agent crashed, then the container's process ends
- **GIVEN** a container started by an agent process that was killed, and a new agent process
- **WHEN** the container's process ends
- **THEN** the instance runs again under the same ID, counted as a restart, and no other instance was created
- Test: `TestContainerRestartsUnderSameIDAfterAgentCrash/process_exit`, Check: `deploy-run:same-id-after-agent-crash`

#### Scenario: Power loss
- **GIVEN** a machine whose instances' namespaces are gone and whose address reservations are still there
- **WHEN** its agent starts
- **THEN** every instance runs again under its ID and none was `failed`
- Test: `TestContainerRestartsUnderSameIDAfterAgentCrash/power_loss`; on cca-iso by hand (recorded in tasks.md)

#### Scenario: Each leftover alone
- **GIVEN** an ID without a container, with only a namespace, only a reservation, or both
- **WHEN** the instance starts
- **THEN** it starts at the first attempt
- Test: `TestStartReleasesLeftovers`

#### Scenario: Normal restart
- **GIVEN** a container started by the running agent process
- **WHEN** its process ends
- **THEN** it is restarted as before, and nothing of another instance is released
- Test: `TestContainerRestartsUnderSameIDAfterAgentCrash/same_agent`

### Requirement: Stateful instances keep their name
A stateful instance SHALL keep its instance ID, and with it its ordinal and DNS name, through every case of "An instance starts again under its own
ID". (M360.)

#### Scenario: Restart of a stateful instance after an agent crash
- **GIVEN** stateful instances `db-0` and `db-1` whose agent was killed and restarted
- **WHEN** `cca restart db-0` runs
- **THEN** `db-0` runs in a new container, `db-1` keeps its container, and no instance with another ID was created
- Test: `TestStatefulNameSurvivesAgentCrash`, Check: `deploy-run:same-id-after-agent-crash`

### Requirement: A confirmed removal releases the network
When the removal of a container is confirmed, the agent SHALL release its namespace, interface, address and NAT rules, whichever agent process started it.
The release counts as done only when the machine shows that nothing is left, not when a plugin reports success. (M360.)

#### Scenario: Container of an earlier agent process
- **GIVEN** a container started by an earlier agent process
- **WHEN** it is removed
- **THEN** its namespace, reservation, interface and NAT rules are gone
- Test: `TestStopReleasesNetworkOfEarlierAgent`

#### Scenario: The plugin's answer is wrong
- **GIVEN** a plugin that reports success and leaves the reservation, and one that reports an error after releasing it
- **WHEN** a container is removed
- **THEN** the first counts as not released and is tried again; the second counts as released
- Test: `TestReleaseIsJudgedByWhatIsLeft`

#### Scenario: NAT rules survive the plugin's delete
- **GIVEN** a recorded ID whose interface is already gone, so that the plugin reports success and leaves its NAT rules, beside rules of other containers and of other networks
- **WHEN** its network is released
- **THEN** exactly the rules and the chain of this ID are removed, all others are unchanged, and the ID starts again
- Test: `TestReleaseRemovesSurvivingNATRules`

#### Scenario: The delete stops halfway
- **GIVEN** a leftover of an earlier version whose release fails after the plugin removed the stored attachment
- **WHEN** the next cycle or the next agent process continues
- **THEN** ownership is still proven and the rest is released
- Test: `TestPartialReleaseKeepsItsProof`

#### Scenario: A failed release does not hold the container's removal
- **GIVEN** a removed container with an exclusive volume, whose network release fails
- **WHEN** the agent reconciles
- **THEN** the stop is successful and the volume is free, the failure is logged, and a later cycle releases the network
- Test: `TestFailedReleaseIsRetriedAndDoesNotHoldTheStop`

### Requirement: Nothing is removed without proof of ownership
The agent SHALL release a network resource only when a record of CCattler names it: the agent's own record, or, for containers of earlier versions, the
network library's stored attachment with CCattler's network, this container ID and CCattler's namespace path for it. A name, an age or a missing container SHALL NOT count as
proof. (M360.)

#### Scenario: Resources of others
- **GIVEN** a namespace `cca-foo` that no record names, a reservation of another network, and an attachment under CCattler's network name with another namespace path
- **WHEN** the agent looks for leftovers, with no container visible for any of them
- **THEN** all three stay, and are reported once with their number
- Test: `TestSweepKeepsResourcesWithoutRecord`

#### Scenario: Leftovers of an earlier version
- **GIVEN** a leftover without the agent's own record but with the library's stored attachment
- **WHEN** the agent looks for leftovers after the upgrade
- **THEN** it is released once its container is proven absent
- Test: `TestSweepReleasesLeftoversOfEarlierVersion`; on cca-iso by hand (recorded in tasks.md)

#### Scenario: An unreadable record
- **GIVEN** a record or stored attachment that is empty or damaged
- **WHEN** the agent looks for leftovers
- **THEN** it proves nothing and the resource stays
- Test: `TestSweepKeepsResourcesWithoutRecord/damaged_record`

### Requirement: Nothing is removed without proof of absence
The agent SHALL release a leftover only when a complete reading of every containerd namespace shows no container of that ID and none that uses that
network namespace, and when no process lives in it. A container that exists, running or not, is never absent. (M360.)

#### Scenario: The container exists
- **GIVEN** a container of an earlier agent that runs, one that has exited, and one in another containerd namespace that uses the same network namespace
- **WHEN** the agent looks for leftovers
- **THEN** nothing of the three is released, and the running one keeps its address and its connections
- Test: `TestSweepKeepsNetworkOfExistingContainers`

#### Scenario: Only a process is left
- **GIVEN** a network namespace with a record and without a container, in which a process still lives
- **WHEN** the agent looks for leftovers
- **THEN** it stays until the process is gone
- Test: `TestSweepKeepsNamespaceWithProcess`

#### Scenario: Seen between two steps of a start
- **GIVEN** another CCattler process that has created a namespace and not yet its container
- **WHEN** the agent looks for leftovers at that moment
- **THEN** nothing is released
- Test: `TestSweepDuringConcurrentStart`

### Requirement: Without proof the agent waits
When containerd does not answer, answers incompletely, or a container or process cannot be read, the agent SHALL release nothing. A start under an ID
whose leftovers cannot be released SHALL wait: the instance stays `pending` with the reason in `observed/instance/{id}/status_reason`, is not `failed`, is
not replaced, and starts in the first cycle in which the leftovers are released. (M360.)

#### Scenario: Unknown runtime state
- **GIVEN** an instance with leftovers, and in turn: containerd does not answer, one namespace cannot be listed, one container cannot be read
- **WHEN** the agent reconciles
- **THEN** nothing is released or started and the reason is shown; once the reading is complete the instance starts under the same ID
- Test: `TestStartWaitsWhenAbsenceIsUnknown`

#### Scenario: Unproven ownership of leftovers under a needed ID
- **GIVEN** an instance to start, and a namespace with its name that no record names
- **WHEN** the agent reconciles
- **THEN** the namespace stays and the instance waits; the reason names the path and that no record shows it to be CCattler's
- Test: `TestStartWaitsWhenOwnershipIsUnproven`

### Requirement: Leftovers are removed after an agent start
After each start of the agent it SHALL release the proven leftovers of earlier agent processes and versions, only those that two complete readings at
least 60 s apart show without a container, and at most 5 in one reconcile cycle. It SHALL NOT delay the start of instances until this is done. (M360.)

#### Scenario: Upgrade with running containers
- **GIVEN** a machine with 7 containers and 29 leftovers of an earlier version
- **WHEN** the new agent starts
- **THEN** the 29 are released in several cycles, the 7 containers keep their addresses, and a new instance starts meanwhile
- Test: `TestSweepReleasesLeftoversOfEarlierVersion/with_running_containers`

#### Scenario: A container appears between the readings
- **GIVEN** a leftover without a container in the first reading, and a container of that ID in the second
- **WHEN** the second reading is complete
- **THEN** nothing is released
- Test: `TestSweepKeepsNetworkOfExistingContainers/appears_late`

### Requirement: A release never overlaps a start
A release SHALL exclude every creation of network resources on the machine while it runs, also by another CCattler process. Record, container absence and process absence SHALL be checked again within that exclusion, right before the removal. (M360.)

#### Scenario: Start against cleanup
- **GIVEN** a leftover that both readings show as stale
- **WHEN** a start under its ID and the cleanup run at the same time, in every order of their steps
- **THEN** the started container keeps its namespace, address and rules, and the leftover is released exactly once
- Test: `TestSweepDuringConcurrentStart/same_id`

### Requirement: Cleanup is bounded and its failures are visible
One resource that cannot be released SHALL NOT hold up the others or the reconciliation of unrelated instances beyond a fixed limit per cycle, and SHALL be retried with growing pauses. What was not released, and what is preserved without proof, SHALL be in
`observed/node/{node}/network_leftovers` with its reason. (M360.)

#### Scenario: One release hangs
- **GIVEN** 6 leftovers of which the first never finishes, and an instance waiting to start
- **WHEN** the agent reconciles
- **THEN** the other 5 are released, the instance starts, and the fact and `cca describe node` name the first with its reason
- Test: `TestSweepIsBounded`

#### Scenario: Nothing is left
- **GIVEN** a fact from a failed release
- **WHEN** the retry succeeds
- **THEN** the fact is deleted
- Test: `TestSweepIsBounded/recovers`

### Requirement: Failures do not use up the machine's network
After any number of failed starts, container crashes and agent crashes, the machine SHALL hold namespaces, interfaces and addresses only for its existing containers,
once the agent has released the leftovers. (M360.)

#### Scenario: Start fails at every step
- **GIVEN** starts that fail at the namespace, the container, the network setup, the task creation and the task start, 50 times each
- **WHEN** the last one has failed
- **THEN** no namespace, reservation or record is left
- Test: `TestFailedStartsLeaveNoNetwork`

#### Scenario: The agent dies at every step
- **GIVEN** an agent killed after the record, the namespace, the container, the network setup and the task start of a start
- **WHEN** the next agent runs
- **THEN** the instance starts under its ID, and nothing else is left
- Test: `TestAgentDeathDuringStartLeavesNoNetwork`

#### Scenario: Repeated kills on a real machine
- **GIVEN** a machine with running instances
- **WHEN** the agent is killed 20 times, with one container's process killed after each
- **THEN** every instance keeps its ID, and namespaces, interfaces, addresses and NAT rules equal the number of containers
- Test: on cca-iso by hand (recorded in tasks.md); Check: `deploy-run:same-id-after-agent-crash` (one kill)
