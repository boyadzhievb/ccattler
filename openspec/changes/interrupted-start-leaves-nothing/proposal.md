# Proposal

Milestone M374. **Both parts approved as a plan by the user on 2026-12-28, with the boundaries in design.md. No implementation is approved.**

## Why

When an agent stops or is killed while it starts a container, a process of that container can stay behind. The instance then never starts again on that node:
it stays `pending` with "a process still lives in /var/run/netns/cca-…" until somebody ends the process or the machine restarts.

Reproduced on cca-iso with v1.121.2-beta (2026-12-28, containerd 2.2.2, runc 1.4.0, 8 to 10 containers to start), the third round each time:

| How the agent ended | Left behind |
|---|---|
| `systemctl stop` | one `runc init`, its shim, runc's state `created`; no container and no task in containerd |
| SIGKILL | the same |

- The left process is runc's, not the workload: the container was created and never started.
- Ending the process by hand was **not enough**. runc still had its state for the ID, so the next start failed with "container with given ID already exists", and both
  instances were replaced under new IDs. A stateful instance is the worse case: it is bound to its node and its ID.

## What Changes

1. **A stop no longer cuts a container start in half.** An agent that is asked to stop lets the step under way end, for at most 5 s, then removes the container it has just created. The
   workload is not started any more. If the step does not end in that time, the stopping agent leaves the container alone, and the next agent deals with it.
2. **What an interrupted start left is removed by the next agent**, only with affirmative proof that the container is ours and was created but never started. For that the agent writes
   a durable mark before it creates a container and takes it back just before it starts the workload. The instance then starts under the same ID and with the same address.
3. **Unknown means keep and report.** Without the proof nothing is ended or removed: the instance waits, and the reason is shown.
4. **A container whose process still lives is not gone**, also when containerd no longer knows it. Until it is gone, its exclusive volume stays claimed.

Part 2 is a narrow exception to an approved rule of M360 (a network namespace in which a process lives stays until the process is gone). It is no general cleanup of old containers.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `instance-stop`: stopping the agent while it starts a container; a container whose process still lives is not gone.
- `container-network`: one exception to "nothing is removed without proof of absence", for a container that was created and never started.

## Compared with others

- **containerd's CRI plugin**, which Kubernetes uses, cleans up a failed start with a context of its own, so an ended request does not stop the cleanup. Point 1 does the same.
- **Kubernetes** gives every new attempt a new container ID, so a leftover never blocks the next one; it only uses resources. CCattler keeps the ID on purpose (names,
  addresses, volumes), so it has to remove the leftover.

## Out of scope

- **Setup (`init`) steps** and the containers they leave behind: M378.
- Leftovers of earlier versions: they have no mark, so they are kept and reported, as today. Restarting the machine removes them.
- Containers started through nerdctl: not examined.
- A frozen containerd or shim (M358's limits), and M364's lifecycle owner.

## Impact

- Code: `runtime/containerd_start.go`, `runtime/network_release.go`, a new small file for the leftover, `runtime/network_host.go`. One more field in the node's own network record file. No store key, no API, no command, no configuration.
- The agent runs the `runc` program, only to read the state of a leftover and to remove a proven one.
- One more small synced file write per container start (the mark is taken back).
- Stopping an agent can take up to 5 s longer when a start is under way.

## How it is proven done

Failing tests first; then on cca-iso the same stop and kill rounds (at least 30 each, old and new build), with a stateful instance among them; the reviews (`code-reviewer`
with Codex, patterns, and `security-audit`, because a root process ends another process); Test and one full Deploy Testbed run on the same commit.
