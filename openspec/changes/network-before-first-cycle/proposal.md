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
- Its first pass runs at once, not after the first tick. The first cycle waits until a pass has **succeeded**, for at most 10 seconds.
- **The limit ends the wait, it gives no permission.** Until a network pass has succeeded, no init step runs. An instance that still has one to run stays `pending` with the reason and is tried again in every cycle. Instances without one are started as today.
- When the agent stops, this loop has ended before the network is removed.

## Capabilities

### New Capabilities

- `node-network`: when a node's service addresses and its network to other nodes work, in relation to the instances on it.

### Modified Capabilities

None.

## Impact

- Code: `agent/agent.go` (`Run`, `dataPlaneLoop`), `agent/init.go`, and `agent/dataplane.go` and `agent/vxlan.go`, whose passes now say whether they succeeded. No new command, option, fact or store key, and, by the user's decision 3 (design), `network/iptables_dataplane.go` and `network/nftables_dataplane.go`, which now return the failures they only logged.
- Tests: `agent/`, one new testbed check in the node-failure group.
- No step for an upgrade or a rollback.
- An agent start takes as long as the first successful pass, usually well under a second, before it looks at its instances; 10 seconds at most.
- **Changed behaviour:** on a node whose network cannot be set up at all, for example because a kernel module for eBPF is missing, instances with init steps now stay `pending` and say why. Before, their init steps ran without the network.

**Compared with others:** in Kubernetes, kube-proxy and the network plugin are processes of their own, so an init container never holds them up. The kubelet starts pods (other than host-network ones) only once the node's network is ready (`NetworkReady`), without a limit. Here the same holds for init steps. Instances without init steps start after 10 seconds at the latest, so that a store that is away does not keep every local container down.

## Out of scope

- **A slow init step still holds up the other instances of its node**: instances are started one after another. That is older and a larger change.
- **Probes** also start only after the first cycle, as today (user decision 2026-12-27); see design, D5.
- M371, M369, M356 D9, and any change to M370.

## Proven done by

- The tests named in the spec, recorded failing on the present code first.
- On cca-iso with real containers: agent restart, `kill -9` of the agent, and a full reboot, each with an init step that is held; and a network setup that fails for longer than 10 seconds.
- The new testbed check, shown failing with the build before this change.
- Correctness and patterns reviews, and a security review because the change concerns the node's network (CLAUDE.md).
- A full Deploy Testbed run started by the user, with the adversarial replay. It is also the closing run for the other milestones that wait for one.
