# Design

Flow: 47 (drain) changes, and a new flow for the node's two states. Read in the code and measured on cca-iso, 2026-12-26.

## Decisions

**D1. Two facts.**

| | Fact | Values | Who writes |
|---|---|---|---|
| Does it report? | `observed/node/{id}/state` | `alive`, `unreachable` | the agent (first registration only), the node-failure controller, the cloud node controller |
| May it be used? | `desired/node/{id}/administrative_state` | `disabled`, `draining`; missing = available | the API only: `cca drain`, `disable-node`, `enable-node` |

Agents have no right to write `desired/`, so a machine cannot make itself available. A value nobody knows counts as not available.
*Rejected, the smallest fix:* the agent's start leaves `disabled` and `draining` alone. It would stop the case found, but one fact would still hold both answers: a dead disabled node stays hidden, `disable-node` on a dead node removes its failure (M366), and the cloud controller still turns `draining` into `unreachable` and then `alive`.

**D2. The agent reports, it does not decide.** Its start writes capacity and addresses, but no state (`registerAgentNode` writes `alive` today). `PublishAliveState` creates `alive` only when there is none. An `unreachable` node becomes `alive` through the node-failure controller when it sees a fresh heartbeat, as today.

**D3. The node-failure controller looks at every node**, whatever the administrator decided. A dead disabled or draining node becomes `unreachable`, its instances get their failure marks, stateless ones are replaced elsewhere, stateful ones wait for it (M356). When it reports again it is `alive` and still `disabled` or `draining`. With this, M366 is fixed.

**D4. One rule for "may get instances", in `types`: `alive` and no administrative state.** Used by everything that chooses a node. What each reader uses:

| Reader | Uses |
|---|---|
| scheduler: candidates, rebalancing, counts; cluster autoscaler: capacity, idle nodes | may get instances |
| storage controller (move or release a claim), instance GC, waiting reason | `unreachable` only, as today |
| cloud routes | `alive`: a disabled node keeps the route its containers need (today it loses it) |
| secret and gate-key delivery | the administrative state (D8) |
| drain controller | administrative state `draining`; ends the drain when the node is `alive` and has none |
| key migrations that wait for every node (`NodesNotReporting`) | not `disabled`, as today |

**D5. A placement cannot slip past the command.** The scheduler decides from a snapshot, and its transaction compares only the keys it changes. A node disabled in between would get one more instance. So the runner gets explicit preconditions: a group of changes can name keys and revisions that must still hold, and they are never left out for lack of room. A placement compares the
target's administrative state (revision 0 when missing). M356 D9 needs the same thing.

**D6. The commands.** One transaction each, compared with the state that was read; three tries on a conflict, then an error. A failed write is an error to the user (today the answer is ok).
- `drain`: writes `draining`, start and initiator, removes an old `drain/complete`.
- `disable-node`: writes `disabled`. On a draining node it ends the evictions; the marks stay (M368 D2).
- `enable-node`: deletes the administrative state, nothing else. It never writes `alive`. On an unreachable node it says that the node gets instances once it reports. It is the only thing that deletes the fact. Without one it answers ok and changes nothing.

**D7. Existing containers.** The administrative state is no proof that a container ended, and nothing is released because of it.

| | `disabled` | `draining` |
|---|---|---|
| running containers | go on; probes, restarts and logs as always | are evicted within the budget (M368 D6) |
| after an agent restart or reboot | the placed ones start again on this node, by the normal start | evicted ones stay stopped, the others start and are evicted in their turn |
| containers no longer placed there | removed by the agent as always | same |
| volume claims, addresses | M358 and M360 decide, unchanged | same |
| an instance that fails there | stateless: replaced on another node. Stateful: waits, also when its volume is on this node | not started again there |
| per-node services | the instance on it stays and is counted; none is added | it is evicted, and not counted |

The last row is new. Today the count goes down by one when a node is disabled, and the instance stopped for it is the first by ID, on whatever node (probe on the controller: `n3` disabled, the instance on `n1` stopped). The count becomes: nodes that may get instances, plus disabled ones that are `alive` and have one. The instances to stop are first those on nodes that are not counted.

**D8. Secrets stay refused for a disabled node.** That is a security rule of its own (config-secrets.md): `disable-node` also cuts off a machine that is no longer trusted. Consequence: after a reboot, instances with secrets on a disabled node show `waiting-for-secrets` with "node is disabled" until it is enabled, and gates there have no certificate. The website says so under `disable-node`, and recommends `drain`
before a planned reboot. `draining` nodes get secrets as today. An unreadable state is an error, never a delivery.

**D9. Conversion at the upgrade.** Each time a server becomes leader, before its controllers start (the place of the resource migration of M243): for every node whose observed state is `disabled` or `draining`, one transaction writes the administrative state if there is none, and sets the observed state to `alive` with a fresh heartbeat, else `unreachable`; it compares the observed state's
revision. It can run any number of times. If it fails, the controllers do not start; it is tried again with growing pauses.

**D10. A terminated cloud machine.** The cloud node controller wrote `draining`, then `unreachable`. It now writes `unreachable` at once, and the node-failure controller does not make a node `alive` whose cloud machine is recorded as terminated.

**D11. Output.** The API keeps `state` (now only `alive` or `unreachable`) and adds `administrative_state`. `cca get nodes` and `describe node` print `alive`, `alive, disabled`, `unreachable, draining` and so on.

## Failure cases

| Case | What the system does |
|---|---|
| agent restart, reboot, new agent version | the administrative state is not touched |
| heartbeat lost and back | `unreachable`, then `alive`; still drained or disabled |
| store not readable while scheduling | the cycle fails as a whole, nothing is placed |
| `disable-node` and a placement at the same moment | one wins; the placement is refused if the node was disabled first, and planned again |
| `drain` and `enable-node` at the same moment | the later one reads again and applies; the result is one of the two, never a mix |
| old agent, new server | its `alive` changes nothing |
| new agent, old server | as before this change: the old server knows one fact. Hence servers first |
| two servers of different versions | a command sent to the old one writes the old fact; converted at the next leader start. The upgrade page says not to use these commands in between |
| node enrolled again under the same ID | stays disabled until it is enabled |

## Store keys

- `desired/node/{id}/administrative_state` (new): API, compared with the revision read; the conversion, only when missing. Read by the controllers, the scheduler and the secret delivery.
- `observed/node/{id}/state`: writers as in D1. The API no longer writes it.
- `derived/node/{id}/drain/*`: unchanged (M368), except that `drain` removes `complete`.
- Per cycle: no more writes than today. Preconditions: one compare per target node of a placement, within the 128 operations of a transaction.

## Risks

- **A disabled node now stays disabled.** Whoever relied on a reboot to end a drain must run `cca enable-node`. → Release notes, upgrade page, and the state is shown in `cca get nodes`.
- **A dead disabled node now causes replacements.** Before, its instances were silently missing. → Same rules as for any dead node.
- **Many readers change.** → One rule in one place (D4), and a test that finds any other comparison with the node states outside a short list.

## Decisions of the user

2026-12-26: **the change is approved for implementation**, with all four proposals:
1. "Disabled nodes refuse secrets. A disabled node is administratively untrusted. Rebooting it must not restore secret access. Instances requiring secrets wait until explicit readmission." (D8)
2. "Include M366. A dead disabled node must still be detected as dead. Administrative state and liveness are independent facts." (D3)
3. "Reject placement atomically. If a node is disabled when placement is committed, the placement must fail. A prior eligibility check is insufficient; the controller runner must enforce this at commit time." (D5)
4. "Fix per-node services. Disabling one node must not stop or disrupt the instance of a per-node service on a different, healthy node." (D7)

The central invariant: "**Liveness describes what the machine reports. Administrative state describes what the administrator permits. Neither can overwrite the other.**" Agent heartbeats and restarts never re-enable a node. M358 volume ownership and M360 network ownership are preserved throughout disable, reboot and readmission.
Limits: after B2 of M368; local commits only; no D9; no expansion into the CPU minimum, evictions of instances that are still pulling, or running jobs that count as succeeded. Stop and report before D9. A pass on cca-iso does not close the Deploy Testbed run.

## Decisions during the implementation (main session, 2026-12-26; reported to the user)

- **D5, revision:** a placement always requires that the target has *no* administrative state (revision 0), instead of the revision in the snapshot. The same for a node that was chosen correctly, and closed for one that was not. A preemption requires it for the node on which it makes room.
- **D5, groups:** the services of a `group` share one node. A new member followed the group's other members even to a disabled, draining or dead node, which breaks the invariant. It now joins a member on a node that may get instances. If members still run only on nodes that may not, it **waits**: placed elsewhere, the group would be split.
  Members that are stopped or failed hold the group nowhere: once none runs, the whole group is placed on another node. Consequence: with a budget that needs the replacement first, the drain of a node with such a group waits until the budget is lowered or the node is enabled.
  The waiting member shows `insufficient_capacity`, which is not the real reason; recorded, not changed.
- With more than 8 target nodes a cycle commits less than 60 changes (30 nodes: 25 placements); the rest follows in the next one.
- **D9, commands before the conversion:** a node command converts its node first, with the same function as the server's start. Otherwise `enable-node` answered ok, changed nothing, and the conversion then disabled the node. `enable-node` itself still writes nothing to `observed/`.
- **Audit:** a transaction is logged as "N ops" without keys, so each node command writes its own entry (`node-drain`, `node-disable`, `node-enable`, node ID, allowed or refused), like join tokens.
- **D8, after `enable-node`:** a refused delivery was asked for again only after 5 minutes. Found on cca-iso: the instance did not start for over a minute after the node was enabled. The agent now asks at once when its node's administrative state has changed; the server still decides. The shown reason names "node is disabled". Gate keys come back within 30 s (retry with back-off, unchanged).
- **Accepted:** an old `draining` that the cloud controller wrote for a terminated machine becomes a decision that stays until the node is enabled or removed. The API server's role may delete below `desired/node/` and `derived/node/`. `cca run` and the demo still register their own node as `alive`; that says nothing about the administrative state.

## Decisions of the user after review round 1 (2026-12-26)

- **F1:** "when a node is confirmed dead, every unfinished instance on it must be treated as failed, including instances waiting for secrets. This must also unblock affected groups. Preserve stateful identity, volume ownership and M360 address protections." So node failure marks every placed instance whose effective state is neither `stopped` nor `failed`. What a drain does with instances that are pulling or waiting stays as it is.
- **F2:** convert "only after the new server has become leader"; "the old `disabled` value must continue to prevent secret delivery during the transition"; "document and enforce the upgrade order: upgrade standby servers first and the leader last"; "never allow a standby's migration to make nodes eligible for placement or secret delivery under an old leader". See D12.
- **Secrets after an agent restart without a reboot:** the agent may reuse what the machine's memory already holds. "No new secret delivery is permitted while disabled. After reboot, instances wait for explicit readmission and fresh authorization." Gate certificates the same.
- The accepted limit until M181 (a node's etcd certificate can write this fact) is documented, not changed.

**D12. The upgrade order is enforced by what the servers report.** Every server keeps a report in the store under a 30 s lease (`observed/keyring/replica/{node}`, M178). The report gets a field that says that this server knows the administrative state. A live report of another server without the field, or one that cannot be decoded, is an *older server*.

| | While an older server is alive | When none is |
|---|---|---|
| a new server | does not take the leadership; the older leader, or an older standby after it, goes on | takes it as usual, converts, then starts its controllers |
| `drain`, `disable-node`, `enable-node` on a new server | refused with 409 and the name of the older server; nothing is written or converted | as D6 |
| secret delivery by a new server | refuses the old value `disabled` in the observed state too | the same check, nothing left to find |

- The conversion of node states is only in the leadership precondition, no longer in the start of a server. The resource units (M243) stay where they are.
- Reports not readable: no leadership is taken in that round, and commands fail with the store's error.
- The server's own report is not looked at (same node ID, written by the version before). Clusters with one server start at once.
- After the last older server stopped, its report ends within 30 s; the new leader starts then. The old leader is upgraded last, so this is the only pause.
- An older server that runs no controllers (`--api-only`) also holds the leadership back: it would deliver secrets by the old rule. The log and the refused command name it.
- Not enforced: starting an older server again after the upgrade (rollback). The upgrade page says so.
