# Proposal

## Why

Milestone **M286 — setup.sh Stops Editing the Host Firewall** (bug, found after the M280 release, 2026-11-26;
milestone by user decision; first in the bugs-first order decided 2026-11-30).

When firewalld or ufw is active, the `setup.sh` that `cca init` writes changes the host firewall itself
(`buildSetupScriptFirewallStep`, cmd/cca/command_init.go:733-765). It opens 4789/udp, 9770/tcp and 2379/tcp (from
the `--etcd-client-cidr` networks only), adds ufw route rules on `cca-vxlan0`, and adds firewalld masquerade.

- **Bug:** it never opens 15353/udp, the cluster DNS port that worker agents query on the control plane. On a
  multi-node cluster whose control plane runs firewalld or ufw, worker DNS fails.
- **Design problem:** the product edits the operator's firewall. Since M280 dropped the peer firewall, the user's
  direction is that firewalling is the operator's job.

**This supersedes M279's behaviour.** M279 (v1.98.0-beta, host-setup spec, decision S2 of 2026-11-24) made setup.sh
open 2379 only to the named networks. That was right for a script that edits the firewall. This change takes
editing away altogether. The spec and the guide say so explicitly instead of quietly rewriting what M279 did.

**How others do it:**
- **Kubernetes (kubeadm):** never touches the firewall. Its preflight warns when firewalld is active and the docs
  list the required ports.
- **Consul and Vault:** both publish a port table and leave the firewall to the operator.
- **Docker:** the counter-example. It writes its own iptables chains and a firewalld zone, and its clashes with
  ufw are a long-known problem.

This change follows kubeadm and Consul.

## What Changes

- **setup.sh changes no firewall state.** It still detects firewalld or ufw with read-only calls
  (`firewall-cmd --state`, `ufw status`). When one is active, it prints the exact commands for that firewall and
  runs none of them. When none is active, it prints one line pointing to the guide's port table.
- **The printed commands cover every port a `cca init` cluster uses:**
  - 2379/tcp: only from the `--etcd-client-cidr` networks, or with a `<your node network>` placeholder and the flag
    named, as today.
  - 9770/tcp.
  - 15353/udp: the bug.
  - 4789/udp.
  - The forwarding rules setup.sh runs today: ufw route rules on `cca-vxlan0`, and firewalld masquerade. Each is
    labelled with what needs it.
  - Ports setup.sh doesn't configure (2380 for multi-member etcd, the gate proxy's 80 and 443) are not printed.
    The guide's table still lists them.
- **First, verify what a host really needs.** On Rocky 9 with firewalld and Debian 13 with ufw, check whether a
  *single* host needs the forwarding or masquerade rules for container egress, a service VIP, DNS and a gate. Use
  the new script, with the firewall active and nothing opened. The result decides each rule's label: "needed on
  every host" or "needed only with several nodes". It is recorded in design.md, and the guide says the same. The
  rules are printed either way and never run.
- **One port list.** A Go table in `cmd/cca` produces the printed commands. A test checks that it matches the
  guide's "Ports and firewalling" table (website/installation.md) row for row: port, protocol and service.
- **`--etcd-client-cidr` stays.** It now fills in the printed 2379 rule, and its validation is unchanged: it still
  refuses networks that cover every address and still warns on wide or public ones.
- **Existing hosts:** rerunning setup.sh removes nothing. Rules an older setup.sh added stay until the operator
  removes them, and the guide's upgrade note says so.
- **Docs:** update every place that says setup.sh opens ports:
  - in the guide (website/installation.md): the RHEL section (:197-199), "Ports and firewalling" (:337-352),
    adding workers (:382-386) and the worker etcd note (:422-429);
  - `design/cli-reference.md:19`;
  - the `--etcd-client-cidr` help text.

Out of scope:
- CCattler's own nftables rules for its data plane (VIP DNAT, policy). They belong to the product, not the host
  firewall.
- Restricting 2380 (M181).
- Removing rules an older setup.sh added.
- The Ansible roles and the HA set, which don't touch the host firewall (verified: no `firewall-cmd` or `ufw` in
  them).
- A firewall preflight in `cca agent` or `cca server`.

## Capabilities

### New Capabilities
- (none)

### Modified Capabilities
- `host-setup`:
  - setup.sh never changes the host firewall, and prints the commands for every port in one port list (new
    requirements).
  - The etcd-client-port requirement is renamed and changed from "opens" to "prints". Its network validation
    scenarios stay.

## Impact

- **Code:** cmd/cca/command_init.go (firewall step, port table, flag help).
- **Tests:** cmd/cca/setup_script_etcd_test.go (existing firewall tests rewritten for printing; new tests).
- **Docs:** website/installation.md and design/cli-reference.md.
- **Upgrade note:** setup.sh no longer opens ports. A fresh host with firewalld or ufw active needs the printed
  commands. That includes single hosts, if the verification step shows they need a forwarding rule.

## Proof

- **Tests, recorded failing first on the current code:**
  - setup.sh makes no state-changing `firewall-cmd` or `ufw` call (firewalld, ufw and no-firewall cases, with fake
    tools that log every call);
  - the printed commands include 15353/udp and every other port in the list;
  - the port list matches the guide's table;
  - the existing etcd-network tests, which now read the printed rules.
- **By hand on the test hosts:**
  - **Hosts:** Rocky 9.8 with firewalld (192.168.100.108) and Debian 13 with ufw (192.168.100.103). The user
    approves each host's reset or revert first.
  - **No firewall change:** the firewall's rule listing is identical before and after setup.sh.
  - **Single-host verification:** the result of the check described under What Changes.
  - **The bug itself:** a two-node check. Use the .108 control plane with firewalld and only the printed
    commands applied, and the .103 host as a worker. The worker's DNS must resolve a service.
- **Reviews:** `code-reviewer` (correctness and patterns), plus `security-audit`, because the etcd and API ports'
  exposure is now in the operator's hands. At most two rounds, with a stop after each.
- **Closing run:** a full Deploy Testbed run that passes (job summary `full run`).
