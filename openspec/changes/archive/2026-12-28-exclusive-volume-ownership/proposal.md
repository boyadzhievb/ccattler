# Proposal

## Why

Milestone M358 (product bug, found 2026-12-24). The invariant this change establishes (user, 2026-12-25):

> At most one running container may have an exclusive volume mounted, regardless of instance name, incarnation, node failure
> or replacement path.

Today "exclusive" means one *node*. The specs say so (`persistent-volumes`: "every instance on that node may mount it"), and
the agent starts a replacement before it stops the old container. Two databases on the same files can corrupt them, and what the
old one writes after the new one has read is lost.

**Evidence, and what it does not show:**

| Claim | Status |
|---|---|
| A replaced Redis got a new name on the same machine and volume (`87f8c99db7` to `redis-0`; `4b144f1e7f` to `7ef8de9c9e` in run 51556275246) | observed |
| The agent starts the new container before it stops the old one when the ID changes | code inspection; existing tests require it |
| Both had the volume mounted at the same moment, and for how long | **not measured**; journal times suggest it. A direct regression test is task 1.2 |
| PostgreSQL's "was not properly shut down" | **no proof of an overlap**: a default stop is a SIGKILL, which explains it alone |

## What Changes

- A container with an exclusive volume starts only after the node's runtime confirms that no other running container has that
  volume mounted. Otherwise it waits and says for which container. The check reads the mounts, not names or records.
- **BREAKING, intentionally:** two instances can no longer share an exclusive volume. The second one waits and says why (design.md D6).
- Two containers that already share one when the new agent starts are not stopped. The conflict stays visible until it is resolved (D7).
- A stop is successful only when the container is confirmed gone. A failed stop is retried, shown, and never leads to a start.
- Containers with an exclusive volume are shut down gracefully, also when the agent itself stops: the image's stop signal, time to
  finish, then a kill.
- Rollouts of a service with an exclusive volume replace in place instead of starting an extra instance first, which would wait
  for ever. Shared volumes and services without volumes keep today's start-first behaviour and have no new interruption.
- A machine that is only unreachable no longer loses its exclusive volumes to another machine; the move needs the confirmation
  that M356 adds. The rule is the same for every storage provider (D8). `cca demo-storage` shows the new step.
- M356 decides that an instance needs a replacement; this change decides whether it is safe to start (D9).

## Capabilities

### New Capabilities

- `instance-stop`: when a stop counts as finished, and how a container with an exclusive volume is shut down.

### Modified Capabilities

- `persistent-volumes`: an exclusive volume belongs to one running container, not to one node.
- `volume-attachment`: a claim needs the volume to be free; hand-over only for containers an earlier version left; no move from a
  machine that is only unreachable.
- `service-rollout`: services with an exclusive volume are replaced in place.

## Impact

- Code: `agent/` (volume gate, claim, stop), `runtime/` (mounts in the status, confirmed stop, stop signal), `controllers/`
  (rollout, instance, storage), `cmd/cca/command_agent.go` (agent stop), `cca demo-storage`.
- **Compatibility change, to be announced:** these setups no longer have all replicas running:
  - a `stateful` service with several instances and a local volume: every ordinal mounts the *same* directory today, because the
    per-ordinal volumes are recorded but never mounted. Only one instance would run (D6);
  - several instances or services that share one volume on `local` storage, e.g. WordPress with 2 instances or
    `examples/templates/airflow.cca` (`dags`, `logs`). On NFS nothing changes.
- The deploy cluster has no such case: `pgdata` and `redisdata` have one user each, whoami's volume is on NFS.
- M313's proposal, Flow 44 and the troubleshooting page name `cca restart` as the way to replace a random ID. It is safe only
  after this change.

**Compared with others:** Kubernetes has both meanings: `ReadWriteOnce` is one node, `ReadWriteOncePod` one pod, and a
Deployment with such a volume needs the `Recreate` strategy or it hangs. A StatefulSet deletes a pod before it creates its
successor. Nomad's `single-node-writer` volumes and AWS EBS attachments are per node. CCattler has one kind, "exclusive", and it
protects databases, so it takes the strict meaning.

## Out of scope

- Names after a loss, scale-down, and the command that confirms a lost machine: M356.
- Connections that hang while a service has no running instance: M357. This change makes that interval longer.
- Mounting one volume per ordinal, or declaring that a local volume may be shared (D6).
- The default stop of services without an exclusive volume (D5).

## Proven done by

- The tests named in the specs, recorded failing first where today's behaviour is wrong.
- cca-iso, with exit and start times taken from the container runtime: replacement under a new ID, restart, rollout, a stop that
  does not finish, and a machine that is lost and returns.
- One full Deploy Testbed run, after M356's naming part. The run alone is no proof: it does not measure the interval.
