# Spec Delta

## ADDED Requirements

### Requirement: A release also covers the iptables variant not in use
When the network of an instance is released, or found released before a start under the same ID, the agent SHALL also remove the instance's own rules and chain from the variant of iptables that the node does not use now. The proof of ownership and of absence, and the exclusion of starts, SHALL be the same as for the rest of the release. Only rules with the instance's exact name and its exact chain SHALL be removed, and no table SHALL be created by looking. (M376, extends M360.)

#### Scenario: The variant was switched while containers ran
- **GIVEN** a container whose rules were written with one variant, and a node whose `iptables` is now the other one, for each direction
- **WHEN** the container is stopped, started again under the same ID, and all firewall rules of the variant in use are flushed
- **THEN** the old rules are gone since the stop, and the node's own egress rule comes back after the flush
- Test: `TestReleaseClearsOtherIptablesVariant`

#### Scenario: Left by an earlier version or a failed removal
- **GIVEN** an instance whose network was released, while its rules stayed in the variant not in use
- **WHEN** it is started again under the same ID
- **THEN** they are removed before its container is created
- Test: `TestStartClearsOtherIptablesVariant`

#### Scenario: Rules of others
- **GIVEN** in the variant not in use: rules of another instance, one of them with an ID that begins with the released one, rules of another network, and rules of another program
- **WHEN** the instance's network is released
- **THEN** all of them are the same as before, in the same order
- Test: `TestOtherVariantCleanupTouchesOnlyTheInstance`

#### Scenario: The other variant is not there
- **GIVEN** a node on which the other variant is not installed, or has no nat table
- **WHEN** a network is released
- **THEN** the release completes, nothing is reported, and the other variant still has no table
- Test: `TestOtherVariantMissing`

#### Scenario: The other variant fails
- **GIVEN** the variant not in use cannot be read, refuses a removal, or does not answer
- **WHEN** a network is released and the instance is started again
- **THEN** both succeed, delayed by a fixed limit at most; the log names the variant, the instance, its chain and the failure; and a later release or start of the instance tries again
- Test: `TestOtherVariantFailureBlocksNothing`

#### Scenario: The other variant hangs while many instances stop
- **GIVEN** 12 running instances and a variant not in use that does not answer
- **WHEN** all of them are stopped at the same time and started again
- **THEN** all 12 networks are released within the time limit of one release, and the starts together lose at most the limit of one reading
- Test: `TestHangingOtherVariantHoldsUpNoParallelStop`

#### Scenario: Skipped for a minute
- **GIVEN** a variant not in use that did not answer in time
- **WHEN** other instances are released or started during the next minute, and then after it
- **THEN** during that minute it is not asked for any instance and the log says so; after it, it is asked again and the instances' old rules are removed
- Test: `TestOtherVariantIsAskedAgainAfterAMinute`

#### Scenario: Not proven to be gone
- **GIVEN** a container of the instance exists, or whether one exists cannot be established
- **WHEN** a release or a check before a start runs
- **THEN** nothing is removed from the variant not in use
- Test: `TestOtherVariantNeedsProofOfAbsence`
