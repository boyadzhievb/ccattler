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

**D4. The E2E check asks more often, not longer.** One attempt asks the service address up to five times and stops at
the first answer from the other node, or at the first request without any answer. With two instances one attempt misses
by chance in 1 of 32 cases, and several attempts fit in the unchanged 15 seconds. This makes the check about the
network again. It no longer detects this defect reliably, because five requests in a row are spread by a counter too;
that is what `TestConnectionsSpreadWhilePassesRun` is for, which fails on the old rules every time.

On failure it prints the node's rules (`nft list table ip cca`, or the `CCA` chains of `iptables-save -t nat`) and which
instance answered each request. Run 52145267728 had neither, so its cause is strongly supported, not directly proven.

**D5. The tests use real containers' conditions.** Instances are processes in their own network namespaces, joined to
the "node" by veth pairs, one of them behind a second namespace that stands for another node. Where namespaces are not
allowed these tests are skipped with a message; `TestServiceRulesChooseAtRandom` always runs.

## Failure cases

- `statistic` or `numgen` missing in the kernel: both were needed before, with the same modules; the pass fails and is
  reported as today (M372).
- An instance disappears: it leaves the rules at the next pass, as today. A connection made in between can fail, as today.
- iptables empties a service's chain and fills it again, which is not one step: a new connection in that moment may find
  no rule. Older, read in the code, **not measured**; task 3.2 measures it. If real, it is reported to the user, not
  fixed here.
- The same instance several times in a row: expected with a random choice.

## Store

No key is read or written differently.

## Risks

- [Tests with random results can fail by chance] The bounds 55 to 145 of 300 are 5.5 standard deviations from 100,
  about one false failure in several million runs.
- [Someone relies on strict turns] Not promised for eBPF; the upgrade page says it.
