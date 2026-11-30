## RENAMED Requirements

- FROM: `### Requirement: setup.sh opens the etcd client port only to the networks the operator names`
- TO: `### Requirement: setup.sh prints the etcd client rule only for the networks the operator names`

## MODIFIED Requirements

### Requirement: setup.sh prints the etcd client rule only for the networks the operator names
Agents on worker hosts connect to etcd on the control-plane host. When ufw or firewalld is active, `setup.sh` SHALL
print a 2379/tcp rule only for the networks given to `cca init --etcd-client-cidr`, never for every source, and
SHALL run none of it. Without the flag it SHALL print the rule with a placeholder network, naming the flag.
(Changed during apply, 2026-11-24, user decision on security finding S2: option b. Changed again by M286,
2026-11-30: M279's setup.sh opened the port itself; it now only prints the rule.)

#### Scenario: Networks given
- **GIVEN** `cca init --etcd-client-cidr 192.0.2.0/24` and firewalld running
- **WHEN** the generated `setup.sh` runs
- **THEN** it prints a firewalld rule allowing 2379/tcp only from 192.0.2.0/24 (a source-restricted rich rule),
  and runs no state-changing `firewall-cmd` call; the ufw subcase prints
  `ufw allow from 192.0.2.0/24 to any port 2379 proto tcp`
- Test: `TestSetupScriptPrintsEtcdClientRuleOnlyForGivenNetworks` (firewalld and ufw subcases, several CIDRs;
  renamed from `TestSetupScriptOpensEtcdClientPortOnlyToGivenNetworks`)

#### Scenario: No networks given
- **GIVEN** `cca init` without `--etcd-client-cidr`
- **WHEN** the generated `setup.sh` runs
- **THEN** it does not open 2379/tcp from any source, and prints the firewalld and ufw commands that open it for a
  network, naming the flag
- Test: `TestSetupScriptLeavesEtcdClientPortClosedWithoutNetworks`

#### Scenario: Invalid network
- **GIVEN** `cca init --etcd-client-cidr 192.0.2.0/33` (or any value that is not an IPv4/IPv6 CIDR)
- **WHEN** `cca init` runs
- **THEN** it exits with an error naming the value, and writes no files
- Test: `TestInitRejectsInvalidEtcdClientCIDR`

#### Scenario: A network that covers every address
- **GIVEN** `cca init --etcd-client-cidr 0.0.0.0/0`, `::/0` or `::ffff:0.0.0.0/96` (an IPv4-mapped form of every IPv4
  address)
- **WHEN** `cca init` runs
- **THEN** it exits with an error saying the flag must name the cluster's networks, not every source, and writes no
  files (added during apply, 2026-11-24: security round-2 finding, which reproduced `0.0.0.0/0` opening etcd to all)
- Test: `TestInitRejectsInvalidEtcdClientCIDR` (subcases for the three values, and the leading-zero forms
  `0.0.0.0/00`, `::/000`, `::ffff:0.0.0.0/096`, which review round 3 reproduced getting through)

#### Scenario: Networks that together cover every address
- **GIVEN** `cca init --etcd-client-cidr 0.0.0.0/1,128.0.0.0/1` (or any set whose union is a whole IPv4 or IPv6
  family)
- **WHEN** `cca init` runs
- **THEN** it exits with the same error as for a single all-covering network, and writes no files (added during apply,
  2026-11-24, user decision on review round 3, option ii)
- Test: `TestInitRejectsInvalidEtcdClientCIDR` (subcases `0.0.0.0/1,128.0.0.0/1`, `::/1,8000::/1` and
  `0.0.0.0/1,128.0.0.0/2,192.0.0.0/2,10.0.0.0/8`)

#### Scenario: Wide or public network
- **GIVEN** `cca init --etcd-client-cidr` with a network wider than /8 (IPv4) or /32 (IPv6), or one containing
  public (non-private, non-loopback) addresses
- **WHEN** `cca init` runs
- **THEN** it accepts the value, prints a warning naming it and saying that every cluster-CA certificate can use
  etcd (M280), and prints the rule (M286: printed, never run)
- Test: `TestInitWarnsOnWideEtcdClientCIDR`

#### Scenario: Every written rule is re-checked
- **GIVEN** any accepted `--etcd-client-cidr` value, among them the forms above
- **WHEN** the generated `setup.sh` is read back
- **THEN** no 2379 rule it prints, firewalld or ufw, covers every address of a family, alone or together with the
  others
- Test: `TestSetupScriptEtcdRulesNeverCoverEveryAddress` (parses the printed rules out of the generated script)

## ADDED Requirements

### Requirement: setup.sh never changes the host firewall
`setup.sh` SHALL detect firewalld and ufw only with read-only calls and SHALL change no firewall state. When one is
active it SHALL print the exact commands for every port in the cluster port list that a `cca init` cluster uses,
15353/udp included, and the forwarding rules a host needs, each labelled with what needs it. When none is active it
SHALL print where the port list is. Firewalling is the operator's job (kubeadm model).

#### Scenario: firewalld running
- **GIVEN** firewalld running (`firewall-cmd --state` answers `running`)
- **WHEN** the generated `setup.sh` runs
- **THEN** the only `firewall-cmd` call it makes is `firewall-cmd --state`, and it prints the firewalld commands
  for 2379/tcp (per the etcd rule above), 9770/tcp, 15353/udp and 4789/udp, 53/udp and 53/tcp from the cluster
  CIDR (added 2026-11-30, design.md D5), the masquerade rule, and the reload
- Test: `TestSetupScriptNeverChangesHostFirewall/firewalld` (fake tools log every call)

#### Scenario: ufw active
- **GIVEN** ufw active (`ufw status` answers `Status: active`)
- **WHEN** the generated `setup.sh` runs
- **THEN** the only `ufw` call it makes is `ufw status`, and it prints the ufw commands for the same ports, the
  route rules on the container bridge `cca0` (added 2026-11-30, design.md D5), and the route rules on `cca-vxlan0`
- Test: `TestSetupScriptNeverChangesHostFirewall/ufw`

#### Scenario: No host firewall active
- **GIVEN** neither firewalld nor ufw active (or neither installed)
- **WHEN** the generated `setup.sh` runs
- **THEN** it makes no state-changing firewall call, and prints that no host firewall is active and where the
  port list is (the guide's "Ports and firewalling")
- Test: `TestSetupScriptNeverChangesHostFirewall/none`

#### Scenario: A host an older setup.sh configured
- **GIVEN** a host whose firewall holds rules an older `setup.sh` added
- **WHEN** the new `setup.sh` runs
- **THEN** it removes no rule and adds none: the firewall's rule listing is identical before and after
- Test: `TestSetupScriptNeverChangesHostFirewall` (no state-changing call in any case); Check:
  `install-host:m286-firewalld-rocky` and `install-host:m286-ufw-debian` (by hand: `firewall-cmd --list-all` or
  `ufw status numbered` before and after, compared)

#### Scenario: Forwarding rules labelled from evidence
- **GIVEN** the single-host verification recorded in this change's design.md (Rocky 9 with firewalld, Debian 13
  with ufw: container egress, a service VIP, DNS and a gate, with the firewall active and nothing opened)
- **WHEN** the generated `setup.sh` prints the forwarding rules
- **THEN** each rule's label matches that evidence ("needed on every host" or "not needed on a single host"; the
  several-node need is settled by the two-node check), and the guide says the same (changed 2026-11-30, design.md
  D5)
- Test: `TestSetupScriptNeverChangesHostFirewall` (asserts the labels); Check: `install-host:m286-firewalld-rocky`,
  `install-host:m286-ufw-debian` (by hand, the verification itself)

#### Scenario: A worker resolves names through a firewalled control plane
- **GIVEN** a control plane with firewalld running and only the commands `setup.sh` printed applied, and a worker
  joined to it
- **WHEN** an instance on the worker resolves a service name through the cluster DNS
- **THEN** the name resolves (15353/udp reaches the control plane); with the old script's rules only, it did not
- Check: `install-host:m286-worker-dns` (by hand: control plane 192.168.100.108, worker 192.168.100.103)

### Requirement: The printed ports and the guide's port table come from one list
The ports `setup.sh` prints SHALL come from one cluster port list in the code, and that list SHALL match the guide's
"Ports and firewalling" table row for row (port, protocol and service), so a port cannot be added to one and missed
in the other.

#### Scenario: The list and the guide agree
- **GIVEN** the cluster port list and website/installation.md
- **WHEN** the test reads the guide's "Ports and firewalling" table
- **THEN** every row has a matching list entry and every list entry has a matching row, and every port `setup.sh`
  prints is in the list
- Test: `TestClusterPortListMatchesInstallGuide`

#### Scenario: A port missing from the guide
- **GIVEN** a list entry with no row in the guide's table (or a row with no entry)
- **WHEN** the test runs
- **THEN** it fails naming the port and protocol
- Test: `TestClusterPortListMatchesInstallGuide` (a subcase with a modified copy of the table)
