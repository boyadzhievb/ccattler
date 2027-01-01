# Spec Delta

## ADDED Requirements

### Requirement: An instance gets an answer from its own service address
When an instance connects to the address of its own service, the connection SHALL be answered whichever instance is picked, the calling instance included, with every data plane. The source address the instance then sees is not
promised. (M384.)

#### Scenario: Several instances
- **GIVEN** a service with three instances on three nodes
- **WHEN** one of them connects to the service address again and again, until every instance has answered, at most 60 times
- **THEN** every instance has answered, the calling one included, and no connection failed
- Check: `deploy-run:service-reaches-itself` (eBPF); on cca-iso by hand for eBPF, nftables and iptables (recorded in tasks.md)

#### Scenario: One instance
- **GIVEN** a service with one instance
- **WHEN** that instance connects to the service address ten times
- **THEN** it answers itself every time
- Test: `TestInstanceReachesItselfThroughItsService/nftables`, `/iptables` (real tools, with `bridge-nf-call-iptables` on; where that is not available the case is skipped by name)

#### Scenario: UDP
- **GIVEN** a UDP service with one instance
- **WHEN** that instance sends datagrams to the service address
- **THEN** it receives them
- Test: `TestInstanceReachesItselfThroughItsService/nftables_udp`, `/iptables_udp`

#### Scenario: The setting reaches the bridge port
- **WHEN** the real bridge plugin sets up a container with the agent's configuration
- **THEN** hairpin mode is on for that container's port, and the container's IPv6 link-local address is valid
- Test: `TestBridgePortsReturnTraffic` (root, real plugin); `TestContainerNetworkConfigurationHasHairpin` (never skipped)
