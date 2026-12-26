# Design

Builds on M360 (`container-network-release`, D1, D12, D16). Flow: the start of a container in design/runtime-invariant-flows.md gets the check as a step.

## Decisions

**D1. Record the MAC, do not compute it.** `recordedAddress` gets `hardware_address`. It is taken from the plugin's result (the interface inside the container's namespace) and written with the IP, before the task starts. A reclaim passes it with the IP (`CNI_ARGS`: `MAC=`, supported by the bridge plugin; an
unknown argument is ignored by `IgnoreUnknown`). *Computing it from the IP, as Docker did:* it is known only after the first allocation, so the first container's interface would have to be changed from outside; more code for the case in "Out of scope" only.
A MAC that does not parse as a 6-byte unicast address is not recorded and not passed.

**D2. The check: a TCP connection from the node to a port nobody listens on.** The namespace has its interface and address before the process starts, and its kernel answers. "Refused" or "connected" is an answer; a timeout, "no route" and everything else is not. It takes the same way as the health checks, needs no
extra program and no raw socket. Short attempts within 3 s together. *Ping:* needs a raw socket and can be switched off by a sysctl. *Looking at the neighbour table:* shows what the node believes. *Checking after the process has started:* a database would be started and stopped again.
Limit: it does not say that the application answers, nor that other machines reach it. A firewall of the administrator that answers in the container's place would be taken for an answer.

**D3. Only when an address is reclaimed.** That is the recovery. A first start has no old entry, and a check there would add a way for every start to fail.

**D4. The node's own entry.** Before the check the agent removes the neighbour entry of exactly this IP on the container bridge (`ip neigh del`), never a flush. That there is none is normal; another error is logged and the check decides. It is needed for records without a MAC and for a plugin that ignores the MAC.

**D5. No answer is a waiting start.** The same `StartError` as M360's (`PreviousNetworkNotReleased`): `pending` with the reason, no `failed`, so no controller replaces it. The container without a process is removed and its network released to the extent M360 defines for a failed start of an instance that keeps its address: the
reservation and the record stay. The reason text says that the container could not be reached, not that a network was not released. The pause between attempts is M360's for allocations; the check runs outside the address lock, so it holds up no other CCattler process, and it counts against the cycle's time budget like an allocation.

## Failure cases

| Case | What the system does |
|---|---|
| agent dies between reclaim and check | the record names the address; the next agent releases and starts again as in M360 |
| agent dies after the check, before the start | the same |
| the record cannot be written | the start waits (M360) |
| the check never succeeds | the instance waits, visible with its reason; nothing is released or moved. An administrator decides |
| the liveness probe replaces a stateful instance (M356) | same ID, IP and MAC; the check comes before its process starts |

## Store keys

None added. `status_reason` and `state` of the instance are written by the agent as today, guarded by its placement.
