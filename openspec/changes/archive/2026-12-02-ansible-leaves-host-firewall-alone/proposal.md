# Proposal

## Why

Milestone **M291 — The Ansible Roles Open etcd and Other Ports in the Host Firewall** (bug, found 2026-12-01 by a
trial EGM review of the M286 proposal; verified in the code; next in the bugs-first queue).

The common role (`deploy/ansible/roles/common/tasks/main.yml:106-124`, run on every host) changes the host firewall:
- when `ufw.service` is running, it opens 4789/udp, 9770/tcp, **2379/tcp** and the gate ports to any source;
- on every host it sets the iptables FORWARD policy to ACCEPT.

This contradicts the user decision that CCattler manages no host firewall (2026-11-26, PKI_GRAPH.md:45) and what
setup.sh does since M286 (prints the commands, runs none). It opens the etcd client port wider than M279 ever
allowed, and it still misses 15353/udp and 53 from the cluster CIDR.

**User decision (2026-12-02, "do a"):** the roles stop changing the firewall, like setup.sh.

**Checked on both testbeds (2026-12-01/02):** the two tasks change nothing there today. In the last deploy run
(46715842480) and the last E2E run (46857414173), the ufw task was skipped (ufw inactive) and the FORWARD task
reported "ok" (already ACCEPT). Removing them breaks neither testbed.

## What Changes

- **The common role stops changing the host firewall:** the tasks "Allow VXLAN traffic through ufw" and "Set
  iptables FORWARD policy to ACCEPT for overlay routing" are removed.
- **The operator sees the commands to apply:** the controlplane role shows the output of setup.sh, which since M286
  prints the exact firewall commands for the active firewall from one port list. Today the role runs setup.sh
  without showing its output.
- **A test keeps it that way:** a Go test reads every Ansible file under `deploy/ansible/` and fails on a task that
  changes the host firewall (the ufw or firewalld modules or commands, or an iptables policy change). Clearing
  CCattler's own chains (`CCA_*`, the `cca` nftables table) and stale CNI chains stays allowed.
- **Spec `host-setup`:** a new requirement, "The Ansible roles never change the host firewall".
- **Docs:** deploy/DEPLOYMENT.md (the common role's list) says the roles change no firewall and points to the
  printed commands and the guide's port table.
- **Out of scope:**
  - an opt-in firewall variable (option b, not chosen);
  - the bare-metal and HA inventories beyond what the roles themselves do;
  - the 3 risky `| head` pipes in cluster_test.sh (recorded with M282).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `host-setup`: adds "The Ansible roles never change the host firewall".

## Impact

- `deploy/ansible/roles/common/tasks/main.yml`, `deploy/ansible/roles/controlplane/tasks/main.yml`, a new test in
  `integration/`, `deploy/DEPLOYMENT.md`.
- No product code changes.
- **Operators of existing Ansible clusters:** the rules already added stay; nothing is removed from a running host.
  A new host with ufw active needs the printed commands applied.

## Proof

- **Test that fails first:** `TestAnsibleRolesNeverChangeHostFirewall` on today's roles (it names both tasks).
- **Static check:** the same test file checks that the controlplane role shows setup.sh's output.
- **Runs:** the next push E2E run (its deploy goes through the changed roles) and a full Deploy Testbed run.
- **Review:** `code-reviewer`, plus `security-audit` (firewall and etcd exposure). At most two rounds.
