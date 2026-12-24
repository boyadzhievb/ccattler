# Design

## Context
Flow to add in design/runtime-invariant-flows.md: "A new service starts only when completely stored" (Flow 44). A reconcile reads one
store revision (Flow 38, M265), so the order of the writes decides what a controller can see.

## Decisions

### D1: One transaction per service is the activation boundary
`WriteCompiledFacts` stores all other facts first, in their present order. Then, for each service, one transaction stores its activation
facts: `desired/service/{svc}` (the declaration), the counts (`desired/`, `intent/user/` and `effective/service/{svc}/instances`) and
the kind (`desired/` and `effective/service/{svc}/stateful`, `desired/.../placement_mode`), as far as the configuration has them. That
is at most 7 operations, against a limit of 128.
- The user intent belongs in it: the intent resolver turns it into the effective count of a declared service.
- The declaration belongs in it: after a deletion an old intent can still be stored, and the declaration alone would revive it.
- Because a reconcile reads one revision, it sees either none of these facts or all of them, with everything stored before them.

Alternatives:
- **One transaction for the whole apply or service:** a transaction holds at most 128 operations, and a service can have more.
- **A new "ready" fact that every controller must check:** also correct, but every controller, and every service stored by an earlier
  version, would need it. The declaration and the counts already are what the controllers act on.
- **The instance controller also reads `desired/.../stateful`:** that fact can be missing at the same moment, so the race stays.

### D3: The intent resolver writes a per-node service's count and placement mode together
It writes both today, as two separate changes, so the instance controller can see the count without the mode. They become one group,
which the runner commits in one transaction.

### D2: Existing random IDs are kept
No automatic replacement, following the M339 rule that an ordinary upgrade must not recreate containers.

## Store keys and writers
| Key | Other writers | Fencing |
|---|---|---|
| `desired/service/{svc}`, `desired/service/{svc}/instances`, `intent/user/service/{svc}/instances` | `cca scale` (one transaction) | unchanged |
| `effective/service/{svc}/instances` | intent resolver | unchanged: it corrects the count on its next cycle |

The set of facts stays the same. The intent resolver writes the same number of changes, two of them now in one group per per-node service.

## Failure cases
| Case | Result |
|---|---|
| The store fails halfway through a first apply | The service is not declared or wants no instances, so nothing starts. The apply returns the error; the next one completes it. |
| Two applies of the same service at once | The activation facts come from one of them, never mixed; for the other facts the last write wins, as today. |
| The server stops during an apply | As the first case. |

## Risk
A component could rely on the declaration being stored first. Every reader of `desired/service/{svc}` is checked in task 2.1.

## Decision record
- **2026-12-24, user: implementation approved**, to start after the option G trial, the restored and verified deploy cluster, and the M293
  investigation. Requirement: "writing declaration facts last must provide a genuine activation boundary. A controller must never observe
  a service as ready to reconcile until all facts needed to construct its intended instances—including the stateful flag and instance
  count—are coherent. Prefer an atomic transaction where possible; otherwise use an explicit final activation fact and test every
  controller path that can create or recreate a service." And: "Do not change existing instance identities during ordinary upgrades."
- Following from it (main session, same day): D1 changed from ordered single writes to one transaction per service; D3 and the scenarios
  for updates and for both paths that write counts added.
