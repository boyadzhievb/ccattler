# Design

Alters Flow 13 "Goroutine isolation" (`design/runtime-invariant-flows.md`). Call graph: `design/graphs/CALL_GRAPH.md`, "Agent.Run".

## Order of an agent's start

| | Today | With this change |
|---|---|---|
| 1 | the subnet is known (`AwaitSubnet`), this process owns the machine's containers (`ClaimContainerOwner`) | the same |
| 2 | register, data plane `Initialize` and `RegisterNode` | the same |
| 3 | DNS forwarder, heartbeats | the same |
| 4 | first cycle over the instances | **network loop starts, its first pass runs at once** |
| 5 | probe loop | **first cycle, once a pass has succeeded or 10 s have gone; init steps only once a pass has succeeded** |
| 6 | network loop, first pass after 1 s | probe loop |
| 7 | watch loop | the same |

## Decisions

**D1. The network loop starts before the first cycle.** It stays one goroutine, started once in `Run`. The first cycle neither starts nor restarts it.

**D2. The first pass runs at once, and the first cycle waits for the first *successful* pass, at most 10 s** (`firstNetworkWaitTimeout`). Starting the loop earlier is not enough. Init steps run in the host's network (`buildInitContainerSpecOptions`), and there eBPF replaces the service address only at the moment of `connect()`. A connection opened before the entry exists goes to an address that nobody has, and retries of the same connection go there too.

**D3. No init step runs before the first successful pass** (user, 2026-12-27: "The timeout must bound the wait, not convert network unavailability into permission to start"). After the 10 s the cycle goes on with the other instances. An instance with an init step that has not succeeded yet:
- stays `pending`, with the reason that it waits for the node's network and the last error of the setup;
- uses up none of the step's retries, and no fact says that the step runs;
- keeps its place, ID, address and volume claim, and is not marked failed;
- is looked at again in every cycle and starts in the first one after the success.

The check returns at once, so the instance holds up no other. It applies to every kind of init step, because the agent cannot know whether a command needs the network. It does not apply to instances without init steps or with all of them done: they start as today.

*A pass has succeeded* when the service addresses, the routes of the gates and the policies were read and programmed without an error, and the VXLAN interface is up and the routes to all known nodes are set. Whether another node **answers** does not count, else one dead node would keep this node's instances down. A peer whose recorded address or subnet cannot be used is skipped as today and does not count either; a command that fails on this machine does. Without a data plane and without VXLAN there is nothing to set up, and nothing waits.

*First* means once: after a success, a later failed pass closes nothing again. Running nodes behave as today.

**D4. `Run` returns only after the network loop has ended.** Today it does not wait. On a stop, `performAgentShutdownCleanup` removes the VXLAN interface and the eBPF programs, while a pass that is still running could create the interface again and reads `initialized` at the same time. During the first cycle this could not happen, because the loop did not run yet; D1 would open that case, so it is closed here. The stop's present limit of 5 s (`agentLoopStopTimeout`) stays.

**D5. Probes keep their place after the first cycle** (user, 2026-12-27). Before it, they would also test containers that have not been started again yet, and could count failures against them (M339, M367). **Known limit, to be documented for users:** while the first cycle is held by an init step, probes on this node do not run. An instance with a readiness probe there may get no new result and stay out of its service until the cycle has ended.

## No duplicate and no conflicting work

| What | Who changes it | Why there is no conflict |
|---|---|---|
| service addresses, routes, stale backends | the network loop only | one goroutine, passes one after another; each provider also has a lock |
| VXLAN interface, routes to other nodes | the network loop only (`initialized` is its own) | created if missing, else repaired; D4 keeps the clean-up apart |
| attachment to the container bridge `cca0` | first cycle, `RetryBridgeAttachment` | under the provider's lock; it already runs beside the loop from the second cycle on |
| the node's subnet | written once, before `Run` | unchanged, compare-and-swap |
| facts in the store | a network pass writes none | proven by a test, so there is no new writer and no change budget to state |

The first cycle and the loop now run at the same time. All later cycles always have. What is new is only that this holds from the start.

**Without the bridge** (first start, or after a reboot) the VXLAN interface is created before `cca0` exists. That is today's order on every new node: in the run, all three nodes created it before their first container.

## Safeguards that stay

- **M358 (volumes):** the network loop has no access to the runtime or to volume claims. `ClaimContainerOwner` still ends a second agent process before `Run`, and every cycle still begins with it. A start or a stop can come up to 10 s later than today, an init step later still, never earlier. An instance that waits for the network keeps its claim, as one between two tries of an init step does today. A claim is still released only with proof.
- **M360 (addresses):** no container starts before the node's subnet is known. The loop gives out, reserves and releases no address. It removes routes to other nodes' subnets only, never the bridge, a namespace or a reservation.
- **M367:** a container's process still starts only after its own network answered the node.
- **M370:** a node's administrative state is neither read nor written here. A disabled node also gets its network, because its instances keep running.

## Failure cases

| Case | What happens |
|---|---|
| an init step hangs in the first cycle | network and service addresses work and follow changes; other instances of the node wait, as today |
| the store does not answer at the start | the first cycle begins after 10 s at the latest; passes go on every second; no init step runs until one has succeeded |
| the setup takes longer than 10 s, or fails and succeeds later | instances with init steps are `pending` with the reason, all others start; the init steps run in the first cycle after the success |
| the data plane cannot be initialized (kernel module missing) | logged as today, and it is tried only once per agent start, as today: every pass ends with an error. Instances without init steps start; the others stay `pending` and name the error until it is repaired and the agent restarted |
| the VXLAN interface cannot be created | logged and tried again every second; init steps wait for it |
| agent restart, orderly | containers and network were removed; network first, then the instances |
| agent killed and started again | containers still run; the network is repaired within the first pass, not after the first cycle |
| full reboot | nothing is left on the machine; network, then instances. Until a local container runs again, its old address may still be among a service's backends, so some requests from this node fail. Today all of them fail in that time |
| all nodes reboot | each node's network comes up alone and needs no other node |
| stop during the first pass or the first cycle | both end with the context, then the network is removed (D4) |

## Tests

- **In-process:** the agent with the memory store, the recording data plane and a runtime whose `ExecInit` is held by the test. The VXLAN part calls `ip` and is not covered here.
- **Real machines:** VXLAN, eBPF and connections to another node are covered on cca-iso and by the testbed check `deploy-run:network-before-init`. It applies a service whose init step sleeps for 75 s, restarts the agent of the node it was placed on, and asks from there, **while the init step still runs**, for a container on another node by its own address and through a service address. Both have to answer within 15 s. If the init step has already ended, the check fails as not proven instead of passing.

## Decisions of the user, 2026-12-27

The proposal was approved with two decisions:
1. **Wait, with an important timeout rule** (D2, D3): "Instances must wait for the first successful network setup, with a 10-second initial wait limit. If networking is not ready after 10 seconds, the agent must not proceed into an init step that may hang because of missing connectivity. Keep that instance pending and retry when networking becomes ready. The network loop must continue independently." This replaces the proposed rule that the first cycle goes on whatever the pass did.
2. **Probes** stay where they are (D5): "Keep probe ordering unchanged and document the temporary readiness limitation."

## Decisions of the user during implementation, 2026-12-27

3. **Firewall failures count as failed setup.** D3 ("a command that fails on this machine does") and the proposal ("no change in the data plane providers") contradicted each other: the nftables and iptables providers logged some failures and reported success. User: "nftables or iptables errors must count as failed network setup. The agent must not report networking ready or allow dependent instance initialization to proceed after a firewall operation fails. Preserve M360's support for either backend independently; an unavailable, unselected backend is not itself an error." So the two providers change:
   - every service address, chain and rule that cannot be programmed is returned; the others are still programmed;
   - iptables is not marked as initialized when its isolation rules failed, else the second pass would report success; a stale rule that could not be removed is returned and tried again;
   - nftables applies changed gate routes in the same pass. Before, it stored them for the next pass, so the first success could come before their rules, and a failure of theirs after it.
   - only the selected provider's tools are used. M360's own choice of tools (`runtime/network_host.go`) is not touched.
4. **Testbed check.** The 15 s from the agent's restart stay the limit for the network answers. The agent starts instances one after another, so on a busy node the init step begins later than that (cca-iso: 12 to 30 s after the restart). The check therefore asks twice: within the 15 s, and again once the init step runs, before it ends. A step that has not begun yet is reported as such, not as a network failure.
5. **Review round 1, findings F1, F3 and F4** (user). "use short, unique iptables chain names. Clean up legacy chains safely, without touching unrelated firewall rules"; "match exact chain names, not prefixes"; "skip nodes whose advertised address is not IPv4 when configuring VXLAN. One node's IPv6 address must not prevent other nodes from establishing networking"; "Keep the original M372 readiness rule strict". So D's "no change in the data plane providers" no longer holds for the iptables provider:
   - chains are `CCA-S-` or `CCA-R-` and 16 hex characters of the SHA-256 of the name. No comment match on the jump rule: a machine without that module would fail every pass; the troubleshooting page shows how to find a chain;
   - an earlier chain is one with the old prefix that `CCA_SERVICES` jumps to. It is removed after the new ones are programmed, kept while its replacement fails, and one that cannot be removed fails the pass (decision 3);
   - a node whose own address is not IPv4 reports a failure when there are other nodes, else skipping them all would count as a setup.
6. **Findings F5 and F6** (user, 2026-12-27, approved to be fixed together here, with one targeted extra review). "Use short, unique internal chain identifiers, independent of gate names"; "never rely on truncation or simple character replacement as the uniqueness mechanism"; "validate the maximum supported gate name length when configuration is applied, before accepting the desired state"; "give a clear error for existing gates that exceed the limit"; "preserve unrelated firewall rules during cleanup and migration". How:
   - one identifier for every firewall object built from a service or gate name, on nftables and iptables: a prefix and 22 characters of the base32 text of the SHA-256 of the full name. That is 110 bits, the most that fits iptables' 28 characters with a 6 character prefix. The 64 bits of decision 5 were never released; against a search for a name that hits one of many existing chains the longer value is the safe one. It replaces the `CCA-S-`/`CCA-R-` hex form, nftables' `svc_`/`rt_` names (also service chains: a nested name stored before M230 and a flat one could share one) and the names of iptables' client lists;
   - the limit is **252 bytes**, the longest sticky gate name nftables ever accepted (measured: 252 works, 253 is refused), so no working sticky gate has to be renamed. Refused where a configuration is compiled, so by `cca lint`, by `cca apply` and by the server before it writes. A stored longer gate keeps running, now with a chain that works;
   - traffic is dispatched only to a chain that the same ruleset defines. A cookie gate whose proxy does not listen on this node made nft refuse the whole ruleset (measured); now everything else is programmed, the service keeps its plain rules, and the pass still counts as failed (decision 3), as with iptables;
   - the nftables table `cca` is replaced as a whole in one step, so its old chains need no clean-up and nothing outside the table is touched.
   - the duplicate address of two overlapping servers is **not** part of this (M180, user).
