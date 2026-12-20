# demo-commands Specification

## Purpose

States what the `cca demo*` commands must show on their simulated cluster, and how each reports whether it showed
it, so that a demo that no longer works fails visibly instead of exiting as if it had succeeded.

## Requirements

### Requirement: The storage demo shows a volume failover end to end
`cca demo-storage` SHALL show, on its simulated three-node cluster, the postgres instance running with `pgdata`
attached on one node, that node's failure, and a new postgres instance running with `pgdata` attached on another of
the three nodes. On success it SHALL print one line naming the volume, the failed node and the new node, then keep
printing status until interrupted.

#### Scenario: Postgres fails over to another demo node
- **GIVEN** the storage demo started with timings shortened for the test, the scheduler's initial placement grace
  period still above zero
- **WHEN** the demo runs
- **THEN** a postgres instance reaches `running` on one of `node-1`, `node-2` or `node-3` with `pgdata` attached
  there
- **AND** after that node's agent is stopped, the node becomes `unreachable`
- **AND** a new postgres instance reaches `running` on another of the three nodes, and `pgdata` is attached there
  to that instance
- **AND** the demo prints the completion line naming `pgdata`, the failed node and the new node, and reports no
  failure
- Test: `TestStorageDemoCompletesVolumeFailover`

#### Scenario: The shipped command, with its real timings
- **GIVEN** the built `cca` binary
- **WHEN** `cca demo-storage` runs and is interrupted after it prints the completion line
- **THEN** the completion line appears within the demo's own deadlines, and the process exits with status 0
- Test: `TestStorageDemoCommandShowsVolumeFailover`

### Requirement: The storage demo runs only on its own nodes
The storage demo's cluster SHALL consist of the three nodes it registers, each with a running agent. No other node
SHALL be added while the demo runs, so that no instance can be placed on a node that never runs it.

#### Scenario: No node is added during the initial placement grace period or after it
- **GIVEN** the storage demo started with timings shortened for the test
- **WHEN** it runs through discovery, the kill and the failover
- **THEN** the store never holds a node other than `node-1`, `node-2` and `node-3`
- **AND** every instance placement names one of those three nodes
- Test: `TestStorageDemoRegistersOnlyItsOwnNodes`

### Requirement: The storage demo waits for postgres within a deadline
The storage demo SHALL keep looking for a running postgres instance until a deadline long enough for the
scheduler's initial placement grace period and the controller runner's resync interval. A single early look SHALL
NOT decide the outcome.

#### Scenario: Postgres runs only after the initial placement grace period
- **GIVEN** the storage demo whose grace period ends several seconds after the apply
- **WHEN** postgres reaches `running` after that grace period and before the discovery deadline
- **THEN** the demo goes on to the kill, and reports no failure
- Test: `TestStorageDemoCompletesVolumeFailover`

### Requirement: The storage demo fails visibly
When postgres does not reach `running` before the discovery deadline, or the failover's steps have not all been
observed before the failover deadline, the storage demo SHALL print which step did not happen and SHALL exit with a
non-zero status. It SHALL NOT exit with status 0 after a failure.

#### Scenario: Postgres never runs
- **GIVEN** the storage demo whose nodes cannot place postgres (each node's capacity below its request)
- **WHEN** the discovery deadline passes
- **THEN** the demo reports that postgres did not reach `running`, naming its instance state and placement
- **AND** its exit status is non-zero
- Test: `TestStorageDemoFailsWhenPostgresNeverRuns`

#### Scenario: The failover does not complete in time
- **GIVEN** the storage demo whose failover deadline is shorter than the node lease timeout
- **WHEN** the failover deadline passes with the killed node still `alive`
- **THEN** the demo reports the first failover step not observed (the node not `unreachable`), naming the node
- **AND** its exit status is non-zero
- Test: `TestStorageDemoFailsWhenFailoverDoesNotComplete`

#### Scenario: Interrupted before the end
- **GIVEN** the storage demo before the failover completed
- **WHEN** it is interrupted with Ctrl+C
- **THEN** it stops without printing the completion line or a failure line, as an interrupted demo did before
- Test: `TestStorageDemoInterruptedBeforeFailoverReportsNeither`
