## ADDED Requirements

### Requirement: A state publish never keeps another node's IP
The publish right after an agent starts an instance's container SHALL leave `observed/instance/{id}/ip` holding the
IP it resolved, or absent when it resolved none, in the same transaction as the state and node; and
`network/allocation/{id}` holding its network-provider IP, or absent. Any other publish SHALL NOT delete an IP it
does not know. A publish SHALL NOT write a key it leaves unchanged. (M278; narrowed by user decision 2026-12-02.)

#### Scenario: The target resolves no IP after a move
- **GIVEN** `web-1` published `running` on node-1 with `ip` and `network/allocation` set to node-1's IP, then moved
  to node-2
- **WHEN** node-2's agent starts `web-1` and its IP allocation fails
- **THEN** if `web-1` is `running` with node = node-2, neither `observed/instance/web-1/ip` nor
  `network/allocation/web-1` holds node-1's IP, whichever single write fails
- Test: `TestPublishRuleHoldsWhenAnyWriteFails` (scenario `move target, no IP`)

#### Scenario: The target resolves its own IP after a move
- **GIVEN** the same move
- **WHEN** node-2's agent allocates its own IP and publishes `running`
- **THEN** `ip` and `network/allocation` hold node-2's IP, as before M278
- Test: `TestPublishRuleHoldsWhenAnyWriteFails` (scenario `move target`)

#### Scenario: An instance that never had an IP
- **GIVEN** a process-runtime instance (the runtime reports no IP) with no `ip` and no `network/allocation`
- **WHEN** its agent publishes `running` again
- **THEN** no delete or put of `ip` or `network/allocation` is written
- Test: `TestPublishWithoutIPWritesNoIPKeys`

#### Scenario: An adopted container whose IP the agent does not know
- **GIVEN** `web-1` running on node-1 with `observed/instance/web-1/ip` set, and node-1's agent restarted without
  stopping the container, so the runtime adopts it and reports no IP
- **WHEN** the agent publishes `web-1` running again
- **THEN** `observed/instance/web-1/ip` and `network/allocation/web-1` keep their values
- Test: `TestAdoptedInstanceWithUnknownIPKeepsPublishedIP`
