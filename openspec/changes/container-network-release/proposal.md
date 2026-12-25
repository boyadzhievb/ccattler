# Proposal

## Why

Milestone M360 (product bug, found 2026-12-25). After an agent crash or a power loss a container cannot start again under its own ID. The
instance is then replaced under a new one, and a stateful instance loses its name. M356 makes replacements keep their ID, which is useless
while the agent cannot create the network again under that ID; therefore M360 comes first (user, 2026-12-25).

**Root cause:** what a container holds in the network is known only in the memory of the agent process that started it. For a container of
an earlier agent process the release does nothing and says nothing, although the names follow from the instance ID.

**Reproduced on cca-iso (2026-12-25, code of 585e3596, CNI plugins 1.9.1; logs in `~/ccattler-handoff/m360/`):**

| Case | What stays behind | Result |
|---|---|---|
| Agent killed, then the process of a stateless container ends | namespace, address | `create netns file: operation not permitted`; replaced under a new ID |
| The same, `cca restart` of a stateful instance | namespace, address | **`m360-s-0` came back as `m360-s-78b446d686`** |
| The same, namespace file removed by hand | address | `duplicate allocation is not allowed`; replaced |
| Machine powered off hard | address (it is on disk, the namespace is not) | **all 6 instances failed and were replaced under new IDs** |
| Control: container started by the running agent | nothing | restarted in place, same ID |

**The six replacements after the power loss are a loss of identity, not a recovery.** That new instances run does not give the old ones back.

**The leak:** cca-iso-ctrl held 36 namespaces, interfaces and addresses for 7 containers. A machine has 253 addresses; from the plugin's code,
no container can start once they are used up (not run).

**Found while preparing this proposal (cca-iso-worker-2, a separate throwaway network):**

| Question | Answer of the real plugins |
|---|---|
| Delete an address whose namespace is gone | the address is released, but **its NAT rules stay**: a third leftover. A reboot clears them, a namespace removed first does not |
| Delete the same one twice, or with an empty path | succeeds, nothing changes |
| Delete one whose reservation file is empty (power loss before it reached the disk) | **reports success, the reservation stays** |
| Delete one that was added twice | **reports an error although the address was released** |

So the plugin's exit code is no evidence in either direction.

## What Changes

- What a container holds in the network is released when its removal is confirmed, whichever agent process started it.
- Before the agent creates network resources it writes a durable record on the machine, and removes it only when nothing is left.
- A start under an ID with leftovers releases them first, and then starts at the first attempt under the same ID.
- When it cannot be proven that the leftovers belong to CCattler and that their container is gone, nothing is touched. The start **waits with its
  reason**; the instance is not marked failed, so it is not replaced and keeps its ID and name.
- After its start the agent releases leftovers of earlier agent processes and versions under the same proof, a few per cycle.
- A failed release is shown, logged and tried again, never ignored. NAT rules that the plugins leave are removed exactly, for recorded IDs only.

## Capabilities

### New Capabilities

- `container-network`: what a container holds in the machine's network, when it is released, and the proof needed before anything is removed.

### Modified Capabilities

None. `instance-restart` already requires the same ID after an exit; this change makes that true after a crash and a power loss.

## Impact

- Code: `runtime/` (containerd start, stop, network release, machine-wide container reading of M358), `agent/` (the waiting start of M358, one
  call per cycle), `test/e2e/`. One new fact, `observed/node/{node}/network_leftovers`, shown by `cca describe node`; no new command, no configuration.
- New files on each machine: `/var/lib/ccattler/network/{instance ID}.json`, and a lock in `/run/ccattler`.
- **Upgrade:** running containers keep address and traffic; the agent changes nothing about a container that exists. **Rollback:** the old
  version ignores the records, and has the bug again.
- Not affected (from the code): the nerdctl and process runtimes, setup containers.

**Compared with others:** Kubernetes has the same split. containerd's CRI plugin keeps the namespace path and the network result of each pod sandbox
in its own durable store, so a restarted kubelet or containerd can still release them; that is the record proposed here. It also gives each
sandbox a new random ID, so a leftover never blocks the next one (design.md D2 says why not here). CNI 1.1 added a `GC` command that removes every
attachment not on a list of live ones. That infers "stale" from "not listed", which the user's constraint for this change rules out (D5).

## Out of scope

- A replacement that keeps its ordinal after a real loss or a real failed start, and scale-down of an instance without one: M356. The
  instance that lost its name on cca-iso also shows M356's bug 2: scaled to 0, it runs on, "scaling down" logged every 30 s.
- The missing back-off when starts keep failing: M361. Two CCattler processes that remove each other's containers: M362.
- Keeping the same IP address on **another** node. On the same node it is kept (user, 2026-12-26; design D12).
- Names already lost on a running cluster are not given back.
- A command by which an administrator confirms that an unproven resource may go (user, 2026-12-25: later, separately).

## Proven done by

- The tests named in the spec, recorded failing on today's code, with fakes of containerd and of the network plugin that show the four answers above.
- On cca-iso: the five cases of the first table keep every ID, `m360-s-0`'s name included; the upgrade releases the leftovers kept there; after 20
  agent kills with container restarts, addresses, namespaces, interfaces and NAT rules equal the number of containers.
- A new testbed check `deploy-run:same-id-after-agent-crash` in the closing Deploy Testbed run.
- Correctness, security and patterns reviews (CLAUDE.md).
