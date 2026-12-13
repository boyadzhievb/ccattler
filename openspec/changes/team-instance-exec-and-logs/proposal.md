# Proposal: M311 — Team Members Cannot Exec Into or Read Logs of Their Own Instances

## Why

`cca exec` and `cca logs` reach a container only through the API's agent debug proxy (Flow 24). It checks every
endpoint's capability at cluster scope (`api/node_debug_proxy.go:67`). So `workload.exec` or `workload.read` granted
at `team/payments` is accepted by `cca role grant`, but a payments member still cannot exec into or read the logs of
payments' own instances. The failure is closed: nothing leaks. But a team needs cluster-wide rights to debug its own
service, which is what team scopes exist to avoid.

The user filed M311 on 2026-12-11 as a bug right after M310, with the wanted behaviour. Exec and logs resolve the
instance's service and then its team, and check the capability at that team, the way `/api/state` decides
visibility. The node-level endpoints stay cluster-only. The user approved the discovery plan on 2026-12-12.

## What Changes

- **Exec and logs are authorized at the instance's team** (design D1).
  - A caller holding the capability at cluster scope is handled exactly as today, with no lookup.
  - Any other caller is allowed only when:
    - the instance is a service instance (M296's attribution at one store revision: mapping present, no job
      marker);
    - its service's owner is a team where the caller holds the capability, at exactly `team/<name>`. These are the
      same grants visibility counts: team membership adds nothing, and neither does a platform group.
  - This covers logs with and without `follow` and with `previous`.
- **Deny by default** (D1).
  - These are all refused with the same 403 and the same message:
    - another team's instance;
    - a platform-owned instance;
    - a job instance;
    - an instance without a mapping;
    - an unknown ID.
  - The answer never reveals whether an instance exists.
  - A failed lookup is refused with 503.
- **The node-level endpoints stay cluster-only:** `containers`, `images`, `stats` and `images/pull`.
- **What is checked is what the agent receives** (D2).
  - The proxy decodes the exec body once, checks its `instance_id`, and forwards the re-encoded request. Duplicate
    or case-variant JSON keys therefore cannot make the agent use a different instance than the one checked.
    `DebugExecRequest` moves to `types`, shared by the CLI, the proxy and the agent.
  - A logs request must carry exactly one `instance` parameter.
  - Both endpoints require the runtime's instance ID pattern. Logs already required it at the agent; exec gains it.
- **`cca logs -f` is re-authorized while open** (D3, recommended in the approved plan).
  - The log stream is wrapped in the stream re-authorization of `/api/watch` and the other streams (M216). Every
    30 s it re-runs authentication and the D1 check for the instance.
  - It ends on any of these, with a `stream.close` audit entry:
    - a revoked grant;
    - an owner that moved to another team;
    - a credential deadline;
    - the 1-hour lifetime of a credential without expiry.
  - Logs are plain text, not SSE, so the stream is ended by cutting the connection, without a close frame.
  - `cca logs` reports a stream that the server cut ("log stream ended unexpectedly; reconnect") and exits 1. Today
    it ignores the read error and exits 0.
  - **Cluster scope changes too:** a revoked admin's log stream now ends, and a log stream opened with the local
    token ends after one hour, as `cca watch` already does.
- **Tests:**
  - The tenant canary matrix classifies the debug proxy per endpoint: logs and exec team-visible, the rest
    cluster-only.
  - A new replay case runs `cca logs` and `cca exec` as a team member on the deploy cluster. It needs a
    `retry_seconds` step field in the replay runner, so a step can wait until the instance runs.
- **Exec output is bounded in the agent** (review round 1 finding M-1; design.md, 2026-12-12 and 2026-12-13; D6).
  Opening exec to team members must not let one team exhaust the agent's memory.
  - Debug exec keeps at most 4 MiB of stdout and stderr, marks the response truncated, and the CLI exits 1.
  - At the limit, on Linux runtime hosts, the agent stops the exec's original session and every process holding a
    write end of the exec's output pipes, drains the streams within a bounded deadline, and reports whether cleanup
    completed. A process the agent can no longer associate with the exec is outside that guarantee (spec,
    "Known limitations").
  - Exec probes keep a 512-byte tail and drain the rest; the exit status still decides the probe.

Out of scope:
- **Job instances at team scope.** They stay refused, as in visibility: jobs are not attributed to a tenant (M296).
- **`cca images` and `cca node-inspect` for teams.** They are node-level.
- **An audit entry for exec** (D4). Exec writes no audit entry of its own at any scope today. If wanted, it becomes a
  separate milestone.
- **Re-checking a running exec.** An exec is one request, checked once. A command that runs on after a revocation
  is not stopped, as in Kubernetes.
- **Interactive exec (TTY).**
- **Ordinal-ID reuse** (see design, Risks). Stateful IDs (`{service}-0`) come back when a service is deleted and a
  service of the same name is created again. A container of the old service that is still running would then answer
  to the new owner's team. This is accepted as a residual, the same as for `/api/state` facts.

Comparison with other systems:
- **Kubernetes:** `pods/exec` and `pods/log` are namespaced subresources. RBAC is checked against the pod's
  namespace, and `kubectl exec` needs `get pods` as well as `create pods/exec`. Here `cca exec` likewise needs
  `workload.read` (to find the node through `/api/state`) as well as `workload.exec`.
- **Nomad:** `alloc-exec` and `read-logs` are capabilities of the allocation's namespace.
- **Consul and Vault:** no container exec. Vault's namespaces give the same pattern: a capability on a path under
  the namespace.

CCattler follows Kubernetes and Nomad. The team that owns the workload is the scope of the check, derived from the
store at request time. It is never taken from the request.

How it is proven done:
- API tests with a fake agent that records the instance it received:
  - a payments member's exec and logs (including follow and previous) on a payments instance are allowed;
  - every refusal case gives the same 403, and nothing reaches the agent;
  - a lookup failure is refused;
  - cluster scope is unchanged, including platform-owned and unmapped instances;
  - the node-level endpoints refuse team scope;
  - duplicate keys, case-variant keys, a repeated `instance` parameter and an invalid ID cannot redirect the agent;
  - an open team log stream ends when its grant is revoked or the service's owner moves, with a `stream.close`
    audit entry and no SSE frame.
- A CLI test: `cca logs` exits 1 on a cut stream and 0 on a clean end.
- The tenant canary matrix passes with the per-endpoint classes.
- Every new test is recorded failing on the base commit first.
- The replay case `team-member-debugs-own-instance` passes on the deploy cluster.
- Lint and unit tests; correctness, patterns and security reviews.
- A full Deploy Testbed run closes the milestone.

## Capabilities

### New Capabilities

- `exec-output-capture`: how the agent bounds the output of debug exec and exec probes, and what debug exec stops at
  the limit.

### Modified Capabilities
- `service-ownership`:
  - added: exec and logs follow the instance's owner;
  - added: the instance checked is the instance the agent receives;
  - added: a log stream ends when access to its instance ends;
  - modified: "No read route crosses the tenant boundary" now classifies the debug proxy per endpoint.

## Impact

- `api/node_debug_proxy.go`: the per-instance check for exec and logs, request binding, and the route wrapped in
  stream re-authorization for `logs?follow=true`.
- `api/visibility.go`: the team-set resolution takes the capability, so visibility and the debug check share one
  function.
- `api/stream_reauthorization.go`: a log stream is a stream request, and is ended without an SSE frame.
- `types`: `DebugExecRequest` moves here. `agent/debug_api.go` and `cmd/cca/command_exec.go` use it.
  `DebugExecResponse` moves here too and gains `truncated` and `cleanup`.
- `runtime/`: `exec_capture.go` (the two capture policies), `containerd.go` and `container.go` (exec at the
  limit), a termination routine replacing `exec_process_tree.go`, and a termination suite run against both
  runtimes.
- `agent/`: debug exec and exec probes name their capture policy.
- `cmd/cca/command_status.go`: `cca logs` exits 1 on a cut stream.
- `test/e2e/adversarial/`: the new case, and `retry_seconds` in `run.sh` with a self-test.
- Tests in `api/` and `cmd/cca/`; `api/team_canary_matrix_test.go`.
- Docs:
  - Flow 24 and Flow 25 in `design/runtime-invariant-flows.md`;
  - `AUTHZ_GRAPH.md` (route table row);
  - `CALL_GRAPH.md` (Flow 24, including the exec termination routine);
  - `EXTENSIBILITY_GRAPH.md` (capture policies);
  - `OBSERVABILITY_GRAPH.md` (logs read path);
  - `design/multi-tenancy.md`;
  - `design/threat-model.md` (T12).
- The CLI sends the same exec body and logs query as before. The exec response gains two optional fields,
  `truncated` and `cleanup`; an older CLI ignores them.
