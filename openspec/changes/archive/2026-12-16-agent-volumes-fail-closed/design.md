# Design: M316 — An Agent Without a Storage Backend Silently Ignores Persistent Volumes

## Context

See proposal.md, "Why". Requirements: `specs/persistent-volumes/spec.md` and `specs/host-setup/spec.md`.

The start path today, in `reconcileDesiredInstance` (agent/agent.go:744; graph: CALL_GRAPH.md "reconcileDesiredInstance
→ full instance startup sequence", INSTANCE_LIFECYCLE_GRAPH.md section 3):

```
image → config hash → secrets → image pull → legacy token → init steps
  → [storageProvider != nil] "waiting for volumes" + ensureVolumesAttachedForInstance   (Scan #1 of the declarations)
  → "starting" → buildRuntimeSpecForInstance → secret mounts
  → [storageProvider != nil] resolveVolumeMountsForSpec                                  (Scan #2, Warn + skip)
  → startInstanceAndPublishState
```

`lookupServiceVolumeMountsFromStore` (agent.go:1881) returns nil on a Scan error. `resolveVolumeMountsForSpec`
(agent.go:2066) skips a volume whose host path is "". Declarations exist only under
`desired/service/{svc}/volume/{name}` = container path. Nothing else in the store says that a service has volumes.

The agent starts a container in exactly one place: `runtime.Start` in `startInstanceAndPublishState` (agent.go:946).
Its only caller is `reconcileDesiredInstance` (:814). A restart after an exit, or the replacement after an image or
config change (`replaceContainerOnAnotherImage`, `detectConfigChange`, which stop the old container), reaches the
runtime through that one path too. A gate in `reconcileDesiredInstance` therefore covers every start.

Any bail-out returns false. `reconcileInstanceWithoutRunningContainer` then neither counts a restart nor changes the
state, and the bail-out's own reason stays visible (INSTANCE_LIFECYCLE_GRAPH.md :750–765). M316 uses that path.

## Goals / Non-Goals

**Goals:**
- One place decides whether an instance may be started with respect to volumes. It decides before any work with
  side effects: secret delivery, image pull, init steps.
- Attach and mount resolution use the same declaration list, read once per start attempt.
- No new state, store key or controller change.

**Non-Goals:**
- Changing what "waiting for volumes" means when a backend is present: a volume that is not available, or an
  exclusive volume held by another node. It keeps its current behaviour and per-cycle reason write.
- Volumes in the config hash. Adding a volume to a running service still does not restart it (pre-existing).
- Retrying a detach whose declaration read failed (pre-existing; see Risks).

## Decisions

### D1. The volume gate runs early, once, and hands its list on

`reconcileDesiredInstance` reads the declarations right after the config hash (agent.go:752) and before
`prepareInstanceSecretMaterial`:

```
declaredVolumes, readError := lookupServiceVolumeMountsFromStore(service)        // (map, error)
readError != nil                          → refuse("cannot read the service's volume declarations: <err>")
len(declaredVolumes) > 0 && no backend    → refuse(noStorageBackendReason)
otherwise                                 → clear the refusal entry; go on
```

The map is passed to `ensureVolumesAttachedForInstance` and `resolveVolumeMountsForSpec`, which no longer read it
themselves. The `storageProvider != nil` conditions at :782 and :808 become `len(declaredVolumes) > 0`. A
non-empty list implies a backend once the gate has passed.

- **Why before secrets and pulls:** an instance that cannot start should not fetch secret material, pull a large
  image or run init exec steps. Init steps can have side effects, such as a schema migration.
- **Why after the config hash:** the hash must be taken before anything the container is built from is read (Flow
  33, "PUT config-hash = hash the start was built from"). Declarations are not hashed, so reading them after it
  changes nothing.
- **Alternative: keep the check at the existing volume step, after init.** Rejected. It runs secret delivery,
  pulls and init steps for every refused cycle.
- **Alternative: one Scan of all of `desired/service/{svc}/`.** Rejected. It changes every other lookup; out of scope.

### D2. A refusal is a status reason, not a state

`refuseVolumeStart(instanceInfo, reason)`:
- compares the reason with `volumeStartRefusals[instanceID]`, a new per-instance map;
- when the reason differs, logs one Warn (agent, instance, service, volumes, reason) and writes the reason with
  `publishStatusReason` (guarded);
- records the reason only when the guarded write succeeded;
- returns false.

When the gate passes, the entry is deleted. Entries of instances no longer placed are removed in the cycle's
cleanup, next to `imagePullBackoffs` and `initStepBackoffs`.

- **State stays as it was**, which is `pending` for a new instance and `crash-loop-backoff` for a refused restart.
  `failed` would make the instance controller replace it (spec: "A refused start is retryable"). `stopped` would make
  `findInstancesPlacedOnThisNode` skip it forever.
- **Except a recorded `running` or `starting`** (user decision 2026-12-16 after 7.1, "Decisions recorded"): the
  refusal runs only when the instance has no running container, so these two states are false. The refusal sets
  the state to `pending`, with the reason, in the same guarded write. The state compared is the one recorded when
  the refusal is made, not the one read at the start of the cycle: a `pulling` written earlier in the same cycle is
  kept. Once `pending`, the next refusals write nothing (`dropNoOpChanges`), so there is no state churn. A container
  that is still running never reaches the refusal: it stays `running` and gets the D4 warning.
- **Alternative: a new state `waiting-for-volumes`,** like `waiting-for-secrets`. Rejected for this bug. A typed
  state reaches the CLI, the API, readiness and the rollout and instance controllers. The user asked for visibility
  through the status reason (D3).
- **Reason texts** (exact, so the tests and the .103 check can match them):
  - `waiting for storage: this node's agent has no storage backend (start cca agent with --storage-backend and
    --storage-dir)`;
  - `waiting for volumes: cannot read the service's volume declarations: <error>`;
  - `waiting for volumes: no host path recorded for volume <name> on this node`;
  - `waiting for volumes: cannot read the host path of volume <name>: <error>`.

### D3. Errors are returned, never turned into "nothing"

- `lookupServiceVolumeMountsFromStore(ctx, service) (map[string]string, error)`: a Scan error is returned; no facts
  gives `(nil, nil)`.
- `lookupVolumeHostMountPath(ctx, volume, instance) (string, error)`, checked in this order:
  1. the shared attachment fact; a value is returned;
  2. a not-found, or an empty value, falls through to the exclusive `mount_path`;
  3. any other read error is returned;
  4. a missing `mount_path` returns an error that names the volume.
- `resolveVolumeMountsForSpec(..., declaredVolumes, *spec) error`: it returns the first error, so the gate (D2)
  refuses the start with that reason. The Warn + `continue` at agent.go:2075 is removed.
- `detachVolumesForInstance` gets the new signature. On a read error it logs a Warn naming the instance and returns.
  Today it detaches nothing, silently, so only the log line is new (see Risks).

### D4. Running instances: one warning each, from the running branch

In `executeReconciliationCycle`'s running branch, only when `storageProvider == nil`,
`warnRunningInstanceWithoutStorage(instanceInfo)` works as follows:
- an instance already in `volumeWarningsChecked` is skipped;
- otherwise it reads the declarations:
  - on a read error it returns, and the next cycle tries again;
  - with no volumes the instance is marked checked;
  - with volumes it logs one Warn naming the instance, its service, the volumes and "its next start will be
    refused", and marks the instance checked.

It writes nothing. Entries are cleaned with the other per-instance maps.

- **Alternative: check every cycle.** Rejected. It costs one Scan per running instance per second on every agent
  without a backend.
- **Startup line:** with no backend, `configureAgentStorageProvider` prints `Agent <id>: no storage backend:
  instances whose service declares a volume do not start on this node (set --storage-backend and --storage-dir)`.
  `TestAgentStorageStartupLine` captures the output of `configureAgentStorageProvider` itself, so it compiles and
  fails on the base. The code comment "volumes declared in .cca files are ignored" goes.

### D5. Configuration surfaces

- **`cca agent`:** `validateAgentCommandConfig` adds `--storage-dir` without `--storage-backend` → error
  "--storage-backend is required when --storage-dir is set" (A1). The existing backend-without-directory rule stays.
- **`cca init`:**
  - `--storage-backend` and `--storage-dir` are parsed and validated in `parseInitCommandArgs`, before
    `executeInitCommand` writes anything. The rules: a pair, `local|nfs`, an absolute path, `filepath.Clean`-stable,
    and only `[A-Za-z0-9._/-]`.
  - The path goes into a root-run script inside a quoted heredoc and into a systemd `ExecStart` line. The allowlist
    keeps whitespace, newlines, `%` (systemd specifiers) and quotes out of both.
  - `buildSetupScript` takes an `agentStorageConfiguration{backend, directory}` value. It does not get two more
    string parameters. Both lines go after `--dns-upstream`, before the final `--etcd-ca` line.
- **`cca join`:** one line after the printed agent command: `For services with volumes, add --storage-backend
  local|nfs --storage-dir <path> (see the installation guide)` (A2). First, a refactor with no output change moves
  the three printed lines of `executeJoinCommand` into `printJoinedAgentStartInstructions`. There is no end-to-end
  `cca join` test, and this gives `TestJoinOutputNamesStorageFlags` a function that exists on the base, to capture
  and fail on.
- **Lima:** `deploy/lima/lima-deploy.yml`'s agent unit gets `--storage-backend local --storage-dir
  /var/lib/cca/volumes` (A3). `TestShippedUnitFilesPassOnlyKnownFlags` already parses it.
- **Installation guide:** the worker unit keeps no storage flags. A "Persistent volumes on this worker" step follows
  it, with the two lines for `local` and for `nfs` (the share must be mounted first) and what happens without them.
  - **Alternative: flags in the unit.** Placeholders fail `TestShippedUnitFilesPassOnlyKnownFlags`, because the
    agent validates the backend name.
  - **Alternative: a concrete `local` in the unit.** It would be the implicit default that D2 rules out.

## Flow

Graphs to update: CALL_GRAPH and INSTANCE_LIFECYCLE_GRAPH (reconcile order, the gate, new signatures), BACKUP_GRAPH
(`lookupServiceVolumeMountsFromStore` callers), PKI_GRAPH (`buildSetupScript`), and `agent-reconcile-flow.puml`
(its `if storageProvider` edge).

New **Flow 40: An instance with volumes starts only with them mounted (M316)** in
`design/runtime-invariant-flows.md`: the gate, the three refusal causes, a refusal keeps the state, the reason and
log on change, running instances warned once, and recovery. It links Flow 14 (shared attach), Flow 26 (home node)
and Flow 33 (a refused restart is not counted). Flow 14's "agent: instance placed, image ready" line gets a pointer
to Flow 40.

## Failure cases

| Case | What happens |
|---|---|
| No backend, service declares volumes | Refused before secrets and pull. Reason names both flags. One Warn per change. State unchanged, except a recorded `running` or `starting`, which becomes `pending`. |
| No backend, no volumes | Starts as today. |
| Declaration Scan fails | Refused for every instance, with or without volumes (spec: they cannot be told apart). Retried every cycle. |
| Image or config change of a running volume instance, no backend | The old container is replaced as today, which means stopped. The new start is refused (user decision D4: refused at the next start or recreation). The status reason says why. |
| Declaration Scan fails while the instance runs | Running branch: no warning this cycle, retried. The instance is not touched. |
| `observed/volume/{name}/state` missing or unreadable | Unchanged: "waiting for volumes", no attach. |
| Attach or create fails in the provider | Unchanged: Error log, wait. |
| Volume attached but host path missing or unreadable | Refused, reason names the volume. An exclusive volume stays attached to this node and is found again next cycle (`isExclusiveVolumeOnThisNode`). |
| Status reason write fails (store down) | The entry is not recorded, so the next cycle logs and tries again. |
| Instance moved off the node during a refusal | The guarded write is not applied. The next cycle no longer sees the instance, and cleanup drops the entry. |
| Agent restarted | Maps are empty. The gate decides again. An identical reason is dropped by `dropNoOpChanges` (no write). One new Warn per still-refused instance. |
| Agent stopped in order, restarted without a backend | The stop ends every container (`performAgentShutdownCleanup`, cmd/cca/command_agent.go:548, pre-existing). The volume instance's recorded state is still `running`. The refusal sets it to `pending` with the reason, so `cca get instances` and the endpoint controller (which routes only to `running` instances) no longer treat it as running. Seen on `cca-docs` in 7.1. |
| Agent crashed, its volume container still running, restarted without a backend | The running branch: the container keeps running, the state stays `running`, one D4 warning. |
| Agent restarted with a backend | The gate passes. The reason becomes "waiting for volumes", then "starting". The instance starts with its mounts. |
| `--storage-backend nfs` with the share not mounted | Unchanged: `NewNFSStorageProvider` fails, the agent exits non-zero, systemd restarts it. Documented. |
| `cca init` with an incomplete or invalid pair | Error naming the flag. No file written. |
| Data in a running instance's writable layer | Not moved. A recreated container mounts the (empty) volume. Migration note. |

## Store keys

| Key | This change | Other writers | Fencing |
|---|---|---|---|
| `desired/service/{svc}/volume/{name}` | read (Scan) | apply/compiler only | read-only here |
| `observed/instance/{id}/status_reason` | write, on reason change | only the agent of the node the instance is placed on (the other `statusReasonChange` publishes) | `writeGuarded`: `placementGuard` compares the placement revision, so a node the instance moved off cannot write; `dropNoOpChanges` skips an identical value |
| `observed/volume/{name}/attachment/{node}/{instance}` | read | this node's agent (shared attach, Flow 14) | read-only here |
| `observed/volume/{name}/mount_path` | read | the attaching node's agent (`WriteObservedVolume`) | read-only here |

No new keys. No controller changes.

## Output per cycle

- **Writes:** at most one guarded transaction with one op per refused instance, and only when its reason changes.
  In steady state there are none (map, then `dropNoOpChanges`). The agent is not a controller, so the runner's change
  budget does not apply. One op is far below the etcd transaction limit.
- **Reads:**
  - With a backend: one declaration Scan per not-running placed instance per cycle, down from two (attach and
    resolve).
  - Without a backend: one Scan per not-running instance per cycle (new, also for instances without volumes),
    plus one Scan per running instance per agent process (D4).
  - Steady state has no not-running instances, apart from refused ones.

## Risks / Trade-offs

- **A failed declaration read now blocks instances without volumes too.** → This follows the user's rule "never
  convert it into an empty volume list". The config and secret reads already block the same way (agent.go:752).
  The reason says what failed.
- **Instances are placed on nodes that will refuse them** (no scheduler awareness). → A visible reason, and the
  agent log at start. Scheduling is out of scope (proposal).
- **A refused instance blocks a rollout that waits for its readiness.** → Intended (fail closed). The reason is
  shown in `cca get instances` and `cca describe`.
- **Detach after a failed declaration read is not retried** (pre-existing: teardown runs once). → Now logged.
  Recorded as a note in the checklist, not fixed here.
- **A volume added to a running service on an agent without a backend is not warned about** (D4 checks once per
  instance). → Tied to "volumes not in the config hash" (pre-existing). The next start is still refused.

## Migration Plan

1. Before upgrading the agents of a cluster that runs services with volumes, check that each agent unit carries
   `--storage-backend` and `--storage-dir`:
   - `cca init` hosts: add both lines to the `ExecStart` of `/etc/systemd/system/cca-agent.service` (running
     `cca init` again refuses the existing output directory, and a new one means new CAs; found in 7.1);
   - hand-written workers: the installation guide's step;
   - Ansible: `storage_backend` and `storage_directory` in the inventory.
2. Data a running instance wrote so far is in its container, not in a volume. Copy it out before the container is
   recreated, or accept the loss it already faced.
3. Upgrade, storage first. An orderly agent stop ends its containers (pre-existing), so the volume instances stop
   with it:
   - with the flags in the unit before the restart, they start again with their volumes mounted;
   - without them, they do not start again: their state becomes `pending`, and the reason names both flags;
   - a container that survived an unclean agent failure is a separate case: it keeps running, and the agent log
     names it (D4).
   (Corrected 2026-12-16 after 7.1: this step said "Running instances keep running".)
4. **Rollback:** the previous agent accepts the same flags. Without them it starts such instances without mounts,
  as before.

**Changelog row (milestones.md table, D1, M243 style):**

> Bug fix (found 2026-12-14 during M312): an agent started without `--storage-backend` started instances that
> declare a volume with nothing mounted and no warning, so their data was lost when the container was recreated.
> **BREAKING:** such an instance now does not start on that agent. Its status reason names the missing flags, the
> agent logs it, and it starts once the agent has a backend. The start also waits, instead of running without the
> mount, when the volume declarations cannot be read or a volume's host path cannot be resolved. Instances without
> volumes run as before. Migration: give the agent `--storage-backend` (`local` or `nfs`) and `--storage-dir <path>`,
> either through the new `cca init` flags of the same names (a pair, no default) or in the agent unit you manage.
> Configure storage before restarting the agent: an orderly agent stop ends its containers, and without a backend
> the instances with volumes do not start again and show `pending` with that reason. A container that survived an
> unclean agent failure keeps running, and the agent logs a warning naming it. Data written so far is in the
> container, not in the volume. `cca agent --storage-dir` without `--storage-backend` is now refused.

## Decisions recorded

- **2026-12-16, the user, before apply:** D1–D4 approved, with the D4 addition (one warning for each affected
  running instance) and the acceptance condition (tests prove that the runtime's start is never called for a
  refused case).
- **2026-12-16, the user ("Yes" to the proposal summary):** the eight points the summary raised are approved.
  - Point 1 changes the D2 wording "update the hand-written worker unit": the unit in `website/installation.md`
    stays without storage flags, and a separate storage step follows it (D5).
  - The other points: a failed declaration read waits for every instance; A1–A3; the `--storage-dir` character
    allowlist and a scoped `security-audit`; a replaced container on an agent without a backend is refused at its
    new start; the bare-metal `--env test` inventory is recorded, not changed.
  - Still open, outside this change:
    - where the init-exec volume finding is filed;
    - whether a test enforces `startInstanceAndPublishState` as the only start site;
    - whether a Deploy Testbed check proves that a volume is mounted inside the container.
- **2026-12-16, the user, during apply ("Decision: B"), on task 2.2:** a refusal after the image pull found the
  state `pulling`, not `pending`. The pull writes `pulling` (agent.go:858), and nothing resets it before the start.
  The spec's "leave the instance's state as it was" means the following, quoted from the user:
  > A storage-related refusal does not change the instance's lifecycle state. It must not set the instance to
  > failed or stopped. The refusal reason remains visible and the instance remains eligible for reconciliation
  > when the condition is resolved.
  - `TestAgentRefusesStartWhenVolumeMountPathUnresolved` keeps zero starts and the reason check, and asserts that
    the state stays `pulling`, the state the flow wrote before the refusal. It is not loosened to "not `running`,
    `failed` or `stopped`".
  - The no-backend tests keep asserting `pending`. Their refusal comes before the pull.
  - Rejected:
    - A. Reset the state to `pending` on a refusal: extra writes and state churn, worst with pull policy `always`.
    - C. Attach and resolve the volumes before the pull: it changes the start order of every volume instance.
  - The stale `pulling` state is its own bug, filed as M319 after M317. The user named M318, which bundle 7
    already holds.
- **2026-12-16, the user, during apply ("Decision: A, with the no-container guard"), after 7.1 on `cca-docs`:**
  - Found: an orderly agent stop ends every container (`performAgentShutdownCleanup`, pre-existing). After a
    restart without a backend, the refusal kept the recorded `running`. `cca describe instance` showed
    `State: running` with its old IP, and no container existed. The endpoint controller routes only to `running`
    instances. Migration step 3 ("Running instances keep running") was wrong.
  - Revised state rule, quoted from the user:
    > When a storage-related start is refused:
    > - If the container is absent and the recorded state is `running` or `starting`, transition it to `pending`.
    > - Preserve other states. In particular, keep the previous decision for `pulling`: the refusal itself does not
    >   reset it.
    > - Never set the instance to `failed` or `stopped`.
    > - Keep the refusal reason visible and allow normal reconciliation to retry when storage becomes available.
  - Guard, from the user: a container that survives an agent crash stays `running` and gets the D4 warning. The
    correction is for the no-container start path only.
  - Main-session reading, reported to the user: "the container is absent" means no running container. The refusal
    is reached only when the instance has no running container, missing or exited; an exited container is not
    running either.
  - Tests: the existing refusal tests stay as they are. New: a restarted agent with recorded `running` (and
    `starting`), no container, no backend: start never called, state `pending`, the storage reason. And a recorded
    `running` whose pull writes `pulling` in the same cycle before a mount refusal: the state stays `pulling`.
    `TestAgentWarnsOnceForRunningVolumeInstanceWithoutBackend` keeps the surviving container `running`.
  - Docs: migration step 3 and the changelog row corrected; the installation guide's upgrade step says to
    configure storage before restarting an agent that hosts volume instances.
  - Scope: M316, not M318 or M319.
  - The decision B entry above stays for `pulling`. Its rejected option A (reset to `pending` on every refusal)
    stays rejected: this rule writes only when the recorded state is `running` or `starting`.
- **2026-12-16, the user, after review round 1 ("Decision: option A, with the additional reason-write
  verification; expand the security audit to cover the two omitted checklist items"):**
  - Finding M1 (code-reviewer, confirmed by the main session; tasks.md 8.2):
    - An exclusive attach is saved as separate Puts (`WriteObservedVolume`, types/codec.go:521), with node before
      `mount_path`.
    - `attachExclusiveVolumeForInstance` only logs a failure of that write.
    - Once the volume is `attached` to this node, the attach is skipped.
    - So one failed `mount_path` Put, or an agent that dies between the Puts, refuses the instance for good. Each
      cycle then writes "waiting for volumes", "starting" and the refusal.
    - Only the local-path backend is affected. Before M316 the same state started the container without the mount.
    - The earlier assumption (tasks.md 6.1) that the attach is saved in one write was wrong.
  - Decided:
    - An exclusive volume recorded as attached to this node without a recorded host path is attached again, and
      its host path is recorded before the start. The user approved repeating the attach on both backends,
      provided the operation is idempotent. Both providers return the same path for the same node
      (storage/local.go, storage/nfs.go).
    - The repair covers a record that is already half-written, from an agent that died between the Puts or from
      before the upgrade.
    - An error saving the attachment is returned to the caller (D3), not only logged. The start waits and tries
      again in the next cycle.
    - The instance never starts before every declared volume has a recorded host path and is mounted.
  - Reason writes: the lead-developer measures how many of the reported 153 reason writes (51 cycles) are durable
    store writes, before the fix in the half-written state and after it in each lasting refusal state.
    - Unchanged refusal reasons must not produce repeated durable writes; this is already the spec rule "write the
      reason only when the reason changes".
    - If the measurement shows repeated writes in a state reachable through supported paths, that is fixed in the
      same task.
    - A state reachable only by a forced fault is reported to the user with its count, not fixed on its own.
  - Rejected: B (one transaction for `WriteObservedVolume`, the broader refactor), and C (record only).
  - Round 2:
    - Code review limited to the attachment-retry fix and its tests: the recovery path, idempotency, error
      propagation, and that the instance cannot start before the host path and mount are valid.
    - Security audit of three areas:
      - the new retry and its error handling;
      - what `cca init` writes into the root-run `setup.sh` and the systemd unit (quoting, injection boundaries,
        file permissions, supplied values);
      - the `cca join` output (credentials, private keys, tokens or other sensitive material).
      The audit separates exploitable findings from theoretical concerns. The unchanged storage-refusal audit of
      round 1 is not repeated.
    - Codex is recorded as unavailable (usage limit), not as a failed review.
    - After round 2 the main session stops. No push and no release.
- **2026-12-16, the user, after the patterns review (tasks.md 8.3; "Approve the R1–R3 fixes, the queue order and
  the Redis volume check"):**
  - R1, R2 and R3 are fixed in M316. They are rule violations in M316's own new code, with no behaviour change.
    - R1: one typed backend set and one shared flag-pair check, used by `cca init` and `cca agent`.
    - R2: `maps.DeleteFunc` for the two new cleanup loops.
    - R3: doc comments of at most 4 lines.
  - A2 (the fourth token-revoke copy) was not included: it stays a recorded advisory.
  - The fixes get a patterns re-check of their diff only. That is not a third correctness round.
  - Queue order confirmed: M320 right after M316, M321 and M322 after M319, M323–M325 after bundle 11.
  - The closing evidence gains the check `deploy-run:volume-survives-recreation`. It runs on airflow's `redisdata`
    (`type local`: exclusive, on the local-path backend, the path this change gates), mounted at `/data`:
    1. `cca get volumes` gives the volume's node and recorded host path.
    2. On that node, the container's spec shows a bind mount at `/data` whose source is exactly that host path.
    3. A marker written through `cca exec` into `/data` is found in the host path.
    4. `cca restart` on the instance. The service must come back `running` in a different container.
    5. The bind mount is checked again, and the new container reads the marker back. The marker is then removed.
    - Instance status or an application response alone does not pass it (user requirement for 8.4).
    - Any failed step fails the run. The check is never skipped as a pass.
  - Main-session choices, within the approved plan:
    - The check runs whenever airflow is in the workload set, like the WordPress step (5.18). Airflow is a
      default workload, so every full run has it. It is not a new skippable group, so the Deploy Testbed form and
      `select_deploy_checks.sh` stay unchanged.
    - The scenario "On the deploy cluster, the bind mount and data survive recreation" is added to "An instance
      with volumes starts only with every volume mounted". It names the check.
  - Not added: the whoami NFS mount check, which the user did not approve.
  - If `cca restart` does not yield a different container, the check fails, and the main session goes back to the
    user before choosing another trigger.
  - Correction: task 8.4 said the airflow volumes are on the NFS backend. They are `type local`. whoami's and
    wordpress's volumes use the NFS backend.
- **2026-12-16, the user, after run 2 of the new check (tasks.md 8.3.2; "File M326 and change the check to look up
  by volume name"):**
  - Found: after `cca restart`, the replacement kept the bind mount and data, but the volume record said
    `available` and named the stopped instance. This is pre-existing and not in M316's diff. It is filed as M326.
  - The check looks the volume up by name:
    - An exclusive volume: its recorded node and host path.
    - A shared volume: the attachment of the checked instance.
    - The container is read on the instance's node, and that node must equal the recorded node.
  - It still proves the actual bind mount before and after recreation and the data read back in the new container
    (the user's 8.4 condition).
  - It no longer requires the record to name the new instance. That strict part moves to M326's regression test,
    and M326 restores it in the deploy check.
  - The spec scenario's wording ("a bind mount whose source is the volume's recorded host path") already fits, so
    the spec is unchanged.
  - M326's queue position (right after M320), proposed by the main session, was confirmed by the user the same day.
- **Open, 2026-12-16 (the user's confirmation of M326):** that message also says the deploy check must require the
  volume record to name the new instance, and must not accept merely finding an attached volume. This conflicts with
  the lookup by name decided just before. The script is not committed until the user decides between the two.
- **Resolved 2026-12-16, the user ("Approve option A. Keep M316's check based on the volume name, not the instance
  ID"):** the strict instance match was "too strict for M316" because it belongs to M326.
  - M316 proves persistence: it looks the volume up by name, checks the bind mount at `/data`, writes a marker
    through the old container and reads it back in the new one. It does not require the record to name the new
    instance.
  - M326 repairs the record's ownership, restores the strict assertion, and tests the second-instance attach.
  - Run 3 is M316's evidence for the check. The record happening to name the new instance does not change the
    acceptance criteria.
  - The patterns reviewer inspects only the fix diff.
