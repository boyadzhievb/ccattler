# container-network Specification

## Purpose
States what a container holds in its machine's network, when that is released, and the proof needed before anything is removed.

## Requirements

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

### Requirement: An instance keeps its address on its node
As long as an instance is placed on a node, it SHALL have the same IP address in every container that runs under its ID there: after a container restart, an agent restart or stop, a crash and a reboot. The address SHALL stay reserved while no container runs, and SHALL NOT be given to another
instance. It is released when the instance is no longer placed there, or as "The address of an instance that will not run again" says. A new instance gets a new address. When the address cannot be reclaimed safely, the instance SHALL wait as `pending` with the reason; it SHALL NOT get another address. (M360.)

#### Scenario: Same address after every restart
- **GIVEN** running instances, and in turn: a process exit, a removed container, a killed agent, a planned agent stop, a power loss
- **WHEN** the instance runs again on this node
- **THEN** it has the same ID and the same address, also when other instances started in between
- Test: `TestInstanceKeepsAddress`, Check: `deploy-run:same-id-after-agent-crash`

#### Scenario: The address is released with the instance
- **GIVEN** an instance that is no longer placed on the node, and one that is placed and waits without a container
- **WHEN** the agent reconciles
- **THEN** the first one's address is free again and the second one's stays reserved; with an incomplete reading of the placements nothing is released
- Test: `TestAddressIsReleasedWithTheInstance`

#### Scenario: The address is taken
- **GIVEN** an instance whose recorded address is reserved by another ID
- **WHEN** it starts
- **THEN** it waits, the reason names address and holder, and it runs with its address once that is free
- Test: `TestStartWaitsForItsAddress`

#### Scenario: Reservation lost or destroyed
- **GIVEN** a recorded address whose reservation file is missing, or empty after a power loss
- **WHEN** a new instance starts first, then the recorded one
- **THEN** the new one gets another address and the recorded one its own
- Test: `TestInstanceKeepsAddress/reservation_missing`, `TestInstanceKeepsAddress/reservation_destroyed`

#### Scenario: A container of an earlier version
- **GIVEN** a running container without a record, with the library's stored attachment and one reservation
- **WHEN** it is restarted after the upgrade
- **THEN** it keeps its address
- Test: `TestInstanceKeepsAddress/earlier_version`

### Requirement: The address of an instance that will not run again
The address of a placed instance SHALL be released only when two complete readings at least 60 s apart, and a check immediately before the release, show that its controller stopped it for good; or at once when the machine's record proves that no container of it ever ran.
When any of this is missing, unreadable or changed, the address SHALL stay reserved. (M360.)

#### Scenario: Replaced instances free their addresses
- **GIVEN** a service whose instances keep failing and are replaced under new IDs, while their placements stay
- **WHEN** many more of them have failed than the range has addresses
- **THEN** the addresses of the replaced ones are free again, and an instance of another service gets one
- Test: `TestReplacedInstancesFreeTheirAddresses`

#### Scenario: Not certain that it is stopped for good
- **GIVEN** in turn: only one reading, readings less than 60 s apart, a mark that cannot be read in the first, the second or the last check, a mark removed before the release, an ID created again between the readings, an instance that is only observed as stopped or failed,
  and a marked stateful ID whose ordinal is below the service's count or whose count cannot be read
- **WHEN** the agent sweeps
- **THEN** the address stays reserved, and the instance has it when it runs again
- Test: `TestAddressIsKeptUntilStoppedForGood`

#### Scenario: The container never ran
- **GIVEN** starts of new instances that fail before the call that starts the task, and starts that fail at or after it
- **WHEN** the start returns its error
- **THEN** the address of the first is free at once; that of the second stays reserved, also when the call reported a failure and no container is left
- Test: `TestOnlyANeverRunContainerFreesItsAddress`

#### Scenario: The proof cannot be withdrawn
- **GIVEN** a record that cannot be written before the task's start
- **WHEN** an instance starts
- **THEN** the task is not started
- Test: `TestNoTaskStartsWithoutWithdrawingTheProof`

### Requirement: Only a changed address range changes an address
When a node's address range, read successfully, no longer contains an instance's recorded address, the instance SHALL get a new address from the new range, with a warning that names instance, node, previous address, new address and reason. Record and reservation SHALL be durable before the
container starts. A failed or incomplete read of the range SHALL NOT change any address. (M360.)

#### Scenario: The range has changed
- **GIVEN** instances with recorded addresses, and a node whose range was changed to one without them
- **WHEN** they start
- **THEN** each runs with an address of the new range, the record holds the old and the new one, the warning names all five facts, and later restarts keep the new address
- Test: `TestChangedRangeReaddresses`

#### Scenario: The range is unknown
- **GIVEN** a store that fails, answers something unparsable, or refuses the allocation when the agent reads its range
- **WHEN** the agent starts
- **THEN** no range is allocated or guessed, no container is started or readdressed, and once the range is read every instance has its earlier address
- Test: `TestUnknownRangeChangesNothing`

#### Scenario: No address can be reserved in the new range
- **GIVEN** a changed range whose allocation fails
- **WHEN** an instance starts
- **THEN** it waits as `pending` with the reason, no container runs, and it starts once an address is reserved
- Test: `TestChangedRangeReaddresses/allocation_fails`

### Requirement: Stateful instances keep their name
A stateful instance SHALL keep its instance ID, and with it its ordinal and DNS name, through every case of "An instance starts again under its own
ID". (M360.)

#### Scenario: Restart of a stateful instance after an agent crash
- **GIVEN** stateful instances `db-0` and `db-1` whose agent was killed and restarted
- **WHEN** `cca restart db-0` runs
- **THEN** `db-0` runs in a new container, `db-1` keeps its container, and no instance with another ID was created
- Test: `TestStatefulNameSurvivesAgentCrash`, Check: `deploy-run:same-id-after-agent-crash`

### Requirement: A confirmed removal releases the network
When the removal of a container is confirmed, the agent SHALL release its namespace, interface and NAT rules, and its address when the instance is no longer placed on the node, whichever agent process started it.
The release counts as done only when the machine shows that nothing is left, not when a plugin reports success. (M360.)

#### Scenario: Container of an earlier agent process
- **GIVEN** a container started by an earlier agent process
- **WHEN** it is removed
- **THEN** its namespace, interface and NAT rules are gone, and its reservation when the instance is not placed here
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

#### Scenario: Either firewall tool
- **GIVEN** a node with only `nftables`, one with only `iptables`, and one with both, each with rules of other containers and networks
- **WHEN** a network is released
- **THEN** exactly this ID's rules are gone in every tool that is installed, and all others are unchanged
- Test: `TestReleaseWithEitherFirewallTool`, `TestNetworkPluginContract/real`; on cca-iso by hand (recorded in tasks.md)

#### Scenario: A firewall that cannot be read
- **GIVEN** an installed tool that fails or answers something unreadable, or no tool at all
- **WHEN** a network is released
- **THEN** it counts as not released, nothing else is removed, and it is tried again
- Test: `TestReleaseWithEitherFirewallTool/unreadable`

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
network namespace, and when no process lives in it. A container that exists, running or not, is never absent. The only process the agent ends for this is one that
"A left process is ended only on proof" allows. (M360, M374.)

#### Scenario: The container exists
- **GIVEN** a container of an earlier agent that runs, one that has exited, and one in another containerd namespace that uses the same network namespace
- **WHEN** the agent looks for leftovers
- **THEN** nothing of the three is released, and the running one keeps its address and its connections
- Test: `TestSweepKeepsNetworkOfExistingContainers`

#### Scenario: Another instance's container has a similar name
- **GIVEN** service `web` with `web-0`, whose container is named `web-web-0`, and service `web-web` with `web-web-0` on one node
- **WHEN** the instance `web-web-0` is restarted
- **THEN** it runs again, and nothing of `web-0` is touched
- Test: `TestSimilarContainerNameClaimsNothing`

#### Scenario: The agent itself is in no container's namespace
- **GIVEN** a namespace creation that begins on the agent's main thread
- **WHEN** it has finished
- **THEN** the main thread is in the machine's own namespace, and the network can be released
- Test: `TestNamespaceIsNeverCreatedOnMainThread` (as root), and repeated agent starts on cca-iso (recorded in tasks.md)

#### Scenario: Only a process is left
- **GIVEN** a network namespace with a record and without a container, in which a process still lives that is not a proven never-started container's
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
- **THEN** the started container keeps its namespace, address and rules, the leftover's network is released exactly once, its kept address at most once, and nothing the started container uses is released
- Test: `TestSweepDuringConcurrentStart/same_id`

### Requirement: Cleanup is bounded and its failures are visible
One resource that cannot be released SHALL NOT hold up the others or the reconciliation of unrelated instances beyond a fixed limit per cycle, and SHALL be retried with growing pauses. What was not released, and what is preserved without proof, SHALL be in
`observed/node/{node}/network_leftovers` with its reason. (M360.)

#### Scenario: One release hangs
- **GIVEN** 6 leftovers of which the first never finishes, and an instance waiting to start
- **WHEN** the agent reconciles
- **THEN** the other 5 are released, the instance starts, and the fact and `cca describe node` name the first with its reason
- Test: `TestSweepIsBounded`

#### Scenario: Many allocations hang
- **GIVEN** more instances with hanging allocations than the sweep releases per cycle, and the network of an instance that is gone
- **WHEN** the agent reconciles
- **THEN** that network is released after each hanging one had at most one more turn, and until then the fact names it as waiting
- Test: `TestHangingAllocationsDoNotStarveReleases`

#### Scenario: Nothing is left
- **GIVEN** a fact from a failed release
- **WHEN** the retry succeeds
- **THEN** the fact is deleted
- Test: `TestSweepIsBounded/recovers`

#### Scenario: The cause of a report is gone
- **GIVEN** a namespace and NAT rules reported without proof of ownership, both later removed by an administrator, and the instance of that name then started
- **WHEN** the agent reconciles
- **THEN** neither is reported any more, without an agent restart, and no resource of a running container is ever reported
- Test: `TestReportFollowsTheMachine`

#### Scenario: A namespace creation hangs
- **GIVEN** a namespace creation that does not return, and another instance to start
- **WHEN** the agent reconciles
- **THEN** the other instance starts, and a second start of the first ID waits until the first operation has ended
- Test: `TestHangingNamespaceHoldsOnlyItsInstance`

### Requirement: Failures do not use up the machine's network
After any number of failed starts, container crashes and agent crashes, the machine SHALL hold namespaces and interfaces only for its existing containers, and addresses only for the instances placed on it that may run again,
once the agent has released the leftovers. (M360.)

#### Scenario: Start fails at every step
- **GIVEN** starts that fail at the namespace, the container, the network setup, the task creation and the task start, 50 times each
- **WHEN** the last one has failed
- **THEN** no namespace is left, and no reservation or record once the instance is not placed here any more
- Test: `TestFailedStartsLeaveNoNetwork`

#### Scenario: The agent dies at every step
- **GIVEN** an agent killed after the record, the namespace, the container, the network setup and the task start of a start
- **WHEN** the next agent runs
- **THEN** the instance starts under its ID, and nothing else is left
- Test: `TestAgentDeathDuringStartLeavesNoNetwork`

#### Scenario: Repeated kills on a real machine
- **GIVEN** a machine with running instances
- **WHEN** the agent is killed 20 times, with one container's process killed after each
- **THEN** every instance keeps its ID, and its address, and namespaces, interfaces, addresses and NAT rules equal the number of containers
- Test: on cca-iso by hand (recorded in tasks.md); Check: `deploy-run:same-id-after-agent-crash` (one kill)

### Requirement: An instance keeps its hardware address with its IP address
As long as an instance keeps its IP address on a node (M360), every container that runs under its ID there SHALL have the same MAC address. When the network plugin gives another one, the agent SHALL record the one that is really used and SHALL log it; this alone SHALL NOT end the reservation of the IP. (M367.)

#### Scenario: Container restart
- **GIVEN** a running instance with IP A and MAC M
- **WHEN** its container ends and it is started again, also by another agent process or after a reboot
- **THEN** the new container has A and M
- Test: `TestInstanceKeepsHardwareAddress/restart`, `/other_agent_process`

#### Scenario: Record of an earlier version
- **GIVEN** a record with an address and without a MAC
- **WHEN** the instance is started again
- **THEN** it keeps A, and the MAC it gets is recorded and used from then on
- Test: `TestInstanceKeepsHardwareAddress/earlier_record`

#### Scenario: The plugin ignores the request
- **WHEN** the plugin gives another MAC than asked for
- **THEN** the instance keeps A, the MAC in use is recorded, and one warning names both
- Test: `TestInstanceKeepsHardwareAddress/plugin_ignores_it`

#### Scenario: New address
- **WHEN** an instance gets a new IP because the node's range changed, or its first IP
- **THEN** the MAC of that network setup is recorded with it, and no earlier one is asked for
- Test: `TestInstanceKeepsHardwareAddress/new_address`

### Requirement: Recovery needs proof that the container can be reached
When an instance gets its recorded address back, the agent SHALL start the container's process only after the container's own network answered a connection from the node at that address. Without an answer in the time limit, or when the check itself fails, the instance SHALL stay `pending` with the reason. It
SHALL NOT be `running` or `failed`, SHALL keep its ID, node, IP address and MAC, and SHALL be tried again after a growing pause of at most five minutes. (M367.)

#### Scenario: It answers
- **WHEN** the network at the recorded address answers
- **THEN** the process is started and the instance becomes `running` as before
- Test: `TestStartNeedsReachableAddress/answers`

#### Scenario: No answer
- **WHEN** nothing answers in the time limit
- **THEN** no process was started, the instance is `pending` with the address and the reason, its reservation and record are unchanged, and no other instance is created
- Test: `TestStartNeedsReachableAddress/no_answer`, `TestUnreachableRestartIsNotReplaced`

#### Scenario: The check cannot be made
- **WHEN** the check ends with an error that says nothing about the container
- **THEN** the same as without an answer
- Test: `TestStartNeedsReachableAddress/inconclusive`

#### Scenario: It answers later
- **GIVEN** an instance that waits for this reason
- **WHEN** a later attempt gets an answer
- **THEN** it runs with the same IP and MAC
- Test: `TestStartNeedsReachableAddress/answers_later`

#### Scenario: Old entry of the node
- **GIVEN** the node still has a neighbour entry with another MAC for the address
- **WHEN** the instance is started again
- **THEN** the agent removes the entry of exactly this address and the check reaches the new container
- Test: `TestStaleNeighbourEntryIsRemoved`; on cca-iso with a record without a MAC (recorded in tasks.md)

### Requirement: A container that never started does not block its instance
A process that an interrupted start left behind SHALL be removed, with the runtime's state for it, before the instance starts again. The instance SHALL then start under the same ID and
with the same address, and SHALL NOT be marked `failed`. (M374.)

#### Scenario: The agent was killed while it started a container
- **GIVEN** an instance whose agent was killed while it created the container, and a process, runtime state and network namespace left by it
- **WHEN** the agent runs again
- **THEN** all three are removed after the proof, and the instance runs under the same ID and with the same address; it was never `failed`
- Test: `TestInstanceStartsAfterInterruptedStart/killed`, and repeated agent kills on cca-iso (recorded in tasks.md)

#### Scenario: Only the runtime's state is left
- **GIVEN** the mark, and runtime state of the marked container, whose process has ended
- **WHEN** the instance starts
- **THEN** the state is removed first and the start succeeds
- Test: `TestStartRemovesStateOfDeadLeftover`

#### Scenario: The removal fails
- **GIVEN** a leftover that cannot be removed
- **WHEN** the agent tries
- **THEN** the instance stays `pending` with the reason, other instances of the node start, and the next attempt follows the existing pauses
- Test: `TestFailedLeftoverRemovalWaits`

### Requirement: A container is marked until its workload is started
Before it creates a container the agent SHALL durably mark it as created and not started. It SHALL withdraw the mark durably before it asks for the workload's start; if that fails, the workload
SHALL NOT be started. (M374.)

#### Scenario: The workload may have started
- **GIVEN** an agent killed at each point between the withdrawal of the mark and the end of the workload's start
- **WHEN** the agent runs again
- **THEN** the container is adopted when the runtime lists it as running, else kept and reported; its process is never ended as a leftover
- Test: `TestMarkIsGoneBeforeWorkloadStarts`

#### Scenario: The mark cannot be withdrawn
- **GIVEN** a mark that cannot be removed durably
- **WHEN** the agent is about to start the workload
- **THEN** the workload is not started, and the instance waits with the reason
- Test: `TestStartNeedsMarkWithdrawn`

### Requirement: A left process is ended only on proof
The agent SHALL end a left process, or remove the runtime's state, only for a container whose valid mark proves that its workload never started, and only the runtime's own waiting process, never a workload. The
runtime's state or a missing process SHALL NOT replace the mark. A mark that is missing, invalid, unreadable or contradicted by another reading SHALL count as unknown: the container is kept and reported. (M374.)

#### Scenario: Something is not proven
- **GIVEN** a leftover of an interrupted start and, in turn: no mark, as after an earlier version; a damaged mark; a mark for another container; a container of another start under the same ID; no runtime state; runtime state that says running, or stopped without a mark; a process that is no longer the
  runtime's own init; a second process in the namespace that is not the container's; a container with a similar name; another container that uses the namespace; and each of these readings failing
- **WHEN** the agent wants to start the instance
- **THEN** no process is ended and nothing is removed; the instance stays `pending` with the reason, and starts once the cause is gone
- Test: `TestUnprovenLeftoverIsKept`, one case for each

#### Scenario: The runtime may still be cleaning up
- **GIVEN** a leftover that is younger than 15 seconds
- **WHEN** the agent wants to start the instance
- **THEN** it waits, and removes the leftover only afterwards, so that the runtime's own late cleanup never meets the new container of the same ID
- Test: `TestYoungLeftoverIsNotTouched`

### Requirement: A cleanup never overlaps the start of a workload
The agent SHALL read the mark and act on it only while no start on the machine can be between its mark and its settled end. A mark that was read earlier SHALL NOT be used. (M374.)

#### Scenario: A start in another process
- **GIVEN** another CCattler process that is held, in turn, before and after the mark is withdrawn and while the workload is being started
- **WHEN** the agent wants to clean up under the same ID
- **THEN** it ends and removes nothing, and judges anew once the other start has settled; a workload that was started runs on
- Test: `TestCleanupNeverActsOnStaleMark`, with two processes and one case for each point

#### Scenario: The starting process dies
- **GIVEN** a process that is killed while it holds a start open
- **WHEN** the next agent runs
- **THEN** the cleanup is not blocked by the dead process
- Test: `TestCleanupNeverActsOnStaleMark/killed_holder`

### Requirement: A release also covers the iptables variant not in use
When the network of an instance is released, or found released before a start under the same ID, the agent SHALL also remove the instance's own rules and chain from the variant of iptables that the node does not use now. The proof of ownership and of absence, and the exclusion of starts, SHALL be the same as for the rest of the release. Only rules with the instance's exact name and its exact chain SHALL be removed, and no table SHALL be created by looking. (M376, extends M360.)

#### Scenario: The variant was switched while containers ran
- **GIVEN** a container whose rules were written with one variant, and a node whose `iptables` is now the other one, for each direction
- **WHEN** the container is stopped, started again under the same ID, and all firewall rules of the variant in use are flushed
- **THEN** the old rules are gone since the stop, and the node's own egress rule comes back after the flush
- Test: `TestReleaseClearsOtherIptablesVariant`

#### Scenario: Left by an earlier version or a failed removal
- **GIVEN** an instance whose network was released, while its rules stayed in the variant not in use
- **WHEN** it is started again under the same ID
- **THEN** they are removed before its container is created
- Test: `TestStartClearsOtherIptablesVariant`

#### Scenario: Rules of others
- **GIVEN** in the variant not in use: rules of another instance, one of them with an ID that begins with the released one, rules of another network, and rules of another program
- **WHEN** the instance's network is released
- **THEN** all of them are the same as before, in the same order
- Test: `TestOtherVariantCleanupTouchesOnlyTheInstance`

#### Scenario: The other variant is not there
- **GIVEN** a node on which the other variant is not installed, or has no nat table
- **WHEN** a network is released
- **THEN** the release completes, nothing is reported, and the other variant still has no table
- Test: `TestOtherVariantMissing`

#### Scenario: The other variant fails
- **GIVEN** the variant not in use cannot be read, refuses a removal, or does not answer
- **WHEN** a network is released and the instance is started again
- **THEN** both succeed, delayed by a fixed limit at most; the log names the variant, the instance, its chain and the failure; and a later release or start of the instance tries again
- Test: `TestOtherVariantFailureBlocksNothing`

#### Scenario: The other variant hangs while many instances stop
- **GIVEN** 12 running instances and a variant not in use that does not answer
- **WHEN** all of them are stopped at the same time and started again
- **THEN** all 12 networks are released within the time limit of one release, and the starts together lose at most the limit of one reading
- Test: `TestHangingOtherVariantHoldsUpNoParallelStop`

#### Scenario: Skipped for a minute
- **GIVEN** a variant not in use that did not answer in time
- **WHEN** other instances are released or started during the next minute, and then after it
- **THEN** during that minute it is not asked for any instance and the log says so; after it, it is asked again and the instances' old rules are removed
- Test: `TestOtherVariantIsAskedAgainAfterAMinute`

#### Scenario: Not proven to be gone
- **GIVEN** a container of the instance exists, or whether one exists cannot be established
- **WHEN** a release or a check before a start runs
- **THEN** nothing is removed from the variant not in use
- Test: `TestOtherVariantNeedsProofOfAbsence`

### Requirement: A container can reach itself
In every container with a network of its own, the loopback interface SHALL be up before the container, its init steps or its probes run. A program in the container SHALL be reachable from the same container at `127.0.0.1` and at the
container's own IP address, with every data plane and after every restart. (M384.)

#### Scenario: A new namespace
- **WHEN** the agent makes the network namespace for a container
- **THEN** the loopback interface in it is up and has `127.0.0.1`, before anything runs there
- Test: `TestNewNamespaceHasLoopbackUp`

#### Scenario: Both addresses answer
- **GIVEN** a running instance that listens on all addresses, on an eBPF, an nftables and an iptables node
- **WHEN** it connects to `127.0.0.1` and to its own IP
- **THEN** both are answered
- Check: `deploy-run:service-reaches-itself` (eBPF); on cca-iso by hand for all three (recorded in tasks.md)

#### Scenario: Restart under the same ID
- **GIVEN** such an instance whose process ended
- **WHEN** it runs again under its ID
- **THEN** both addresses answer again
- Check: on cca-iso by hand (recorded in tasks.md)

#### Scenario: Loopback cannot be set up
- **GIVEN** a machine on which setting up the loopback interface fails
- **WHEN** an instance starts
- **THEN** the start fails, its reason names the loopback interface, and no namespace is left
- Test: `TestLoopbackFailureFailsTheStart`
