# Design

## Context

See proposal.md (Why). The two tasks are in `deploy/ansible/roles/common/tasks/main.yml:106-124`. The controlplane
role runs `/tmp/cca-init/setup.sh` with `command:` and no `register`, so its printed firewall commands
(`buildSetupScriptFirewallStep`, M286) never reach the operator. No flow in design/runtime-invariant-flows.md, no
store key and no product code is involved. The other firewall-related commands in the roles clear CCattler's own
state: `CCA_*` iptables chains and the `cca` nftables table (cleanup role, baremetal-reset.yml), and stale `CNI-*`
chains (common role).

## Decisions

### D1: Remove the two tasks, add nothing in their place

The ufw task and the FORWARD-policy task go. No variable brings them back (option b was not chosen).

- **Why the testbeds don't need them:** ufw is inactive on the deploy and E2E VMs, and FORWARD is already ACCEPT
  (runs 46715842480 and 46857414173: the ufw task skipped, the FORWARD task "ok").
- **Hosts that need forwarding:** they get it from the operator, through the commands setup.sh prints (M286 D5/D6:
  `ufw route allow in on cca0` on ufw hosts).

Alternative: keep the FORWARD task only. Rejected: it changes the host firewall for every source, which is exactly
what the user decision excludes.

### D2: Show setup.sh's output

The "Run setup script" task registers its result, and a following `debug` task prints `stdout_lines`. That task
runs only when setup.sh ran (`creates:` guard), so a rerun stays quiet.

### D3: A Go test guards the roles

`TestAnsibleRolesNeverChangeHostFirewall` (integration/) parses every `*.yml` under `deploy/ansible/` with
`gopkg.in/yaml.v3`. It fails on a task that:
- uses a ufw or firewalld module (`ufw`, `community.general.ufw`, `firewalld`, `ansible.posix.firewalld`);
- uses the `iptables` module with `policy:`;
- runs `ufw `, `firewall-cmd ` (anything but `--state`), or `iptables … -P` in `command:` or `shell:`.

Flushing or deleting chains named `CCA_*` or `CNI-*`, and deleting the `cca` nftables table, stay allowed. Each
problem names the file and the task. `TestControlplaneRoleShowsSetupScriptOutput` checks that the setup.sh task
registers its result and that a `debug` task prints it.

## Failure cases

| Case | What happens |
|---|---|
| A host with ufw active and nothing opened | the cluster can't reach its ports until the operator applies the rules; for the control-plane host, setup.sh's output in the Ansible run lists them; workers follow the guide's worker rules (website/installation.md, "2. Worker hosts") |
| A host where something set FORWARD to DROP | container traffic between nodes stops until the operator adds the printed forwarding rule |
| An existing cluster deployed before M291 | its earlier rules stay; nothing is removed |
| Someone adds a firewall task again | `TestAnsibleRolesNeverChangeHostFirewall` fails in `go test ./...` |

## Migration Plan

None on running hosts. The upgrade note in deploy/DEPLOYMENT.md says the roles no longer open ports.

## Decisions recorded during apply

- **2026-12-02, user go ("yes") on review round 1's CR-M1 (docs for workers), CR-M2 and SA-M1.**
  - CR-M2: the guard (D3) also catches ufw and firewall-cmd called by path (`/usr/sbin/ufw`,
    `/usr/bin/firewall-cmd`), inside quotes (`sh -c "ufw …"`) and in the argv form.
  - SA-M1: deploy/DEPLOYMENT.md's upgrade note names the `ufw allow` rules earlier releases added from any source
    (4789/udp, 9770/tcp, 2379/tcp, the gate HTTP port, 443/tcp) and tells the operator to remove them and apply
    setup.sh's printed commands instead.
  - CR-M1: the failure table's first row now covers the control-plane host only; workers do not run setup.sh and
    follow the guide's worker rules (website/installation.md, "2. Worker hosts"), which DEPLOYMENT.md points to.
  - The ha-controlplane role still runs setup.sh without showing its output: recorded, not fixed (the user's
    decision keeps HA out of scope).
- **2026-12-02, user go ("go") on review round 2's CR-R2-M1:** the failure table's first row is reworded to match
  the record above: setup.sh's output covers the control-plane host, and workers follow the guide.
