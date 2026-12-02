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

- [ ] 2.1 `deploy/ansible/roles/common/tasks/main.yml`: remove "Allow VXLAN traffic through ufw" and "Set iptables
  FORWARD policy to ACCEPT for overlay routing" (D1). `deploy/ansible/roles/controlplane/tasks/main.yml`: register
  the setup.sh result and print its `stdout_lines` with `debug` when it ran (D2). 1.1 passes;
  `ansible-playbook --syntax-check` on the playbooks that use the roles passes.
- [ ] 2.2 deploy/DEPLOYMENT.md: the common role's step 5 drops "VXLAN firewall rules"; a note says the roles change
  no host firewall, the controlplane run shows setup.sh's printed commands, and the guide's port table lists every
  port.

## 3. Checks

- [ ] 3.1 `gofmt -l integration/` (empty), `golangci-lint run ./integration/...` (0 issues), `go test ./... -count=1`
  (ok), `openspec validate ansible-leaves-host-firewall-alone --strict` (valid).
- [ ] 3.2 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and
  `security-audit`. At most two rounds; the main session stops after each round and waits for the user's go. LOW
  findings are recorded, not fixed.
- [ ] 3.3 The first push E2E run after the change passes, with its deploy through the changed roles. Record the run ID.
- [ ] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M291 <version>`, archive the change (syncing the host-setup spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
