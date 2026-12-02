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
- [x] 3.2 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and
  `security-audit`. At most two rounds; the main session stops after each round and waits for the user's go. LOW
  findings are recorded, not fixed.

  Round 1 (2026-12-02, on a63ffa1). code-reviewer: **CHANGES REQUESTED**. security-audit: **PASS**. Stopped for
  the user's go.
  - Red confirmed on 122040c (exported with `git archive`): both tests fail and name the two tasks and the missing
    register. Mutations caught: the ufw FQCN in a block, `iptables -P`, `firewall-cmd --add-port`, firewalld, ufw in
    handlers. The allowed clean-up passes.
  - D2 was checked in a real local playbook: the output is shown on the first run, and the task is skipped on a
    rerun. Syntax check rc=0. Patterns clean. Nothing in workflows, test/e2e or Go relies on FORWARD ACCEPT or
    ufw.
  - security-audit: no host-firewall change is left under deploy/ansible/. setup.sh's stdout leaks no key, token
    or PKI path; it was checked on a generated script.
  - **CR-M1 = SA-M2 (MEDIUM), checked.** Only the single-controlplane role shows setup.sh's output:
    - the HA control-plane role runs setup.sh at roles/ha-controlplane/tasks/main.yml:31 and :189 with no
      register;
    - workers never run setup.sh, and it reads only its own host's firewall;
    - DEPLOYMENT.md's "a new host with ufw active needs the printed commands applied", and design.md's first
      failure row, overclaim for workers.
  - **CR-M2 (MEDIUM), checked.** The guard's command patterns (integration/ansible_firewall_test.go:50, :53) allow
    only whitespace or `;&|(` before the command. They miss `/usr/sbin/ufw`, `/usr/bin/firewall-cmd`,
    `sh -c "ufw …"`, and the argv form (`fmt.Sprint` gives `[ufw …`).
  - **SA-M1 (MEDIUM), checked.** DEPLOYMENT.md's upgrade note (:139-140) says earlier rules "stay" but doesn't name
    them. On upgraded ufw hosts, `ufw allow 2379/tcp` from any source stays open: the exposure M291 removes.
  - **Rejected Codex claims** (by the code-reviewer):
    - "setup.sh doesn't print `ufw route allow in on cca0`": it does, cmd/cca/setup_script_firewall.go:151-153;
    - "`/sbin/iptables -P` evades": the `\b` matches.
  - **LOW, recorded and not fixed:**
    - CR-L1 = SA-L2: the guard is narrower than "no host firewall state". It misses iptables ACCEPT rules or the
      module with `jump:`, `nft add rule`, stopping firewalld, `raw:`, `ansible.legacy.*`, `action:`, and `*.yaml`
      or templates.
    - CR-L2: an inverted `when:` on the debug task passes the test.
    - SA-L1: the note should say that the old FORWARD ACCEPT was never saved; at a reboot it is gone.
  - **Out of scope, a separate bug (security-audit, checked):** roles/worker/tasks/main.yml:20-37 registers the
    join token without `no_log` and passes it to `cca join` as an argument. It shows in `-v` runs and in the
    worker's process list.
  - **Fixed after round 1** (user go 2026-12-02; design.md "Decisions recorded during apply"):
    - CR-M2: `integration/ansible_firewall_test.go` lets a quote or a path come before `ufw`/`firewall-cmd`
      (`commandStartPattern`), stops the firewall-cmd argument at a quote, and joins argv elements with spaces.
      New `TestAnsibleFirewallGuardCommandForms` (10 cases). Red on the old guard:
      `go test ./integration/ -run TestAnsibleFirewallGuardCommandForms -count=1` → FAIL in all 7 new forms
      (`/usr/sbin/ufw`, `./bin/ufw`, `/usr/bin/firewall-cmd --add-port`, `sh -c "ufw allow 2379"`,
      `bash -c 'firewall-cmd --add-port…'`, argv ufw, argv `/usr/bin/firewall-cmd`). The 3 allowed cases pass: quoted
      and argv `firewall-cmd --state`, CCA_*/CNI-*/`nft delete table ip cca`. After the fix, all 4 tests PASS, and
      the real tree passes `TestAnsibleRolesNeverChangeHostFirewall` (no new false positives).
    - SA-M1 and CR-M1 (docs): deploy/DEPLOYMENT.md says setup.sh's output covers only the control-plane host it ran
      on, and points workers to website/installation.md#_2-worker-hosts (53 from the cluster CIDR, 4789/udp,
      `ufw route allow in on cca0`). Its upgrade note names the old any-source `ufw allow` rules (4789/udp,
      9770/tcp, 2379/tcp, gate HTTP 8080 by default, 443/tcp) and says to remove them
      (`sudo ufw delete allow 2379/tcp`, likewise the others) and apply setup.sh's printed commands instead.
    - HA control-plane role gap: recorded, not fixed (user decision).
    - Checks: `gofmt -l integration/` empty; `golangci-lint run ./integration/...` 0 issues; `go test ./integration/
      -count=1` ok; `go test ./... -count=1` all ok; `openspec validate … --strict` valid.

  Round 2 (2026-12-02, on 2a28985, the last round). code-reviewer: **CHANGES REQUESTED** (one MEDIUM).
  security-audit: **PASS**. Stopped for the user's decision (a MEDIUM remains after round 2).
  - CR-M2, SA-M1 and the CR-M1 docs are confirmed fixed.
    - The mutations on a `git archive` export are caught.
    - The red run of the new test on e19c33b fails in the 7 new forms. The real roles give no false positives.
    - security-audit checked with ufw 0.36.2's own parser that `ufw delete allow 2379/tcp` removes the old
      commented rule.
    - The worker paragraph covers the full "needed on every host" set.
    - Codex found nothing.
  - **CR-R2-M1 (MEDIUM), checked.** design.md's apply record (:64-65) says "the failure table's first row now
    covers the control-plane host only", but the row (:47) was not changed (the rework's design.md diff only
    adds the record). The fix is one line: reword the row, or correct the record.
  - **LOW, recorded and not fixed:**
    - CR-R2-L1: DEPLOYMENT.md links `installation.md#_2-worker-hosts`, the site's slug. On GitHub the slug is
      `#2-worker-hosts`, so the anchor doesn't resolve there.
    - CR-R2-L2 = SA-R2-L3: the upgrade note says to delete the old rules and then apply setup.sh's commands. But
      setup.sh doesn't rerun on an update, workers never run it, and it prints no gate ports. Deleting first can
      cut traffic or gate clients; the new rules should go in before the old ones come out. The note also says
      443 where the role used `proxy_tls_port`.
    - CR-R2-L3 = SA-R2-L1: guard forms still missed: a backtick ``echo `ufw …` ``, `args: {argv: …}`, `ufw&&` and
      `ufw>`.
    - SA-R2-L2: false positives possible on `/etc/default/ufw`, `systemctl is-active ufw` and `test -x
      /usr/sbin/ufw`. None is in the tree.
  - CR-R2-M1 fixed after the user's go (2026-12-02, "go"), by the main session, as a docs-only change to the
    design: the failure table's first row now names setup.sh's output for the control-plane host and the guide
    for workers. Recorded in design.md. The review is closed after round 2, and the LOWs stay recorded.
- [x] 3.3 The first push E2E run after the change passes, with its deploy through the changed roles. Record the run ID.
  - Push run 46914753908 on 4b75709, attempt 2 (2026-12-02 16:24-16:28 UTC): **success**. "Run e2e cluster test"
    ran (about 4 min) and ended `All checks passed` / `TEST PASSED`; PLAY RECAP `failed=0 unreachable=0` on
    cca-lan-ctrl and both workers. The common role ran no ufw or FORWARD-policy task. "Run setup script" was
    `changed`, and "Show setup script output (firewall commands to apply)" printed setup.sh's lines, including
    "Host firewall (setup.sh changes no firewall rule)" and the 2379/tcp ufw/firewalld rules (D2 in a real run).
  - Attempt 1 failed as a testbed fault, before Ansible: `vmherd up` hit an SSH timeout on all three VMs. At
    13:01 on y510p, NetworkManager had reactivated `br1` (the .77 address fix), which detached the running VMs'
    `vnet1800`-`vnet1802`. Fixed on the host (`ip link set vnetN master br1`), then the failed job was rerun.
  - The other push checks on 4b75709 passed: Test 46914753925, CodeQL, Trivy, Pages.
- [x] 3.4 A full Deploy Testbed run on the final commit (job summary says `full run`). Record the run ID.
  - Deploy Testbed run 46932733808 (workflow_dispatch, 2026-12-02 17:18-17:29 UTC) on 4b75709, the last code
    commit (4f309c4 only records 3.3 here): **success**, a full run. The summary step resolved `RUN_KIND: full`,
    workloads airflow,whoami,whoami-multiport,gate-tls, `SKIP_CHECKS` empty (none), adversarial replay on with
    all cases, deploy and replay outcomes `success`. The deploy step ended `All checks passed` / `TEST PASSED`,
    with PLAY RECAP `failed=0 unreachable=0` on cca-deploy-ctrl and both workers. The common role ran no ufw or
    FORWARD-policy task, and the controlplane role ran "Show setup script output". Replay: `32 passed, 0 failed,
    0 skipped`.

## Review notes

- 2026-12-02, Codex stop-time check, recorded only (stop-hook findings never trigger work): the ha-controlplane
  role (deploy/ansible/roles/ha-controlplane/tasks/main.yml:30) also runs setup.sh without showing its output.

## Workflow follow-up

- Release with `scripts/release.sh M291 <version>`, archive the change (syncing the host-setup spec, then
  `openspec validate --specs --strict`), and move the milestone's checklist and row to milestones-archive.md.
