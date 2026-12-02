# Tasks

Milestone M291. See proposal.md; requirement in specs/host-setup/spec.md; decisions in design.md.
Each ticked task records its evidence (command and result, commit, or run ID) under its checkbox.

## 1. Tests that fail first

- [x] 1.1 Add `TestAnsibleRolesNeverChangeHostFirewall` and `TestControlplaneRoleShowsSetupScriptOutput` in
  `integration/` (design.md D3). Commit them alone and record both **failing** on today's roles
  (`go test ./integration/ -run 'TestAnsibleRoles|TestControlplaneRole' -count=1`).
  - Added in `integration/ansible_firewall_test.go`, with `TestAnsibleFirewallGuardFindsNestedTasks` (in-memory
    file: block/rescue/always and play pre_tasks/tasks are found; CCA_*/CNI-* chain clean-up, `nft delete table ip
    cca` and `firewall-cmd --state` pass). Red on today's roles (2026-12-02), `FAIL`, the only hits:
    `roles/common/tasks/main.yml: task "Allow VXLAN traffic through ufw" uses the ufw module`;
    `... task "Set iptables FORWARD policy to ACCEPT for overlay routing" sets an iptables chain policy with the
    iptables module`; `roles/controlplane/tasks/main.yml: task "Run setup script" does not register its result`.

## 2. Implementation

- [x] 2.1 `deploy/ansible/roles/common/tasks/main.yml`: remove "Allow VXLAN traffic through ufw" and "Set iptables
  FORWARD policy to ACCEPT for overlay routing" (D1). `deploy/ansible/roles/controlplane/tasks/main.yml`: register
  the setup.sh result and print its `stdout_lines` with `debug` when it ran (D2). 1.1 passes;
  `ansible-playbook --syntax-check` on the playbooks that use the roles passes.
  - Both tasks removed (a comment points to setup.sh's printed commands). "Run setup script" registers
    `setup_script_run`; "Show setup script output (firewall commands to apply)" runs `debug: var:
    setup_script_run.stdout_lines` with `when: setup_script_run is changed` (skipped when the `creates:` guard
    skips setup.sh). `go test ./integration/ -run 'TestAnsible|TestControlplaneRole' -count=1 -v`: all 3 PASS.
    `ansible-playbook -i localhost, --syntax-check` on site.yml, ha-deploy.yml, demo-deploy.yml, test-deploy.yml,
    baremetal-deploy.yml, rotate-root-key.yml and baremetal-reset.yml: rc=0 each (only "could not match host
    pattern" warnings from the localhost inventory).
- [x] 2.2 deploy/DEPLOYMENT.md: the common role's step 5 drops "VXLAN firewall rules"; a note says the roles change
  no host firewall, the controlplane run shows setup.sh's printed commands, and the guide's port table lists every
  port.
  - Step 5 now "Enables IP forwarding and `br_netfilter`"; the note after the common list says the roles change no
    host firewall (only CCA_*/`cca` table/CNI-* clean-up), the controlplane run shows setup.sh's commands, links
    website/installation.md#ports-and-firewalling, and has the upgrade note (D: Migration Plan).

## 3. Checks

- [x] 3.1 `gofmt -l integration/` (empty), `golangci-lint run ./integration/...` (0 issues), `go test ./... -count=1`
  (ok), `openspec validate ansible-leaves-host-firewall-alone --strict` (valid).
  - 2026-12-02 on the 2.1/2.2 tree: gofmt empty; golangci-lint `0 issues.`; `go test ./... -count=1` every package
    ok, no FAIL; openspec validate: "Change 'ansible-leaves-host-firewall-alone' is valid".
- [ ] 3.2 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and
  `security-audit`. At most two rounds; the main session stops after each round and waits for the user's go. LOW
  findings are recorded, not fixed.
- [ ] 3.3 The first push E2E run after the change passes, with its deploy through the changed roles. Record the run ID.
- [ ] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.

## Review notes

- 2026-12-02, Codex stop-time check, recorded only (stop-hook findings never trigger work): the ha-controlplane
  role (deploy/ansible/roles/ha-controlplane/tasks/main.yml:30) also runs setup.sh without showing its output.

## Workflow follow-up

- Release with `scripts/release.sh M291 <version>`, archive the change (syncing the host-setup spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
