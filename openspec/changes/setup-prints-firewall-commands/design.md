# Design

## Context

See proposal.md (Why). The firewall step is `buildSetupScriptFirewallStep` (cmd/cca/command_init.go:733-765), with
`buildSetupScriptEtcdPortClosedNote` (:785-806) for the no-network case. It is host setup and runs before any
CCattler process, so no flow in design/runtime-invariant-flows.md covers it, and none is added. It reads and writes
no store keys. No controller or agent output changes.

## Goals / Non-Goals

- Goal: setup.sh can't change firewall state by construction. Every firewall command it emits is inside a printed
  heredoc, and the tests run the generated script with fake tools that log every call.
- Non-goal: deciding the operator's policy. The printed commands are the minimum the cluster needs, scoped where
  CCattler knows the scope (2379 per `--etcd-client-cidr`).

## Decisions

### D1: Print, never run; detect with read-only calls

The script keeps today's detection (`ufw status`, `firewall-cmd --state`), because naming the active firewall
makes the printed commands exact. The commands are emitted in a quoted heredoc (`cat <<'FIREWALL_COMMANDS'`), so
the shell can't expand or run them.

Alternative: print a generic port list with no detection. Rejected, because the operator would have to translate
it, and the current printed etcd note already proves the exact form is useful.

### D2: One port list in Go, checked against the guide

The list lives in cmd/cca, next to the step that prints it. Each entry holds port, protocol, service, who reaches
it, and whether setup.sh prints it (2380 and the gate ports are listed but not printed). A test parses the guide's
"Ports and firewalling" table and compares both ways.

Alternative: generate the guide's table from Go. Rejected, because the guide is hand-written VitePress Markdown, a
generator is out of proportion for six rows, and the cross-check test catches drift just as well.
`TestDocCrossCheckCLICommandsExist` is the precedent.

### D3: The forwarding rules are labelled from evidence, never dropped on assumption

The ufw route rules on `cca-vxlan0` and firewalld masquerade are printed as today's script runs them. Task 1.1
records whether a single host needs them, and the result fixes each rule's label. If the verification shows that a
single host needs a rule the old script did not have (for example a rule for the container bridge), that rule is
added to the printed list and recorded here as a decision.

### D4: `--etcd-client-cidr` keeps its validation

The flag's refusals (every-address networks, unions that cover a family) and its wide-network warning stay. A
printed rule the operator copies is still a rule that opens etcd. The flag's help text changes from "allowed to
reach" to "for the printed etcd client rule".

## Failure cases

| Case | What happens |
|---|---|
| firewalld installed but not running | detected as inactive; prints the no-firewall note |
| ufw installed but inactive | detected as inactive; prints the no-firewall note |
| both active (unusual) | ufw is checked first, as today; the printed note names ufw. The guide says to manage one firewall |
| `firewall-cmd --state` hangs or fails | the `2>/dev/null` and `grep -q` checks treat it as inactive, as today; nothing is changed either way |
| operator never applies the printed commands on a multi-node cluster | workers can't reach 2379, 9770 or 15353 on the control plane: the agent logs connection errors and DNS fails. The guide's "Adding worker hosts" step names the commands |
| host configured by an older setup.sh | its rules stay; nothing is removed (upgrade note) |

## Decisions recorded during apply

- 2026-11-30, lead-developer, for the user to confirm: the guide's one gate row (`443/tcp, 80/tcp`) is matched
  port by port: the test splits a Port cell on `, ` and the list holds two entries with the same service. The test
  also compares the "Reachable from" column, because the list holds it (D2) and prints it as each rule's comment.
- 2026-11-30, lead-developer: without `--etcd-client-cidr`, the printed block names 2379 in a comment and the
  existing etcd note below it prints the firewalld and ufw placeholder commands (the "No networks given" scenario),
  so the placeholder rule is not printed twice.
- 2026-11-30, the user confirmed all three, with one condition on the third: no printed 2379 command may open the
  port beyond the given networks. It holds:
  - with `--etcd-client-cidr`, the only 2379 rules printed are scoped to exactly those networks
    (`TestSetupScriptPrintsEtcdClientRuleOnlyForGivenNetworks`, `TestSetupScriptEtcdRulesNeverCoverEveryAddress`);
  - without it, the main block prints no 2379 rule, and the note prints only `<your node network>`-scoped commands
    and names the flag (`TestSetupScriptLeavesEtcdClientPortClosedWithoutNetworks`).
  The user also placed the ufw detection fix (`'^Status: active'` instead of the substring `active`) in M286.
- 2026-11-30, lead-developer, for the user to confirm (D5 apply): the printed ufw 53 rules use the same form as the
  2379 rule, `ufw allow from <cluster CIDR> to any port 53 proto udp|tcp comment 'CCattler node DNS'`, not the
  tested `ufw allow proto udp from <cluster CIDR> to any port 53 ...`; ufw documents both orders as the same rule,
  and one form keeps one rule formatter. A `--cluster-cidr` that does not parse (cca init does not validate it) is
  printed as given with the `<ipv4 or ipv6>` family placeholder in the firewalld rule.

### D5: Rules added from the task 1.1 evidence (2026-11-30, the user approved: "yes")

The task 1.1 evidence is in tasks.md: Rocky 9.8 with firewalld and Debian 13 with ufw, single host, steps A–E.
- **New port-list entry, needed on every host with either firewall:** 53/udp and 53/tcp to the node, from the
  cluster CIDR, for the agent's DNS forwarder (`cca agent` listens on `<advertise address>:53`,
  cmd/cca/command_agent.go:236). Containers resolve names through it, and firewalld and ufw both reject it until
  it's opened. The printed rule's source is the cluster's `--cluster-cidr`, or the default `10.100.0.0/16`, never a
  literal. The guide's port table gets the matching row.
- **New ufw rule, needed on every host:** `ufw route allow in on cca0` and `ufw route allow out on cca0`. ufw's
  packaged forward policy is DROP, which blocks container egress and the VIP even on a single host. firewalld
  needs no equivalent, because forwarding worked there with nothing opened.
- **Labelled "not needed on a single host":** firewalld masquerade and the ufw route rules on `cca-vxlan0` (steps D
  and E). Whether several nodes need them is decided by task 3.2 (the two-node check). If they aren't needed there
  either, removing them is a further decision for the user.
- The spec's firewalld and ufw scenarios and the labelled-forwarding scenario are updated to match.

### D6: Only `ufw route allow in on cca0` is printed (2026-12-01, user decision "do a" on review finding SA-M1)

- **The finding:** security-audit SA-M1. `ufw route allow out on cca0` allows forwarding into containers from any
  source. CCattler filters nothing on forwarded container traffic, so any host routing the cluster CIDR through the
  node would reach every container port.
- **The evidence it isn't needed:** on the Debian ufw worker, with only `route allow in on cca0` (and with the
  `cca-vxlan0` rules), container egress, DNS and the VIP stayed OK for 3 rounds (tasks.md 3.3). Replies come back
  through ufw's RELATED,ESTABLISHED rule.
- **The change:**
  - The printed ufw rules on `cca0` become the `in` rule only, still labelled "needed on every host".
  - The guide says what that rule allows: forwarding from containers.
  - The `cca-vxlan0` pair is unchanged (its several-node need waits for M289).
- **The test:** `TestSetupScriptNeverChangesHostFirewall` stops expecting the `out` rule and asserts that it's
  absent. That changes an assertion by decision; it doesn't weaken it.
