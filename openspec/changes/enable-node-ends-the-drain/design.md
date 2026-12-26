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
