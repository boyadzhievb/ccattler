# Troubleshooting

This guide covers how to diagnose and fix common issues in a running CCattler cluster. It is organized in three tiers: quick diagnosis commands, instance-level debugging, and low-level container and etcd inspection.

## Quick diagnosis

Start here. These commands give you a cluster-wide picture in seconds.

### Cluster overview

```bash
# Full cluster status — services, instances, nodes, networking
cca status

# Service convergence: desired vs running
cca get services

# Instance state, health, placement, and reason
cca get instances

# Include stopped/failed instances (hidden by default)
cca get instances --all

# Node health and capacity
cca get nodes

# Resource utilization
cca top nodes
cca top workloads
```

### Live event stream

The event stream shows state transitions as they happen — the fastest way to understand what the cluster is doing right now.

```bash
# Recent events (batch)
cca events

# Live stream (blocks, Ctrl-C to stop)
cca events --follow

# Filter to one service
cca events --follow --service webserver
```

Event output format:
```
TIMESTAMP                 KIND                    TARGET                          DETAIL
2026-10-28 12:21:07.701   instance.running        scheduler-eb7509a28e            is now running (init/step/1)
2026-10-28 12:21:35.738   instance.failed         worker-43a2115efd               has failed (init/step/0)
```

The TARGET column shows `<service>-<instanceID>` — you can double-click to select and copy the instance name for use in other commands.

### Fact store watch

For deeper inspection, watch raw fact store changes. This shows every key write as it happens.

```bash
# All changes
cca watch

# Watch a specific instance
cca watch observed/instance/<instanceID>

# Watch all placements
cca watch placement/

# Watch a specific service's desired state
cca watch desired/service/<name>
```

---

## Instance-level debugging

When you've identified a problematic instance from the quick diagnosis, drill in.

### Container logs

```bash
# By service name (streams all running instances)
cca logs webserver

# By container name (service-instanceID from events or get instances)
cca logs webserver-eb7509a28e

# Follow mode (like tail -f)
cca logs webserver -f

# Last 100 lines
cca logs webserver --tail 100

# Logs since a timestamp
cca logs webserver --since "2026-10-28T12:00:00Z"

# Logs of the run before the last restart (why a crash-looping container exited)
cca logs webserver --previous

# Logs for all services matching a tag
cca logs --tag tier=frontend
```

**"workload not found" error:** If `cca logs` returns this, the container may not exist yet (instance is in init phase, pulling an image, or was recently stopped). The CLI will print a hint showing the instance's current state.

### Node runtime inspection

Query a node's agent debug API for live runtime stats:

```bash
# Detailed runtime state on a node
cca node-inspect <node-id>

# Shows: workload count, running/stopped containers, log dirs, CPU, memory
```

### Exec into a running container

```bash
# Run a command inside a container
cca exec webserver-eb7509a28e -- /bin/sh

# Non-interactive (single command)
cca exec webserver-eb7509a28e -- cat /etc/hosts
```

### Instance describe

```bash
# Detailed view of a single instance
cca describe instance webserver-eb7509a28e

# Detailed view of a service (all instances, config, probes)
cca describe service webserver
```

---

## Why is my instance stuck?

### Stuck in `pending`

The instance was created but not yet scheduled to a node.

**Check:**
1. **No nodes available** — `cca get nodes`. Are any nodes `alive`?
2. **Insufficient resources** — `cca top nodes`. Does any node have enough free CPU/memory?
3. **Placement constraints** — Does the service have `require` labels? Do any nodes match?
4. **Scheduler not running** — Is the server process healthy? `cca status`

```bash
# Stream unplaced reasons as the scheduler records them (new and changed reasons only)
cca watch derived/scheduler/unplaced/
```

### `pending`: "the network is not released"

A network namespace, interface or NAT rules of an earlier container still exist under the instance's ID, for example after the agent or the machine crashed, or the instance's address cannot be given to it again. CCattler releases what is left before it starts the container. It keeps it, and the instance waits, when it cannot do that safely. The reason says which case it is:

| Reason contains | Meaning | What to do |
|---|---|---|
| `whether a container exists is unknown` | containerd did not answer, or a container cannot be read | restore containerd; the start is retried by itself |
| `a container of this ID or using its network namespace exists` | something still uses the network, possibly a container made by hand | remove that container (`ctr --namespace <ns> containers ls`) |
| `a process still lives in` | a process is in the network namespace, and nothing proves that it may be ended | do not end it before you have checked what it is: see "An interrupted start" below |
| `an interrupted start left` | a container was left half made, and nothing proves that it may be removed | see "An interrupted start" below |
| `the start mark ... cannot be understood` | the file that says how far a start came is damaged; the instance waits | see "A damaged start mark" below |
| `a start of it is under way` or `has not settled` | a start of this instance has not ended | nothing; if the agent was asked to stop, the next agent looks at what is left |
| `paused and is kept` or `which is kept` | the instance's container waits to be started or is paused, and nothing proves that it may be ended | see "An interrupted start" below |
| `a container start on this machine is under way` | a leftover is looked at only while nothing starts | nothing; it is tried again |
| `no record shows that CCattler created` | nothing proves that CCattler made the resource; it is never removed automatically | check the named path; if it is junk, remove it yourself |
| `network not released: left` | the network plugin's delete left something behind | read the agent's log; the release is retried with growing pauses, at most 5 minutes |
| `the instance's address ... cannot be reclaimed` | another ID holds the address, several addresses claim to be the instance's, or the allocator refuses it | the reason names address and holder; free the address (remove the holder's instance or its stale file in `/var/lib/cni/networks/cca-net/`); no other address is given |
| `no new address can be reserved` | the node's address range changed and the new one gives no address | make room in the new range; the start is retried by itself |
| `the node's address range is unknown` | the agent's range cannot be read | check `--cluster-cidr` and the node's published subnet |
| `an earlier creation of its network namespace has not ended` | creating the namespace hangs; only this instance waits | check the agent's log and the kernel log; restarting the agent ends the operation |
| `it is tried again after others` | this instance failed before, and instances that have not failed come first | the reason before it says what failed |
| `failing network releases and allocations have used the time of this cycle` | others are failing and took this cycle's time | nothing for this instance; look at the other waiting instances and "Network leftovers" |
| `the network record ... cannot be understood` | the instance's network record is damaged; it is never overwritten | check the named file; remove it only if the instance may get a new address |
| `read the network record` or `read the address reservation` | a file cannot be read, so nothing is decided | fix the disk or the file's permissions; the start is retried |

`cca describe node <node>` lists under "Network leftovers" what the node could not release, what waits for its turn to be released and what it keeps without proof of ownership (at most 10 entries, with the three totals). The agent looks for leftovers once a minute; what two readings in a row show is removed, at most five per cycle.

#### An interrupted start

When the agent is killed while it starts a container, the container, or runc's waiting process, can be left
behind. CCattler removes it by itself, after 15 seconds, when its own mark
(`/var/lib/ccattler/starts/<id>.json`) proves that the workload never started. Without that proof it keeps the
container, the instance waits and the reason says why. This also happens on purpose in one case: an agent that is
killed in the moment (under a tenth of a second) after it withdrew the mark and before the workload ran leaves a
container that only you can remove. A leftover of an earlier version has no mark either. A container that an
operator paused is kept too. (With the `nerdctl` runtime only a paused container is kept; one that was created and
not started is removed at the next start.)

**First wait a minute.** Right after the agent was killed, a container that CCattler will remove by itself shows
the same reason. Go on only when the reason is still the same after a minute, and not while it says
`it is only ... old` or `a container start on this machine is under way`: the instance can start again at any
moment, under the same container name.

**Before you delete anything, check what runs.** The state `created` in runc's list is **no** proof that the
workload never ran. Make the check right before the deletion:

```bash
sudo ip netns pids cca-<id>                                    # processes in the instance's network namespace
sudo runc --root /run/containerd/runc/ccattler list            # the container's ID, PID and state
sudo cat /proc/<pid>/cmdline | tr '\0' ' '; echo              # for every PID from the two lists
```

- Every PID shows exactly `runc init`: the container never ran its command. It may be removed.
- Any other command line: a workload may be running. **Do not delete it.** Stop it as a workload, for example
  `cca scale <service> 0` (this stops every instance of the service; scale back afterwards), or decide knowing
  what you end.
- No process at all: nothing is running.

To remove a container that passed the check:

```bash
sudo runc --root /run/containerd/runc/ccattler delete --force <container>
```

An exclusive volume of the instance stays claimed until the container is gone and the volume is mounted nowhere
else on the node (`grep <volume directory> /proc/*/mountinfo`).

**A paused container** (`paused` in runc's list) is a workload that had started. Let it go on with
`sudo ctr -n ccattler tasks resume <container>`, or stop it with `cca scale <service> 0`.

#### A damaged start mark

The reason `the start mark /var/lib/ccattler/starts/<id>.json cannot be understood; it is kept` blocks its
instance: CCattler neither removes anything nor writes a new mark over it. Make the check above, remove the
container if it passed (or stop the workload), and then remove the file:

```bash
sudo rm /var/lib/ccattler/starts/<id>.json
```

This is not the network record of the same words (`the network record ... cannot be understood`), which holds the
instance's address; see the table above.

### `pending`: "waiting for the node's network"

The instance has an init step to run, and its node has not set up its network since the agent started: the service addresses, or the tunnels to other nodes. No init step runs before that has succeeded once, because a step that needs a database on another node would hang. The instance keeps its ID, address and volumes, uses no retry and is looked at again every few seconds. Instances without init steps start after 10 seconds at the latest.

The rest of the reason is the last error of the setup (`the first setup has not finished` while the first attempt runs).

| What the error says | What to do |
|---|---|
| reading facts fails | check that the node reaches etcd (`journalctl -u cca-agent`) |
| `ip`, `bridge`, `nft` or `iptables` commands fail, or the VXLAN interface cannot be created | read the command's message; check the node's advertise address and kernel modules; the setup is tried again every second |
| `applying nftables ruleset`, `removing chain`, `setting up global chain` | the node's firewall refused a rule. Every service address and rule that can be programmed still is; nothing is missing from the reason but later errors. Read the command's message (permissions, kernel modules, another program holding the tables); the setup is tried again every second |
| `ebpf data plane not initialized` | the eBPF programs could not be loaded when the agent started (look for `data plane initialization failed` in its log, for example a missing kernel module). This is tried once per start: repair it, then **restart the agent** |

An unreachable node, or one whose recorded address or subnet is unusable or not IPv4, does not hold anything back. The tunnels need IPv4: a node whose own `--advertise-address` is not IPv4 cannot set up its network while there are other nodes.

While an init step holds the agent's first pass over its instances after a start, **no probe runs on that node**. An instance there with a readiness probe may get no new result and stay out of its service until the step has ended.

### Finding a service's iptables chain

Chain names do not contain the service or gate name. They are a prefix and the first 22 characters of the base32 SHA-256 of the full name: `CCA-S-` for a service and `CCA-R-` for a sticky gate with the iptables data plane, `svc_` and `rt_` with nftables. Print the part after the prefix with:

```bash
printf %s <name> | openssl dgst -sha256 -binary | base32 | cut -c1-22
```

Then list the chain:

```bash
sudo iptables -t nat -L CCA-S-<that> -n        # iptables
sudo nft list chain ip cca svc_<that>          # nftables
```

`sudo iptables -t nat -S CCA_SERVICES` or `sudo nft list map ip cca vip_dispatch` shows which chain each service address and port goes to.

`no cookie proxy is listening for route <gate>` means the node could not start the proxy of that sticky gate (look for `cookie proxy` in the agent's log). Every other rule is still programmed and the gate's service answers without stickiness, but the node counts as not set up until the proxy listens.

`removing chain CCA_SVC_<name>` (or `CCA_RT_<name>`) with `Device or resource busy` means a rule of your own still jumps to a chain of an earlier release. CCattler empties the chain and keeps trying to delete it, and the node counts as not set up until it can. Find the rule with `sudo iptables -t nat -S | grep CCA_SVC_` and remove it; do not point rules of your own at CCattler's chains, their names and contents are not an interface.

### `pending`: "the container's network does not answer at ... from this node"

After a restart an instance gets its IP and MAC address back. Before its process is started, the node connects to that address; the new network must answer. When it does not, no process is started, the instance waits and keeps its ID, node and addresses, and CCattler tries again with growing pauses, at most 5 minutes. It is not replaced or moved.

`cca describe instance <id>` shows this reason. `cca get instances` may still show how the previous container ended, for example `exit(137)`.

Check on the instance's node:

1. `ip -br link show cca0` and `bridge link show`: is the container bridge up and does it have its ports?
2. `ip route get <address>`: does the route lead to `cca0`?
3. Firewall rules of your own that drop or reject traffic from the node to the container addresses (`sudo nft list ruleset`, `sudo iptables -S`)
4. `ip neigh show <address> dev cca0`: an entry with a MAC that belongs to another machine or interface means something else uses the address
5. The agent's log: `the container does not answer` names the last error of the connect

The check proves only that the container's network answers its node. It does not show that the application works (use probes) or that other machines reach it.

### Instance addresses

An instance keeps its MAC address together with its IP address. An instance keeps its IP address while it may run again on its node: across container restarts, `cca restart`, agent restarts and reboots. The address is released when the instance is no longer placed there, or when it was stopped for good (replaced after failing, or scaled down), one to two minutes later. A stateful instance that is scaled down and back after that may get another address. The address of an instance whose container never ran is released at once. While a service is replaced quickly, each replaced instance still holds its address for those minutes, so a very fast crash loop can fill the node's range; fix or stop the failing service. It changes only when the node's address range changes (for example a redeploy with another `--cluster-cidr`): the agent then logs `the instance has a new address` with the instance, node, previous and new address and the reason.

While an agent in VXLAN mode cannot read its node's subnet it logs `waiting until this node's subnet is known` and starts and stops no container. It retries by itself.

### Stuck in `pulling`

The node is downloading the container image.

**Check:**
1. Is the image reference correct? Typo in name or tag?
2. Can the node reach the registry? `cca exec <instance> -- nslookup <registry>`
3. Check agent logs for pull errors: `journalctl -u cca-agent` on the node

### Stuck in `image-pull-backoff`

Image pull failed and the agent is waiting before retrying. Backoff: 10s, 20s, 40s, 80s, 160s, 5m max.

```bash
# Check pull status fact
cca watch observed/instance/<id>/pull-status
```

**Common causes:**
- Bad image reference (typo, tag doesn't exist)
- Registry authentication failed (check image pull secrets)
- Registry unreachable (network, DNS, firewall)

### Stuck in `crash-loop-backoff`

The container exited and the agent waits before restarting it on the same node. Wait: 10s, 20s, 40s, 80s, 160s, 5m max; it starts over after the instance has run for 10 minutes. The status reason names the exit and the wait (`exited with code 1; restarting in 40s`); `cca describe` shows the restart count. A config or secret change ends the wait at once. If the restart cannot start the container (the image cannot be pulled, secrets are missing, an init step fails), the instance shows that state instead and is retried every cycle; such an attempt is not counted as a restart.

**Common causes:**
- The process fails at start (bad env var, missing secret or file, wrong command) — fix the configuration and re-apply
- Out of memory (`OOMKilled`) — raise the memory limit

### Stuck in init step

The instance is running init steps before starting the main container. Status reason shows `init:N/M <label>`.

```bash
# Check init progress
cca watch observed/instance/<id>/init-progress

# Check init step states
cca watch observed/instance/<id>/init/
```

**Common causes:**
1. **Connection probe failing** — the target service isn't ready yet (normal during first boot). Init steps retry with backoff: 1s, 2s, 4s, 8s, 16s, 30s max. Connection probes default to 30 retries (~15 min window).
2. **Exec step failing** — the init command returned non-zero. Check the init-progress fact for the error message. For `check-migrations`, the database migration may not have completed yet on another node.
3. **Max retries exceeded** — init step permanently failed. Re-apply the service definition to reset.

### Stuck in `starting`

The container was created but `runtime.Status()` is returning an error. The container may actually be running.

```bash
# Check if container exists on the node
sudo ctr -n ccattler containers list
sudo ctr -n ccattler tasks list

# Check what etcd says
cca watch observed/instance/<id>/state
```

### Running but `unhealthy`

Probes are failing. Check which probe:

```bash
# Probe progress (shows failure counts and errors)
cca watch observed/instance/<id>/probe-progress

# Individual probe states
cca watch observed/instance/<id>/probe/
```

**Probe types:**
- **Startup probe** — gates liveness and readiness. Must pass before other probes run. Failure beyond threshold triggers replacement.
- **Liveness probe** — fails → drain grace period → replacement.
- **Readiness probe** — fails → removed from endpoints. Instance keeps running (no restart).

### Instance keeps restarting (crash loop)

The failure controller replaces failed instances with exponential backoff: 10s, 20s, 40s, 80s, 160s, 5m max.

```bash
# Check crash-loop counter
cca watch derived/crash-loop/<service-name>

# See replacement events
cca events --service <name>

# Check exit reason
cca watch observed/instance/<id>/exit-reason
```

**Common causes:**
- Application crashes on startup (check `cca logs`)
- Missing config or secrets (check service definition)
- Port already in use (another instance on the same node)

---

### Stateful instance has a random ID

An instance of a `stateful` service named like `redis-87f8c99db7` instead of `redis-0` was created by the first apply of
an earlier version, or, in an earlier version, replaced an instance that failed or lost its node. Applying the
configuration again keeps it. From this version a replacement keeps the ordinal name, and an instance with a random ID
gets its ordinal name when it fails for good.

> **Warning: there is currently no safe way to give such an instance its ordinal name.** Leave it running, and keep its
> volume and data as they are.
>
> - Do not run `cca restart` on it. The new instance can start before the old one has stopped, so two containers may use
>   the same volume, which can damage a database.
> - Do not scale the service to 0 and back as a workaround. Scaling down can leave this instance running or stop a
>   correctly named one instead.
> - Do not delete the volume, its files or stored state, and do not force a replacement.
>
> This page will describe a procedure once both problems are fixed and verified (M356 and M358).

## Draining and enabling a node

- `cca drain <node>` evicts the node's instances, one per service at a time and within the disruption budgets. A stateless instance is replaced on another node. A stateful instance keeps its name and node, so it waits as `pending`. An instance that had not started yet is handled the same way, except a job's: it stays `pending` and is not counted as done.
- A budget counts running instances only, so a drain waits until replacements run. If instances stay on the draining node, `cca get instances` shows which instances do not run and why, and the server log names the blocked service. Then add capacity, lower the service's budget, or enable a node that waiting instances belong to. For stateful services, drain one node at a time and enable it again before draining the next.
- `cca disable-node <node>` stops new placements; what runs keeps running. The node also gets **no secrets and no gate certificates**: after a reboot, instances with secrets on it show `waiting-for-secrets` with "node is disabled" until it is enabled, and gates there have no certificate. After `cca enable-node` the instances are asked for again within a reconcile cycle, gate certificates within 30 seconds. Restarting only the agent is different from a reboot: the secrets and gate certificates the machine already holds in memory are used again, so those instances start and gates keep serving. Nothing new is delivered. Before a planned reboot, use `cca drain` instead.
- `cca enable-node <node>` returns a disabled or drained node to normal use. It ends the drain: the instances that waited for it start there again under their names, within a few seconds. One that is still being stopped finishes stopping first.
- An instance still waits after that when its volume is in use elsewhere or its container network is not ready; `cca describe instance <id>` shows the reason.
- A drain or a disable stays until `cca enable-node`. Restarting the agent, rebooting the machine or losing the heartbeat does not end it. `cca get nodes` shows both what the node reports and what you decided, for example `unreachable, disabled`. Enabling an unreachable node gives it instances once it reports again.

## Low-level inspection

When `cca` commands aren't enough, inspect the container runtime and etcd directly. Run these commands on the node where the instance is placed.

### containerd commands

CCattler uses the `ccattler` namespace in containerd.

```bash
# List all containers
sudo ctr -n ccattler containers list

# List only container IDs
sudo ctr -n ccattler containers list -q

# List running tasks
sudo ctr -n ccattler tasks list

# Check a specific container's state
sudo ctr -n ccattler containers info <container-id>

# Check task state (PID, status)
sudo ctr -n ccattler tasks ps <container-id>

# View container logs (raw, from containerd)
sudo ctr -n ccattler tasks exec --exec-id debug <container-id> cat /proc/1/fd/1

# List images cached on this node
sudo ctr -n ccattler images list

# List snapshots (disk usage)
sudo ctr -n ccattler snapshots list

# Check for orphan log directories
ls -la /var/lib/ccattler/logs/
```

### etcdctl commands

etcd stores all cluster state. All keys are under the `/ccattler/` prefix.

```bash
# Set up TLS flags (required for mTLS clusters; before M280: pki/ca.pem, node.pem, node-key.pem)
export ETCDCTL_CACERT=/etc/ccattler/pki/etcd-access-ca.pem
export ETCDCTL_CERT=/etc/ccattler/pki/node-etcd-client-certificate.pem
export ETCDCTL_KEY=/etc/ccattler/pki/node-etcd-client-certificate-key.pem
export ETCDCTL_ENDPOINTS=https://127.0.0.1:2379

# Check etcd health
etcdctl endpoint health

# List all keys under a prefix
etcdctl get --prefix /ccattler/observed/instance/<id>/ --keys-only

# Read a specific key
etcdctl get /ccattler/observed/instance/<id>/state

# Watch a key for changes (real-time)
etcdctl watch --prefix /ccattler/observed/instance/<id>/

# List all services
etcdctl get --prefix /ccattler/desired/service/ --keys-only

# List all placements
etcdctl get --prefix /ccattler/placement/instance/ --print-value-only

# Check node heartbeats
etcdctl get --prefix /ccattler/observed/node/ --keys-only

# Count keys under a prefix
etcdctl get --prefix /ccattler/observed/instance/ --keys-only | wc -l
```

**Key prefixes:**

| Prefix | Contents |
|--------|----------|
| `desired/service/` | Service definitions (image, instances, config) |
| `desired/route/` | Route definitions (host, service, port) |
| `observed/instance/` | Instance state, health, IP, probes |
| `observed/node/` | Node state, heartbeat, resources |
| `placement/instance/` | Instance → node assignments |
| `placement/node/` | Node → instance assignments |
| `derived/instance/` | Controller markers (stopped, failed, init phase) |
| `derived/endpoint/` | Service endpoints (IP:port per instance) |
| `derived/vip/` | Virtual IPs assigned to services |
| `derived/crash-loop/` | Crash-loop counters per service |
| `network/node/` | Overlay subnet assignments |

### systemd service logs

```bash
# Server logs (control plane)
journalctl -u cca-server --no-pager -n 100
journalctl -u cca-server -f    # follow

# Agent logs (node agent)
journalctl -u cca-agent --no-pager -n 100
journalctl -u cca-agent -f     # follow

# etcd logs
journalctl -u etcd --no-pager -n 100

# Filter by time
journalctl -u cca-agent --since "2026-10-28 12:00:00" --until "2026-10-28 13:00:00"
```

### Agent debug API

Each node agent exposes a debug API (default port 9771). This is what `cca node-inspect` queries.

```bash
# Runtime stats (container counts, resource usage)
curl -s http://localhost:9771/debug/stats | jq .

# Container logs via debug API
curl -s "http://localhost:9771/debug/logs?instance=<id>&tail=100"

# Image pull
curl -X POST http://localhost:9771/debug/images/pull \
  -d '{"image":"myapp:1.0"}'
```

---

## Common issues

### Node not joining

**Symptom:** `cca join` fails or times out.

**Check:**
1. Is the server running and reachable? `cca status` (or `curl --cacert /etc/ccattler/pki/cluster-identity-ca.pem https://<server>:9770/healthz`)
2. Is the token valid? `cca token list` on the server
3. Is the CA certificate correct? Use `--ca-cert` flag with the server's CA

**Token expired:** tokens are short-lived (default 15 minutes). Create a new one with `cca token create`.

**Token already used:** tokens are single-use. Create a new one.

### Node shows unreachable

**Symptom:** `cca get nodes` shows a node as `unreachable`.

**Cause:** The node agent's etcd lease expired (no heartbeat for 30 seconds).

**Check:**
1. Is the agent running? `systemctl status cca-agent` on the node
2. Can the agent reach etcd? Check network connectivity
3. Check agent logs: `journalctl -u cca-agent`

**Resolution:** Restart the agent. It will re-register and renew its lease. Instances that were rescheduled during the outage will be cleaned up by the reconciler.

**A stateful instance stays `failed`:** an instance of a `stateful` service on an unreachable node is not replaced or
moved, because the node may still run it and write its data. `cca describe instance <id>` names the node it waits for.
It runs there again, under the same name, when the node is back. There is no command yet to confirm that a node is lost.
See [Stateful services wait for their node](/operations/disaster-recovery#stateful-services-wait-for-their-node).

### etcd leadership loss / timeouts

**Symptom:** Agent logs show `etcdserver: request timed out` or `failed to write heartbeat`.

**Causes:**
1. **API request flood** — too many concurrent TLS handshakes exhausting goroutines. Check for burst callers (monitoring, reverse proxy sync).
2. **Disk I/O** — etcd is sensitive to disk latency. Check `iostat` on the control plane node.
3. **Network partition** — etcd members can't reach each other.

**Check:**
```bash
# etcd member health
etcdctl endpoint health --cluster

# etcd performance
etcdctl endpoint status --write-out=table

# Check for TLS errors in server logs
journalctl -u cca-server | grep "tls:"
```

### VIPs not working

**Symptom:** `curl http://10.200.0.x:port` times out.

**Check:**
1. Are endpoints populated? `cca watch derived/endpoint/`
2. Are nftables rules created? `sudo nft list table cca` on the node
3. For cross-host: is `--advertise-address` set on agents?
4. Is the overlay network working? Can containers on different nodes ping each other?

### Clients are refused after an upgrade, or containers on other nodes do not answer

**Symptom:** an application that allows clients by node address refuses connections from other nodes, and its log shows a client such as `10.100.3.0`.

**Cause:** in VXLAN mode, traffic between nodes has the sending node's tunnel address as its source, the first address of its container subnet. It is not a container's address. **What to do:** allow the cluster's container range (`--cluster-cidr`, `10.100.0.0/16` by default).

**Symptom:** containers on other nodes get no connection from one node, or from its containers.

**Check:** `ip -4 addr show dev cca-vxlan0` on that node must show exactly one address, the first of its subnet as `/32`. The agent restores it on every pass; when it cannot, its log says `failed to set up the tunnel address` with the reason. With the nerdctl runtime the address is set only after the `cca-net` network exists.

### A service has no address

**Symptom:** the service's name does not resolve, and `cca get networking` shows `-` as its VIP with a reason such as
`no free address in the service address pool 10.200.0.0/29`.

**Check:** `cca get networking` lists every service that has an address and every one that waits for one. The server
log says `service has no address`.

**What to do:** restart the server with a larger `--vip-cidr`; the waiting services get an address within seconds, and
services that have one keep it. Make sure the range does not overlap `--cluster-cidr` or your network. Scaling a service
to 0 does not release its address, and there is no command yet that deletes a service.

### DNS not resolving

**Symptom:** Container can't resolve service names.

**Check:**
1. Is DNS enabled? `cca server --dns` must be set
2. Does the service have running endpoints? `cca get instances` for the service
3. Is the DNS forwarder running on the agent? Check agent logs
4. Test from inside a container: `cca exec <name> -- nslookup <service>.cca.local`

### Container accumulation

**Symptom:** Node runs out of disk/memory. `cca node-inspect` shows high stopped count or log dir count.

**Check:**
```bash
# Runtime stats per node
cca node-inspect <node-id>

# All instances including stopped
cca get instances --all

# Raw container count
sudo ctr -n ccattler containers list -q | wc -l

# Orphan log directories
ls /var/lib/ccattler/logs/ | wc -l
```

**Resolution:** The agent GC should clean orphan containers automatically. If containers accumulate, check for crash loops (`cca events --service <name>`) and consider the circuit breaker threshold.

---

## Controller behavior

### Reconciliation cycle

Controllers reconcile on two triggers:
1. **Watch events** — fact store changes trigger immediate reconciliation (debounced 50ms)
2. **Resync ticker** — full reconciliation every 30 seconds regardless of watch events

If a change isn't taking effect, wait 30 seconds for the resync.

### Controller restart backoff

Controllers restart with exponential backoff when they fail:

```
100ms → 500ms → 1s → 2s → 5s → 30s (max)
```

### Agent reconciliation

The node agent reconciles on a 1-second ticker and on watch events. Each cycle:
1. Finds instances placed on this node
2. Starts instances that should be running but aren't
3. Stops instances that are running but shouldn't be
4. Publishes observed state to the store

### HA mode

In HA mode, controller replicas use leader election. Only the leader processes changes. If the leader crashes, another replica takes over within one lease TTL.
