# Proposal: M316 — An Agent Without a Storage Backend Silently Ignores Persistent Volumes

## Why

An agent started without `--storage-backend` skips every volume step (agent/agent.go:782, :808). An instance
whose service declares a volume starts with nothing mounted. Its data lives in the container's writable layer and
is lost when the container is recreated. No log line, status reason or apply error says so. Every install path
except the two Ansible inventories that set `storage_backend` is affected, `cca init` included.

The same fail-open exists with a backend present:
- a failed store read of the volume declarations is treated as "no volumes" (agent.go:1884);
- a volume whose host path cannot be read is logged and left out of the container (agent.go:2075).

M316 was filed on 2026-12-14 during M312, as a bug of its own, next in the queue. The user approved the
discovery and decisions D1–D4 on 2026-12-16.

## What Changes

The invariant (user, D3): **an instance that declares persistent volumes starts only when every required volume
has been resolved and its mounts are ready.**

- **The agent refuses such a start** in three cases (D3). In each one the runtime's container start is never
  called:
  - **No storage backend:** the agent has no `--storage-backend` and the instance's service declares a volume.
  - **Store read failure:** the volume declarations cannot be read. A failed read is never turned into an empty
    list. Declarations live only in the store, so a failed read means "unknown", for every instance. The config
    and secret reads already work this way (agent.go:752).
  - **Mount resolution failure:** a declared volume's host path cannot be read or is not recorded. A declared
    mount is never left out of the container.
- **A refusal keeps the instance retryable** (D3).
  - Its state stays as it was. It is never marked failed or stopped, so the instance controller does not replace
    it, and a refused restart is not counted.
  - Its status reason names the cause, and for the no-backend case it names the two flags.
  - The agent logs a warning when the reason changes, not every cycle.
  - Every cycle tries again. When the cause is gone, normal reconciliation clears the reason and starts the
    instance. For example, the agent restarts with a backend, or the store answers again.
- **Instances that declare no volumes are unaffected.** The backend check and mount resolution apply only when the
  declaration read returned volumes.
- **Running instances are not stopped** (D4).
  - On an agent without a backend, each running instance whose service declares a volume gets one warning that
    names the instance, its service and the volumes. Its state stays `running`.
  - It is refused at its next start or recreation: a crash restart, a config change or a new image.
  - An orderly agent stop ends its containers (pre-existing), so after an agent restart without a backend these
    instances do not start again: a recorded `running` or `starting` becomes `pending` (user decision 2026-12-16
    after the real-user check, design.md "Decisions recorded").
  - At startup, an agent without a backend prints one line saying that instances with volumes will not start on
    this node.
- **`cca init --storage-backend local|nfs --storage-dir <path>`** (D2, option A).
  - The flags work as a pair, with no default backend.
  - Both given: they are written into the generated agent unit. The path must be absolute.
  - One without the other, an unknown backend or a relative path: rejected with an error, and nothing is written.
  - Neither given: the unit has no storage flags, as today.
- **A1 (my addition, consistent with D2):** `cca agent --storage-dir` without `--storage-backend` is rejected.
  Today it is silently ignored. `--storage-backend` without `--storage-dir` is already rejected.
- **A2 (my addition):** after enrolment, `cca join` prints a note under the agent command it already prints. The
  note names the two flags, for nodes that will run services with volumes.
- **A3 (my addition, needed by the change):** the Lima demo's single-node agent (deploy/lima/lima-deploy.yml)
  gets `--storage-backend local --storage-dir /var/lib/cca/volumes`. The playbook applies airflow.cca, whose
  postgres and redis declare volumes, so they would otherwise never start. On one node, `local` pins nothing.
- **Documentation:**
  - `website/installation.md`, the hand-written worker unit: storage becomes an explicit step next to the unit.
    The step offers two choices:
    - `local`: the data stays on that node, so the instance is pinned to it;
    - `nfs`: the share must be mounted first.
    
    Each choice gives the two `ExecStart` lines to add. Without them, instances with volumes wait on that worker
    with a status reason. The unit itself stays without storage flags, like `cca init` without the flags (design
    D5), for two reasons:
    - a concrete value in it would be the implicit default D2 rules out;
    - `TestShippedUnitFilesPassOnlyKnownFlags` parses the unit, and the agent rejects placeholder values.
  - The DSL reference's `volume` section says that a backend is required.
  - The website and design CLI references list the flags.
  - `design/storage.md` describes the refusal.
- **BREAKING (D1, changelog in M243 style):**
  - A service with a volume that runs today, unpersisted, on an agent without a backend no longer starts there.
  - Migration: give the agent `--storage-backend` and `--storage-dir`, through `cca init` or in the hand-managed
    unit.
  - Configure storage before restarting the agent: its orderly stop ends its containers, and without a backend the
    instances with volumes then show `pending` and wait. A container that survived an unclean agent failure keeps
    running until its next start, which is refused until storage is configured.
  - `cca run` and `cca run-container` have no storage backend, so a configuration with volumes waits there with
    the same reason.

## Out of scope

- **Keeping such instances off nodes without storage** (scheduling, publishing each node's backend). The filed
  milestone allows this later, but never instead of the agent-side check. Until then, an instance placed on such a
  node waits there visibly. No milestone is filed for it.
- **Init exec steps without volume mounts.** `ExecSpec` has no volume mounts (runtime/runtime.go:189,
  agent/init.go:221), and init runs before attach. The user decided on 2026-12-16 to record this separately as
  its own finding.
- **A storage backend for `cca run` and `cca run-container`.** They only get the refusal and its reason.
- **NFS mounting by `setup.sh`.** The operator mounts the share, as with Ansible today. The agent already exits
  with an error when the directory is missing.
- Routing between the NFS primary and the local fallback, and volumes in the config hash: unchanged.

## How others solve it

| System | No storage configured, workload asks for a volume |
|---|---|
| Kubernetes (kubeadm) | No default StorageClass. The PVC stays `Pending`, and so does the pod, with an event. The pod never runs without its volume. |
| k3s | Ships a `local-path` default class: node-pinned data, accepted implicitly. |
| Nomad | Host volumes are declared in the client config. The job does not place: "missing compatible host volumes". |
| Docker | The `local` volume driver always exists. |
| ECS | The task declares the volume type. An EFS mount failure fails the task. |

CCattler follows kubeadm and Nomad: the instance waits, visibly, and never runs without the volume it declares.
There is no implicit `local` default as in k3s (D2), because it would pin instances to nodes without the operator
choosing it.

## Capabilities

### New Capabilities
- `persistent-volumes`: when an instance whose service declares volumes may start on a node, what the operator
  sees when it may not, and how the agent's storage backend is configured.

### Modified Capabilities
- `host-setup`: the agent unit that `setup.sh` installs carries the storage backend chosen at `cca init`, or none.

## How it is proven done

- **Unit tests** in `agent/` use a runtime that counts start calls. They show zero starts for every refused case
  (no backend, failed declaration read, failed or missing mount path, a refused crash restart), not only a pending
  status. Further unit tests cover:
  - the start once the cause is gone;
  - an instance without volumes that still starts;
  - the warning per running instance, which leaves the state unchanged;
  - mounts that are still present with a backend.
- **CLI tests:**
  - `cca init` with both flags, with one, with neither, with an unknown backend and with a relative path;
  - `cca agent` with the pair rule;
  - the note `cca join` prints.
- **The real-user check on the docs test host (192.168.100.103)**, with a default `cca init` and no storage
  flags:
  - a service with a volume does not start, its status shows the reason, and the agent's journal shows the
    warning;
  - a service without volumes runs;
  - after `cca init` again with `--storage-backend local`, the service with a volume starts with its mount.
- **A full Deploy Testbed run** closes the milestone. On the NFS backend, the whoami, wordpress and airflow
  instances that declare volumes reach `running`, so none of their starts is refused. The testbed has no check that
  a mount is present inside a container. The mount is proven by the unit tests and the .103 check.

## Impact

- **Code:**
  - `agent/agent.go`: reconcile order, volume lookup and mount resolution return errors, the refusal reason and
    its log, and the warning for running instances;
  - `cmd/cca/command_agent.go`: the pair rule and the startup line;
  - `cmd/cca/command_init.go`: flags, validation and the unit;
  - `cmd/cca/command_misc.go`: the join note;
  - `deploy/lima/lima-deploy.yml`: the agent's storage flags.
- **Docs:**
  - `website/installation.md`, `website/reference/dsl.md`, `website/reference/cli.md`;
  - `design/cli-reference.md`, `design/storage.md`;
  - `design/runtime-invariant-flows.md` (new flow);
  - the graphs: CALL, INSTANCE_LIFECYCLE, BACKUP and PKI (`buildSetupScript`), and the
    `agent-reconcile-flow.puml` diagram.
- **Store:** no new keys. The refusal writes the existing `observed/instance/{id}/status_reason`, guarded, only
  when it changes.
- **Testbeds:**
  - The deploy and LAN e2e inventories already set `storage_backend=nfs`.
  - The HA demo (`baremetal-demo.cca`) declares no volume.
  - The bare-metal inventory (`--env test`, used only by the manual `e2e-extended` and `upgrade-test` runs on the
    retired nodes) sets no backend. whoami's volume would be refused there. This is recorded, not changed: those
    runs wait for the testbed's return (milestones.md:118).
