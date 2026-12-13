## Purpose

States how the node agent captures the output of a command run in an instance, by debug exec or by an exec probe, so
that no output volume can grow the agent's memory without bound, and what each caller gets when the output is large.

## ADDED Requirements

### Requirement: Debug exec output is capped at 4 MiB
The node agent SHALL impose a maximum of 4 MiB on the total output captured from an exec request. When output
exceeds this limit, the agent SHALL terminate the exec process, return the captured output marked as truncated, and
the CLI SHALL report truncation and exit non-zero.

#### Scenario: Output below, at and above the limit
- **GIVEN** the debug exec capture policy
- **WHEN** stdout and stderr together write less than 4 MiB, exactly 4 MiB, and more (64 MiB in total)
- **THEN** below and at the limit all output is kept, not marked truncated, and the process is not stopped; above
  it the first 4 MiB in write order are kept, marked truncated, the stop is requested once, and the capture never
  holds more than 4 MiB
- Test: `runtime/TestExecCaptureStopAtLimitPolicy` (sub-cases `below`, `at`, `above`, `combined streams`,
  `memory bound`)

#### Scenario: The nerdctl runtime stops a process that keeps writing
- **GIVEN** the container runtime with a test `nerdctl` command whose exec starts a background child, and both
  write without end
- **WHEN** debug exec captures its output
- **THEN** it returns within 10 seconds with 4 MiB of output marked truncated; neither process remains, both are
  reaped, and no capture goroutine is left
- Test: `runtime/TestContainerRuntimeDebugExecStopsAtOutputLimit`

#### Scenario: The containerd runtime stops a process that keeps writing
- **GIVEN** a running test container on containerd
- **WHEN** debug exec captures `sh -c 'yes & yes'`
- **THEN** it returns within 10 seconds with 4 MiB of output marked truncated, no `yes` process remains in the
  container, and the exec process is deleted
- Test: `runtime/TestContainerdRuntimeConformance` (sub-case `DebugExecStopsAtOutputLimit`; needs root and
  containerd, run on a deploy worker VM)

#### Scenario: The truncation reaches the client
- **GIVEN** a team member and a cluster-scope caller running `cca exec` against an agent whose runtime truncated the
  output
- **WHEN** the response passes the agent, the API proxy and the CLI
- **THEN** the agent's `types.DebugExecResponse` has `truncated: true`, the proxy delivers it unchanged, and the CLI
  prints the output, then on stderr a note that the output was truncated at 4 MiB and the command stopped, and exits
  1; output that was not truncated exits as before
- Test: `agent/TestDebugExecReportsTruncatedOutput`; `api/TestNodeDebugExecKeepsTruncatedFlag`;
  `cmd/cca/TestExecReportsTruncatedOutput` (sub-cases `truncated`, `not truncated`)

### Requirement: Exec probe output is bounded without changing the probe result
An exec probe SHALL keep only the last 512 bytes of its output for diagnostics and SHALL drain the rest, so the
agent's memory stays bounded whatever the output volume. Output SHALL NOT stop a probe: its exit status SHALL
decide the result, and its timeout SHALL still end a command that does not finish.

#### Scenario: The tail policy keeps only the last bytes
- **GIVEN** the probe capture policy with a 512-byte tail
- **WHEN** stdout and stderr together write a few bytes, and then 64 MiB
- **THEN** a short output is kept whole; of 64 MiB only the last 512 bytes are kept, the capture never holds more,
  and the writer is never stopped
- Test: `runtime/TestExecCaptureKeepTailPolicy` (sub-cases `short output`, `tail of 64 MiB`, `combined streams`,
  `never stops`)

#### Scenario: A probe with large output follows its exit status, on each runtime
- **GIVEN** each runtime (nerdctl with a test command, containerd with a running test container)
- **WHEN** a probe command writes more than 4 MiB and exits 0; one writes more than 4 MiB and exits 1; and one writes
  without end past its timeout
- **THEN** the first passes and is not stopped; the second fails and returns its last 512 bytes; the third ends at
  its timeout and fails; the capture stays within the tail in every case
- Test: `runtime/TestContainerRuntimeProbeCaptureFollowsExitStatus` (sub-cases `exit 0 passes`, `exit 1 keeps tail`,
  `endless output ends at timeout`); `runtime/TestContainerdRuntimeConformance` (sub-case
  `ProbeCaptureFollowsExitStatus`; needs root and containerd, run on a deploy worker VM)

#### Scenario: The agent's probe result and its logged tail
- **GIVEN** an agent exec probe on a runtime that captures with the probe policy
- **WHEN** the probe command writes more than 4 MiB and exits 0, and in a second case exits 1
- **THEN** the first probe passes; the second fails, and its warning log holds the output's last bytes
- Test: `agent/TestExecProbeWithLargeOutputFollowsExitStatus`

### Requirement: Every exec capture names its output policy
Every call that captures exec output SHALL pass an explicit capture policy, stop-at-limit or keep-tail. A call
without one SHALL be refused on every runtime, never given a default.

#### Scenario: A capture without a policy
- **GIVEN** each runtime that captures exec output (containerd, nerdctl and the simulator)
- **WHEN** a capture is requested with no policy
- **THEN** it is refused with an error naming the missing policy, and no command runs
- Test: `runtime/TestExecCaptureRequiresPolicy`
