# Design: M311 — Team Members Cannot Exec Into or Read Logs of Their Own Instances

## Context

See proposal.md "Why". The current shape (graphs: `CALL_GRAPH.md` "Agent debug API through the API server proxy
(Flow 24)", `OBSERVABILITY_GRAPH.md` "Container Logs", `AUTHZ_GRAPH.md` "API Route Authorization" and "Instance
attribution"):

```
cca exec <id> -- args   → GET /api/state?prefix=placement/instance/{id}   (visibility: workload.read, team-filtered)
                        → POST /api/node/debug/{node}/exec  {"instance_id":…, "args":[…]}
cca logs <svc>|--instance → GET /api/state …observed/instance/ and placement/instance/{id}
                        → GET /api/node/debug/{node}/logs?instance=…&follow=…&previous=…
handleNodeDebugProxy (api/node_debug_proxy.go:56)
├── nodeDebugEndpointRules[endpoint] → method, capability
├── requireCapability(capability, ScopeCluster)          ← the bug: team grants never count
├── Get(observed/node/{node}/debug_address) → resolveAgentDebugTarget (mTLS pinned to the node)
└── reverse proxy, body and query forwarded untouched
agent: handleDebugExec decodes instance_id (no ID pattern); handleDebugLogs reads Query().Get("instance") (pattern)
route registration (api/server.go:438): no instrumentedHandler, no withStreamReauthorization
```

What already exists and is reused:
- Instance → service at one store revision, with job instances and unmapped IDs counted as not service instances:
  `tenant.InstanceAttributionMemo.ServiceOf` (M296 D2).
- Service → owner: `tenant.ServiceOwnerMemo.OwnerOf`.
- Both read `Server.serviceOwnerStore`, the raw store. These lookups write no audit entry; that is M230 group 13's
  rule for visibility lookups.
- Team set from grants: `resolveWorkloadVisibility` (api/visibility.go:45), from
  `GrantedScopes(principal, workload.read)`. A cluster grant gives all teams, an exact `team/<name>` gives that team,
  and nothing else counts.
- Stream re-authorization: `withStreamReauthorization` (api/stream_reauthorization.go:76, M216). It re-runs
  authentication and a route's access check every 30 s ±20 %. A changed fingerprint or a refusal ends the stream,
  with a `stream.close` audit entry.

## Goals / Non-Goals

**Goals:**
- One decision function for "may this principal use this capability on this instance", used at the request and at
  every re-check.
- The team set comes from the same code as visibility, so the two can never disagree about which grants count.
- No new store reads on the cluster-scope path.

**Non-Goals:**
- Changing the agent's authorization. The agent still trusts only the API server's certificate (Flow 24).
- Stream slots for logs follow. A logs follow takes no slot of the per-principal or total cap today, at any scope;
  this stays as it is (see Risks).
- Metrics for the debug route, which has no `instrumentedHandler` today.

## Decisions

### D1: One instance-access decision, with the cluster path unchanged

`authorizeInstanceDebug(principal, capability, instanceID) → (scopeFingerprint, error)`, the one decision function:
1. If `AuthorizeAPI(principal, capability, ScopeCluster, nil)` passes, return `"cluster"`. No lookup is made, so
   admins keep reaching platform-owned and unmapped instances, and the path does not depend on the store.
2. Otherwise take the team set from the capability's grants. `resolveWorkloadVisibility` becomes
   `resolveCapabilityTeams(authorizer, principal, capability)`. Visibility calls it with `workload.read`; the debug
   check calls it with the endpoint's capability. An empty set is refused.
3. `ServiceOf(instanceID)` on a fresh `InstanceAttributionMemo` over `serviceOwnerStore`. Not a service instance
   (job, no mapping, unknown) is refused.
4. `OwnerOf(service)` on a fresh `ServiceOwnerMemo`. An owner `""` (platform-owned) or an owner outside the team set
   is refused.
5. Otherwise return `"team:<owner>"`.

All refusals use one error and one 403 body: "forbidden: <capability> is not granted for instance <id>". A lookup
error (steps 3 and 4) is a separate error that the proxy answers with 503 "instance ownership could not be checked".
The proxy runs the decision before it reads `debug_address`, so a refused request reads nothing else and reaches no
agent.

Alternatives considered:
- `AuthorizeAPI(capability, TeamScope(owner), resourceContext)`. It would also let ABAC conditional policies (for
  example `resource.team in subject.groups`) grant debug access. Visibility deliberately ignores membership and
  policies. If debug access honoured them, a principal could exec into an instance it cannot list. Rejected.
- Resolving the owner in the CLI and sending it. Rejected: the scope must come from the store, never from the
  request.

### D2: The checked instance is the forwarded instance

- **Exec:** `DebugExecRequest` moves from `agent` to `types`; the agent, the proxy and the CLI use the one type.
  - The proxy reads the body within its existing limit (`maxSmallRequestBodyBytes`) and decodes it once. It checks
    `instance_id` and `args` (the same "required" rule as the agent), runs D1, and replaces the outgoing body with
    `json.Marshal` of the decoded struct (`ContentLength` set).
  - Go's decoder takes the last of duplicate keys and matches keys case-insensitively. Re-encoding means the agent
    parses exactly one `instance_id`, the one that was checked, whatever the agent's decoder does.
- **Logs:** `Query()["instance"]` must have exactly one value, otherwise 400. The outgoing `RawQuery` is set to the
  parsed values re-encoded, so the agent's `Query().Get` sees that one value.
- **ID pattern:** both endpoints require `runtime.InstanceIDPattern`, before D1 and for every caller. Logs already
  required it at the agent (M238 D7). Exec now gets it too, closing the path where an exec ID reached
  `LoadContainer` unchecked.

Alternative considered: forwarding the original bytes after decoding a copy. Rejected, because the agent's parse
could differ from the proxy's (duplicate keys, a future agent decoder, a version skew during a rolling upgrade).

### D3: A logs follow is a re-authorized stream that is cut, not framed

- **Wrapping:** the debug route is wrapped in `withStreamReauthorization(instanceLogStreamAccess, …)`.
  - `isStreamRequest` treats a debug request as a stream only for the `logs` endpoint with `follow=true`. Exec, plain
    logs and the node-level endpoints pass straight through, as today.
- **Access check:** `instanceLogStreamAccess` parses the node path and the `instance` parameter and returns D1's
  fingerprint for `workload.read`. Each re-check therefore re-resolves the instance and its owner. These end the
  stream: a revoked team grant (refused), a moved owner (refused, or a different `team:` fingerprint), and a cluster
  grant replaced by a team grant (`cluster` → `team:…`).
- **Answer at open:** for this route the wrapper writes the D1 answer unchanged, the same 403 body or 503. The
  spec's "refused alike" holds for follow requests too. Other routes keep their "access denied: …" body.
- **Ending:** the wrapper's `end` cancels the stream context. The reverse proxy's outgoing request is cancelled, its
  body copy fails, and the response is aborted (`http.ErrAbortHandler`), so the client sees the chunked body cut.
  - The wrapper must not write an SSE close frame on this route. That is a per-route property passed to the wrapper,
    not a side effect of the abort: a log stream is plain text, and an `event: closed` line would be printed as a
    log line.
- **Lifetime and audit:** unchanged from the other streams. The credential deadline applies, or one hour for a
  credential without expiry, and every forced end leaves a `stream.close` deny entry naming the request path.
- **CLI:** `streamContainerLogs` checks the `io.Copy` error. A read error after the 200 prints "log stream ended
  unexpectedly; reconnect" and makes `cca logs` exit 1. A clean end (EOF) stays exit 0. The CLI cannot tell a
  re-authorization end from a lost connection, and the message says only what it knows.

Alternatives considered:
- An SSE close frame for logs. Rejected: it changes the logs wire format for every client.
- A trailer header with the reason. Rejected: the CLI would need a new parser, and the reason is already logged and
  audited on the server.
- Leaving logs follow unchecked and filing it separately: plan option B, not chosen.

### D4: No exec audit entry in M311

Exec writes no audit entry of its own at any scope; the only entry is the store read of `debug_address`. Adding one
(who, which instance, allow or deny, maybe the argv) is a separate decision about audit coverage and the size of
audit entries. It is out of scope by the approved plan.

### D5: Tests that prove it on the real paths

- **API tests** use the existing proxy fixture (`api/node_debug_proxy_test.go`) with a fake agent that records the
  path, query and body it receives. "The agent receives no request" is asserted on that record, not inferred from the
  status.
  - The owner and mapping facts are written to the fixture store. The lookup-failure case wraps `serviceOwnerStore`
    in a store that fails the mapping or owner read.
- **Canary matrix:** `canaryRouteClassification` keeps the route entry. A new `canaryDebugEndpointClassification`
  classifies each `nodeDebugEndpointRules` endpoint: logs and exec team-visible, the rest cluster-only. An endpoint
  added to `nodeDebugEndpointRules` without a class fails the matrix.
  - For each canary instance, the payments reader gets logs from the fake agent for payments instances only, and
    403 for frontend and platform ones.
  - The fake agent echoes the instance, so a leak would carry the canary name.
- **Replay:** `team-member-debugs-own-instance`.
  - `run.sh` gets a step field `retry_seconds: N`: the step is re-run every 5 s until its assertions pass or N
    seconds have passed, and every attempt goes into the transcript.
  - `run.sh` gets a step field `capture: {name, pattern}`. Once the step's assertions pass, it saves the one match
    of `pattern` in the output under `name`. Zero matches or more than one fail the step. Later steps' commands and
    `must_contain` / `must_not_contain` patterns use it as `${name}`. (User decision 2026-12-12, fix A; the earlier
    plan used stateful ordinal IDs, which proved unreliable.)
  - `{{registry}}` in a case file's content is replaced by the `registry:` value of the environment's values file
    (`test/e2e/deploy.ccv`, `test/e2e/e2e-lan.ccv`). A missing value fails the run, with no public fallback.
  - `run_selftest.sh` gets cases for each field:
    - a step that passes on the third attempt, and one that never passes and fails at the deadline;
    - a capture with exactly one match used by a later step, one with no match, and one with two matches;
    - a missing registry value.

### D6: Terminating a debug exec at its output limit (user decision 2026-12-13, option A)

Measured on containerd 2.2.2, runc 1.4.0 and nerdctl 2.0.3 (tasks 3.4): runc makes every exec's first process a
session leader; the shim holds the read end of each exec's stdout and stderr pipe and copies them to FIFOs; orphans
are reparented to the container's init. The containerd shim passes no cgroup to `runc exec`, so a per-exec cgroup is
not reachable through either runtime.

- **Identity.**
  - Each exec gets a random 128-bit marker, `CCA_EXEC_ID=<hex>`, in its environment (containerd: the process spec's
    `Env`; nerdctl: `exec -e`). The marker associates sessions and pipes with the exec; being marked alone does not
    put a process in the termination set, so a process that leaves both the session and the pipes survives, as the
    first limitation says. Only a match is checked; the agent never logs or keeps another variable of a tenant
    process.
  - The first process: containerd reports its PID (`process.Pid()`); it counts as alive only after a pidfd is opened
    and the runtime still reports the exec running. On nerdctl it is the marked process whose parent is the shim; a
    command that clears its own environment (`env -i yes`) is therefore not identified on nerdctl.
  - The container: its init PID (containerd task PID, `nerdctl inspect` `.State.Pid`), the shim (the init's parent)
    and the PID namespace (`stat` of `/proc/<init>/ns/pid`). The exec's start is recorded as boot-clock ticks
    before the exec starts.
- **Termination set** (inside the container's PID namespace only):
  - **Sessions:** the first process's session while it is alive, and the session of every marked process that is
    not its own session leader. A session ID is never reused while the session has a member, so a live member
    anchors it against PID reuse. This can add a session a descendant created; its members are the exec's own.
  - **Pipes:** pipes whose read end the shim holds and that an associated process (first process, marked process,
    session member) holds for writing, on any fd. A pipe that a process older than the exec also writes is dropped,
    so `>/proc/1/fd/1` never makes the container's log pipe the exec's. Pipes are compared by `stat` of
    `/proc/<pid>/fd/<n>` (device and inode), never by link text; write access comes from `fdinfo` flags. A pipe inode
    is not reused while the shim holds its read end. Only descriptors whose file type is FIFO (`S_IFIFO`) count, on
    the shim's side and on the process's side (user decision 2026-12-13, V3): anonymous descriptors (epoll, eventfd,
    inotify) share one device and inode, and regular files and devices are never pipes. A descriptor whose type or
    access cannot be read never widens the set; if that leaves the selection uncertain, the cleanup is incomplete
    (or unsupported where inspection is not available). A descriptor is stat-ed only when its link names an
    anonymous pipe (`pipe:[…]`), so the sweep never touches a file on a filesystem that can block; named FIFOs are
    not candidates (user decision 2026-12-13, rework 3).
  - **Bounded sweep:** the stop sequence never waits for the sweep past the cleanup deadline. A sweep still
    running then is left behind, the runtime kills the exec, the streams are released and the cleanup is
    `incomplete`; processes the sweep already stopped receive SIGKILL (user decision 2026-12-13, rework 3).
  - **Set:** the members of those sessions, every process holding one of those pipes for writing, and their
    descendants through parent links that still exist (today's containerd tree kill, kept so a probe timeout on
    containerd stops no fewer processes).
  - **Never:** a process chosen by command name, by ancestry that can no longer be established, or only because it
    runs in the container; the container's init (if it holds the pipe, cleanup is incomplete; stopping the container
    is the agent's lifecycle decision, not exec's); processes outside the namespace (the shim, the host).
  - **No association left:** when the limit is reached and no process associated through the runtime PID, the
    marker, a session or an output pipe remains, the set is empty. The remaining processes are the second
    limitation; the agent does not guess, and cleanup ends complete or incomplete by whether the streams reach EOF.
- **Signals.** Every signal goes through `pidfd_open`; start time (stat field 22, parsed after the last `)`) and
  namespace are checked again after the pidfd is open, then `pidfd_send_signal`. SIGSTOP is repeated until the set is
  stable (at most `processTreeFreezePasses`), then SIGKILL.
- **Cleanup** (`execCleanupDeadline`, a named constant, about 5 s):
  - The agent keeps reading and discarding until both streams reach EOF. **Complete:** the set is gone and EOF
    arrived. **Incomplete:** the deadline passed first, `/proc` could not be read, or the init holds the pipe. The
    agent closes its ends of the streams (containerd: the FIFOs before `Delete`, which runs under a bounded
    context; nerdctl: kills the client's process group), so no reader or goroutine waits for an EOF that never comes.
    **Unsupported:** the runtime host is not Linux (Lima on macOS): the client is stopped as today.
  - The 2 s grace that today ends the copy silently is removed: an end without EOF is incomplete, never success.
  - The state is a typed value on `ExecCaptureResult` and `types.DebugExecResponse.Cleanup` (`complete`,
    `incomplete`, `unsupported`; only with `truncated`). The CLI prints one note per state and exits 1.
- **Per runtime.** containerd: one routine replaces `terminateExecProcessTree` on both stop paths (limit and
  cancellation). nerdctl: the sweep runs in the container while the client keeps draining; the client then ends by
  itself and is killed only after the deadline. nerdctl's cancellation path (probe timeout, a closed client) keeps
  stopping only the client; that existing gap is outside M311 (see Risks).
- **Isolation.** Another exec's processes enter the set only if a process of this exec holds that exec's pipe for
  writing: it must have opened `/proc/<pid>/fd/<n>` of the other exec (ptrace-read access, which needs the same
  rights that would let it kill that process) or received the fd over a socket. Forging another exec's marker only
  makes the forger's own processes associated.
- **Tests:** one termination suite (`runtime/exec_termination_contract_test.go`) runs against both runtimes that
  production can select on Linux (`cmd/cca/command_agent.go`: `containerd`, `container`), as the contract-suite rule
  requires; the simulator has no processes. The containerd sub-case `DebugExecStopsAtOutputLimit` moves into the
  suite as `ExecTermination/SameSessionWriters`, keeping its `sh -c 'yes & yes'` command. The fixture test covers
  what a live run cannot force (PID reuse).

## Flow

Alters Flow 24 (Agent Debug API Access) in `design/runtime-invariant-flows.md`:
- the endpoint table gets a scope column: exec and logs at the instance's team or cluster; the rest cluster only;
- "What must hold" gains the D1 rule, the D2 binding and the logs-follow re-authorization.

Flow 25's list of re-authorized streams gains `logs?follow=true`. `AUTHZ_GRAPH.md`'s route table row for
`/api/node/debug/` changes its capability and scope columns. `CALL_GRAPH.md` Flow 24 and `OBSERVABILITY_GRAPH.md`'s
logs read path show the new check.

Flow 24 also states the exec output bound (D6): the termination set, the three cleanup states and both
limitations. `EXTENSIBILITY_GRAPH.md` (capture policies paragraph) and `CALL_GRAPH.md` (Flow 24) show the new
termination routine.

## Failure cases

| Case | What happens |
|---|---|
| Caller has the capability at cluster scope | Forwarded as today, with no lookup |
| Team caller, own service instance | Forwarded with the re-encoded body or query |
| Another team's, platform-owned, job, unmapped or unknown instance | 403, the same body; no agent request |
| Grant at `team/x/sub`, a node scope, or team membership only | 403, the same body |
| Mapping or owner read fails | 503; no agent request |
| Mapping moves while D2 resolves (job created or deleted) | D2's revision fence: a job is never a service instance (M296) |
| Invalid instance ID, repeated `instance`, missing `instance_id` or `args` | 400; no lookup, no agent request |
| Node-level endpoint at team scope | 403 from the cluster check, as today |
| Follow: grant revoked, owner moved, scope changed | Ended within one interval; cut, no frame; `stream.close` audited; CLI exit 1 |
| Follow: store read fails at a re-check | Ended (fail closed); the client reconnects and gets 503 or the stream |
| Follow: credential deadline or 1 h lifetime (no expiry) | Ended, as other streams |
| Agent unreachable or node without debug address | Unchanged: 502 or 404 after D1 allowed |
| Instance deleted between check and agent call | The agent answers "not found", as today |
| Debug exec passes 4 MiB, writers in the exec's session | Truncated; session and pipe holders stopped; cleanup complete |
| A writer moved to a new session but holds the pipe | Stopped as a pipe holder; complete |
| First process gone, a marked writer remains | Its session and pipes associated through the marker; complete |
| A process left the session and the pipes (setsid + redirect) | Survives (first limitation); cleanup can still be complete |
| First process gone, the writer cleared its marker (`setsid env -i yes & exit 0`) | Not associated: untouched (second limitation); the pipe stays held, so incomplete at the deadline |
| The command clears its own marker (`env -i yes`) | containerd: stopped through its runtime PID, complete. nerdctl: no PID, untouched (second limitation), incomplete |
| A process outside the container or the init holds the pipe | No EOF; incomplete at the deadline; readers released |
| `/proc` unreadable on a Linux host | Client or IO stopped; incomplete |
| Lima on macOS | Client stopped; unsupported |
| Another exec running in the same container | Untouched unless it holds this exec's pipe |
| A writer redirected to `/proc/1/fd/1` | The log pipe is not associated; the container's processes keep running |

## Store keys

Read only. M311 writes no fact, so there is no change budget or transaction limit to consider.

| Key | Read by | Other writers | Fencing |
|---|---|---|---|
| `observed/instance/{id}/service` | D1 step 3 (D2 of M296) | node agent (single writer per instance) | M296 D2: compare at the mapping's ModRevision together with the job marker absent |
| `derived/instance/{id}/job_owner` | D1 step 3 | job controller (leader) | the same transaction compare |
| `desired/service/{name}/owner` | D1 step 4 | `cca apply` through `/api/apply` | single read; an owner change during a follow is caught at the next re-check |
| `observed/node/{node}/debug_address` | proxy, after D1 | node agent | unchanged |

## Risks / Trade-offs

- **Ordinal-ID reuse** (accepted residual, approved plan).
  - A stateful service's IDs come back (`{service}-0`) when it is deleted and a service with the same name is
    created again. Service names are unique across the cluster, so this needs an admin to delete the service first.
  - If the old container still runs on a node while the new service's mapping is published, the new owner's member
    reaches the old container.
  - The same residual exists for `/api/state` facts on a reused ID. A later fix would have the agent compare the
    container's service label with the mapping.
- **TOCTOU between D1 and the agent call.** The ID is fixed. Only an owner change in that window, of a few
  milliseconds, would matter: an exec runs once with the old decision, and a follow is caught at the next re-check.
- **Log follows end after one hour with the local token, at cluster scope too.** `cca watch` already behaves this
  way. Scripts that tail logs for longer must reconnect, and the CLI's exit 1 says so.
- **A transient store error ends a team follow.** The cluster path makes no lookup and is not affected. This follows
  the fail-closed rule of team streams (M296 D5).
- **No stream slot for log follows** (pre-existing, unchanged). A principal can hold many log follows, each with an
  agent connection. With M311 this includes team members. If wanted, it can be a separate item: log follows take a
  slot like the other streams.
- **Processes the agent cannot associate survive** (both approved limitations). They stay inside the container's
  resource limits and lifetime and cannot grow the agent's memory.
- **The marker is visible to the command** (`env` shows `CCA_EXEC_ID`). It is random per exec and grants nothing.
- **Incomplete cleanup leaves shim state:** the shim's copy goroutine and the exec FIFO stay until the last writer
  ends or the container stops.
- **nerdctl cancellation stops only the client** (pre-existing: probe timeout, closed `cca exec`). Proposed as its
  own bug milestone; M311's probe decision is unchanged.

## Migration Plan

- No data migration. The CLI already sends exactly `instance_id` and `args`, and one `instance` parameter.
- The exec response gains `truncated` and `cleanup`, both optional and both new in M311, so no released agent sends
  one without the other; an older CLI ignores them.
- Rolling upgrade: an old agent receives a body with the same two fields. An old CLI against a new server works the
  same. A new CLI against an old server gets today's cluster-only behaviour.
- Rollback: reverting the change restores the cluster-only check.

## Decisions with the user

- **2026-12-11, filed by the user:** exec and logs at the instance's team scope, the way `/api/state` decides
  visibility; node-level endpoints cluster-only; deny by default; tests for own instance, another team's instance
  and node-level endpoints.
- **2026-12-12, the user approved the discovery plan** (plan mode, then `ExitPlanMode`). It recommended:
  - D1 as described;
  - D2 binding with re-encoding;
  - D3 option A, logs follow re-authorization in M311 (the plan marked it the user's choice; it was approved with the
    plan and is confirmed by the go on this proposal);
  - D4: no exec audit entry;
  - the ordinal-ID reuse accepted as a residual.
- Implementation starts only after the user's go on this proposal. Section 1's tests are shown failing on the base
  first (the stop point at task 1.13).
- **2026-12-12, the user's go on this proposal for section 1** ("yes").
  - Before the go, the user was told two things: D3 option A had been taken from the plan approval, and log follows
    take no stream slot (recorded under Risks).
  - No change was asked for, so D3 option A stands.
  - The go covers section 1 only. Section 2 waits for the stop point (1.13).
- **2026-12-12, the user approved fix A for the replay case** after its base run (task 1.12) showed the case
  broken. Short image names don't pull on the deploy cluster (M252). Stateful ordinal IDs are not reliable (the M214
  finding, reproduced). The changes:
  1. **Image:** `{{registry}}/nginx:1.27`, filled in by `run.sh` from the environment's values file
     (`test/e2e/deploy.ccv` for `--env deploy`). A missing registry value fails the run with a clear message. There
     is no fallback to a public image.
  2. **Instance selection:** no `stateful` and no hardcoded `adv-td-pay-0`. A new `capture` step field lets the
     admin discover the running payments and frontend instances. Later steps pass the exact container name, which
     the CLI accepts, to `cca exec`.
     - Safeguards set by the user: the admin identity only discovers and captures. Every exec and logs step of the
       contract runs with the team member's (or exec-only user's) credentials.
     - The target is selected deterministically: the capture requires exactly one match. The pattern includes the
       instance being `1/1 running`, so it is verified running before it is captured.
     - The admin's own exec positive control is replaced by these captures, which already prove both instances
       run.
  3. **Spec:** the scenario "A team member debugs its own instance on a real cluster" now refers to services and
     their running instances instead of stateful services and `adv-td-pay-0`. This is the one change to the frozen
     spec, recorded here.
  - Dropping `stateful` here does not fix the stateful random-ID defect. That stays a separate product bug with its
    own milestone, ordered after M249 and M250 and before M306–M309 (user decision, same date).
  - The replay must still prove the team authorization boundary, not only that exec works.
- **2026-12-12, the user approved renaming the replay services to `adv-tdx-pay` and `adv-tdx-front`.** This is a
  replay-fixture isolation decision, made after the second base run.
  - Why: the first run stored `desired/service/adv-td-{pay,front}/stateful = true`. The CLI and DSL cannot remove
    that flag (no `stateful false`, no service delete). Reusing those services made the case depend on execution
    history on the persistent deploy cluster.
  - Every reference is renamed consistently: configuration, capture selectors, assertions, steps and the spec
    scenario.
  - The old `adv-td-pay` and `adv-td-front` stay untouched at 0 instances, with no cleanup workaround.
  - The capture still takes the actual running instance's container name (10-hex ID). Ordinal IDs are not accepted
    as an alternative.
  - This is not a fix for M313 (stateful random IDs, first seen in M214) or for M244 (apply never removes a field).
  - Acceptance: the case works on repeated runs against the persistent deploy cluster, without a clean cluster.
- **2026-12-12, the user's go for section 2** ("go"). It came at the stop point (1.13), after all section 1 results
  were reported:
  - 8 Go tests fail on the base for the stated reasons, and the 2 guards pass;
  - the replay runner self-test passes 35/35;
  - two back-to-back base replay runs fail only on the team member's own logs and exec.

  Section 2 commits are implementation progress, not approval of the milestone. Section 3 (checks, reviews, closing
  run) stays.
- **2026-12-12, the user approved authorization before input validation** for an invalid instance ID. This resolves
  a conflict between D2 ("400 for every caller") and the existing `api-route-authorization` requirement that every
  route refuses a principal without the required capability (`api/TestEveryRouteRefusesPrincipalWithoutGrants`).
  - A caller with no applicable grant gets 403, whether or not the instance ID is malformed.
  - A caller holding the capability at cluster scope or at a team scope gets 400 for an invalid ID, before any store
    lookup.
  - The requirement "The instance checked is the instance the agent receives" is amended to: "An invalid instance
    ID SHALL return 400 for every caller that holds the capability at cluster scope or at a team scope, before any
    lookup." This is the user's sentence in the spec's normative form.
  - Tests must prove both sides (task 2.9): authorized callers get 400 with every lookup failing, so no lookup ran
    before it; callers without the capability get 403, even with malformed IDs.
- **2026-12-12, the user's decision on review round 1:** fix M-1 and all 13 Low findings except L4, in one rework
  commit.
  - **M-1 is a security issue and belongs in M311.** Opening exec to team members without bounding its output lets
    one team exhaust memory outside the container's limits and disrupt other tenants.
  - **Approved requirement**, to add to the M311 spec:
    > The node agent SHALL impose a maximum of 4 MiB on the total output captured from an exec request. When output
    > exceeds this limit, the agent SHALL terminate the exec process, return the captured output marked as
    > truncated, and the CLI SHALL report truncation and exit non-zero.
  - **Implementation details set by the user:**
    - The 4 MiB is stdout and stderr combined, not per stream.
    - The limit is enforced while capturing. Truncating after an unbounded buffer has grown does not fix it.
    - The exec process and its descendants are terminated, not only the immediate wrapper. The process is reaped,
      and no output-reader goroutine can stay stuck.
    - The truncation flag goes through `types.DebugExecResponse` and is preserved through the API and the CLI.
    - The limit applies to every caller, cluster-scope exec included. That also fixes the pre-existing exposure.
  - **Tests required:**
    - output below, exactly at and above the limit;
    - combined stdout and stderr;
    - termination of a process that keeps writing;
    - propagation of the truncation flag;
    - the CLI's non-zero exit and its note;
    - both runtime implementations (containerd and nerdctl).

    The new tests fail on the base code and pass on the rework.
  - **Lows:** fix L1–L3 and L5–L13. L4 stays unchanged: the `workloadVisibility` name is kept, because a rename with
    no behavioural benefit is churn. The commit carries no unrelated graph corrections.
  - **Verification:** no second full review round is required. The main session's focused check must verify M-1's
    process termination and memory bound independently, not only the response flag. Then the full Deploy Testbed
    run follows. The round 1 security PASS stays valid for the authorization checks, but it does not cover the newly
    fixed output path.
- **2026-12-12, accepted by the user:** a team logs follow is checked twice at open, by the re-authorization
  wrapper and by the handler, so it makes the instance lookup twice. The cluster path makes none. This is not a
  reason to expand M311 or to weaken either check.
- **2026-12-13, the user's decision on exec probes (option C).** Exec probes (`agent/probes.go:403`, `runExecProbe`)
  capture output through the same `ExecCapture` as debug exec.
  - **The invariant:** every path that captures exec output keeps the agent's memory bounded. Whether the process
    is stopped depends on the caller's contract.

    | Caller | Output handling | On reaching the limit |
    |---|---|---|
    | Debug exec | up to 4 MiB, stdout and stderr combined | stop the process and its descendants; truncated response; the CLI exits non-zero |
    | Exec probe | only the diagnostic tail (`maxProbeOutputLogBytes`, 512 bytes), the rest drained | keep running; the exit status decides the result |

  - A probe's existing timeout still ends a command that does not finish. A probe is never failed only for its
    output volume, so no instance is replaced or drained for it.
  - **The two policies are explicit in the runtime API.** Every `ExecCapture` call names its capture policy
    (stop-at-limit or keep-tail) as a typed value, and a missing policy is refused, never defaulted. Truncation is a
    field of the returned result, not only an error string, so it cannot be dropped silently. No caller wraps its
    own buffer.
  - **Tests required, for both runtimes (containerd and nerdctl):**
    - a successful probe that writes more than 4 MiB still passes;
    - a failed probe that writes more than 4 MiB still fails and keeps its diagnostic tail;
    - captured memory stays bounded whatever the output volume;
    - debug exec still stops at 4 MiB and reports truncation.
  - **Where the rules live** (main session, 2026-12-13): both rules go in a new capability `exec-output-capture`,
    inside this change, because the invariant spans both callers. The debug exec rule is the user's approved
    requirement, verbatim.
  - **The containerd tests** run only as root with a containerd daemon, so CI skips them. The main session runs the
    compiled conformance tests as root on a deploy worker VM, on the base (must fail) and on the rework (must pass).
    The live check after the Deploy run comes on top.
- **2026-12-13, the user's decision on exec termination (option A, with refinements).** The real-runtime
  measurements (tasks 3.4) showed the earlier requirement unmet: nerdctl stops nothing in the container, containerd
  only a live first process's tree. Every descendant cannot be stopped through containerd or nerdctl, so the
  requirement now names an enforceable set: the exec's original session and every write holder of its output pipes,
  on Linux hosts, with stated limitations. It replaces the 2026-12-12 requirement and its "the exec process and its
  descendants are terminated" detail, the earlier text in `specs/exec-output-capture/spec.md`, and "stop the process
  and its descendants" in the table above.
  - **Four conditions:** isolation between concurrent execs, with PID-reuse guards; both kinds of pipe holder
    stopped; incomplete cleanup reported distinctly, with memory and goroutines bounded; the setsid-with-redirect
    escape tested as the limitation.
  - The probe decision is unchanged. Tests fail on the base (68ee17b) and pass on the change, on both real runtimes;
    the fake-nerdctl test stays for command construction. A focused security review covers discovery and kill. No
    production code before the amended requirement, design and failing tests are reviewed.
  - **Attribution gap (option A):** the termination mechanism acts only on processes associated with the exec
    through a verified runtime PID or session, its unique marker, or its identifiable output pipes. Once those are
    gone, the agent does not guess by command name, by ancestry that can no longer be established, or by the
    container. The user's limitation, verbatim: "A process that can no longer be attributed to the exec through the
    available runtime PID, marker, session or output-pipe identities is outside the termination guarantee. M311 does
    not guarantee termination of such processes. They remain subject to the container's configured resource
    controls and lifetime."
  - **Rejected:** B1, a containerd `binary://` IO relay (a containerd-specific workaround); B2, nerdctl exec through
    the containerd API (a substantial runtime change that does not remove every gap); C, holding M311 for per-exec
    cgroup support that is not available.
  - **Main session's reading, recorded for review:** descendants reached through a parent link that still exists
    (today's containerd tree kill) count as established ancestry, so the spec lists them among the associations.
  - **Spec layout (main session, for review):** strict validation allows at most 500 characters of text per
    requirement and needs SHALL or MUST in each. The approved text is therefore split across six requirements in
    its own order, with its wording unchanged. Two sentences were added only to meet the SHALL rule, one per
    limitation requirement: "Such a process SHALL NOT delay the debug exec response beyond the cleanup deadline or
    add to the output the agent retains." and "The agent SHALL NOT signal such a process, and SHALL report the
    cleanup state it observes." Both restate D6.
  - D6 records the design.
- **2026-12-13, the user's decision on the unattributable writer (option A).** On base containerd the unmarked
  writer of `UnattributableProcessesUntouched` ended although nothing selected it, so the scenario's "still running"
  could not hold. The user, verbatim in substance: the unattributable writer may terminate through SIGPIPE when the
  exec output pipe is closed, but the agent must never signal it. Allowed: the agent releases its readers and
  deletes the exec, the runtime closes the pipe, and the writer receives SIGPIPE because no reader remains. Not
  allowed: the agent sends SIGTERM, SIGKILL or another termination signal to a process it cannot reliably attribute
  to the exec. Keeping the writer alive would make the agent retain the exec and its resources until the container
  stops, an avoidable leak that conflicts with the cleanup design.
  - The limitation stays explicit: the agent does not guarantee termination of unattributable processes; it
    guarantees that it does not deliberately kill them.
  - The test records the writer's exit status inside the container (a wrapping shell writes `$?` to a file) and
    passes only on 141 (SIGPIPE). It fails on any other signal, on a missing status, and on a writer still running
    when the bound ends, which means a pipe that was never released. Option B (keep the writer alive by not
    deleting the exec) was rejected.
  - **Bound, main session's measurement (VM, 2026-12-13):** through nerdctl, after the client is killed, the writer
    was still blocked in `anon_pipe_write` at 3 s and had ended with 141 about 10 s after the kill, in three of three
    runs; the runtime closes the pipe, the agent sends nothing. The scenario's 30 s bound is three times that.
    Through containerd the agent closes the FIFOs and deletes the exec itself, so the pipe closes at the return.
- **2026-12-13, the user's decision on the still-running unattributable exec on nerdctl (option A; B2 stays
  rejected).** The rerun on base showed case 2 (`env -i sh -c 'yes; …'`) blocked in `anon_pipe_write` after 30 s on
  nerdctl. The exec's first process still runs, so the runtime keeps the exec and its pipe; nerdctl cannot identify
  it once the marker is removed and cannot delete the exec through its CLI. The writer can therefore stay blocked
  until the container stops, which the approved attribution limitation already covers.
  - Case 1 (the first process has exited) keeps the strict rule on both runtimes: status 141 within 30 s.
  - Case 2 on nerdctl: the agent does not signal the writer; it stays blocked or exits with 141 if the runtime
    closes the pipe on its own; the test records it as the documented attribution limitation, not as cleanup;
    stopping the container removes the writer and leaves no process or container behind.
  - Cleanup states stay honest: this case never reports complete while the writer is alive. The 4 MiB bound and the
    termination of processes that can be attributed are unchanged.
  - Two test corrections approved: removing the status file must succeed before each case, so case 1's status can
    never satisfy case 2; the 30 s window starts the instant the capture returns.
- **2026-12-13, the user's go for the task 3.5 implementation.** Asked after the 3.5 tests failed on base on both
  runtimes (6911a6c); the user deferred it for weekly usage, then answered "continue" in the next session. D6 is
  implemented on both runtimes by `lead-developer` as specified; the 3.5 tests are unchanged.
- **2026-12-13, the user's decision on V3 (option A): candidate pipes are FIFOs only.** Found in the main-session
  verification of d60fc20. The implementation took every read-only shim descriptor as an exec pipe. A probe on the
  VM showed the shim holding `anon_inode:inotify` read-only. That descriptor has the same device and inode
  (17:1078) as every epoll, eventfd and timerfd. So an exec process using epoll made every epoll user in the
  container a "pipe writer". The effects were a false `incomplete` when the init uses epoll, and signals to newer
  processes, such as another exec or an exec probe. That breaks the approved isolation invariant, so V3 is fixed,
  not documented as a limitation. Required:
  1. Only descriptors whose file type is FIFO (`S_IFIFO`) with matching device and inode are candidates.
  2. The guards test builds real named pipes at run time; git cannot store FIFOs. Its assertions stay as they are.
  3. A new guard case: the shim and a newer process share the epoll/inotify identity; the newer process receives no
     signal.
  4. A separate test keeps the regular-file rejection: a regular file shared by the shim and a process is never a
     pipe. That coverage is not lost when the old stand-ins are replaced.
  5. When descriptor inspection fails or a type cannot be established, the candidate set is never widened; the
     cleanup is reported incomplete or unsupported.
  - The PID-reuse, namespace and concurrent-exec protections stay mandatory. Rework 2 is separate from rework 1
    (fbbf076): its own commit and tests.
- **2026-12-13, the user's go for rework 3: the stop sweep never blocks the exec.** Found in review round 2
  (`code-reviewer`, Medium, confirmed by code path).
  - The problem: the sweep stats every descriptor of every container process, and that stat reaches the open
    file. On a hard-mounted NFS volume whose server is unreachable, it blocks without limit. The exec never
    returns, and a timed-out exec probe stops every probe on the node. Reading a process's environ needs its
    mmap lock and can stall the same way.
  - The user approved my proposal ("Yes"):
    1. A descriptor is stat-ed only when its link text names an anonymous pipe (`pipe:[…]`); reading the link
       never touches the file. For those, requirement 1 of V3 still holds: `S_IFIFO`, matching device and inode.
       Named FIFOs are no longer candidates; the containerd shim gives exec processes anonymous pipes.
    2. The stop sequence never waits for the sweep past the cleanup deadline. A sweep still running then is left
       behind: the runtime kills the exec, the streams are released, and the cleanup is reported `incomplete`. A
       thread blocked in the kernel stays until the filesystem recovers; that cannot be cancelled. Processes the
       sweep already stopped with SIGSTOP receive SIGKILL.
    3. A test with a descriptor whose inspection blocks forever. It must fail on 6c9eee4 and pass on the fix.
  - Rework 3 is separate from rework 2 (6c9eee4): its own commit and tests. The precondition from the security
    audit (an unreadable older or init writer widens the set) is not part of it; it waits for its own decision.
