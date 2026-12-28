# Design

## Context

Flows: 41 (stop confirmed, start waits; M358) and 43 (re-created ID gets a new container) are used; a new flow "A container's network is released" is
added to design/runtime-invariant-flows.md with the first task. Graphs: NETWORK_GRAPH.md "Container bridge cca0", INSTANCE_LIFECYCLE_GRAPH.md.

Read in the code (585e3596):

- `ContainerdRuntime.Start` creates the namespace file, the container, the network, the task, in this order. `containerCNIStates` is filled last, in memory.
- `cleanupCNIState` returns when that map has no entry. `teardownCNINetwork` returns when this process has not started a container yet, and ignores errors.
- An agent has one reconcile loop; `Start` and `Stop` are called from it one at a time. `cca run-container` is a second CCattler process on the same containerd.

What exists on the machine for ID `X`, all derived from the ID:

| Resource | Where | Survives an agent crash | Survives a power loss |
|---|---|---|---|
| Namespace | `/run/netns/cca-X`, a mount | yes | no |
| Interface pair | `cca0` and the namespace | yes | no |
| NAT rules | iptables, comment names network and `X` | yes | no |
| Address reservation | `/var/lib/cni/networks/cca-net/{IP}`, first line `X` | yes | **yes** |
| The library's stored attachment | `/var/lib/cni/results/cca-net-X-eth0`, with network, `X`, namespace path, address | yes | yes, if it had reached the disk |

On the three machines of cca-iso the first two, the reservation and the stored attachment agree for all 49 IDs, leftovers included; cca-iso-ctrl has one NAT rule more, of `34358a9fd5`, whose namespace was removed by hand in the investigation (counted 2026-12-25).

## Goals / Non-Goals

**Goals:** same ID after every crash; no leak; nothing removed without both proofs. **Non-goals:** see proposal.md, "Out of scope".

## Decisions

Approved by the user on 2026-12-25 with additional safeguards; see "Decisions of the user".

### D1. A durable record before the resources
`/var/lib/ccattler/network/X.json`: ID, network name, namespace path, time. Written and synced before the namespace is created, removed last, after nothing is left.
It closes the gaps the library's file has: that one is written only after the setup succeeded, so an agent killed before leaves a namespace nobody can attribute.
For a leftover of an earlier version the record is written from the library's stored attachment **before** anything is released: the plugins' delete also removes that attachment, and a release that stops halfway would lose its proof.
- *Containerd labels instead:* the container is gone when the network has to be released. *A fact in etcd:* the machine must be able to do this without the store, and it is a fact about one machine.

### D2. The names stay derived from the instance ID
- *A new random network ID per start (Kubernetes):* a leftover could then never block a start. Rejected for now: every resource would need a stored mapping to its instance, the leak would
  need the same sweep and the same proofs, and a leftover that cannot be released would be hidden behind a working start. The user asked for repeated container IDs to work.
  It stays the way out if waiting starts turn out to be common.

### D3. Proof of ownership
One of: the record of D1; or the library's stored attachment with network `cca-net`, container `X` **and** namespace path `/run/netns/cca-X` (or `/var/run/...`, the same directory). A reservation belongs to `X`
only by its content, in the directory of a network that such a record names. Damaged or empty files prove nothing. The prefix `cca-` alone is no proof.

### D4. Proof of absence
Both are needed, each complete or it counts as unknown:
1. **containerd**: the machine-wide reading of M358 (`ContainerMounts`: every namespace, a failed list is an error, an unreadable container is reported), extended by each container's network namespace path. No container is `X`, none uses the path.
2. **The kernel**: no process whose `/proc/{pid}/ns/net` is the same namespace. This also covers runtimes that containerd does not know. A process that cannot be read, other than one that has ended, makes it unknown. Without a namespace there is nothing to ask.

An exited container still exists: its removal is confirmed first (M358), then its network is released.

### D5. Order of a release, and when it is done
1. Proofs of D3 and D4 under the lock of D7. 2. The plugins' delete **while the namespace still exists**, because only then the NAT rules go too. 3. Unmount and remove the namespace file. 4. Read again: no
reservation with `X`, no namespace file, no NAT rule and chain of `X` (D10 removes what the plugins left). 5. Remove the record. The plugins' answer is logged and decides nothing (proposal.md, the four answers).
- *CNI `GC`:* removes all that is not on the list it is given; one incomplete list would take live containers' addresses. Not used.

### D6. Where it is called
- **Confirmed stop:** releases at once. A failure is not a failed stop: the container is gone and its volume is free. The leftover stays recorded and D8 tries again.
- **Start:** if anything exists for `X`, releases first. Not possible or not proven: a `StartError` with a new value of M358's `PreviousContainerProblem` ("network not released"), which the agent already turns into a waiting `pending` instance with its reason. Nothing is
  written as `failed`, so no controller replaces it.
- **Failed start:** releases what it created; the record stays if that fails.

### D7. Starts and releases do not overlap
A lock file `/run/ccattler/container-network.lock`: a start holds it shared from the record until the container exists, a release holds it exclusively for one ID. The kernel drops it when a process dies. So a namespace without a container is never judged while
another CCattler process is between the two steps. Several starts do not block each other; a start waits at most for one release (limited by the runtime's call limit).
An old version's process does not take the lock: D8's second reading covers it.

### D8. The sweep
After the agent's start, in the reconcile loop: first complete reading, a second at least 60 s later; what both show as recorded and absent is released, at most 5 per cycle, each checked again under the lock right before its removal: an unchanged record, a new complete reading of containerd, the processes.
It ends when nothing releasable is left, and starts again only for releases that failed, with a pause that grows to 5 minutes. An incomplete reading releases nothing and is repeated. What stays for lack of proof is logged once with its number and paths.
The two readings are an additional guard, for a container that containerd finishes creating after its agent died and for old versions; they are not the proof.

### D9. No other limits
Two agents on one machine (M362) see each other's containers in the reading, so neither takes the other's network. Who owns the *containers* stays M362's question.

### D10. NAT rules that the plugins leave
The bridge plugin removes the rules only when it finds the interface in the namespace. If that is gone, or its delete stopped halfway, no repetition removes them, and the next start of `X` would reuse the chain with the old
address's rule still pointing to it. The agent then removes exactly the plugin's own entries for `X`: the `POSTROUTING` rules whose comment names network and `X` **and** that jump to the chain computed from both, then that chain. Same command and
names as the plugin's `TeardownIPMasq`; never a flush of a table, a shared chain or a pattern. Only for an `X` with a record. Rules that cannot be read count as not released.

**Both tools (user, 2026-12-26; review finding R2).** The plugin writes `iptables` rules, or, on a machine without `iptables`, rules in the nftables table `inet cni_plugins_masquerade`, chain `masq_checks`, one per address, with the comment
`hash(network)-hash(eth0:X), net: ..., if: ..., id: X`. Every inspection reads **both** and every release cleans both, as the plugin's own teardown does. In nftables exactly the rules of that chain whose whole comment equals the computed one are deleted, by handle; the table, the
chains and all other rules stay. A program that is not installed (`exec.ErrNotFound`, nothing else) or a table that a successful listing of the tables does not show means "no rules there". Any other error, output that cannot be parsed, or both programs missing means unknown: nothing counts as released.

### D11. Bounded and visible
Each plugin, `iptables` and containerd call has a limit; a cycle spends at most a fixed time on the sweep; an ID whose release failed waits longer each time (to 5 minutes) and does not take the place of the others. What could not be released, and what is preserved for lack of
proof, is in the fact `observed/node/{node}/network_leftovers`: counts and up to 10 entries with their reason. `cca describe node` shows it. It is written only when it changes and deleted when nothing is left.

### D12. An instance keeps its address on its node (user, 2026-12-26)
As long as an instance is placed on this node, its address belongs to it: across agent restart, container restart, `cca restart` under the same ID, planned agent stop, crash and reboot.
- **Record:** D1's record gets `address`. After the network setup succeeded and before the task starts, the address is written to the record and the reservation file and its directory are synced: a power loss can then lose neither.
- **Release has two extents.** *Network release* (container removed or replaced): namespace, interface, NAT rules, attachment; record and reservation stay. *Full release* (instance no longer placed here): the reservation and then the record too. The runtime's stop always does the
  first. The agent passes the IDs placed on this node to the sweep, from a complete placement reading only; an ID with a record that is not placed, has no container and passes D3 and D4 gets the full release. Default on doubt: the address stays reserved.
- **The plugins' delete also drops the reservation.** So under the exclusive lock the reservation is restored right after it, durably, with the content the plugin writes. Before **any** address allocation, reservations missing for recorded addresses are restored first: a recorded address is never given to another instance, also after a crash between two steps.
- **Reclaim:** a start of `X` with a recorded address removes X's own reservation and asks the allocator for exactly this address (CNI argument `IP`), and checks that the result is that address. Both steps, and every other allocation, run under one exclusive machine-wide lock, so nobody can take the address between them. Allocation has a time limit.
- **When it cannot be reclaimed:** the reservation names another holder, more than one address claims to be X's and the record names none, or the allocator refuses: the instance waits as `pending` with the address, the holder and the reason. Never another address.
- **A reservation whose content was destroyed** (empty or unreadable text) at exactly the address X's record names, and that no other record names: the record is the authoritative proof, X reclaims it. Without such a record it is kept and reported as before.
- **Containers of earlier versions:** no address in a record. Its one reservation, proven by D3, is taken over into the record before anything is released.
- **The node's address range has changed** (user, 2026-12-26): only when the range was **read successfully** from its source in this agent process, and the recorded address lies outside it, the instance is readdressed; this is a change of the infrastructure, not a failed reclaim. An address inside the
  range is always kept: a missing reservation or a conflict there is no permission. The record also holds the range the address came from, so that the reason can name both ranges. New address and range, the previous address and the reason are written to the record, and the reservation is synced, **before** the
  container starts. One warning names instance, node, previous address, new address and reason. If no new address can be reserved, the instance waits with its reason; no container starts without a valid reservation.
- **A failed reading is never a changed range.** Today `EnsureSubnetPublished` treats every error of its read as "no subnet yet", and `executeAgentCommand` falls back to the whole cluster range when `AllocatedSubnet` returns "". Both change: only `ErrKeyNotFound` (or an empty value) leads to an allocation;
  every other error, an unparsable value and a failed allocation mean unknown. Then the agent does not start its container network on a guess: it tries again until the range is known, visibly in its log, and starts, stops and readdresses nothing meanwhile.
- Not covered: another node (no guarantee), a new instance ID (new allocation), and the stateful renaming at `cca restart` of a random ID (M356).
- *Address from etcd:* the start would depend on a published fact that can be stale; the machine's own record is written before the container runs. *Own allocator:* more code, and the plugin's files would still have to agree.

### D13. The agent's main thread never enters a container's namespace (R1)
A thread that has unshared is never reused and ends. The main thread cannot end, so the namespace is never created on it: a locked goroutine that finds itself on the main thread hands the work to another one and returns its thread unchanged. The creation has a time limit. An operation that did not end stays noted for its ID: a later start of
the same ID waits until it has ended, other IDs are not held up, and what it still creates late is not taken for a finished namespace. The process check of D4 stays as strict as it is and makes no exception for the agent.

### D14. Whose container it is (R3)
A container whose instance is established (M358) is only that instance's: its ID and its namespace path count, its name does not. The name forms count only for containers without an established instance.

### D15. The report is what is true now (R4)
Entries kept without proof are not remembered as judgements: they leave when a release or start of that ID succeeds or its record exists, and the rest is judged again by a complete reading at a slow fixed interval while there are any, NAT rules in both tools included. A resource of an existing container is never reported. A failed reading changes nothing.

### D16. When the address of a placed instance is released (S1; user, 2026-12-26)
D12 kept the address of every ID with a placement. A replaced instance keeps its placement until instance-gc runs, so a service that keeps failing used up the node's range. Two exceptions, each only on positive proof; every uncertainty keeps the address.
- **Stopped for good.** The controller's mark `derived/instance/X/controller_stopped` is `true`, and X does not return under its ID. A stateful ID returns when its `ordinal` is below its service's effective instance count; only a missing service or a count
  read as not above the ordinal says otherwise. `observed` state `stopped` or `failed` alone is no such proof: `cca restart` writes it for an ID that runs again.
  - **Two complete readings at least 60 s apart** must both say so, for the same incarnation of X. A read that fails or cannot be parsed makes X unknown: that reading does not count for X, and the two start again.
  - **Checked again immediately before the release,** under the address lock, from the store, with a time limit: mark, incarnation, return of the ID, and for an ID that is not placed the missing placement. Changed or not readable: nothing is released.
  - Containers, processes and ownership are checked as before (D3, D4). The agent is the only one that starts X here, and its start takes the same lock: a start after the release allocates like a new instance, a start before it is seen by the check.
- **The container never ran.** The first allocation writes `never_ran: true` into X's record with the address. Immediately before the task's start is called it is removed, durably; when that fails, the task is not started. So `never_ran` on disk proves that no process of X ever
  had this address; its absence proves nothing (it ran, or it may have, or the record is of an earlier version). When a start fails while it is there, the full release follows at once. A failed start call, a missing container or a missing task are no proof.
  A crash between the two steps leaves the proof valid: the next agent may release, or start X with the same address. An address kept or renewed by D12 (reclaim, readdress) never gets `never_ran`.
- *Observed state `stopped`/`failed` as proof:* would free the address at every `cca restart` that takes longer than a minute. *Deleting the placement when an instance is replaced:* changes what placement means to the scheduler, instance-gc and the agent.
- Consequence: a stateful instance that is scaled down and comes back later than about a minute may get another address. Not covered: a stateless ID replaced after `cca restart` keeps its address until instance-gc. How fast failing instances are replaced is M365.

### D17. One order for choosing and admitting (S2)
The sweep chooses its releases by the same rank by which `admit` lets them in (the worse of release and allocation history), so a refused ID cannot take a place in every cycle. A release that waits for its turn is in `network_leftovers` with the reason that it waits, from the first cycle that turned it away.

## Failure cases

| Case | What the system does |
|---|---|
| containerd does not answer, or not completely | nothing released; starts under IDs with leftovers wait, others start; tried again each cycle |
| No record, or a damaged one | the resource stays, is reported; a start under that ID waits and names the path |
| Agent killed between record and namespace | only a record: nothing to release, the record goes |
| Agent killed between namespace and container, or during the network setup | proven by the record; released by the next start or the sweep |
| Agent killed during a release | what is left is still recorded; every step can be repeated |
| Power loss | the containers still exist without a process; they are removed first, then their addresses; then the same ID starts |
| Power loss before the reservation reached the disk | an empty file: no ID, blocks no start, one address stays reserved and is reported |
| The plugin is missing or fails for good | the start waits with the plugin's error; it could not start without the plugin either |
| The disk is full, the record cannot be written | the start fails as other local file errors do today, before anything is created |
| A process of the old container is stuck in the namespace | the removal is not confirmed or the namespace is not free: waits, reason shown |
| The node has a new subnet | the reservation is released by ID, whatever its range |
| Rollback to the old version | records are ignored; after the next upgrade a record without resources is removed, one with a container is kept |

## Store keys

New: `observed/node/{node}/network_leftovers`, written and deleted only by that node's agent, one change per cycle at most, so no compare is needed. `observed/instance/{id}/status_reason`: written by the instance's agent, guarded by placement and incarnation as in M358; no other writer while the instance is `pending` there.

## Risks / Trade-offs

- **A start can wait where it failed before.** An ID with unprovable leftovers waits until an administrator removes them. → Only possible for a namespace of an earlier version whose attachment file is missing; the reason names
  the path; the troubleshooting page gets the entry. It was replaced under a new ID before, which M356 forbids for stateful instances anyway.
- **NAT rules without any record** (cca-iso-ctrl has one, of `34358a9fd5`, whose stored attachment is gone): they stay and are reported, like every resource without proof.
- **The reading costs time** on machines with many containers (M358: containerd is fast, the slow scan was nerdctl). → The start's reading only when leftovers exist; the sweep reads twice. Measured with 200 containers.
- **The agent edits NAT rules itself** (D10). → Only entries computed for one recorded ID; a test compares the names with the real plugin's.

## Decisions of the user

2026-12-25, **proposal accepted, implementation approved**; local commits only; M356 untouched until this is implemented, reviewed and verified.

1. D2: names stay tied to the instance ID. An old resource that cannot be proven safe makes the instance wait with a visible reason; no new name per start. "Keep the network namespace and address identity stable across agent restarts."
   Read as (main session): a running container keeps namespace and address across agent restarts; a new container of the same instance gets the same names, and its IP may differ, as the approved proposal says ("Out of scope").
2. D3: without an authoritative record nothing is touched and it is reported. Never inferred from names, age, address patterns or similarity to an instance ID. A confirmation by an administrator is a separate, later question.
3. D8: two complete readings at least 60 s apart, at most 5 removals per cycle.
5. 2026-12-26, after review round 1: fix R1 to R4 in M360, support `iptables` and `nftables` (D10), and **the IP address belongs to the identity on the same node** (D12): "same instance ID, same network identity and same IP" after agent restart, container restart and
   machine reboot; "reclaim its existing reservation, rather than allocate a different address"; a genuinely new instance gets a new allocation; "If the original reservation cannot safely be reclaimed, wait and report the reason. Never silently allocate a different IP to work
   around an unresolved ownership conflict." No guarantee for another node. Exception, same day: a changed address range of the node leads to a new address with an explicit warning (D12); an incomplete or failed read never does. This replaces the reading in 1. Second and last review limited to these fixes and their interaction with ownership and cleanup.
6. 2026-12-26, after review round 2: fix S1 to S3, one additional correctness review as an explicit exception to the two rounds, narrowly on these fixes, then stop. S1 (D16): "release an instance's IP only after two complete readings, at least 60 seconds apart, agree that the
   controller has marked the instance stopped for good. Recheck immediately before release. If the mark or either reading is unavailable or incomplete, retain the reservation"; and "release immediately only when there is authoritative evidence that the container never ran. A failed
   start command or missing container observation alone is not sufficient proof." S2 (D17): one order, and the wait visible in the node report. S3: the test fails without the protection. "If the isolated-cluster checks reveal address reuse, premature release, or a cleanup race, stop
   and investigate before review." The replacement delay is M365, filed only. The rule for returning stateful IDs in D16 is the main session's reading of "for good"; it only ever keeps an address.
4. Safeguards: cleanup serialized against network creation and starts; ownership, container absence and process absence checked again immediately before removal; a failed or incomplete reading means no cleanup; the actual state decides (reservations **and NAT
   rules**), not exit codes; no broad flush; the result is verified, and what remains is a visible failure that is retried safely; one failing resource never blocks unrelated instances. This changed D1 (record before a legacy release), D5, D8, and added D10 and D11.
5. Regression tests at least for: agent crash, process crash, power loss, repeated container IDs, partial cleanup, surviving NAT rules, unreadable runtime state, start against cleanup.

**Central criterion (user):** "same instance identity can recover its network resources safely after agent or machine failure, without deleting foreign resources or leaking resources indefinitely".
