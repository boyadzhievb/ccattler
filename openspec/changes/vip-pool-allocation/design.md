# Design: service address pool (M213)

## Context

`NetworkController` is the only writer of `network/vip/service/{svc}` and its `/port`. Agents program every address
found there; DNS answers from the same key. Flow: service address allocation in `design/networking.md`, Layer 2.

## Decisions

**D1. The pool is the CIDR itself.** A `netip.Prefix`; usable means inside it, neither network nor broadcast address.
The parsed pool is given to the controller, so an invalid flag cannot reach it: the commands refuse it at the start.

**D2. The state is the facts.** Used addresses are read from the facts in each run; there is no counter or bitmap that
could disagree with them. The address of a service being deleted still counts as used in the run that removes it, so it
is assigned at the earliest after the removal is stored.

**D3. Next after the highest, then the lowest free.** Clients may know a released address for as long as DNS answers are
cached (30 s, on the server's answer and in the node's cache). Taking the lowest free address at once would send them to
another service more often than necessary. As today, the highest address is used again at once when its service is
deleted; in a nearly full pool so is any other. A stored waiting time would close that; it is not part of this change.
The milestone's first note said "lowest free"; this keeps its bound and its reuse.

**D4. A full pool is a fact.** `network/vip/unassigned/service/{svc}` holds the reason with the pool. Outside
`network/vip/service/`, so no agent or DNS server takes it for an address, also older ones. Written by this controller
only, in its existing write domain, and attributed to the service's owner like the address.

**D5. Existing addresses stay** (user, 2026-12-27), also outside the current pool, and also a `.255` given by an earlier
release, which works on a `/32` interface address. Only a value that is not an IPv4 address is replaced: it never worked
on any machine, and with M372 it would hold all init steps. This is not silent (warning), and it concerns a service's
address, never an instance's.

## Failure cases

| Case | Behaviour |
|---|---|
| Pool full | reason stored, others unaffected, tried again on every run |
| Impossible stored value, pool full | value removed, reason stored |
| Server stops between removal and assignment | next run sees a free address |
| Store write refused | nothing changed, next run computes again |
| Two leaders for a moment | see Fences |

## Fences

One leader runs the controllers, and the runner's guards apply. The implementation checks and records whether two
servers could assign one address to two services during a change of leader; if yes, that is reported, not worked around.

## Change budget

Per service at most address, port and removal of the reason (3), as one group; the runner takes whole groups up to 60
changes per cycle and continues in the next.

## Rollback

An earlier release ignores the reason facts and keeps the addresses; it allocates without a bound again.
