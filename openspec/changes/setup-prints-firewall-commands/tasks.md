# Tasks

Milestone M286. See proposal.md; requirements in specs/host-setup/spec.md.

## 1. Verify first, then tests that fail

- [x] 1.1 Single-host verification (D3), by hand, with the user's OK for each host's revert or reset:
  - **Rocky 9.8 with firewalld** (192.168.100.108): a single-host cluster from `cca init` and setup.sh, with the
    firewall step removed and firewalld running with nothing opened;
  - **Debian 13 with ufw** (192.168.100.103): the same, with ufw active.
  On each, record container egress, a service VIP, cluster DNS and a gate, first with no forwarding rule and then
  with each one. Record the outcome in design.md as the labels for the printed rules.
  Progress, Rocky 9.8 + firewalld (2026-11-30, binary m286-7be4d51, single host `rocky`, cluster CIDR 10.100.0.0/16;
  scripts and logs in scratchpad m286/):
  - setup.sh printed the commands, and the firewalld listing before and after it is identical (`FIREWALL_UNCHANGED`).
  - A: nothing opened: `egress_ip=OK dns=FAIL egress_name=FAIL vip_ip=OK vip_name=FAIL`. Containers query the
    agent's DNS forwarder on the node address, port 53 (`192.168.100.108:53`, from `cca0`), and firewalld's
    public zone rejects it (`nslookup: write to '192.168.100.108': No route to host`).
  - B: exactly the printed commands (9770/tcp, 15353/udp, 4789/udp, masquerade, reload): the same, DNS still fails.
  - C: B plus 53/udp and 53/tcp from the cluster CIDR (rich rules): everything OK.
  - D: C without masquerade: everything OK. A single host does not need masquerade.
  - Gate (agent `--proxy-listen 192.168.100.108:8080` by drop-in, gate `web.m286.test`): 200 from the host;
    blocked from the LAN until the operator opens the gate port (the guide's gate row, not printed).
  Progress, Debian 13 + ufw (2026-11-30, same binary, single host `debian`, ufw enabled with OpenSSH allowed,
  `DEFAULT_FORWARD_POLICY="DROP"` as packaged):
  - The ufw rule listing before and after setup.sh is identical. Only the header line changed, from
    "disabled (routed)" to "deny (routed)": ufw prints "disabled" while kernel IP forwarding is off, and setup.sh
    turns it on (sysctl, as before M286). The forward policy stays DROP.
  - A: nothing opened: everything fails (`egress_ip`, `dns`, `egress_name`, `vip_ip` and `vip_name` all FAIL).
  - B: exactly the printed commands (9770/tcp, 15353/udp, 4789/udp, route in/out on `cca-vxlan0`): everything
    still fails.
  - C: B plus 53/udp and 53/tcp from the cluster CIDR: DNS OK, the rest still fails.
  - D: C plus `ufw route allow in on cca0` and `out on cca0`: everything OK.
  - E: D without the `cca-vxlan0` route rules: everything OK. A single host does not need them.
  - Found on the way, outside M286: a changed service `command` never reaches the running instance (the agent's
    config hash, agent/agent.go:1655, covers env, files, grants, connections, pull secret and secret generations,
    not the command); reported to the user.
- [x] 1.2 Write `TestSetupScriptNeverChangesHostFirewall` (firewalld, ufw and none subcases, with fake tools logging
  every call; asserts the only calls are `firewall-cmd --state` and `ufw status`, the printed ports include
  15353/udp, and the labels from 1.1). Record it failing on the current code.
  Result (D5 assertions, 2026-11-30): added 53/udp+tcp from the cluster CIDR, the ufw `cca0` route rules, each label
  pinned to its rules (multi-line match), and a `default cluster CIDR` subcase. Red on 4fc3a5e plus the guide's 53 row
  (`go test ./cmd/cca/ -run 'TestSetupScriptNeverChangesHostFirewall|TestClusterPortListMatchesInstallGuide'`):
  firewalld, ufw and default subcases `output lacks ... port port="53" ...`, `... # needed on every host:` and
  `... # not needed on a single host:`; `TestClusterPortListMatchesInstallGuide/guide`: `53/tcp`, `53/udp`: in the
  guide's table, not in the cluster port list. Green after the code change.
  Progress (2026-11-30): written without the label assertions (they wait for 1.1). Red on 74515df
  (`go test ./cmd/cca/ -run TestSetupScriptNeverChangesHostFirewall`): firewalld and ufw subcases list the
  state-changing calls (`firewall-cmd --permanent --add-port=4789/udp`, `ufw allow 9770/tcp ...`); `none` (both
  tools installed but inactive) too, because `grep -q 'active'` matched `Status: inactive`. Green after 2.1.
- [x] 1.3 Write `TestClusterPortListMatchesInstallGuide`, including the subcase with a modified table. Record it
  failing, since no port list exists yet.
  Result: cmd/cca/cluster_port_list_test.go; subcases `guide`, `modified table` (15353/udp row swapped for 1234/tcp,
  both named) and `printed by firewalld/ufw step`. Red on 74515df: build failed, `undefined: clusterPort`,
  `undefined: clusterPorts`. Green after 2.1.
- [x] 1.4 Rename `TestSetupScriptOpensEtcdClientPortOnlyToGivenNetworks` to
  `TestSetupScriptPrintsEtcdClientRuleOnlyForGivenNetworks` and make it assert printed rules and no state-changing
  calls. Point `TestSetupScriptEtcdRulesNeverCoverEveryAddress` at the printed rules. Record both failing on the
  current code.
  Result: red on 74515df: the renamed test's firewalld and ufw subcases list state-changing calls; the cover test
  reads only the `FIREWALL_COMMANDS` heredocs and failed `no 2379 rule found` in its 4 accepted subcases. Green
  after 2.1.

## 2. Implementation

- [x] 2.1 The cluster port list (D2), and a firewall step that detects firewalld or ufw and prints the commands in a
  quoted heredoc (D1). The no-firewall note points to the guide. The etcd rule comes from `--etcd-client-cidr` or
  the placeholder, as today. The flag help is updated (D4). 1.2–1.4 go green.
  Result: cmd/cca/setup_script_firewall.go (firewall step and etcd note moved out of command_init.go): `clusterPorts`
  (7 entries, the guide's gate row as 443/tcp and 80/tcp), a `hostFirewall` table (ufw, firewalld) with function
  values for the rule forms, one `cat <<'FIREWALL_COMMANDS'` per firewall; the no-firewall line points to
  https://ccattler.org/installation#ports-and-firewalling. Detection now `grep -q '^Status: active'` and
  `grep -qx running` (design's failure table: inactive is inactive). 1.2 (without labels), 1.3, 1.4 green.
- [x] 2.2 Docs:
  - website/installation.md: the RHEL section, "Ports and firewalling", "Adding worker hosts", the worker etcd note,
    and an upgrade note (older rules stay);
  - design/cli-reference.md:19.
  Each place states that M279's opening of ports is superseded.
  Result: website/installation.md: RHEL section (prints, runs none; single host needs 53 and ufw `cca0` routes),
  "Ports and firewalling" (prints, never runs; new 53/udp, 53/tcp row; which ports are printed and scoped how; the
  D5 labels; upgrade note: older rules stay), step 1 "Firewall" + "Adding worker hosts", worker note (control plane
  needs 2379/9770/15353 opened by hand; a firewalled worker needs 53, 4789, ufw `cca0` routes);
  design/cli-reference.md:19. Each names M286 superseding M279. Code: D5 rules (53 from the cluster CIDR,
  ufw `cca0` routes) and labels in cmd/cca/setup_script_firewall.go; `network.ContainerBridgeInterface` exported;
  `nodeDNSForwarderPort` shared with cmd/cca/command_agent.go.

## 3. Checks

- [x] 3.1 gofmt, golangci-lint, `go test ./cmd/cca/`, and the doc cross-check tests.
  Result (2026-11-30, after 2.2 and D5): `gofmt -l cmd/cca/ network/` empty; `golangci-lint run ./cmd/cca/...
  ./network/...` 0 issues; `go test -race -count=1 ./cmd/cca/ ./network/` ok; `go test ./integration/ -run
  TestDocCrossCheck` 5 PASS.
  Rerun (2026-12-01, after D6): same four commands, the same results (0 issues, ok, ok, 5 PASS). D6 rework:
  `TestSetupScriptNeverChangesHostFirewall/ufw` now asserts `route allow out on cca0` is absent (by decision D6,
  not a weakening); red on 686a14e (`output prints "route allow out on cca0"`), green after `ufwRouteRules` took
  the directions (cca0: `in` only; cca-vxlan0: `in`, `out`).
- [x] 3.2 By hand on the hosts from 1.1, with the new binary:
  - `install-host:m286-firewalld-rocky` and `install-host:m286-ufw-debian`: the firewall listing is identical
    before and after setup.sh; with the printed commands applied, the single-host cluster works.
  - `install-host:m286-worker-dns`: the .108 control plane with only the printed commands applied, and the .103
    host as a worker. The worker's DNS resolves a service.
  Progress (2026-11-30, binary m286-c9e48d1, both hosts reverted to their snapshots first; scripts in scratchpad
  m286/: cp_32.sh, worker_32.sh, two_node_check.sh, prober_rounds.sh):
  - **Rocky .108, control plane with firewalld:**
    - `cca init --etcd-client-cidr 192.168.100.0/24` and setup.sh: `FIREWALL_UNCHANGED`.
    - Only the printed commands applied: 2379 from 192.168.100.0/24, 9770, 15353, 53/udp+tcp from 10.100.0.0/16,
      4789, masquerade, reload.
  - **Debian .103, worker with ufw:**
    - Joined with a one-time token; the guide's worker unit.
    - ufw: 53 from the cluster CIDR, 4789, and route rules on `cca0` and `cca-vxlan0`.
  - **Result:** `dns=OK egress_ip=OK vip_name=OK` on both nodes. The worker's DNS forwarder
    (`192.168.100.103:53`, upstream `192.168.100.108:15353`) resolves through firewalld. This is the M286 bug,
    fixed.
  - **Negative check** (2026-12-01, both hosts powered on as left, not reverted; scratchpad
    m286/negative_check.sh):
    - 15353/udp removed from .108's runtime config: the worker went from `dns=OK` (one more round answered from
      the forwarder's cache) to `dns=FAIL vip_name=FAIL`.
    - `firewall-cmd --reload` restored it, and the worker went from `dns=FAIL` back to `dns=OK vip_name=OK`.
    - So the worker's DNS depends on the 15353/udp rule the old script never opened, and the printed rule fixes
      it.
  - **The printed ufw 53 form was run, not only read:** the worker's ufw got
    `ufw allow from 10.100.0.0/16 to any port 53 proto udp|tcp` (worker_32.sh), and its DNS works. That settles
    apply decision 1 (the rule form) by execution.
  - **Where each check stands:**
    - `install-host:m286-firewalld-rocky`: met on the final binary m286-c9e48d1. setup.sh left firewalld
      unchanged, and with only the printed commands the control plane's own containers had `egress_ip=OK dns=OK
      vip_name=OK`.
    - `install-host:m286-ufw-debian`: the no-change listing and the single-host run were on m286-7be4d51 (1.1,
      steps A–E). Since then the firewall step only gained printed lines, and `TestSetupScriptNeverChangesHostFirewall`
      shows it still makes no state-changing call. Not rerun on c9e48d1 as a single host.
    - `install-host:m286-worker-dns`: met (above).
    - User decision 2026-12-01 ("accept the evidence"): `install-host:m286-ufw-debian` stands on the
      m286-7be4d51 run (1.1), with no single-host rerun on the final binary. D6 (only `in on cca0` printed) was
      checked on the Debian worker (3.3).
  - **Side observation after the reboot, not M286:** `web` on rocky went `failed` while both nodes again gave out
    addresses from the same 10.100.0.x range. That fits M289 (no overlay; every node uses the whole cluster CIDR)
    and is left to it.
  - **Blocked, a separate product bug:** the by-hand path never sets `--network-mode vxlan` (not in setup.sh's
    agent unit, not in the guide's worker unit). Every agent runs in `local` mode, and both nodes gave out
    10.100.0.2 from the whole cluster CIDR (cmd/cca/command_agent.go:197). Cross-node container traffic can't work
    there, so whether several nodes need masquerade or the `cca-vxlan0` route rules can't be answered on this
    setup. Reported to the user for a decision.
- [x] 3.3 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and
  `security-audit`. At most two rounds; the main session stops after each and waits for the user's go. LOW
  findings are recorded, not fixed.
  Round 1 (2026-12-01, on d1e3648), stopped for the user's go:
  - **code-reviewer: APPROVE, no HIGH or MEDIUM.**
    - The four new tests fail on the base behaviour: a scratch worktree at HEAD with the base firewall step and
      the base guide (scratchpad red_behavioural.sh/.out).
    - gofmt, lint, `-race` and the doc cross-checks are clean.
    - Codex returned one finding, kept as CR-L1.
    - The base also had a firewalld detection bug: `grep -q running` matched `not running`. It is fixed by
      `grep -qx running`.
  - **security-audit: PASS, no HIGH.** setup.sh makes only read-only firewall calls, in all four firewall states,
    checked with logging fake tools. 2379 is never printed for every source (S2 holds).
  - **SA-M1 (MEDIUM), verified:** the printed `ufw route allow out on cca0` (setup_script_firewall.go:152,
    `ufwRouteRules` gives in and out) has no source limit. CCattler's only nftables filter on container traffic
    is the etcd block on input (network/nftables_dataplane.go:303-312), so any host that routes the cluster CIDR
    through the node can reach every container port. The guide (website/installation.md:363) explains the rule
    only as "egress and VIPs".
    - Checked on the Debian worker (ufw_out_rule_check.sh): with `route allow out on cca0` removed, `egress_ip`,
      `dns` and `vip_name` all stayed OK for 3 rounds. ufw's own RELATED,ESTABLISHED rule carries the replies.
      The rule was then restored as printed.
    - Pending the user's decision.
  - **LOW, recorded and not fixed:**
    - SA-L1 = CR-L1 (setup_script_firewall.go:193-200): an unparsable `--cluster-cidr` printed as given can end
      the quoted heredoc and run as root in setup.sh. Reproduced (scratchpad poc_injection.sh). It is operator
      input, and the same flag already went unchecked into the unit heredoc (command_init.go:687; `--vip-cidr`
      at :657). M290 closes it.
    - SA-L2: the old setup.sh also added ufw rules on hosts where ufw was inactive (the substring match). They
      become live when ufw is enabled; the upgrade note could say so.
    - SA-L3: design.md's failure table says "The guide says to manage one firewall", but the guide has no such
      line.
    - CR-L2: the literals `"2380"`, `"80"`, `"4789"` and `"cca-vxlan0"` (setup_script_firewall.go:103, 118, 119,
      153) duplicate unexported constants. This is the lead-developer's recorded leftover.
    - CR-L3: the doc comment of `TestSetupScriptNeverChangesHostFirewall` (setup_script_etcd_test.go:363-367) is 5
      lines, against the 4-line rule.
    - CR-L4: the etcd note repeats `'CCattler etcd clients'` and `proto tcp` (setup_script_firewall.go:324)
      instead of taking them from the 2379 entry.
  - **SA-M1 fixed** (user decision "do a", D6, 2026-12-01): 8874206 prints only `ufw route allow in on cca0`.
    The test asserts the `out` rule is absent (red on 686a14e: `output prints "route allow out on cca0"`, then
    green), and the guide says what the rule allows. I checked the commit. 3.1 was rerun clean.
  - **No second round.** The user went straight to the closing run (3.4).
  - **Stop hook (Codex), recorded only:** D5 still names `out on cca0`. D6 records that it replaces that part;
    D5 is left as history.
- [x] 3.4 A full Deploy Testbed run that passes (job summary `full run`); record the run ID.
  Run 46633724210 on a100d22 (2026-12-01): success; RUN_KIND full, DEPLOY_OUTCOME and REPLAY_OUTCOME success;
  gate TLS T1–T19 and `deploy-run:user-token-survives-restart` passed. The two caddy-sync SKIPs are the standing
  M281 deferral.

## Workflow follow-up

- Release with `scripts/release.sh M286 <version>`, then archive (syncing the host-setup spec).
