# Upgrading

## Binary upgrade

CCattler is a single binary (`cca`). To upgrade:

1. Download the new version from [GitHub Releases](https://github.com/boyadzhievb/ccattler/releases)
2. Replace the binary on each node
3. Restart services

### Control plane

```bash
# Download new binary
curl -fsSL https://github.com/boyadzhievb/ccattler/releases/latest/download/install.sh | bash

# Restart the server
sudo systemctl restart cca-server
```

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

## Ansible upgrade

If you deployed with Ansible, re-run the deployment script with the updated release:

```bash
DEMO_MODE=inventory curl -fsSL https://github.com/boyadzhievb/ccattler/releases/latest/download/install-demo.sh | bash
```

This updates the local binary, downloads the latest playbooks, and re-deploys across all nodes in your inventory.

## Version compatibility

- **Control plane and agents** should run the same version. Minor version mismatches are tolerated (agents can be one minor version behind the server).
- **etcd** — CCattler uses the etcd v3 API. Compatible with etcd 3.5+.
- **Certificates** — existing certificates remain valid across upgrades. The CA and node certificates are not version-dependent.

## Rolling back

If an upgrade causes issues:

1. Stop the new version on affected nodes
2. Replace with the previous binary
3. Restart services

State in etcd is not version-dependent — the previous binary can read and write the same keys.
