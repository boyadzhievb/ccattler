# Proposal

## Why

Milestone M379 (product bug, found 2026-12-29). When a node's agent is stopped or restarted in an orderly way, it stops all containers of the node but leaves their instances recorded as `running`. Service addresses
go on sending new connections to them. Measured on cca-iso, with one of two instances of a service on the restarted node (nftables, new connections from two other nodes):

| The agent is | Failed new connections | For how long |
|---|---|---|
| restarted | about half | about 15 s |
| restarted while another instance's init step runs | about half | as long as that step (45 s in the test) |
| killed | none | the containers go on running |

- The connections hang, they are not refused. **A readiness probe does not help:** its old result stays until the instance starts again.
- **Who is affected:** every service with instances on several nodes, at every agent restart, so at every upgrade of a node.

## What Changes

- **A stopping agent takes its instances out of service first.** It records them as `pending` with the reason, waits until the other nodes no longer send connections there, and only then removes the node's network
  rules and stops the containers. The wait is part of the time the agent has for its stop, and is at most 5 s.
- **An agent corrects what is recorded before it starts anything.** An instance recorded as `running` that has no container becomes `pending` at the beginning of the cycle. This covers a machine that lost its power, an
  agent of an earlier version, and a store that could not be reached during the stop.
- **`pending` keeps the instance's identity and node;** nothing replaces it because of that. The events name the reason, which they do not do today: an intentional stop reads differently from a missing container.
- **The whole stop gets one time limit** below the service manager's 90 s. The removal of the network rules has none today.
- **Two consequences are handled:** a drain still moves a stateful instance whose agent was restarted meanwhile (M368), and a warm-zero service is not scaled to zero because its only instance is being restarted.
- **Changed behaviour:** `cca get instances` and the events show `pending` between the stop and the new start. The restart of an agent takes about 2 to 3 s longer, and so does the interruption of a service whose only
  instance is on that node.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `service-traffic`: an instance whose container is stopped with its agent gets no new connections.
- `node-drain`: an evicted instance that ran before its agent was restarted still leaves the node.
- `service-scaling`: a restarting instance does not make a warm-zero service inactive.

## Impact

- Code: `agent/` (stop, beginning of a cycle, evicted instances), `cmd/cca/command_agent.go` (order of the stop), `controllers/warmzero.go`, `controllers/event_projector.go`. No new command, option, fact or store key.
- Tests: `agent/`, `cmd/cca/`, `controllers/`, one new testbed check in the node-failure group.
- Upgrade: nothing by hand, nodes in any order. During the upgrade **to** this version the old agent still does the stopping, so only the second part helps; from the next restart on both do.
- Documents: Flows 41 and 47, `INSTANCE_LIFECYCLE_GRAPH.md`, `CALL_GRAPH.md`, `design/TESTING.md`, `website/operations/upgrading.md`.

**Compared with others:** Kubernetes removes a terminating pod from the endpoints and stops it at the same time; the usual advice against failed connections is a `preStop` pause of some seconds. Its containers go on
running when the kubelet restarts. Consul's agent leaves the catalogue on an orderly stop. An AWS load balancer deregisters a target first and waits before it is ended.

## Out of scope

- **Keeping containers running over an agent restart.** It would remove the interruption altogether, but changes who owns containers, volumes and the network at an upgrade. A proposal of its own, if wanted.
- **M359**, a setup step that holds up the machine. The instances still wait for it, but without traffic.
- Letting connections finish that are open when the agent stops, and long stop periods for containers without an exclusive volume.
- The pause of service addresses on an eBPF node after a killed agent.

## Proven done by

- The tests named in the specs, recorded failing on the present code first.
- On cca-iso, with the measurement above, before and after: nftables, iptables and eBPF; restart with and without a running init step; reboot; power loss; upgrade node by node; a drain during a restart.
- The new testbed check `deploy-run:agent-restart-traffic`, shown failing with v1.121.4-beta.
- `code-reviewer` (correctness, then patterns with data structures and algorithms) and `security-audit`, because the change concerns the network and the agent's stop.
- The Test workflow and a full Deploy Testbed run on the same commit, started by the user.
