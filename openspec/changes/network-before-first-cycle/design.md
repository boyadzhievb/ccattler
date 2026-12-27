# Design

Alters Flow 13 "Goroutine isolation" (`design/runtime-invariant-flows.md`). Call graph: `design/graphs/CALL_GRAPH.md`, "Agent.Run".

## Order of an agent's start

| | Today | With this change |
|---|---|---|
| 1 | the subnet is known (`AwaitSubnet`), this process owns the machine's containers (`ClaimContainerOwner`) | the same |
| 2 | register, data plane `Initialize` and `RegisterNode` | the same |
| 3 | DNS forwarder, heartbeats | the same |
| 4 | first cycle over the instances | **network loop starts, its first pass runs at once** |
| 5 | probe loop | **first cycle, after the first pass has ended or 10 s have gone** |
| 6 | network loop, first pass after 1 s | probe loop |
| 7 | watch loop | the same |

## Decisions

**D1. The network loop starts before the first cycle.** It stays one goroutine, started once in `Run`. The first cycle neither starts nor restarts it.

**D2. The first pass runs at once, and the first cycle waits for its end, at most 10 s** (`firstNetworkPassTimeout`). Starting the loop earlier is not enough. Init steps run in the host's network (`buildInitContainerSpecOptions`), and there eBPF replaces the service address only at the moment of `connect()`. A connection opened before the entry exists goes to an address that nobody has, and retries of the same connection go there too. The init step would hang until its own timeout, only more rarely.
- "Ended" means that the pass returned, not that it succeeded. A pass with errors is repeated every second, as today.
- Why a limit: a store that does not answer must not keep the node's containers down. Heartbeats already run in that time.
- Rejected: wait until every peer is reachable. A dead peer would then keep this node's instances down.

**D3. `Run` returns only after the network loop has ended.** Today it does not wait. On a stop, `performAgentShutdownCleanup` removes the VXLAN interface and the eBPF programs, while a pass that is still running could create the interface again and reads `initialized` at the same time. During the first cycle this could not happen, because the loop did not run yet; D1 would open that case, so it is closed here. The stop's present limit of 5 s (`agentLoopStopTimeout`) stays.

## No duplicate and no conflicting work

| What | Who changes it | Why there is no conflict |
|---|---|---|
| service addresses, routes, stale backends | the network loop only | one goroutine, passes one after another; each provider also has a lock |
| VXLAN interface, routes to other nodes | the network loop only (`initialized` is its own) | created if missing, else repaired; D3 keeps the clean-up apart |
| attachment to the container bridge `cca0` | first cycle, `RetryBridgeAttachment` | under the provider's lock; it already runs beside the loop from the second cycle on |
| the node's subnet | written once, before `Run` | unchanged, compare-and-swap |
| facts in the store | a network pass writes none | proven by a test, so there is no new writer and no change budget to state |

The first cycle and the loop now run at the same time. All later cycles always have. What is new is only that this holds from the start.

**Without the bridge** (first start, or after a reboot) the VXLAN interface is created before `cca0` exists. That is today's order on every new node: in the run, all three nodes created it before their first container.

## Safeguards that stay

- **M358 (volumes):** the network loop has no access to the runtime or to volume claims. `ClaimContainerOwner` still ends a second agent process before `Run`, and every cycle still begins with it. A start or a stop can come up to 10 s later than today, never earlier. A claim is still released only with proof.
- **M360 (addresses):** no container starts before the node's subnet is known. The loop gives out, reserves and releases no address. It removes routes to other nodes' subnets only, never the bridge, a namespace or a reservation.
- **M367:** a container's process still starts only after its own network answered the node.
- **M370:** a node's administrative state is neither read nor written here. A disabled node also gets its network, because its instances keep running.

## Failure cases

| Case | What happens |
|---|---|
| an init step hangs in the first cycle | network and service addresses work and follow changes; other instances of the node wait, as today |
| the store does not answer at the start | the first cycle begins after 10 s at the latest; passes go on every second |
| the data plane cannot be initialized (kernel module missing) | logged as today; the pass ends with an error, the instances start |
| the VXLAN interface cannot be created | logged and tried again every second; the instances start |
| agent restart, orderly | containers and network were removed; network first, then the instances |
| agent killed and started again | containers still run; the network is repaired within the first pass, not after the first cycle |
| full reboot | nothing is left on the machine; network, then instances. Until a local container runs again, its old address may still be among a service's backends, so some requests from this node fail. Today all of them fail in that time |
| all nodes reboot | each node's network comes up alone and needs no other node |
| stop during the first pass or the first cycle | both end with the context, then the network is removed (D3) |

## Tests

- **In-process:** the agent with the memory store, the recording data plane and a runtime whose `ExecInit` is held by the test. The VXLAN part calls `ip` and is not covered here.
- **Real machines:** VXLAN, eBPF and connections to another node are covered on cca-iso and by the testbed check `deploy-run:network-before-init`. It applies a service whose init step sleeps for 75 s, restarts the agent of the node it was placed on, and asks from there, **while the init step still runs**, for a container on another node by its own address and through a service address. Both have to answer within 15 s. If the init step has already ended, the check fails as not proven instead of passing.

## Open decisions for the user

1. **The wait in D2:** at most 10 s, then start anyway (recommended). The alternative is no wait: a simpler change, but an init step in the first second can still hang.
2. **Probes** start after the first cycle too. While it is held, an instance with a readiness probe on *this* node may get no new readiness result and so stay out of its service. Recommended: not in this change. Probes that run before the first cycle would also test containers that have not been started again yet, and could count failures against them (M339, M367). If you want it fixed, it should be its own milestone.
