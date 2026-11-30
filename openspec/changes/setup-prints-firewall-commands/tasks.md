# Tasks

Milestone M286. See proposal.md; requirements in specs/host-setup/spec.md.

## 1. Verify first, then tests that fail

- [ ] 1.1 Single-host verification (D3), by hand, with the user's OK for each host's revert or reset:
  - **Rocky 9.8 with firewalld** (192.168.100.108): a single-host cluster from `cca init` and setup.sh, with the
    firewall step removed and firewalld running with nothing opened;
  - **Debian 13 with ufw** (192.168.100.103): the same, with ufw active.
  On each, record container egress, a service VIP, cluster DNS and a gate, first with no forwarding rule and then
  with each one. Record the outcome in design.md as the labels for the printed rules.
- [ ] 1.2 Write `TestSetupScriptNeverChangesHostFirewall` (firewalld, ufw and none subcases, with fake tools logging
  every call; asserts the only calls are `firewall-cmd --state` and `ufw status`, the printed ports include
  15353/udp, and the labels from 1.1). Record it failing on the current code.
- [ ] 1.3 Write `TestClusterPortListMatchesInstallGuide`, including the subcase with a modified table. Record it
  failing, since no port list exists yet.
- [ ] 1.4 Rename `TestSetupScriptOpensEtcdClientPortOnlyToGivenNetworks` to
  `TestSetupScriptPrintsEtcdClientRuleOnlyForGivenNetworks` and make it assert printed rules and no state-changing
  calls. Point `TestSetupScriptEtcdRulesNeverCoverEveryAddress` at the printed rules. Record both failing on the
  current code.

## 2. Implementation

- [ ] 2.1 The cluster port list (D2), and a firewall step that detects firewalld or ufw and prints the commands in a
  quoted heredoc (D1). The no-firewall note points to the guide. The etcd rule comes from `--etcd-client-cidr` or
  the placeholder, as today. The flag help is updated (D4). 1.2–1.4 go green.
- [ ] 2.2 Docs:
  - website/installation.md: the RHEL section, "Ports and firewalling", "Adding worker hosts", the worker etcd note,
    and an upgrade note (older rules stay);
  - design/cli-reference.md:19.
  Each place states that M279's opening of ports is superseded.

## 3. Checks

- [ ] 3.1 gofmt, golangci-lint, `go test ./cmd/cca/`, and the doc cross-check tests.
- [ ] 3.2 By hand on the hosts from 1.1, with the new binary:
  - `install-host:m286-firewalld-rocky` and `install-host:m286-ufw-debian`: the firewall listing is identical
    before and after setup.sh; with the printed commands applied, the single-host cluster works.
  - `install-host:m286-worker-dns`: the .108 control plane with only the printed commands applied, and the .103
    host as a worker. The worker's DNS resolves a service.
- [ ] 3.3 Independent review: `code-reviewer` (correctness and a patterns review against design/Anti-pattern.md) and
  `security-audit`. At most two rounds; the main session stops after each and waits for the user's go. LOW
  findings are recorded, not fixed.
- [ ] 3.4 A full Deploy Testbed run that passes (job summary `full run`); record the run ID.

## Workflow follow-up

- Release with `scripts/release.sh M286 <version>`, then archive (syncing the host-setup spec).
