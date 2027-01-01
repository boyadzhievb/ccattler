# Design

## Context

See proposal.md for the problem. What shapes the solution:

- The bridge plugin (v1.9.1, `ipMasq`) writes per container: a jump from `POSTROUTING` for the container's address to a chain that accepts the subnet and masquerades everything but `224.0.0.0/4`. It uses `iptables`
  unless that is unusable and nftables is usable (`SetupIPMasqForNetworks`).
- CCattler's own masquerade rules cover only connections that a service address redirected (`ct status dnat`).
- The network pass runs at the agent's start and then every second, independent of the reconciliation cycle: `Agent.executeNetworkPass`.
- A node has one container subnet: its /24 with VXLAN, else the cluster range. The plugin gets the same value, and it does not change while the agent runs.
- `iptables` exists in two variants. `iptables-nft` keeps its rules in nf_tables, as `nft` does; `iptables-legacy` has tables of its own.

**Tried for this proposal** (2026-12-30, private namespaces, iptables 1.8.11, nftables 1.1.3): the rules of D1 with nft, iptables-nft and iptables-legacy. In all three the outside machine saw the node's address, the
other node saw the tunnel address and the same node saw the container's. Also: the iptables forms work beside an nftables nat chain; a dormant nftables table does nothing; `nft flush ruleset` empties iptables-nft
and leaves iptables-legacy alone; an nftables table can be replaced in one transaction. Not tried: multicast, and connections during a replacement.

## Goals / Non-Goals

**Goals:** one mechanism for all data planes; no memory needed between agent processes; no knowledge of the plugin's rule format needed to repair.

**Non-Goals:** ordering our rule before other people's rules; a general firewall abstraction for the data planes.

Flows altered in `design/runtime-invariant-flows.md`: section 7, "Network IP Allocation and Endpoint Chain" (the order of one network pass) and Flow 41 (the order of an orderly stop).

## Decisions

### D1. The rule: matching, exclusions, order

For the node's container subnets *P1…Pn* (today *n* = 1): source in *Pi*, destination in none of *P1…Pn* and not in `224.0.0.0/4` → masquerade.

With `iptables`, table `nat`:

```
-A POSTROUTING -j CCA_EGRESS
-A CCA_EGRESS -d P1 -j RETURN            one for each subnet
-A CCA_EGRESS -d 224.0.0.0/4 -j RETURN
-A CCA_EGRESS -s P1 -j MASQUERADE        one for each subnet
```

With `nft`:

```
table ip cca_egress {
  chain postrouting {
    type nat hook postrouting priority srcnat; policy accept;
    ip saddr P1 ip daddr != { P1, 224.0.0.0/4 } masquerade      one for each subnet, all of them excluded in each
  }
}
```

- **All exclusions come before the first masquerade**, so traffic between two subnets of one node keeps its source.
- **`RETURN`, not `ACCEPT`:** for excluded traffic the later rules still decide, for example the data plane's one for service connections. The plugin's `ACCEPT` ends the table there; we don't imitate that.
- **Order relative to others does not matter.** For traffic that leaves, whichever masquerade comes first gives the same address. For excluded traffic ours does nothing. So the jump is appended, never inserted.
- **The address is the kernel's choice** (`MASQUERADE`, no fixed address): the tunnel address towards other nodes (M375), the outgoing card's address otherwise.
- **Several subnets** are sorted and free of duplicates, so the same input gives the same rules. A subnet that is not IPv4 is an error, never skipped silently.
- Same-node traffic passes this hook when `br_netfilter` is on, which our setup turns on. So the exclusion is needed.

*Rejected:* restoring the plugin's rules (depends on its internal format, and a flush leaves no list of them); extending the data planes' rules (three implementations, and eBPF has no firewall pass).

### D2. What is ours

The chain `CCA_EGRESS` with the jumps to exactly it, and the nftables table `ip cca_egress`. The name is the only mark. Nothing is searched for by subnet or by content, so another program's rule for the same subnet is
never touched. In iptables the only jumps removed are those that consist of `-j CCA_EGRESS` alone; a jump with further conditions was written by somebody else, stays, and makes the pass report it.

The release of container addresses (M360) matches the plugin's whole comment and chain name, so it does not count ours. A test holds that.

### D3. Which firewall interface

The question is through which interface the containers' rules are written; the answer is the plugin's own choice, checked against what is there.

| `iptables` | `nft` | Our rule goes to |
|---|---|---|
| reads the `nat` table | any | `iptables`, in the variant this command is |
| not installed | works | `nft` |
| installed, fails | any | nowhere: reported |
| not installed | missing or fails | nowhere: reported |

- **The same command as the plugin's**, from the same `PATH`. So the variant is right without having to be guessed. The report names it (`iptables --version`).
- **This also works after a flush and a crash**, when no rule is left as evidence and the new agent remembers nothing.
- **Stricter than the plugin in row 3.** The plugin would go on to nftables. We cannot tell a lock or a missing right from a broken program, so we report.
- **Check against the evidence**, only before a write: are there rules for containers of the network `cca-net` in another place than the chosen one? Places: the plugin's nftables table, and the other iptables variant.
  If so, nothing is written, and the report names both. This ends when those containers are gone, for example at the next orderly agent restart.
- **Reading must not change anything.** The first call of `iptables-legacy` loads its kernel module and creates empty tables. So the legacy variant is asked only when `/proc/net/ip_tables_names` lists `nat`.
- **The data plane does not decide.** With the nftables data plane and a working `iptables` the containers' rules are in iptables; that is where ours goes.

*Rejected:* preferring `nft` when installed (excluded by the user, 2026-12-30); following the data plane (says nothing with eBPF, and can differ from the plugin); remembering the choice in a file (can be outdated, and
is not needed).

### D4. One pass

1. Choose the interface (D3, the reading below is the test).
2. Read our part. "Missing" and "cannot be read" are different answers, as in M373 D10. After a failed reading nothing is written.
3. Exactly as D1 wants it: done, nothing is written. For nftables this includes the hook, its priority and that the table is not dormant.
4. Otherwise check the evidence (D3), then replace our whole part in **one transaction**:
   - `iptables-restore --noflush`: declares `CCA_EGRESS`, which empties only that chain, fills it, deletes each surplus plain jump and adds one if there is none;
   - `nft -f -`: add, delete and create the table `ip cca_egress`.
5. Read again. Only what is then exactly right counts as success. A restoration is logged once.

Missing, duplicate, incomplete and outdated rules all take the same path, so there is no repair logic for each case. If something changes between 2 and 4, the transaction either fails as a whole or step 5 finds the
difference; the next pass repeats it.

One pass has a limit of 5 s, waiting for the iptables lock included. In the normal case it runs one command (`iptables`) or two (`nft`).

**Position: a loop of its own**, at once at the agent's start and then every second, beside the loop of the data plane and the tunnel (user, 2026-12-30, decision 7). It waits for neither: their store reads can hang while the store is
away, and on an iptables node they take 4 to 5 s with 47 service addresses (M380). They get no time limit and stay as they were. The order does not matter, because the kernel chooses the masquerade address for each new
connection; until the tunnel address is there, the tunnel does not work either. Both loops can use iptables at once; its lock keeps them apart.

**Which agents run it:** those whose runtime uses the bridge plugin (`containerd` and nerdctl). Simulator and process runtimes have no container subnet.

### D5. Interfaces that change

If `iptables` is installed or removed later, the interface chosen in D3 changes. The new place gets its rule first. Then our own part in the other place is removed, once per agent process and per change. Two correct rules
in two places do no harm in between.

### D6. Reporting

- **Log:** a warning when the reason changes, not on every pass, and one line when it is over.
- **Fact** `observed/node/{id}/container_egress` = `{"reason": …, "since": …}`, only while there is a problem. `cca describe node` shows it as "Container egress". Its form follows `network_leftovers` (M360).
- **It is not part of the readiness for setup steps (M372).** That gate waits for things a new container needs. The way out of a new container comes from the plugin, which refuses the start when it cannot write its rule. Holding all
  starts would turn a loss for the future into an outage now.

### D7. Orderly stop

After all stops have returned, and within the stop's total limit (M379), our part is removed if the runtime confirms that no container is left. The egress loop has ended by then, so nobody writes it again. A rule
that stays behind matches only the node's subnet, and the next agent corrects it.

## Failure cases

| Case | What happens |
|---|---|
| All rules flushed | Restored by the next complete pass |
| Flushed, agent dead | Restored by the first pass of the next agent; until then containers have no way out |
| Flush during our transaction | Step 5 or the next pass finds it |
| Lock held, tool fails, tool hangs | Nothing written, limit 5 s, reported, retried a second after the pass |
| Rule written but not found | Reported, retried |
| Interface unknown or contradicting | Nothing written, reported, checked on every pass |
| Somebody flushes all the time | Restored each time; each restoration is one log line |
| Store does not answer | The rule does not need it, and the loop does not wait for the data plane; the report is stored later |
| Data plane pass slow or hanging | The rule is restored all the same |
| Agent killed between write and report | The next agent's first pass writes or deletes the fact |
| Subnet not known yet | The agent waits before it starts (M360 D12); the old rule stays |
| Older agent after a rollback | The rule stays and does no harm, and is no longer restored |

## Store

| Key | Written by | Other writers | Fencing |
|---|---|---|---|
| `observed/node/{id}/container_egress` | this node's agent, egress loop only | none; removed with the node | through the agent's guarded writes (M267) |

At most one write per change of reason, and one at the agent's start. No controller reads it.

## Risks / Trade-offs

- **[A UDP exchange that began while the rule was missing can stay broken]** → The kernel decides the source address once per connection. A program that keeps sending from the same port keeps the wrong entry alive. TCP
  recovers with the next new connection. We don't delete kernel connection entries, since they may belong to others. Measured in task 3.2 and documented.
- **[Another program's rule before ours ends the table]** → Not covered, as for the shared rules (M373 D10). Our rule is then right and the traffic still fails.
- **[One or two more commands every second]** → Measured in task 3.2 with 47 service addresses. The listing of the `nat` table grows with the services on an iptables node.
- **[The plugin changes how it chooses]** → The version is pinned (1.9.1), and `TestEgressUsesThePluginsFirewall` compares our choice with the real plugin's where it is installed.
- **[A report where nothing is broken yet]** → Possible when `iptables` fails permanently. It is correct: after a flush such a node would not recover.

## Migration Plan

No order between nodes and no setting. The first pass of the new agent adds the rule. Rollback: install the older version; the rule can stay, or be removed with `nft delete table ip cca_egress`, or for iptables with
`iptables -t nat -D POSTROUTING -j CCA_EGRESS`, `-F CCA_EGRESS` and `-X CCA_EGRESS`. The Ansible roles already remove `CCA_*` chains and learn the nftables table.

## Decided by the user (2026-12-30)

1. One CCattler rule per container subnet of the node, reconciled in the network pass, independent of the data plane.
2. The plugin's rules stay and are not rewritten.
3. The source addresses stay as before the flush, for same-node traffic and multicast too.
4. An installed program does not decide the firewall interface; when it cannot be established, it is reported and nothing is repaired.
5. M379's Deploy Testbed run stays a separate gate.

6. Confirmed with the approval of the proposal: D3 (follow the plugin's choice, check it against the evidence), D6 (a failure does not hold up
   starts) and D7 (the rule goes last at an orderly stop).
7. After the implementation (2026-12-30): the egress check runs in a loop of its own every second. Replaces the position after the data plane in D4, with which a hanging store would have kept the rule
   from being restored. A limit of 30 s on the data plane and tunnel part was rejected: it would cut off every pass of an iptables node with several hundred services.
8. The test-only package `runtime/egresstest` is under the exception of `design/Anti-pattern.md`, held by its guard test.
9. After review round 1 (2026-12-31): F1, F2 and F3 are fixed in M376, F3 with the tests of M372, M373 and M375. F1 corrects D4: the xtables lock of iptables-legacy keeps two loops apart only when both wait for it, so the
   data plane's calls wait too (`-w 5`).
10. The rest of F2 (2026-12-31): M360's release also removes the instance's own rules from the iptables variant not in use. Without it an orderly restart brings an instance back under the same ID, its old rules in the other variant
   count as those of an existing container (D3), and after a full flush no egress rule is written. Conditions set by the user:
   - only rules of the exact instance and chain; no prefix match, no removal of other chains, no table flush;
   - M360's protection stays: nothing is removed while the container may run or its state is unknown;
   - the other variant's table must exist before it is asked; none is created, nothing unrelated is changed;
   - a failure there holds up neither the release nor a later start; it is logged with variant, instance, chain and cause, and can be tried again.

   How: the cleanup runs under the release's locks after the release itself was confirmed, with a time limit of its own. The rules left behind name their instance, so they are the record for the next try: a start under the ID looks
   again, also when nothing else is left to release. Not covered: rules of an instance that never comes back to this node. They count for nothing (F2) and are harmless.
   Specs: `container-network`, "A release also covers the iptables variant not in use".
11. After review round 2 (2026-12-31): R1, R2 and R3 are fixed in M376 and checked by the main session, without a third round. For decision 10 this means:
   - the variant not in use is read before the machine-wide locks are taken; the locks are taken for it only when rules of the instance were found and a record names it;
   - under the locks, record, absence, exact name and chain are checked again, by one helper that the release and the cleanup share;
   - when that variant does not answer in time, it is skipped for all instances for one minute, with a log entry, then asked again;
   - it never keeps the variant in use from being released. A start can lose at most the limit of one reading, 1 s (a healthy one takes 4 to 8 ms), and not again during that minute.
   The skipping is kept in the agent's memory: a new agent process asks once more.
   Known limit: rules that could not be removed while the instance was stopped stay until its next start or stop; while it runs, M360's protection forbids it, and the check of D3 refuses the node's own rule and reports it.
