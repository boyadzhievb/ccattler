# Upgrading

## Binary upgrade

CCattler is a single binary (`cca`). To upgrade:

1. Download the new version from [GitHub Releases](https://github.com/boyadzhievb/ccattler/releases)
2. Replace the binary on each node
3. Restart services

Upgrade and restart every control plane server first, then the agents. With several servers, do the standby servers
first and the leader last (see [drained and disabled nodes](#a-drained-or-disabled-node-stays-so-until-you-enable-it)).

### Control plane

```bash
# Download new binary
curl -fsSL https://github.com/boyadzhievb/ccattler/releases/latest/download/install.sh | bash

# Restart the server
sudo systemctl restart cca-server
```

A server that leads and is stopped normally ends its controllers and then gives up the leadership, so another server,
or the restarted one, leads within seconds. The stop takes longer when a controller hangs or etcd does not answer, at
most 20 seconds; a second `Ctrl+C` or `SIGTERM` ends it at once. After a crash, a `kill -9` or
such a forced stop, the next leader waits up to about 20 seconds. Servers of an earlier version always do.

### Worker nodes

Roll upgrades one node at a time to avoid service disruption:

```bash
# On each worker node:
sudo systemctl stop cca-agent
# Replace binary (install script or manual copy)
sudo systemctl start cca-agent
```

The agent re-registers with the control plane and resumes reporting observed state. An orderly agent stop ends the
node's containers; they start again when the new agent runs.

## Exclusive volumes: one running container

A volume is exclusive unless it is on shared storage (NFS). From this version an exclusive volume has one running
container at a time.

**Who is affected:** on one local volume, a service with more than one instance, or several services that mount it. An
example is WordPress with 2 instances and a local uploads volume.

**How to see it before the upgrade:** in your configuration, find each `volume` that is mounted by a service with more
than one instance, or by more than one service. Then check its ACCESS column in `cca get volumes`. `exclusive` means you
are affected.

**What happens after the upgrade:**

- Only one of those instances starts. The others wait, and `cca describe instance <id>` says why. If the record does
  not say which instance owns the data, none of them starts until only one of them is wanted.
- A rollout or rollback of such a service stops the old instance first, so there is an interruption. With
  `max_unavailable 0` the rollout does not proceed.
- An unreachable node keeps its exclusive volumes. The waiting instance starts when the node returns. There is no
  command yet to confirm that a node is lost.

A service with 2 instances on one local volume cannot be updated: the old container keeps running, but the rollout rolls
back and stalls, so set `instances 1` before you update it.

To keep several instances, the volume has to be on shared storage. One volume per instance is separate work.

## Stateful services keep their names and wait for their node

**Changed behaviour** for `stateful` services. Before, a failed instance, or one on an unreachable node, was replaced
by an instance with a random ID, possibly on another node.

- A failed instance is now created again under its ordinal name (`db-0`), on the same node.
- An instance on an unreachable node is no longer replaced or moved. It waits for that node, because the node may still
  run it and write its data. `cca describe instance <id>` names the node. There is no command yet to confirm that a
  node is lost, so a machine that never returns leaves the instance, and every later ordinal that needs re-creating,
  waiting.
- Garbage collection, automatic or `cca gc instances`, keeps such an instance while its node is unreachable.
- An instance that already has a random ID keeps it until it fails for good, and then gets its ordinal name.

Stateless and per-node services behave as before.

## An agent restart takes its instances out of the service first

**Changed behaviour.** When an agent stops, its instances are now shown as `pending` with the reason `node agent stopping or restarting` and leave their services before their containers are stopped. A starting agent marks an instance whose container is gone as `pending` (`no container found after agent start`) before it starts any. Both are shown by an `instance.pending` event too. `pending` keeps the instance's ID and node; nothing replaces it.

A service with **only one instance** on the restarted node is interrupted for about 4 to 5 seconds longer at each agent restart. A warm-zero service no longer becomes inactive because its instances are `pending`. During the upgrade to this version, the agent that stops is still the old one, so only the correction by the new agent applies. No step is needed for the upgrade or a rollback.

## Restarted containers keep their MAC address

An instance now keeps its MAC address with its IP address. A container started before the upgrade has no recorded MAC, so its first restart still gets a new one. The node reaches it at once. Other containers on the same machine may need up to about 40 seconds to reach it, once.

A restarted container's process starts only after its network answered the node. When it does not, the instance stays `pending` with the reason; see [Troubleshooting](troubleshooting.md). Rolling back needs no step: the earlier version ignores the new field.

## Init steps wait for the node's network

**Changed behaviour.** After an agent starts, the node's network is set up beside its first pass over the instances, not after it, and no init step runs before that setup has succeeded once. On a node whose network cannot be set up at all, for example because a kernel module for eBPF is missing, instances with init steps now stay `pending` and say why; before, their init steps ran without the network. See [Troubleshooting](troubleshooting.md#pending-waiting-for-the-nodes-network). No step is needed for the upgrade or a rollback.

## Containers see a different client address for traffic between nodes

**Changed behaviour, VXLAN mode only.** A container that is reached from another node, directly or through a service address, now sees that node's tunnel address as the client: the first address of that node's container subnet (for example `10.100.3.0`). Before, it saw the node's own address (for example `192.168.1.13`). An application or a database that allows clients by node address refuses them after the upgrade: allow the cluster's container range (`--cluster-cidr`, `10.100.0.0/16` by default) instead, before you upgrade.

This fixes a fault: on a node with an extra address on `lo`, or with another network card that the system lists before its own, containers on other nodes could not be reached. No step is needed for the upgrade, and nodes can be upgraded in any order. A rollback gives the old client address again.

## Gate names are limited to 252 bytes

**Changed behaviour.** `cca apply`, `cca diff` and `cca lint` refuse a configuration with a gate name longer than 252 bytes, and nothing of it is stored. A gate that is already stored with a longer name keeps running. To apply its configuration again, rename the gate in the file.

Applying the new name does **not** remove the old gate: there is no command that deletes a gate yet. The old one keeps running beside the new one, with the same service and host.

## Firewall chains have new names

nftables chains are now `svc_<hash>` and `rt_<hash>` ([how to find one](troubleshooting.md#finding-a-service-s-iptables-chain)). The whole `cca` table is replaced in one step, so nothing is left to you. Change scripts of your own that read the old names.

For the iptables (and shadow) data plane, sticky `source-ip` clients may be sent to another backend once after the upgrade, because the client lists have new names too.

## iptables chains have new names

Only for the iptables (and shadow) data plane. Chain names were built from the service or route name, which iptables refuses from 21 characters on. They are now `CCA-S-<hash>` and `CCA-R-<hash>` ([how to find one](troubleshooting.md#finding-a-service-s-iptables-chain)). On its first passes the new agent adds the new chains and then removes the old `CCA_SVC_*` and `CCA_RT_*` chains that `CCA_SERVICES` jumps to; a service address keeps working meanwhile. Two things are left to you:

- A rule of your own that jumps to an old chain keeps the node's network setup failing until you remove it.
- An old chain that nothing in `CCA_SERVICES` jumps to is not removed. It has no effect.

**Rolling back** (iptables only): stop the agent with `systemctl stop cca-agent`, which removes its chains, before installing the earlier release. If the newer agent ended without that (crash, `kill -9`), the earlier one adds its rules after the newer ones, which keep winning with backends that no longer change. Run `sudo iptables -t nat -F CCA_SERVICES` once; the earlier agent adds its rules again within seconds. Unused `CCA-S-*` and `CCA-R-*` chains may stay; nothing jumps to them.

## New connections are spread at random

**Changed behaviour** with nftables and iptables. Before, the rules took the instances in turn with a counter that
started again every time the agent wrote them, every second, so a service with little traffic sent nearly every
connection to one instance. Now each new connection goes to an instance at random, each equally likely, as with eBPF.

Do not rely on strict turns: a few connections in a row can reach the same instance. A new client of a source-ip sticky
gate on iptables is placed at random too, and then stays. The first pass after the upgrade writes the new rules; open
connections stay where they are.

With nftables, clients of a source-ip sticky gate are placed anew once, at the upgrade, and then stay while the gate has
the same number of instances. Before, the agent's rewrites could move them every second.

With iptables, clients that a source-ip sticky gate had placed are forgotten once, at the upgrade: the client lists have
new names. From then on they are remembered through every rewrite, for 30 minutes from a client's first connection, at
most 100 clients for each instance of a gate with the kernel's default (see
[Networking](../concepts/networking.md)). Before, the agent's rewrites made a gate forget them every second.

## The service address range is checked and used fully

**Changed behaviour** for `--vip-cidr`:

- `cca server` and `cca init` now stop with an error when the value is not an IPv4 range with at least one usable
  address. Before, the server warned and used the default range. Check the value in your server unit before you
  restart.
- A range larger than `/24`, for example a `/16`, is now used fully, and a smaller one is no longer exceeded. Addresses
  of deleted services are used again.
- A stored address that no machine can use, such as `10.200.0.256`, is replaced with a free one and the server logs a
  warning. Other addresses do not change, also those outside the range.

## A drained or disabled node stays so until you enable it

Before, restarting a node's agent, for example by rebooting the machine, silently ended a drain or a disable, and a disabled node that died was never noticed. Now only `cca enable-node` ends them, and a dead node is `unreachable` whatever you decided about it.

- **Upgrade the servers first**, then the agents. With several servers, **upgrade the standby servers first and the leader last**, `--api-only` servers before the leader too.
- To see who leads, look for `acquired leadership` in `journalctl -u cca-server`, or read the holder from etcd:

  ```bash
  etcdctl get /ccattler/leader/controlplane/holder \
    --endpoints=https://127.0.0.1:2379 \
    --cert=/etc/ccattler/pki/cca-server-etcd-client-certificate.pem \
    --key=/etc/ccattler/pki/cca-server-etcd-client-certificate-key.pem \
    --cacert=/etc/ccattler/pki/etcd-access-ca.pem
  ```

- An `--api-only` and a `--controllers-only` server on one host need different `--node-id`s. The default is the host name, and a server does not look at the report under its own ID.
- The servers enforce part of this order. While another server of the earlier version reports, a new server does not take the leadership (it logs `not taking the leadership` with that server's name) and refuses `cca drain`, `disable-node` and `enable-node` with the same name. It also gives no secrets to a node the earlier version disabled.
- They do not enforce that the leader is upgraded last. If you upgrade it earlier, an earlier standby takes over, and the upgraded servers wait for it.
- A server's report ends 30 seconds after the server loses the store, so an earlier server that is cut off no longer holds a new one back. **Stop or upgrade it at once when it returns**: it does not read the decisions, so it can give secrets to a disabled node, and it can place instances on drained and disabled nodes if it leads.
- When the last earlier server stops, a new one takes over within 30 seconds. No controller runs during that pause. It then moves the `disabled` and `draining` nodes to the new form, before its controllers start, and logs `node state converted` for each.
- **Until then, do not reboot a drained or disabled node or restart its agent of the earlier version.** That start writes `alive` over the old state, and the drain or disable is lost. The new agent writes no state at start, but upgrade agents after the servers all the same.
- **Do not start a server of the earlier version again** after the upgrade: nothing prevents it, and it does not read the decisions.
- **An earlier version ignores the decisions but does not delete them.** Before you roll back, read [Rolling back](#rolling-back).
- `cca get nodes -o json` keeps `state` (now only `alive` or `unreachable`) and adds `administrative_state`. Scripts that looked for `disabled` or `draining` in `state` have to read the new field.

A node of a terminated cloud machine may show `unreachable, draining` until it is enabled or removed.

## Enabling a node ends its drain

Before, `cca enable-node` left the eviction marks of an earlier drain, so a stateful instance on a drained node stayed `pending` for ever. The marks are now removed once the node is alive and neither drained nor disabled, also marks left by an earlier version: **after the upgrade, instances that were stuck since an old drain start** on alive nodes, and those of other nodes when their node is enabled. See [Draining and enabling a node](troubleshooting.md#draining-and-enabling-a-node).

## Drains may wait longer

**Changed behaviour** for services with a disruption budget: a drain now counts only running instances as available. Before, it also counted instances that were still waiting to start, and could leave fewer running than the budget asks for. A drain that now stays `draining` is explained in [Draining and enabling a node](troubleshooting.md#draining-and-enabling-a-node).

## Ansible deployments

**Do not re-run the deployment script (`install-demo.sh`) to upgrade.** Its playbook starts with a cleanup that removes
the cluster's certificates, secret keys and etcd data, and the local volumes on every node. It also does not upgrade
the servers in the order above. Upgrade an
Ansible deployment with the [binary upgrade](#binary-upgrade) steps.

## Version compatibility

- **Control plane and agents** should run the same version. Minor version mismatches are tolerated (agents can be one minor version behind the server).
- **etcd** — CCattler uses the etcd v3 API. Compatible with etcd 3.5+.
- **Certificates** — existing certificates remain valid across upgrades. The CA and node certificates are not version-dependent.

## Rolling back

If an upgrade causes issues:

1. Stop the new version on affected nodes
2. Replace with the previous binary
3. Restart services

Some state in etcd depends on the version. This concerns a rollback to a version from before
[drained and disabled nodes stay so](#a-drained-or-disabled-node-stays-so-until-you-enable-it). That version does not
read the stored drain and disable decisions: it can place instances on those nodes and give them secrets. **It does not
delete them either.** Its `cca enable-node` changes only the node's observed state, so a stored decision applies again
after the next upgrade.

**Before you roll back**, while only the new version runs:

1. Note the nodes with an `administrative_state` in `cca get nodes -o json`.
2. Run the new version's `cca enable-node` on each node that is to be enabled. This deletes its stored decision. Do the
   same on a node whose drain or disable you want to change. From then on the node can get instances.

**After the rollback**, drain or disable the nodes that are to stay so again, with the earlier version. Do it at once:
until then they can get instances and secrets.

**If you already rolled back without this**, the stored decisions are still there, and nothing you run on the earlier
version removes them. After the next upgrade a node you enabled in between is drained or disabled again, and a drained
node loses its instances. To clear them, upgrade to a version that has `administrative_state`, run its
`cca enable-node` on the nodes concerned, and then drain or disable again the nodes that are to stay so.
