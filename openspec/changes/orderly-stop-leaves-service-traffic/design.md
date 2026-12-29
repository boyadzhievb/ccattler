# Design

## Context

See proposal.md for the motivation. The change alters Flow 41 (agent shutdown) and Flow 47 (drain) in [runtime-invariant-flows.md](../../../design/runtime-invariant-flows.md); the agent's cycle is in
[CALL_GRAPH.md](../../../design/graphs/CALL_GRAPH.md).

What happens today (read in the code, measured in M379):

1. The agent's loop ends. `performAgentShutdownCleanup` removes the node's firewall rules, then the tunnel, then stops all containers in parallel. No instance state is written.
2. The endpoint controller makes a target of every instance that is `running` and has an address; for a service with a readiness probe also only if the recorded result is `ready`. Both stay as they were.
3. The next agent handles its instances one after another, those with init steps last. Each keeps its old state until its turn. Probes start only after this first cycle has ended.

## Goals / Non-Goals

**Goals:** no new connection is sent to a container that an agent is about to stop, or that does not exist.

**Non-Goals:** no interruption for a service with a single instance; open connections; a shorter restart.

## Decisions

### D1: The recorded state changes, to `pending`
Both parts write `pending` with a reason, the way a waiting instance is recorded since M358 (`publishRefusalReason`). The endpoints and the DNS names of the instance then disappear by the existing rules. The address
stays recorded and reserved. The start deletes the old readiness result, as today.

`pending` keeps the instance's identity and placement. It is not a lost or stopped instance: nothing replaces it or places it anew because of this state. Only a node that counts as unreachable leads to that, as before.

Two reasons, fixed constants, tell operators what happened. A stopping agent cannot know whether it will be started again, so the first says both:

- at the stop: `node agent stopping or restarting`
- at the correction (D5): `no container found after agent start` in the first cycle, `no container found` later

- *Rejected, `stopped`:* the instance controller would replace the instances of every node that is upgraded.
- *Rejected, a new fact "not in service":* the endpoint, DNS and gate rules would all have to learn it, and the status would still say `running`.
- *Rejected, only deleting the readiness result:* does nothing for services without a probe.

### D2: Order of the stop
After the loop has ended, and before the data plane is cleaned up: record all placed instances of the node, wait (D3), then go on as today. Doing it later is useless: once the tunnel is gone, no other node reaches the
containers.

### D3: How long the agent waits
Until the store has no endpoint of these instances any more, then two passes of the other nodes' network setup (2 s), because each node writes its rules once a second. At most 5 s together with the writes.
No wait when none of the instances had an endpoint. The node cannot see whether the others have written their rules, so **the 2 s are an assumption, not a measured value: open validation item**, task 3.2, for nftables, iptables and eBPF separately. If one of them needs longer, the value goes back to the user; the 5 s limit stays.

- *Rejected, a fixed pause:* too long when no service is concerned, too short when the server is busy.
- *Rejected, every node confirms that it wrote its rules:* a fact per node and change, for a gain of about a second.
- *Rejected by the user (decision 2):* leaving a service's **only** instance in service until its container is stopped. It would depend on what the agent believes about other instances, which can be outdated.

### D4: The service manager's limit
The agent has 90 s; 85 are planned already. The removal of the network rules and the tunnel is **not** in these 85 and has no limit of its own today (read in the code). New order:

| Step | At most | Ends at |
|---|---|---|
| The loop ends | 5 s | 5 s |
| Withdrawal and wait (5 s), then the network cleanup (5 s); **at the same time** list and mount report (5 s), then the plan (5 s) | 10 s | 15 s |
| Longest stop period | 60 s | 75 s |
| After the kill | 10 s | 85 s |

One limit of 80 s starts when the loop has ended and covers everything after it. A cleanup that takes longer than its 5 s no longer holds up the containers' stop; it goes on beside it, and the next agent removes what is
left, as after a kill. No stop period gets shorter.

### D5: Beginning of a cycle
After the list of containers has been read and before the first start, each placed instance recorded `running` or `starting` that is not in the list becomes `pending`. In the first cycle of an agent's process this
includes a container that has ended, which is what a reboot leaves. In later cycles an ended container belongs to the restart with back-off (Flow 33), which records it itself. No change for: a container that runs,
one whose state is unknown, one that a start left behind (M374), an unreadable incarnation (M339).

### D6: Drain
M368 lets a stateful instance without a container wait on its drained node when it is not `running`, because it may never have been started. After D1 this is no longer a sign of that. What tells the two apart is
`observed/instance/{id}/started_at`, written at every start and deleted when the ID is created again: an evicted instance that is `pending`, has no container and has been started becomes `stopped`. Jobs stay excluded.

### D7: Warm-zero
An active service becomes inactive today as soon as no instance is `running`, and is then scaled to zero. With D1 that would happen at every agent restart. The condition becomes: no instance that runs, starts or waits.

### D8: Who else looks at `running`
Read on 2026-12-29; to be checked again with the tests of task 1.2:

| Reader | With `pending` during the restart |
|---|---|
| Node failure | marks every instance that is not stopped or failed, so also these |
| Drain budget | the instance does not count as available, which is true; another node's drain waits |
| Rollout | not healthy, so it waits; today it counts a container that is gone |
| Scale-down | takes `pending` instances first; fewer running ones are stopped |
| Rebalancing, preemption, memory eviction | not chosen meanwhile |
| Stateful creation | the next ordinal waits until this one runs again |
| Cloud credentials | the record is deleted and issued again after the start: one more request to the provider per instance and restart |

### D9: The testbed check
`deploy-run:agent-restart-traffic`, node-failure group: a throwaway service with a readiness probe on two nodes, constant new connections from the third, the agent of worker-1 restarted while an init step of another
throwaway instance runs. It fails on any failed connection, and as "not proven" when the init step did not run during the measurement or the instance was not on worker-1. About 2 minutes.

### D10: The reason in the events
Today the event of a state change says only "is now pending"; the reason is a fact of its own that no event shows. The event projector already receives that fact's changes. For the reasons of D1, and only these, it
writes an `instance.pending` event with the reason, taken from the change itself.

- *Rejected, reading the reason when the state changes:* the start may have overwritten it by then, and the event would name a wrong one.
- *Rejected, an event for every status reason:* they change often while an instance waits.

## Failure cases

| Case | What happens |
|---|---|
| Store or server does not answer at the stop | The agent goes on after 5 s; the next agent corrects the state (D5) |
| The agent is killed during the wait | Containers run, instances are `pending`: out of service until the next agent finds the containers and records `running` |
| The loop has not ended after its 5 s | A last cycle may write `running` again: as today for that instance |
| Agent killed, containers running | Nothing changes, they stay in service |
| Power loss | The next agent corrects before the first start; until then the node counts as unreachable after its lease |
| Instance moved or stopped meanwhile | The write compares state and placement and is refused |
| The whole cluster is shut down | Each agent waits at most 5 s |

**Store:** written: `observed/instance/{id}/state` and its status reason, by compare-and-swap on the state's revision and the placement, as all agent writes (M267). Other writers of `state`: the controllers at creation
and re-creation, the target node's agent after a move; both make the comparison fail. Read: `endpoints/`. One transaction per instance with at most 3 changes; at a stop or a first cycle one per placed instance, later
none. The endpoint controller then deletes one endpoint per instance and port; the check on a node with 100 instances is task 3.2.

## Risks / Trade-offs

- **A service with its only instance on the node** is interrupted for about 2 to 3 s longer at each agent restart → accepted (decision 2); changelog and `upgrading.md`.
- **The 2 s are not enough on a slow node** → its connections fail as today, for a shorter time. Measured on cca-iso, and the testbed check is strict.
- **More events:** two per instance and restart, the state change and the reason (D10).
- **Cloud credentials** are requested again (D8). Not measured; cca has no other reason to keep them, since the container is new.

## Migration Plan

No step by hand. An old agent stops in the old way, so the first restart into this version profits from D5 only. Rollback: the older agent finds `pending` instances and starts them, as it does for new ones.

## Decisions of the user

Decided on 2026-12-29. **The proposal is approved, the implementation is not yet.**

1. **`pending` in status and events during an agent restart** (D1): approved. It preserves the instance's identity and placement and must not be read as a lost or stopped instance that needs a replacement. The event
   records the reason, so that operators can tell it from an ordinary start or a recovery (D10).
2. **Every instance leaves the service before its container is stopped, also a service's only one** (D3, option a): approved, with the additional 2 to 3 s of interruption per agent restart. A uniform rule is preferred to
   one that depends on an agent's possibly outdated view of other instances.
3. **Conditions:** the 2 s stay an explicit open validation item for nftables, iptables and eBPF (D3, task 3.2), and the bounded waits fit into the service manager's 90 s (D4).
