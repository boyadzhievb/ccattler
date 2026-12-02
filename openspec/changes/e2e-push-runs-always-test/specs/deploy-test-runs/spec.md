## REMOVED Requirements

### Requirement: A code push starts a fast run on the E2E testbed
**Reason**: Its scenarios let a push run skip the cluster test and still end successfully (M292). User decision
2026-12-02: E2E has nothing to do with HA.
**Migration**: Replaced by "A code push starts an E2E run that always runs the cluster test".

## ADDED Requirements

### Requirement: A code push starts an E2E run that always runs the cluster test
A code push to `master` or a milestone branch (not docs-only, not a tag) SHALL start an E2E run (`e2e.yml`), with the
workload whoami, on the bridged-LAN cluster of testbed-100.77, and SHALL NOT start a Deploy Testbed run. Only the
newest pending push run SHALL run, and it SHALL never cancel a run started by hand. Every E2E run SHALL run the
cluster test; a run that cannot SHALL fail, never report success. (M292, user decision 2026-12-02.)

#### Scenario: Code push
- **WHEN** a commit changing Go code is pushed to `master`
- **THEN** an E2E run starts on testbed-100.77 with workload whoami, runs the cluster test, and no Deploy Testbed
  run starts
- Check: `e2e-run:push-fast` (the first code push after M292; its run ID and the executed "Run e2e cluster test"
  step are recorded)

#### Scenario: Docs-only push
- **WHEN** a push changes only files under `openspec/` and `design/`
- **THEN** no E2E and no Deploy Testbed run starts
- Check: `e2e-run:push-docs-only`

#### Scenario: The cluster test cannot be skipped
- **GIVEN** the E2E workflow as committed
- **WHEN** its steps are read
- **THEN** the cluster-test step has no condition and no earlier step can end the job with success
- Test: `TestE2EWorkflowAlwaysRunsClusterTest` (red first: the step is conditional today)
