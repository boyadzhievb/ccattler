## ADDED Requirements

### Requirement: The Ansible roles never change the host firewall
The Ansible roles under `deploy/ansible/` SHALL change no host firewall state: no ufw or firewalld rule and no
iptables chain policy. Clearing CCattler's own chains and stale CNI chains is not a firewall change. The
controlplane role SHALL show the output of `setup.sh`, so the operator sees the printed firewall commands.
(M291, user decision 2026-12-02.)

#### Scenario: No role task changes the firewall
- **GIVEN** every Ansible task file and playbook under `deploy/ansible/`
- **WHEN** their tasks are read
- **THEN** none uses the ufw or firewalld module or command, and none sets an iptables chain policy
- Test: `TestAnsibleRolesNeverChangeHostFirewall` (red first: names the ufw task and the FORWARD policy task)

#### Scenario: The operator sees the printed commands
- **GIVEN** the controlplane role
- **WHEN** it runs `setup.sh`
- **THEN** it shows the script's output in the Ansible run
- Test: `TestControlplaneRoleShowsSetupScriptOutput`

#### Scenario: Clusters deploy without the firewall tasks
- **GIVEN** the testbeds deployed through the changed roles
- **WHEN** a push E2E run and a full Deploy Testbed run deploy them
- **THEN** both pass
- Check: the first push E2E run after M291 and the closing full Deploy Testbed run (run IDs recorded)
