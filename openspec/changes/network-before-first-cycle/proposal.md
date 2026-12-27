# Proposal

## Why

Milestone M372 (product bug, found 2026-12-27 in Deploy Testbed run 52096075868, commit 657d75a2). When an agent starts, it finishes its first cycle over all placed instances before it starts the loop that programs service addresses and the network between nodes. An init step in that first cycle can take minutes. Until it ends, the node reaches no service address and no container on another node. An init step that needs exactly this network then waits for something that starts only after it.

**Seen in the run** (`cca-deploy-worker-1`, times UTC):

| Time | Event |
|---|---|
| 10:50:55 | the agent starts again; the old network was removed when it stopped |
| 10:50:56.9 | the first cycle reaches the Airflow worker, whose init step `airflow db check-migrations` needs the database on another node |
| 10:52:00 to 10:52:30 | `whoami-multiport` does not answer on this node, there is no eBPF entry for it: the check fails |
| 10:52:57 | the init step ends by its timeout of 2 minutes |
| 10:52:58 | the VXLAN interface is created |
| 10:53:15 | the same init step succeeds |

That the init step hung *because* of the missing network is concluded from the last two rows, not measured. The order itself is certain from the code: `Agent.Run` (`agent/agent.go`) calls `executeReconciliationCycle` before `go dataPlaneLoop`. It is so since 15d41b54 (2026-10-21). M370's new testbed check restarts an agent while an init step runs, which made it visible; M370 did not cause it.

**Who is affected:** every restart of an agent and every reboot of a node on which an instance with a slow or waiting init step is placed.

## What Changes

- The loop for service addresses and the network between nodes starts **before** the first cycle and no longer depends on it.
- Its first pass runs at once, not after the first tick. The first cycle waits for the end of that pass, for at most 10 seconds, so that an init step finds the network. After that it goes on, whatever the pass did.
- When the agent stops, this loop has ended before the network is removed.

## Capabilities

### New Capabilities

- `node-network`: when a node's service addresses and its network to other nodes work, in relation to the instances on it.

### Modified Capabilities

None.

## Impact

- Code: `agent/agent.go` (`Run`, `dataPlaneLoop`). No new command, option, fact or store key, and no change in the data plane providers.
- Tests: `agent/`, one new testbed check in the node-failure group.
- No step for an upgrade or a rollback.
- An agent start takes as long as the first pass, usually well under a second, before it looks at its instances; 10 seconds at most when the store or the machine does not answer.

**Compared with others:** in Kubernetes, kube-proxy and the network plugin are processes of their own, so an init container never holds them up. The kubelet starts pods (other than host-network ones) only once the node's network is ready (`NetworkReady`); that is an unlimited wait. Here the wait has a limit, because the network pass also reads the store, and a store that is away must not keep local containers down.

## Out of scope

- **A slow init step still holds up the other instances of its node**: instances are started one after another. That is older and a larger change.
- **Probes** also start only after the first cycle; see design, "Open decisions" 2.
- M371, M369, M356 D9, and any change to M370.

## Proven done by

- The tests named in the spec, recorded failing on the present code first.
- On cca-iso with real containers: agent restart, `kill -9` of the agent, and a full reboot, each with an init step that is held.
- The new testbed check, shown failing with the build before this change.
- Correctness and patterns reviews, and a security review because the change concerns the node's network (CLAUDE.md).
- A full Deploy Testbed run started by the user, with the adversarial replay. It is also the closing run for the other milestones that wait for one.
