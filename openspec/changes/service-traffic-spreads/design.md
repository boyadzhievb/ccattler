# Design

## Context

Every second and after each change the agent calls `ReconcileVIPDataPlane` (`agent/dataplane.go`). nftables replaces the
whole table `cca`; iptables flushes and refills each service's chain. `numgen inc` and `statistic --mode nth` keep their
count inside the rule, so each pass starts it at 0. eBPF uses `bpf_get_prandom_u32() % count`
(`network/ebpf/cca_helpers.h:58`) and is not affected. Flow: the data plane part of `design/runtime-invariant-flows.md`;
its order does not change, only the text of a rule.

## Decisions

**D1. Choose at random.** nftables: `numgen random mod N`. iptables: `--mode random --probability 1/remaining` for each
instance but the last, which takes the rest; with N instances each gets 1/N. The probability is written with ten
decimals; the kernel keeps 31 bits. Nothing is kept between passes, so passes cannot disturb it, and all three data
planes behave alike.

NAT rules see only the first packet of a connection; connection tracking applies the same translation to all its other
packets and to the answers. So the choice is per connection, not per packet, and rewriting rules does not move one. For
UDP a "connection" is the tracked pair of addresses and ports, as today.

For a source-ip sticky gate only a client's *first* choice changes, on iptables; after that it is remembered as today.
nftables picks a sticky client's instance by a hash of its address and keeps no counter, so it does not change.

**D2. Rejected: write the rules only when they changed.** The counter would still start again at each change of any
service (nftables has one table for all), so busy clusters would keep the fault. It would also stop the repair of rules
removed by something else, which today takes one second.

**D3. Rejected: keep the counter outside the rule or restore it.** More state to keep correct, for strict turns that
eBPF does not give either.

**D4. The E2E check asks more often, not longer** (user decision 2026-12-27: up to five distinct connections, one
shared 15-second deadline). One round makes up to five new connections to the service address and stops at the first
answer from the other node, or at the first connection without any answer. All rounds share the one deadline, counted
from the agent's restart; an answer that comes after it is a failure, also when its round began before it. With two
instances one round misses by chance in 1 of 32 cases, and several rounds fit. The same holds while the init step runs.

Five connections in a row are spread by a counter too, so the timed part alone would pass with the old fault. "Keep the
check capable of detecting the original failure" (user, same day): after the timed answers the check therefore makes 12
single connections, each more than one agent pass (1 s) after the one before, and at least two instances must answer.
The old rules fail this every time; a random choice between two instances fails it by chance in 1 of 2,048 runs. It is
an addition: nothing timed depends on it. Recorded by the main session as following from the user's requirement.

On failure it prints the node's rules (`nft list table ip cca`, or the `CCA` chains of `iptables-save -t nat`) and which
instance answered each request. Run 52145267728 had neither, so its cause is strongly supported, not directly proven.

**D5. The tests use real containers' conditions.** Instances are processes in their own network namespaces, joined to
the "node" by veth pairs, one of them behind a second namespace that stands for another node. Where namespaces are not
allowed these tests are skipped with a message; `TestServiceRulesChooseAtRandom` always runs.

**D6. iptables replaces a chain in one step** (user decision 2026-12-27, after review round 1, finding S1: "replacing
each iptables chain atomically"). Each service and gate chain is written with one `iptables-restore --noflush` that
names the chain and all its rules; the kernel takes all of it or nothing. No chain is ever emptied first. The jump to a
new chain is added after the chain is complete, and a chain that is no longer wanted loses its jump before its rules.
Because the new rules hold the `xt_recent` lists before the old ones let go, the remembered clients stay. If the
replacement fails, the old rules stay in force, the pass fails and says so (M372), and the other chains are still written.

Now that the lists live on, they must mean the same instance on every pass: a list is named after the gate **and the
instance's address and port**, not after its position. Adding or removing an instance then moves no client whose own
instance is still there; a client of a removed instance chooses anew. (Main session, from the user's "existing
sticky-client mappings survive replacement".) What the lists do today stays: a client is remembered for 30 minutes from
its first connection, and the kernel module limits the clients per list; both are documented, not changed.

This also closes the gap between emptying and refilling (task 3.2).

**D7. Accepted exception: two copies of `runInPrivateNetwork`** (user decision 2026-12-27). About 17 equal lines in the
tests of `network` and `agent` stay. No shared package only for them.

## Failure cases

- `statistic` or `numgen` missing in the kernel: both were needed before, with the same modules; the pass fails and is
  reported as today (M372).
- An instance disappears: it leaves the rules at the next pass, as today. A connection made in between can fail, as today.
- iptables emptied a service's chain and filled it again: measured in task 3.2 (about 3% of connections under load
  failed), fixed by D6.
- `iptables-restore` fails or is missing: it comes with the same package as `iptables`; the pass fails, the old rules stay.
- The same instance several times in a row: expected with a random choice.

## Store

No key is read or written differently.

## Risks

- [Tests with random results can fail by chance] The bounds 55 to 145 of 300 are 5.5 standard deviations from 100,
  about one false failure in several million runs.
- [Someone relies on strict turns] Not promised for eBPF; the upgrade page says it.
