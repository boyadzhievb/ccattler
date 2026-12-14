# exec-output-capture Specification

## Purpose

States how the node agent captures the output of a command run in an instance, by debug exec or by an exec probe, so
that no output volume can grow the agent's memory without bound, and what each caller gets when the output is large.

## Requirements

### Requirement: Debug exec output is capped at 4 MiB
When combined stdout and stderr captured by debug exec exceed 4 MiB, the agent SHALL retain no more than 4 MiB of
output, continue consuming and discarding excess output, and initiate termination of:
- The exec command and its descendants remaining in the exec's original process session.
- Any process holding a write end of that exec's stdout or stderr pipe, including processes that have moved into
  another session.

#### Scenario: Output below, at and above the limit
- **GIVEN** the debug exec capture policy
- **WHEN** stdout and stderr together write less than 4 MiB, exactly 4 MiB, and more (64 MiB in total)
- **THEN** below and at the limit all output is kept, not marked truncated, and the process is not stopped; above
  it the first 4 MiB in write order are kept, marked truncated, the stop is requested once, and the capture never
  holds more than 4 MiB
- Test: `runtime/TestExecCaptureStopAtLimitPolicy` (sub-cases `below`, `at`, `above`, `combined streams`,
  `memory bound`)

#### Scenario: The command and its same-session writers stop, on each runtime
- **GIVEN** a running test container on each real runtime (containerd; nerdctl over the same containerd)
- **WHEN** debug exec runs `sh -c 'yes & yes'`, `sh -c 'sleep 600 & yes'` and `sh -c 'yes & exec yes'`
- **THEN** each returns within 10 seconds with 4 MiB marked truncated and cleanup complete; no process of the exec
  remains in the container, and no capture goroutine is left in the test process
- Test: `runtime/TestContainerdRuntimeConformance` and `runtime/TestContainerRuntimeConformanceWithNerdctl`
  (sub-case `ExecTermination/SameSessionWriters`; need root, containerd and nerdctl, run on the Linux test VM)

#### Scenario: Pipe holders in a new session stop, also after the first process exits
- **GIVEN** a running test container on each real runtime
- **WHEN** debug exec runs `sh -c 'setsid yes & exec yes'` (first process alive), and `sh -c 'setsid yes & exit 0'`
  (first process gone before the limit)
- **THEN** in both cases it returns within 10 seconds, truncated, cleanup complete, and no `yes` of the exec remains
- Test: the same two tests, sub-case `ExecTermination/NewSessionPipeHolders`

### Requirement: Debug exec cleanup is bounded, with process termination guaranteed on Linux hosts
The agent SHALL drain the output streams to EOF, complete cleanup within a bounded deadline, return the captured
output marked as truncated, and cause the CLI to report truncation and exit non-zero.

The process-termination guarantee applies to Linux runtime hosts. Platforms where the agent cannot inspect the
container's process namespace retain the bounded-output guarantee, but do not claim the same process-termination
guarantee.

#### Scenario: Cleanup that cannot finish is reported, bounded
- **GIVEN** a running test container on each real runtime, and a process outside the container holding a write end
  of the exec's stdout pipe
- **WHEN** debug exec passes the limit
- **THEN** it returns within 10 seconds with 4 MiB marked truncated and cleanup incomplete; no capture goroutine is
  left and the capture never held more than 4 MiB
- Test: `runtime/TestContainerdRuntimeConformance` and `runtime/TestContainerRuntimeConformanceWithNerdctl`
  (sub-case `ExecTermination/IncompleteCleanupReported`; need root, containerd and nerdctl, run on the Linux test
  VM)

#### Scenario: The nerdctl command line and a host without process inspection
- **GIVEN** the container runtime with a test `nerdctl` command whose exec starts a background child, both writing
  without end, and in a second case a test `lima` command
- **WHEN** debug exec captures its output
- **THEN** it returns within 10 seconds with 4 MiB marked truncated; neither process remains, both are reaped, and
  no capture goroutine is left; the exec command line carries the exec's marker variable; through `lima` the
  cleanup is reported unsupported
- Test: `runtime/TestContainerRuntimeDebugExecStopsAtOutputLimit` (sub-cases `nerdctl`, `lima`)

### Requirement: Debug exec reports how its cleanup ended
The agent SHALL report how cleanup ended: complete (the associated processes are gone and both streams reached
EOF), incomplete (the deadline passed first; the agent then releases its readers and keeps the memory bound), or
unsupported (a platform without process inspection). The CLI SHALL name an incomplete or unsupported cleanup
distinctly.

#### Scenario: The truncation and the cleanup reach the client
- **GIVEN** a team member and a cluster-scope caller running `cca exec` against an agent whose runtime truncated the
  output
- **WHEN** the response passes the agent, the API proxy and the CLI
- **THEN** the agent's `types.DebugExecResponse` has `truncated: true` and the cleanup state, the proxy delivers both
  unchanged, and the CLI prints the output, then on stderr a note per cleanup state, and exits 1; output that was
  not truncated exits as before
- Test: `agent/TestDebugExecReportsTruncatedOutput`; `api/TestNodeDebugExecKeepsTruncatedFlag`;
  `cmd/cca/TestExecReportsTruncatedOutput` (sub-cases `complete`, `incomplete`, `unsupported`, `not truncated`)

### Requirement: Debug exec acts only on processes associated with the exec
The agent SHALL act only on processes it associates with the exec through a verified runtime PID or session, the
exec's unique marker, the exec's identifiable output pipes, or a live parent link to such a process. It SHALL NOT
select a process by its command name, by ancestry that can no longer be established, or because it runs in the same
container. Terminating one exec SHALL NOT stop a process of another exec, or of the container itself, that was
never associated with it.

#### Scenario: Another exec and the container are not touched
- **GIVEN** a test container whose main process writes to the container log, and a second debug exec B in it that
  writes a line every 100 ms
- **WHEN** debug exec A runs `sh -c '(setsid yes A &); yes >/proc/1/fd/1 & exec yes'` and passes the limit
- **THEN** A's processes are gone; B's processes are alive and B's capture still receives new lines; the container's
  main process and its log writers are alive
- Test: `runtime/TestContainerdRuntimeConformance` and `runtime/TestContainerRuntimeConformanceWithNerdctl`
  (sub-case `ExecTermination/ConcurrentExecIsolation`; Linux test VM)

#### Scenario: Attribution survives PID reuse
- **GIVEN** a recorded `/proc` tree (fixture) and a signal recorder
- **WHEN** the termination set is built where a recorded PID now names a different process (other start time), a
  process sits in another PID namespace, a session has no live anchor, a pipe is also written by a process older
  than the exec, and the container's init holds the exec's pipe
- **THEN** none of those processes is signalled; the init case reports cleanup incomplete
- Test: `runtime/TestExecTerminationSetGuards` (sub-cases `reused pid`, `other namespace`, `unanchored session`,
  `older pipe writer`, `container init`)

### Requirement: A process that leaves the exec's session and output pipes is outside the termination guarantee
A process that creates a new session and closes or redirects the exec output pipes is outside this termination
guarantee. Per-exec cgroup containment would be needed to guarantee termination of every process descended from an
exec. Such a process SHALL NOT delay the debug exec response beyond the cleanup deadline or add to the output the
agent retains.

#### Scenario: A process that leaves the session and the pipes is outside the guarantee
- **GIVEN** a running test container on each real runtime
- **WHEN** debug exec runs `sh -c '(setsid sh -c "exec yes escaped >/dev/null 2>&1" &); exec yes'`
- **THEN** it returns truncated with cleanup complete; the foreground `yes` is gone; `yes escaped` is still running.
  The test records the survivor as the documented limitation, not as a termination, and removes it itself
- Test: `runtime/TestContainerdRuntimeConformance` and `runtime/TestContainerRuntimeConformanceWithNerdctl`
  (sub-case `ExecTermination/NewSessionRedirectEscapes`; Linux test VM)

### Requirement: A process that can no longer be attributed is outside the termination guarantee
A process that can no longer be attributed to the exec through the available runtime PID, marker, session or
output-pipe identities is outside the termination guarantee. M311 does not guarantee termination of such processes.
They remain subject to the container's configured resource controls and lifetime. The agent SHALL NOT signal such a
process, and SHALL report the cleanup state it observes. It MAY end by SIGPIPE when its output pipe closes.

#### Scenario: A process that can no longer be attributed is not guessed at
- **GIVEN** a running test container on each real runtime, and a `yes` started in it outside any exec
- **WHEN** debug exec runs `sh -c 'setsid env -i sh -c "yes; echo \$? >/tmp/writer-status" & exit 0'` (the first
  process is gone and the writer has no marker), and in a second case `env -i sh -c 'yes; echo $? >/tmp/writer-status'`
  (the first process clears its own marker); the wrapping shell records the writer's exit status in the container
- **THEN** in the first case, on both runtimes, cleanup is reported incomplete within 10 seconds, the output stays at
  4 MiB marked truncated, and no capture goroutine is left. The agent sends the unmarked writer no signal: it is never
  stopped, and within 30 seconds of the return it has ended with status 141 (SIGPIPE) because its output pipe has no
  reader left. The test fails if the writer is still running then (stuck on a pipe that was never released), if it
  ended by any other signal, or if no status was recorded. In the second case containerd stops the command through its
  runtime PID with cleanup complete. nerdctl, which reports no PID, reports cleanup incomplete; its first process
  still runs, so the runtime keeps the pipe and nerdctl cannot delete the exec. For 30 seconds from the return that
  writer is never stopped or signalled, and it either stays blocked writing to the pipe or ends with status 141. The
  `yes` outside the exec is running in every case. The test records each survivor as the documented limitation, not
  as cleanup. At the end it stops the container and checks that no process of the container and no container remain
- Test: `runtime/TestContainerdRuntimeConformance` and `runtime/TestContainerRuntimeConformanceWithNerdctl`
  (sub-case `ExecTermination/UnattributableProcessesUntouched`; Linux test VM)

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
