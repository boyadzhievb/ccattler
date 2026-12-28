# Design

Flow: the drain in design/runtime-invariant-flows.md gets its end.

## Decisions

**D1. The drain controller removes them, `cca enable-node` only sets the state.** The controller writes the marks, so it also ends them: on every node whose state is `alive`, it deletes all facts below `derived/node/{node}/drain/`. The command triggers it by setting `alive`; it takes effect with the controller's next cycle.
*Deleting them in the command:* the controller may hold facts from before and write one more mark right after the command, which would then stay for ever; the runner compares only the keys it changes. The controller sees such a mark in its next cycle. It also covers a drained node that became unreachable and then
`alive` by its heartbeat, without anybody running the command: the drain is over there today already (the node gets instances), only the marks stayed.

**D2. Only `alive`.** A missing or unknown state is not `alive`. `disabled` keeps them: evicted instances must not come back to a machine that is out of use.

**D3. Nothing else is decided here.** Removing a mark starts nothing by itself. The agent runs its normal start: state, `controller_stopped`, volume gate, address and network. No volume claim, address or placement is touched.

**D4. Bounded.** At most `MaxTransactionChanges` per cycle together with the evictions, evictions first, so that a cleanup never delays a drain.

## Failure cases

| Case | What the system does |
|---|---|
| node drained again before the cleanup | the marks belong to a draining node again and stay; instances with one stay evicted |
| marks deleted from an old view while a new drain starts | the instance may start and is evicted again by the next cycle |
| the agent is still stopping the evicted container when the mark goes | the stop ends as it began (M358, M339); the instance is started again afterwards by the normal path |
| server restarts in the middle | the next cycle goes on |

## Store keys

`derived/node/{node}/drain/evict/{id}` and `drain/complete`: written and now deleted only by the drain controller. `drain/started` and `drain/initiator`: written by the API at `cca drain`, now deleted by the controller; the runner's compare on each deleted key makes a new drain at the same moment win. Worst case per cycle: `MaxTransactionChanges`.

**D5 (recorded during apply, 2026-12-26, main session). A mark on an `alive` node does not count as an eviction.** The marks were read as one set of instance IDs over all nodes. A leftover mark of an enabled node could hide the same ID on a node that drains now, whose drain then counted as complete while the instance was active, and nothing took that back. Such marks are being deleted anyway, so they are left out (`TestMarkOfEnabledNodeDoesNotCompleteAnotherDrain`).

**Limit (M370).** Any writer of `alive` ends the drain, also the start of the agent. Whether a drained or disabled node may become `alive` by a restart is M370, not this change.

**D6 (approved by the user, 2026-12-26, after review round 1, finding B1). The disruption budget counts what runs.** Until now it counted `pending`, `starting` and `crash-loop-backoff` instances as available. The mark of a drained stateful instance hid that; with the mark gone, draining the next node could leave 1 of 3 running under `min_available 2`.
- Available is an instance whose effective state is `running` and that is not being evicted. Stateful and stateless alike, for `min_available` and `max_unavailable`.
- Evicting an instance that is not available takes nothing from the budget and is allowed also when the budget is used up. Evicting an available one needs the budget, as before.
- On one node and service, instances that are not available go first, so that a blocked running one does not hold them up. Still at most one eviction per service, node and cycle.
- The change only makes the count smaller. **No running instance may be evicted that the old count would have protected** (user: "don't let this change authorize additional voluntary stops merely because the budget calculation has changed. The budget must still protect the currently running instances").
- Consequence: a drain waits until the replacements run. If they never can (no room, or a stateful service whose instances share the drained node), it stays `draining` and the log names the service. Before, it ended with fewer instances than the budget promises.
- The rollout has its own count and is not changed.
- Only an instance that is not `running` needs no budget. One that is shown `running` with a mark of an enabled node does not count, but evicting it needs the budget.

**D7 (recorded during apply, 2026-12-26, main session; needed for D6). An evicted stateless instance without a container becomes `stopped`.** The agent skips a marked instance. One that was evicted before its container existed stayed `pending` for ever, and nothing replaced it. This is older (probe on the base: 1 wanted, 0 running, no budget at all). With D6 the missing instance would also block the
drain for ever. The agent, which alone knows its containers, writes `stopped` when the mark is there, a complete listing shows no container of the ID, and the store says that the instance is stateless. A container whose state cannot be read counts as one. A stateful instance stays `pending`, its name and node are kept.

**D8 (recorded during apply, 2026-12-26, main session; needed for D6). The mark of an instance that is still `running` is removed only after it stopped.** Replaces for this case "on every node whose state is `alive`" in D1. Without it there is a window after `cca enable-node`: the agent is stopping the instance (up to its grace period), the mark is gone, it is shown `running` and counts, and a
drain of another node may take the last one the budget allows. With the mark it does not count until it is `pending` or `stopped`; then the mark goes and it starts again or is replaced. The agent stops every marked instance within a cycle, so the mark cannot stay on a node that reports. All other drain facts are removed at once.
- Only a mark on the node where the instance is placed is kept. One that names an instance placed elsewhere goes at once, or it would never count for a budget there.
- So that the mark cannot stay for ever: when the mark is there, a complete listing shows no container, and the instance is still shown `running` (the write after its removal failed, or the agent crashed in between), the agent writes `stopped`, for a stateful instance too. That is what the eviction writes after it removed a container; the usual path makes it `pending` again.

**D9 (approved by the user, 2026-12-26, finding B2 of the last review). D7 leaves jobs alone.** The job controller counts `stopped` as succeeded, so a job that was evicted before it ran became `complete`. An instance with `derived/instance/{id}/job_owner`, or one where that cannot be read, keeps its state and waits as before M368. This holds for both states D7 and D8 write over (never started, and shown `running` without a
container). What the job controller counts is not changed: that a job evicted while it runs counts as succeeded is older and stays a separate issue (user).
