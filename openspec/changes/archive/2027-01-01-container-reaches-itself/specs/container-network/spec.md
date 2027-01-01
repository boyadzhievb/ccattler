# Spec Delta

## ADDED Requirements

### Requirement: A container can reach itself
In every container with a network of its own, the loopback interface SHALL be up before the container, its init steps or its probes run. A program in the container SHALL be reachable from the same container at `127.0.0.1` and at the
container's own IP address, with every data plane and after every restart. (M384.)

#### Scenario: A new namespace
- **WHEN** the agent makes the network namespace for a container
- **THEN** the loopback interface in it is up and has `127.0.0.1`, before anything runs there
- Test: `TestNewNamespaceHasLoopbackUp`

#### Scenario: Both addresses answer
- **GIVEN** a running instance that listens on all addresses, on an eBPF, an nftables and an iptables node
- **WHEN** it connects to `127.0.0.1` and to its own IP
- **THEN** both are answered
- Check: `deploy-run:service-reaches-itself` (eBPF); on cca-iso by hand for all three (recorded in tasks.md)

#### Scenario: Restart under the same ID
- **GIVEN** such an instance whose process ended
- **WHEN** it runs again under its ID
- **THEN** both addresses answer again
- Check: on cca-iso by hand (recorded in tasks.md)

#### Scenario: Loopback cannot be set up
- **GIVEN** a machine on which setting up the loopback interface fails
- **WHEN** an instance starts
- **THEN** the start fails, its reason names the loopback interface, and no namespace is left
- Test: `TestLoopbackFailureFailsTheStart`
