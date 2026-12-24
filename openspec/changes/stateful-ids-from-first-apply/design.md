# Design

## Context
Flow to add in design/runtime-invariant-flows.md: "A new service starts only when completely stored" (Flow 44). A reconcile reads one
store revision (Flow 38, M265), so the order of the writes decides what a controller can see.

## Decisions

### D1: The facts that start a service are stored last
`WriteCompiledFacts` stores all other facts first, in their present order. Then, for each service, `desired/service/{svc}` (the declaration)
and the three counts: `desired/`, `intent/user/` and `effective/service/{svc}/instances`.
- The user intent must be late too: the intent resolver turns it into the effective count of a declared service.
- The declaration must be late too: after a deletion, an old intent can still be stored, and the declaration alone would revive it.

Alternatives:
- **One transaction per apply or service:** a transaction holds at most 128 operations, and a service can have more.
- **The instance controller also reads `desired/.../stateful`:** that fact can be missing at the same moment, so the race stays.
- **Only move `stateful` before the count:** fixes this symptom, but the image, placement mode and limits keep the same gap.

### D2: Existing random IDs are kept
No automatic replacement, following the M339 rule that an ordinary upgrade must not recreate containers.

## Store keys and writers
| Key | Other writers | Fencing |
|---|---|---|
| `desired/service/{svc}`, `desired/service/{svc}/instances`, `intent/user/service/{svc}/instances` | `cca scale` (one transaction) | unchanged |
| `effective/service/{svc}/instances` | intent resolver | unchanged: it corrects the count on its next cycle |

The set of facts and the number of writes stay the same. No controller output changes, so no change budget is affected.

## Failure cases
| Case | Result |
|---|---|
| The store fails halfway through a first apply | The service is not declared or wants no instances, so nothing starts. The apply returns the error; the next one completes it. |
| Two applies of the same service at once | As today: the last write of each fact wins. |
| The server stops during an apply | As the first case. |

## Risk
A component could rely on the declaration being stored first. Every reader of `desired/service/{svc}` is checked in task 2.1.
