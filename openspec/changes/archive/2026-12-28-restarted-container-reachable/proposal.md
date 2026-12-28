# Proposal

## Why

Milestone M367 (product bug, found 2026-12-26 on cca-iso as finding N1 of M356). Since M360 an instance keeps its IP address on its node, but each new container gets a new hardware (MAC) address. The node and
the other containers there go on sending to the old one until their neighbour entry expires. The restarted container runs and cannot be reached, its probes fail, and a healthy container is replaced again: three times each in two runs.

**Measured by hand on cca-iso-worker-2 (2026-12-26, CNI bridge plugin 1.9.1, own namespaces, a connection to a closed port so that the other kernel must answer):**

| Second namespace under the same IP | The node reaches it after | Another container reaches it after |
|---|---|---|
| with a new MAC (today) | **38.3 s** | 8.6 s |
| with the same MAC | 0.045 s | 0.030 s |

A plain crash of a container shows the same (M356 tasks.md 4.2a), so it is not caused by M356. Before M360 a restart usually got another IP; that build was not measured.

## What Changes

- The MAC address belongs to the instance like its IP: M360's record on the machine holds both, and a new container asks for both.
- After an instance got its address back, the agent proves that the container's network answers at that address **before** the container's process is started. A start command that succeeded is no proof.
- When there is no proof, the instance waits as `pending` with the reason. It keeps its address, its ID and its place, is not marked `failed`, not reported `running`, and is tried again.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `container-network` (from M360, archived before this change): two requirements added, none changed.

## Impact

- Code: `runtime/` (network record, address reclaim, one new check). No new command, option, fact or store key.
- **Upgrade:** a record of the earlier version has no MAC. The first restart after the upgrade still gets a new one; the agent removes the node's own old entry, so the node reaches it at once. Other containers on the same machine may need up to about 40 s, once.
- **Rollback:** the earlier version ignores the new field.
- Not affected (from the code): the nerdctl runtime, which asks for no fixed IP; the process runtime.

**Compared with others:** Kubernetes never reuses an address on purpose: each pod sandbox gets a new IP and the entry of an old one does not matter. Docker derived a container's MAC from its IP for this reason. CCattler keeps the IP by the user's decision (M360 D12), so it must keep the MAC too.

## Out of scope

- A new instance that gets an IP which another instance had shortly before (the allocator hands out addresses in turn, so this needs a nearly full range). First starts are unchanged.
- Whether the application answers: that is what probes are for.
- M361 and M365 (speed of replacements), eviction marks (M368), node loss (M356 D9).

## Proven done by

- The tests named in the spec, recorded failing first.
- On cca-iso, with real containers: a crash, a liveness replacement of a stateful instance and an agent restart; each time the node and another container on the same machine reach the new container at once, measured with requests and not only with states; M356's `N1` scenario without a second replacement; M360's crash and reboot cases again.
- A reachability step in the testbed check that kills a container, for the closing Deploy Testbed run.
- Correctness, security-relevant and patterns reviews (CLAUDE.md).
