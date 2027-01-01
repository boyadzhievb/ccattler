# Changelog

All notable releases of CCattler are documented here.
## v1.121.7-beta <Badge type="tip" text="latest" /> {#v1-121-7-beta}

**2027-01-01** — A Container Gets No Answer When a Service Address Picks the Container Itself.

- **A Container Gets No Answer When a Service Address Picks the Container Itself** (M384) — Bug fix: a container did not reach itself. Nothing in it could connect to `127.0.0.1` or its own IP, and a call to the address of its own service got no answer when the address picked that same container (with three instances about one call in three). Both now answer, with every data plane. Changed behaviour: software that listens on or connects to `127.0.0.1` inside its container now works. Running containers get this at their next start; an upgrade that restarts the agent starts them again.

---

## v1.121.6-beta {#v1-121-6-beta}

**2027-01-01** — After a Firewall Flush, Containers Cannot Reach Machines Outside the Cluster; Stopping an Instance Holds Up All Work on Its Machine.

- **After a Firewall Flush, Containers Cannot Reach Machines Outside the Cluster** (M376) — Bug (found 2026-12-27 during M373's cluster tests): when all firewall rules of a node are flushed, running containers lose their connections to machines outside the cluster and do not get them back while they run. Services and containers on other nodes recover by themselves. Fix: the agent keeps one masquerade rule of its own for the node's container subnet, checked every second with every data plane; `cca describe node` shows when it cannot.
- **Stopping an Instance Holds Up All Work on Its Machine** (M381) — Bug (found 2026-12-30 while testing M379): while an instance with a long `termination_grace_period` is being stopped, the agent of its machine starts and stops no other instance. With Airflow's worker (600 s) a new instance waited for more than 3 minutes. Fix: stops run beside the agent's loop, and what follows a stop still waits until the container is confirmed gone; an instance restarted in place leaves its service when its stop begins, and it and a replacement waiting for its volume say what they wait for and until when; a container that was created and never started is killed at once instead of holding up every start on the machine.

---

## v1.121.5-beta {#v1-121-5-beta}

**2026-12-30** — An Instance Is Shown as Running While It Has No Container.

- **An Instance Is Shown as Running While It Has No Container** (M379) — Bug (found 2026-12-29 during M375's testbed run): when the agent of a machine is restarted, for an upgrade too, the machine's instances stay `running` with their old address until they are started again, although their containers are gone. Service addresses go on sending connections to them, which then hang; a readiness probe does not prevent it. Fix: a stopping agent first records its instances as `pending` with a reason and waits until they have left their services, a starting agent does the same for instances whose container is gone, before it starts any; a service with only one instance on the node is interrupted 4 to 5 s longer at each agent restart.

---

## v1.121.4-beta {#v1-121-4-beta}

**2026-12-29** — An Extra Address on `lo` Cuts a Node Off from Containers on Other Nodes.

- **An Extra Address on `lo` Cuts a Node Off from Containers on Other Nodes** (M375) — Bug fix: on a node with an extra address on its loopback interface, or with another network card listed before its own, neither the node nor its containers got an answer from containers on other nodes. They do now. Changed behaviour: a container reached from another node sees that node's tunnel address (the first address of its container subnet) as the client, no longer the node's own address; applications that allow clients by node address have to allow the cluster's container range.

---

## v1.121.3-beta {#v1-121-3-beta}

**2026-12-29** — An Instance Stays Stuck When the Agent Stops While Starting Its Container.

- **An Instance Stays Stuck When the Agent Stops While Starting Its Container** (M374) — Bug fix (found 2026-12-27 during M373's cluster tests): when an agent stopped, restarted or was killed while it started a container, a `runc init` process could stay behind, and the instance stayed `pending` until somebody ended the process. A stopping agent now finishes or undoes the start, and the next agent removes a leftover once it is proven that the container never ran; the instance starts again under the same ID and with the same address. Without that proof the container is kept and the reason is reported; this can still happen when an agent is killed in the last moments of a start.

---

## v1.121.2-beta {#v1-121-2-beta}

**2026-12-28** — VIP Pool Allocation; A Slow Init Step Keeps a Restarted Node Off the Network; A Service With Little Traffic Uses Only One Instance; A Stopped Server Keeps the Leadership; Two Containers Can Use One Exclusive Volume; After an Agent Crash, a Container Cannot Start Again under Its Own ID; A Restarted Container Cannot Be Reached for Half a Minute; A Drained Stateful Instance Never Comes Back; A Restarted Agent Ends a Drain or a Disable; Disabling a Dead Node Hides Its Failure; A Stateful Service Can Get Random Instance IDs; Restarting a Stateful Instance Keeps Its Old Container; Stateful Instances Lose Their Names.

**Read [Upgrading](/operations/upgrading) first:** this release has a breaking change for exclusive volumes, stateful instances now wait for an unreachable node, and servers have to be upgraded before agents.

- **VIP Pool Allocation** (M213) — Bug fix: VIP allocation takes highest octet + 1 with no bound or reuse; after 254 allocations it emits `.255`, then invalid addresses. Lowest free address in `--vip-cidr`, explicit exhaustion.
- **A Slow Init Step Keeps a Restarted Node Off the Network** (M372) — Bug fix (found 2026-12-27 in Deploy Testbed run 52096075868): after an agent restart or a reboot, a node reached no service address and no container on another node until its first pass over the instances had ended, which a waiting init step could delay for minutes.
- **A Service With Little Traffic Uses Only One Instance** (M373) — Bug fix (found 2026-12-27 after E2E run 52145267728): with nftables and iptables, connections about a second or more apart all went to a service's first instance, because every rewrite of the rules started the turn-taking again. New connections are now spread at random, as with eBPF.
- **A Stopped Server Keeps the Leadership** (M377) — Bug fix (found 2026-12-28 in Test run 52190444343): a leading server that was stopped normally kept its leadership lease and did not stop its controllers, so no server ran controllers for up to 20 s. It now ends its controllers, releases the lease and only then exits.
- **Two Containers Can Use One Exclusive Volume** (M358) — Bug fix: when an instance was replaced, its new container could start before the old one had stopped, so two databases could briefly write the same files. An exclusive volume now has one running container at a time; the next one waits, and `cca describe instance` says why. A container with an exclusive volume gets time to shut down (30 s, or `termination_grace_period`) instead of being killed at once. **BREAKING:** several instances or services on one local volume no longer run together; only one starts. A rollout of such a service stops the old instance first, so it has a short interruption, and with `max_unavailable 0` it does not proceed. An unreachable node keeps its exclusive volumes until it returns.
- **After an Agent Crash, a Container Cannot Start Again under Its Own ID** (M360) — Bug fix: after an agent crash or a power loss, containers failed to start because of what the earlier ones had left in the node's network, and were replaced under new IDs; stateful instances could lose their names. Instances now start again under the same ID and with the same IP address, and network leftovers are removed instead of using up the node's addresses.
- **A Restarted Container Cannot Be Reached for Half a Minute** (M367) — Bug fix: a restarted container kept its IP address but got a new MAC address, so its node could not reach it for up to about 40 seconds and its health checks could fail. It now keeps both, and it starts only after its network has answered.
- **A Drained Stateful Instance Never Comes Back** (M368) — Bug fix: after `cca drain` and `cca enable-node`, a stateful instance stayed `pending` for ever. Enabling a node now ends its drain. A drain also counts only running instances for a disruption budget, so draining one node after another no longer leaves fewer running than `min_available`; a drain may therefore take longer.
- **A Restarted Agent Ends a Drain or a Disable** (M370) — Bug fix: restarting a node's agent, for example by rebooting the machine, silently made a drained or disabled node available again. Now only `cca enable-node` does. A drained or disabled node that dies is shown as `unreachable`, and its stateless instances are replaced on other nodes. In `cca get nodes -o json`, `state` is now only `alive` or `unreachable`; drained and disabled are in the new field `administrative_state`.
- **Disabling a Dead Node Hides Its Failure** (M366) — Bug fix: when a node was already dead and was then disabled or drained, instances on it that were still waiting for their replacement counted as running and were never replaced. The node now stays `unreachable`, and its stateless instances are replaced on other nodes; stateful ones wait for it.
- **A Stateful Service Can Get Random Instance IDs** (M313) — Bug fix: a new `stateful` service could get random instance IDs instead of `db-0`, `db-1`, … when it was first applied, so its DNS names did not work. New stateful services now always get ordinal IDs. An instance that already has a random ID keeps it; `cca restart <id>` gives it its ordinal name.
- **Restarting a Stateful Instance Keeps Its Old Container** (M339) — Bug fix: `cca restart` and `cca rollout restart` reported a restart of a stateful instance, but its old container could keep running. It now always gets a new container and keeps its ID, node, volumes and data.
- **Stateful Instances Lose Their Names** (M356, naming part) — Bug fix: a stateful instance that failed for good was replaced under a random ID. It is now created again under its ordinal name, on the same node. **Changed behaviour:** a stateful instance on an unreachable node is no longer replaced on another node; it waits for its node to return, because the node may still run it and write its data. There is no command yet to confirm that a node is lost, so if the machine never returns, the instance keeps waiting.

---

## v1.121.1-beta {#v1-121-1-beta}

**2026-12-24** — Security: DNS fixes, please update.

All earlier releases with the DNS services are affected. What to do, and what stays open:
[release notes](https://github.com/boyadzhievb/ccattler/releases/tag/v1.121.1-beta). This release starts from v1.121.0-beta and contains only these fixes.

- **Name Lookups in Containers Stall for Seconds** (M342) — Product bug (found 2026-12-22 in M341's sizing runs): each node's DNS forwarder cached replies by name and ignored the record type, so a container asking for a name's IPv4 and IPv6 address together got a wrong reply for one of them and waited 5 to 15 seconds. A cached reply now answers only the same name and record type.
- **A Cut-Off DNS Query Crashes the Server** (M343) — Bug fix (found 2026-12-23 while proposing M342): a DNS query that ended right after the name crashed `cca server`, and anyone who could reach its DNS port could send one without logging in. Such a query is now ignored.
- **Node DNS Trusts Any Upstream Reply** (M346) — Security fix (found 2026-12-23 in the review of M342 and M343): each node's DNS forwarder relayed and cached a reply without checking that it belonged to the query, crashed on a reply shorter than two bytes, and cut replies at 512 bytes. It now accepts only the reply to its own query and passes large replies on whole.
- **DNS Hardening, Second Part** (M348) — Security fix (found 2026-12-23 in M346's review): the DNS services on the nodes and in `cca server` handled any number of queries at once, so one client could stop the service and the process it runs in. The work is now limited per client and in total, equal questions share one upstream query, a lost packet is sent again, and messages marked as answers are ignored. A container that sends very many queries can still slow down other containers' lookups of external names on its node (M349).

---

## v1.121.0-beta {#v1-121-0-beta}

**2026-12-20** — The Storage Demo Exits Before Postgres Is Placed.

- **The Storage Demo Exits Before Postgres Is Placed** (M329) — Demo bug (found 2026-12-17 during M320's review): the storage demo printed "Could not determine which node runs postgres" and exited, on M320 and on the build before it, so the volume failover it should show never ran. The demo now shows the failover, or the cause is a product defect and is fixed as one.

---

## v1.120.0-beta {#v1-120-0-beta}

**2026-12-19** — Instances Held by the Initial Placement Grace Period Read as a Capacity Shortage.

- **Instances Held by the Initial Placement Grace Period Read as a Capacity Shortage** (M330) — Bug fix (found 2026-12-19 while reproducing M329): during the scheduler's 10 s initial placement grace period, every held instance was recorded as unplaced for `insufficient_capacity` although the nodes had room. The simulated cluster autoscaler in the demos and the in-memory `cca apply` added an agentless node per held instance, and the instances were then placed on those nodes and never started. The held instances no longer read as a capacity shortage.

---

## v1.119.0-beta {#v1-119-0-beta}

**2026-12-19** — A Restarted Instance Leaves Its Volume Marked Available While In Use.

- **A Restarted Instance Leaves Its Volume Marked Available While In Use** (M326) — Bug fix (found 2026-12-16 by M316's volume recreation check): after `cca restart` or a rollout of an instance with an exclusive volume, when the replacement started on the same node before the old instance was removed, removing the old instance marked the volume `available`. `cca get volumes` then showed an in-use volume as available and named the stopped instance. The volume now stays attached to the running instance.

---

## v1.118.0-beta {#v1-118-0-beta}

**2026-12-17** — A Volume Recorded as Attached to No Node Is Never Usable Again.

- **A Volume Recorded as Attached to No Node Is Never Usable Again** (M320) — Bug fix (found 2026-12-16 during M316): the agent saved an exclusive volume's attachment as separate store writes. A failed write or an agent crash between them could leave the volume attached to no node, and its instance stayed `pending` until the store was repaired by hand. A local volume's home node was saved in a further write whose failure was only logged, and without it a node failure could start the instance on another node against an empty directory. The whole attachment, home node included, is now saved in one write that only the node the instance is placed on can make. Such volumes recover by themselves, and a volume without a home node stays on its node until the agent records one.

---

## v1.117.0-beta {#v1-117-0-beta}

**2026-12-16** — An Agent Without a Storage Backend Silently Ignores Persistent Volumes.

- **An Agent Without a Storage Backend Silently Ignores Persistent Volumes** (M316) — Bug fix (found 2026-12-14 during M312): an agent started without `--storage-backend` started instances that declare a volume with nothing mounted and no warning, so their data was lost when the container was recreated. **BREAKING:** such an instance now does not start on that agent. Its status reason names the missing flags, the agent logs it, and it starts once the agent has a backend. The start also waits, instead of running without the mount, when the volume declarations cannot be read or a volume's host path cannot be resolved. Instances without volumes run as before. Migration: give the agent `--storage-backend` (`local` or `nfs`) and `--storage-dir <path>`, either through the new `cca init` flags of the same names (a pair, no default) or in the agent unit you manage. Configure storage before restarting the agent: an orderly agent stop ends its containers, and without a backend the instances with volumes do not start again and show `pending` with that reason. A container that survived an unclean agent failure keeps running, and the agent logs a warning naming it. Data written so far is in the container, not in the volume. `cca agent --storage-dir` without `--storage-backend` is now refused.

---

## v1.116.0-beta {#v1-116-0-beta}

**2026-12-16** — The Push Run Deploys No Real Application.

- **The Push Run Deploys No Real Application** (M312) — Testbed (filed 2026-12-12): the E2E push run deployed only whoami, so no real application ran on push; WordPress (MariaDB, WordPress, nginx through the VIP and the TLS gate) now runs with whoami on the push cluster, and the hourly cluster health check watches that cluster.

---

## v1.115.0-beta {#v1-115-0-beta}

**2026-12-14** — Team Members Cannot Exec Into or Read Logs of Their Own Instances.

- **Team Members Cannot Exec Into or Read Logs of Their Own Instances** (M311) — Bug fix (filed 2026-12-11): the node debug proxy checked every capability at cluster scope, so `workload.exec` and `workload.read` granted to a team did nothing for `cca exec` and `cca logs`; exec and logs are now checked at the instance's team scope, and node-level debug endpoints stay cluster-only.<br><br>`cca exec` now caps combined stdout and stderr output at 4 MiB. When output exceeds the limit, the agent attempts bounded cleanup of the exec command and processes it can safely attribute to that exec. The CLI reports truncation and the cleanup outcome, then exits 1. Exec probe output is bounded too, without changing probe success semantics: the result still follows the command's exit status.

---

## v1.114.0-beta {#v1-114-0-beta}

**2026-12-12** — API Watch Streams Hide Missed Events.

- **API Watch Streams Hide Missed Events** (M310) — Bug fix (found proposing M305, 2026-12-11): the API watch multiplexer sent its missed-events signal only with the next event, and cluster-scope `/api/watch` and `/api/events?follow` dropped the signal, so `cca watch` and event followers continued silently after losing events; the API streams now report the gap to the client.

---

## v1.113.0-beta {#v1-113-0-beta}

**2026-12-11** — An Idle Store Never Reports Lost Watch Events.

- **An Idle Store Never Reports Lost Watch Events** (M305) — Bug fix (found in M298, 2026-12-10): a watcher whose last event was dropped learned of the drop only when another write arrived under its prefix, so on an idle store it never did; the overflow marker now reaches the watcher within a bounded time on both stores, one marker per gap. etcd watches hold 256 events like the memory store, so one transaction at the 128-operation limit reaches a caught-up watcher whole. The gate key syncer now runs a full key sync on a missed-events marker instead of waiting up to 5 minutes. Every production watch consumer is classified (incremental, trigger-only or API stream) by a test that fails on an unlisted one, and the unused `store.ChangeStream` is removed.

---

## v1.112.0-beta {#v1-112-0-beta}

**2026-12-11** — Store Contract Suite.

- **Store Contract Suite** (M304) — Tests (user decision 2026-12-10): one contract suite proves that the in-memory store and etcd give the same guarantees: reads and writes, revisions, transactions and compare-and-swap under concurrent writers, watch order, replay, overflow, compaction and recovery, leases, and closing. The in-memory store now reports that it has no leases instead of granting leases it never enforced, and refuses lease IDs it never granted. Fixed along the way: the in-memory store could deliver concurrent writers' watch events out of revision order, and etcd reported an oversized transaction with its own error instead of `ErrTransactionTooLarge`. The suite runs on a real etcd in the required CI test job, and a store backend the server accepts without contract coverage fails CI. Known gaps are listed by milestone and fail the suite once fixed. One etcd test harness replaces three.

---

## v1.111.0-beta {#v1-111-0-beta}

**2026-12-10** — Agents Rewrite Unchanged Instance State Every Second; Memory Store Watch Replay Drops Events Silently; Release Several Milestones at Once.

- **Agents Rewrite Unchanged Instance State Every Second** (M266) — Bug fix (found in the M262 testbed check, 2026-11-23): every agent rewrote each running instance's unchanged state and node once per second, etcd writes per instance per second that woke every controller watching instances. The agent now writes them only when they change, the controller runner no longer commits a put of a value that is already stored, and the test store treats unchanged writes in transactions like etcd, so such loops fail unit tests. Also in this release: `golang.org/x/net` v0.64.0 and Go 1.26.12, for CVE-2026-97044 and CVE-2026-97047 (excessive CPU on a long invalid hostname, and on a backend returning very many trailers).
- **Memory Store Watch Replay Drops Events Silently** (M298) — Bug fix (found 2026-12-08 during M296): a memory-store watch that starts from a past revision dropped replayed events without an overflow marker once its buffer was full (the memory store serves tests and the single-process modes). A replay that does not fit now delivers only the overflow marker, at once and without any replayed event; the controllers' event projector then resyncs and opens a new watch, and a team watch ends with "events may have been missed; reconnect".
- **Release Several Milestones at Once** (M303) — Tooling (2026-12-10): `scripts/release.sh` releases a bundle of milestones under one tag (`scripts/release.sh M266,M298 v1.111.0-beta`), with a changelog line for each milestone from its own row and a status line, commit and tag that name every one; it checks everything before writing anything, and a test runs it on a fixture repository.

---

## v1.110.0-beta {#v1-110-0-beta}

**2026-12-09** — Controllers Read Watched Prefixes at Different Revisions.

- **Controllers Read Watched Prefixes at Different Revisions** (M265) — Bug fix (found in the M262 testbed check, 2026-11-23): a controller read each watched prefix at a different store revision, so one reconcile could see a state that never existed (seen: the scheduler wrote unplaced facts for an instance GC had just removed). All prefixes of a reconcile are now read at one revision, in one read-only etcd transaction (one round trip instead of one per prefix). A read that fails, or that asks for more than 128 prefixes, commits nothing and is never split into separate reads.

---

## v1.109.0-beta {#v1-109-0-beta}

**2026-12-09** — Team Readers See Every Service's Non-Desired Facts.

- **Team Readers See Every Service's Non-Desired Facts** (M296) — Bug fix (found 2026-12-07 during the M230 revision): a reader with a team-scoped `workload.read` grant got every service's effective, observed, endpoint, intent, network and derived facts through `/api/state` and `/api/watch`; only desired service facts were filtered by tenant. A team reader now gets only facts attributable to a service its tenant owns: service facts by the name in the key, instance facts through the instance's service, and only for service instances (a job named like a service is not one), decided at one store revision. Node, event, volume, route, cloud load-balancer and other unattributed facts are hidden from team readers, so `cca images` shows them nothing. A team watch starts gap-free from its snapshot and ends with "events may have been missed; reconnect" (and `cca watch` exits non-zero) when it misses events or a lookup fails, and with "visibility changed; reconnect" when an instance it shows starts belonging to another service or a job. A team reader's `cca status` lists only its services, their instances, networking and endpoints, secrets granted to its services, and node entries with aggregate health. `cca gc instances` deletes each instance in one transaction and skips an instance that changed since its scan.

---

## v1.108.0-beta {#v1-108-0-beta}

**2026-12-07** — Hierarchical Service Names Overwrite Other Services.

- **Hierarchical Service Names Overwrite Other Services** (M230) — Bug fix (M217 security audit): a service named `web/image` or `web/instances` compiled its declaration to a key of service `web`, so applying it blanked `web`'s image or count. Service names are now one DNS label: a name with `/` is refused by apply, simulate, lint and scale, and so is a nested reference in network allow/deny. A service's tenant comes only from its `owner` field; without `owner` it is platform-scoped (only cluster-scope grants see or manage it, no tenant quota, never removed with a tenant), and an apply without `owner` removes a stored one. Team readers see a service's desired facts, status and audit entries by its owner, and a team watch ends when it misses an event. Stored names with `/` are reported at server start, and an apply that writes a key one of them collides on is refused. The unused `network/dns/{service}` facts are removed. Also fixed: cloud load balancer backends never found their node, nested services' endpoints were listed as the parent's, and tenant cleanup took services whose names merely started with the tenant's name.

---

## v1.107.0-beta {#v1-107-0-beta}

**2026-12-02** — A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown.

- **A Moved Instance Keeps the Source's IP When Its Own IP Is Unknown** (M278) — Bug fix (found in the M267 round-9 review, 2026-11-24): when an instance's IP could not be resolved, its state was published without an IP and the old value stayed, so after a move the target could show `running` with the source's IP and traffic went there. Now the publish after an agent starts a container, and its retries, clear an IP the agent did not resolve, while containers adopted after an agent restart keep their known IP. One gap is accepted: a target agent that crashes between the start and its first publish.

---

## v1.106.0-beta {#v1-106-0-beta}

**2026-12-02** — The Ansible Roles Open etcd and Other Ports in the Host Firewall.

- **The Ansible Roles Open etcd and Other Ports in the Host Firewall** (M291) — Bug fix (found by a trial EGM review of the M286 proposal, 2026-12-01): on hosts running ufw, the Ansible common role opened 2379/tcp (etcd clients), 9770/tcp, 4789/udp and the gate ports to any source, and it set the iptables FORWARD policy to ACCEPT on every host, though CCattler manages no host firewall. The roles now change no host firewall: the ufw and FORWARD-policy tasks are gone, the controlplane run shows the firewall commands setup.sh prints, and a test fails if a role touches the host firewall again. The deploy guide names the rules earlier releases left on upgraded hosts and how to remove them.

---

## v1.105.0-beta {#v1-105-0-beta}

**2026-12-02** — Push E2E Runs Show Green Without Testing.

- **Push E2E Runs Show Green Without Testing** (M292) — Testbed (found 2026-12-01): push E2E runs could skip the cluster test and still report success, and none ran it from 2026-11-10 to 2026-12-01. Every E2E run now runs the cluster test, a run that can't fails red, and a test refuses any way of skipping it again.

---

## v1.104.0-beta {#v1-104-0-beta}

**2026-12-01** — The Debug Proxy Accepts an Agent Certificate of Any Usage.

- **The Debug Proxy Accepts an Agent Certificate of Any Usage** (M282) — Bug fix (from the M280 security audit, confirmed 2026-12-01): when the API server proxied `cca exec`, `cca logs`, `cca node-inspect` and `cca images` to an agent, it accepted the agent's certificate with any usage. On servers that issue gate certificates from the cluster CA (clusters from before M280, servers without `--gate-ca-cert`, and `cca server --tls`), a gate certificate named like a node could therefore pass as that node's agent. The proxy now also requires the ClientAuth usage that node identity certificates carry and gate certificates don't, and its 502 answer says why. The e2e scripts no longer report a found match as a failure (a piped `grep -q` under pipefail), and a test keeps that pattern out.

---

## v1.103.0-beta {#v1-103-0-beta}

**2026-12-01** — setup.sh Stops Editing the Host Firewall.

- **setup.sh Stops Editing the Host Firewall** (M286) — Bug fix (found after M280, 2026-11-26): `setup.sh` from `cca init` changed firewalld and ufw itself and missed 15353/udp, so worker DNS failed on multi-node clusters with a host firewall. It now changes no firewall rule and prints the exact commands for every port the cluster needs, from one port list checked against the guide's table (kubeadm model: firewalling is the operator's job). The list gains 53/udp and 53/tcp from the cluster CIDR, because containers resolve names through the agent on their own node and both firewalls blocked that even on a single host; ufw hosts also need `ufw route allow in on cca0`. Each forwarding rule says when it is needed. Detection no longer mistakes an inactive ufw or a stopped firewalld for an active one. Upgrade note: rules an older `setup.sh` added stay until you remove them.

---

## v1.102.0-beta {#v1-102-0-beta}

**2026-11-30** — The Rollout Determinism Test Reads the Wall Clock.

- **The Rollout Determinism Test Reads the Wall Clock** (M285) — Test bug fix (found in M280 rework 4, 2026-11-25): the determinism test left the rollout and warm-zero controllers on the real clock, so it could fail when two reconciles straddled a second. Both clocks are now frozen at one shared test time, and a guard test fails if any case leaves a controller's clock on the real clock. Test-only; no production code changed.

---

## v1.101.0-beta {#v1-101-0-beta}

**2026-11-30** — Concurrent First Start Can Refuse a Complete Keyring.

- **Concurrent First Start Can Refuse a Complete Keyring** (M284) — Bug fix (found in M280 rework 3, 2026-11-25): when two control-plane replicas started for the first time at once, one could read the store between the other's keyring bootstrap and its own check, and refuse to start with a misleading "restore from backup" error. A replica now decides from one final scan of the keyring area, after the envelope areas, so it loads a keyring another replica has just created; a truly damaged keyring is still refused.

---

## v1.100.0-beta {#v1-100-0-beta}

**2026-11-30** — API Tokens Survive Restarts and Work on Every Replica.

- **API Tokens Survive Restarts and Work on Every Replica** (M283) — Security bug fix (found in the M280 rework, 2026-11-25): the API token signing key was created in memory at every server start, so every `cca user token` token died at a restart and worked only on the HA replica that minted it. The key now lives sealed in the keyring in etcd and is shared by every replica; it fails closed when lost; keys rotate by key ID, and tokens have a maximum lifetime (`cca server --max-user-token-ttl`, default 24h). The cluster's token issuer URL is stored at the first start (`--token-issuer-url`, else the first replica's listen address). Tokens issued before this release must be re-created once. Also in this release: M287, the deploy check T19 judges a TLS refusal by the peer certificate alert (`openssl s_client`, server verified) instead of curl's exit code, so timing no longer decides it; and CI: code pushes run the fast E2E check on testbed-100.77, while the Deploy Testbed runs only by hand.

---

## v1.99.0-beta {#v1-99-0-beta}

**2026-11-26** — Every Cluster-CA Certificate Is an etcd Root Client.

- **Every Cluster-CA Certificate Is an etcd Root Client** (M280) — Security fix (found in the M279 security audit, 2026-11-24): gate certificates were issued by the cluster CA with client authentication, and etcd and the API trusted every certificate from that CA, so a gate key was enough to read and write the whole fact store, and a gate named `ccattler-server` was cluster-admin. Gate certificates are now server-only in every cluster. New clusters made by `cca init` have three CAs (`cluster-identity-ca.pem`, `etcd-access-ca.pem`, `gate-https-ca.pem`) and one certificate per process, with self-explanatory file names and a description line in each file; etcd trusts only its own CA, and `cca join` gives each node its own etcd client certificate. Clients of TLS gates now trust `gate-https-ca.pem`. Clusters from earlier releases keep their files, `cca server` warns at every start that they share one CA, and gate certificates issued before the upgrade stay valid as client certificates for up to 90 days; re-initializing with `cca init` separates the CAs. Until M181 every accepted etcd client certificate still has full etcd access, and firewalling etcd's peer port 2380 is the operator's job (see the new port table in the installation guide). User tokens from `cca user token` do not yet survive a server restart (M283).

---

## v1.98.0-beta {#v1-98-0-beta}

**2026-11-25** — RHEL-Family Install Works.

- **RHEL-Family Install Works** (M279) — Bug fix (found 2026-11-24 following the guide on Rocky Linux 9.8): **security:** install.sh left `/usr/local/bin/cca` owned by the installing user in every earlier release, while systemd and `sudo cca` run it as root; it now installs it root:root 0755 (existing hosts: `sudo chown root:root /usr/local/bin/cca`). install.sh now only installs the binary, like kind and Homebrew: it checks the release checksum, installs `cca` root-owned, and on RHEL, AlmaLinux and Rocky restores its SELinux label; cluster prerequisites are in the guide. setup.sh writes and enables its own etcd unit when no package provides one, names real etcd sources, and resets the base unit's `EnvironmentFile`. New `cca init --etcd-client-cidr <cidr>` (repeatable or comma-separated; a network covering every address is refused): setup.sh opens the etcd client port 2379/tcp in firewalld or ufw only to those networks; without it the port stays closed and setup.sh prints the commands that open it. The agent finds distribution CNI plugins; the installation guide covers RHEL, AlmaLinux and Rocky 9 and 10 (containerd from Docker's repository, checksum-pinned etcd).

---

## v1.97.0-beta {#v1-97-0-beta}

**2026-11-24** — Rebalancing Moves Instances Onto Nodes They Don't Fit.

- **Rebalancing Moves Instances Onto Nodes They Don't Fit** (M267) — Bug fix (found in a full deploy run, 2026-11-23): the scheduler's rebalancing chose a target node by instance count alone, so it moved instances onto nodes without room for their CPU or memory; placement then put the replacement back, in an endless loop. A rebalance move now needs the same fit as a placement, a moved instance is never left looking running on its old node, and every agent write of an instance's facts is guarded by its placement and proven by a fault-injection test that fails every write in turn. Also in this release: M275, `types/keys.go` split into one file per subject (no behaviour change).

---

## v1.96.0-beta {#v1-96-0-beta}

**2026-11-23** — Unplaced-Demand Facts Outlive Their Instance.

- **Unplaced-Demand Facts Outlive Their Instance** (M262) — Bug fix (found in the M243 review, 2026-11-23): the scheduler deleted an instance's unplaced reason and requirements only when it was placed, so a stopped or removed unplaced instance left them behind for good, and cluster scaling would have counted them as demand. They are now deleted as soon as the instance is no longer waiting for a placement, cluster scaling counts only instances that still wait, and the scheduler's own bookkeeping writes are capped per cycle so they never crowd out placements. Leftovers from earlier versions are removed on the first cycle after the upgrade.

---

## v1.95.0-beta {#v1-95-0-beta}

**2026-11-23** — A Host Set Up With `cca init` Never Delivers Secrets.

- **A Host Set Up With `cca init` Never Delivers Secrets** (M248) — Bug fix (found testing the install docs on a fresh Debian 13 host, 2026-11-19): the agent unit that `cca init`'s `setup.sh` writes had no `--api-server`, so secret delivery stayed off and instances that need a secret waited forever on a single-host or first control-plane node. The generated unit now points the agent at the local server. Upgrade: on a host set up with `cca init` before M248, add `--api-server <advertise-address>:9770` to `/etc/systemd/system/cca-agent.service` (then `systemctl daemon-reload` and restart `cca-agent`), or re-run the new `cca init` and `setup.sh`.

---

## v1.94.0-beta {#v1-94-0-beta}

**2026-11-23** — Scheduler Ignores Resource Requests.

- **Scheduler Ignores Resource Requests** (M243) — Bug fix (found in the M241 testbed check): resource requests written with units (`500m`, `64Gi`) were read by the scheduler as 0, so placement never checked node capacity, nodes were overcommitted and a capacity shortage was never reported. Requests are now parsed with one shared rule (Kubernetes notation; a value finer than 1m or 1 byte is rounded up), and a value that cannot be parsed is refused at apply and by `cca lint`; a stored unreadable value blocks only new placements (`invalid_resource_request`). An instance no node can fit stays unplaced with `insufficient_capacity` (shown in rollout reasons and `cca status`), and preemption stops a lower-priority instance only when that alone makes room. The scheduler no longer rewrites unchanged unplaced facts in a loop. **BREAKING:** a bare CPU number now means cores and a bare memory number means bytes, for `resources` requests and limits and for `scale vertical` bounds (before, the scheduler read them as millicores and MiB); re-apply such configurations with units (`500m`, `512Mi`). `cca apply` warns about a bare CPU value of 64 or more. Vertical scaling now works (its bounds were read as 0), so configurations that declare it get resized. Recommendations stored without a unit are migrated when a server becomes leader. Known limits: CPU and memory limits are stored but not applied by the runtimes (M254); `cca server` does not yet turn a shortage into a node request (M260); resource changes restart instances outside the rollout (M239).

---

## v1.93.0-beta {#v1-93-0-beta}

**2026-11-18** — Rollout Correctness.

- **Rollout Correctness** (M241) — Bug fix (found in the M238 review): a rollout whose new image crash-loops rolls back again, counting only this rollout's instances on the new image; a node loss no longer counts as an application failure; crash-looping old instances are replaced first; a rollback reverts to the image right before the rollout, not an older one. Each instance records its image, and the agent replaces a container that runs another image, so stateful and per-node rollouts really change the running container (a re-created instance starts at once, without the old image's back-off or restart count). A new instance counts once it stays healthy for `min_healthy_time` (default 10s); a rollout without progress for `progress_deadline` (default 10m) rolls back, and a waiting rollout always says why (`cca describe service`); stalled and rolled-back services show in `cca status` and the deploy health check. Pacing follows Kubernetes: `max_unavailable`/`max_extra` default to 25%/25% for stateless, 1/0 for stateful and per-node services, a disruption budget caps them, and surge is only added while old instances remain. Per-node rollouts no longer deadlock: a stopped or controller-stopped instance no longer holds its node's slot or requests, and the agent never overwrites a stop with a stale state. Applying a rolled-back image warns. Known limits: a stop request releases node resources before the container is gone (M246); capacity stalls need M243.

---

## v1.92.0-beta {#v1-92-0-beta}

**2026-11-17** — Instant Exit Bypasses the Crash-Loop Back-off.

- **Instant Exit Bypasses the Crash-Loop Back-off** (M238) — Bug fix (found in the M233 review): a container that exits at once, or whose process cannot start (missing or non-executable entrypoint), is now restarted in place with back-off and shown as `crash-loop-backoff` with a readable reason, instead of being marked failed and replaced over and over; only infrastructure start failures (image, network) still mark an instance failed. `cca status` and the deploy health check count crash-looping instances. Log reads validate instance IDs (closes code-scanning alerts #14 and #28). Known gap until M241: a rollout whose new image crash-loops stalls without rolling back.

---

## v1.91.0-beta {#v1-91-0-beta}

**2026-11-17** — Connection Changes Do Not Reach Running Instances.

- **Connection Changes Do Not Reach Running Instances** (M236) — Bug fix (found in the M235 security audit): connection facts were not part of the agent's config hash, so a connection added or changed after an instance started never reached it.

---

## v1.90.0-beta {#v1-90-0-beta}

**2026-11-17** — A Restart Deletes the Previous Container Log.

- **A Restart Deletes the Previous Container Log** (M234) — Bug fix (found in M232): restarting an exited container deleted its log directory, so `cca logs` never showed why it exited. The previous run's log now survives a restart.

---

## v1.89.0-beta {#v1-89-0-beta}

**2026-11-16** — Crash-Looping Containers Restart Without Back-off or Count.

- **Crash-Looping Containers Restart Without Back-off or Count** (M233) — Bug fix (found in M232): a container that keeps exiting was restarted in place every reconcile cycle with no back-off, stayed `running`, and showed 0 restarts, because the restart count was never written and the crash-loop back-off only counted failed instances.

---

## v1.88.0-beta {#v1-88-0-beta}

**2026-11-16** — Instance Starts Without Secrets Applied Moments Later.

- **Instance Starts Without Secrets Applied Moments Later** (M235) — Bug fix (found by the first WordPress push run, M232): an apply wrote its facts one at a time, so an agent could start an instance before its service's secrets were written; the config hash was then taken after the start, from a store that already had the secrets, so the instance was never restarted and ran without them.

---

## v1.87.0-beta {#v1-87-0-beta}

**2026-11-16** — Containers Get a tmpfs Over /run.

- **Containers Get a tmpfs Over /run** (M232) — Bug fix (found by the first WordPress deploy, M231): every container got a tmpfs mounted over `/run`, hiding what the image ships there, so images such as MariaDB (needs `/run/mysqld`) crash-looped. Containers now see the image's `/run`, as with Docker and nerdctl. WordPress joins the push-run profile.

---

## v1.86.0-beta {#v1-86-0-beta}

**2026-11-16** — Faster Deploy Test Runs.

- **Faster Deploy Test Runs** (M231) — Test tooling: the Deploy Testbed form gets checkboxes for the slow check groups (gate TLS, node failure, multi-port, warm zero, adversarial replay) and a replay case filter; a code push to `master` or a milestone branch starts a fast run (whoami, quick checks, only the replay cases it changed); docs-only pushes start nothing. WordPress becomes a deploy workload (manual runs; it joins push runs with M232). The run that closes a milestone is still a full run, and every run's summary says whether it was one.

---

## v1.85.0-beta {#v1-85-0-beta}

**2026-11-16** — Scale API Safety.

- **Scale API Safety** (M217) — Bug fix (M214 run 1): scale had no upper bound (100000 accepted, 436 instances created), accepted undeclared services (orphan instances) and reported success on store errors. Now `cca scale` and `cca apply` warn from 500 instances per service, and above 600 a `cluster.admin` must approve by repeating the exact count (`--approve-above-limit`, or typing it again on a terminal); approvals are audited; there is no ceiling, and the limit is documented as not a capacity promise. Scaling an undeclared service is refused (404), a store error is 500, and orphan instances left by earlier scale calls are stopped. First milestone done as an OpenSpec change (`scale-api-safety`).

---

## v1.84.0-beta {#v1-84-0-beta}

**2026-11-16** — OIDC Issuer Without Client ID Skips the Audience Check.

- **OIDC Issuer Without Client ID Skips the Audience Check** (M228) — Bug fix (M227 security audit): `cca server --oidc-issuer` without `--oidc-client-id` accepted tokens the provider issued for other applications. The server now refuses to start unless both flags are given.

---

## v1.83.0-beta {#v1-83-0-beta}

**2026-11-16** — Daemons Ignore Unknown Flags.

- **Daemons Ignore Unknown Flags** (M227) — Bug fix (M221 review): `cca server` silently ignores unknown flags and flags without a value, so a mistyped or removed security flag leaves the server running without that setting. `cca server`, `cca agent`, `cca init` and `cca join` now stop with an error on an unknown flag, a flag without its value or a stray argument, and `--help` lists every flag. The `cca init` setup script passed one such ignored flag (`--etcd-endpoints`); fixed.

---

## v1.82.0-beta {#v1-82-0-beta}

**2026-11-16** — Rate Limiter Trusts Any `X-Forwarded-For`.

- **Rate Limiter Trusts Any `X-Forwarded-For`** (M226) — Bug fix (M225 design review): the per-IP rate limiter takes `X-Forwarded-For` from any client, so a new made-up address per request bypasses it. The limiter now uses only the connection address, as Consul does.

---

## v1.81.0-beta {#v1-81-0-beta}

**2026-11-15** — Per-Principal Stream Cap.

- **Per-Principal Stream Cap** (M225) — Found by the M216 stream review: watch, events and audit-follow share one cap of 1000 streams, so one `workload.read` user can lock everyone else out of streaming. 32 open streams per principal per API server (429), `cca streams` shows who holds them.

---

## v1.80.0-beta {#v1-80-0-beta}

**2026-11-15** — API Authorization Gaps.

- **API Authorization Gaps** (M216) — Bug fix (M214 run 1): deleting a user keeps its grants and tokens valid; `/api/gc` has no capability check (a read-only user deletes facts); a route sweep test so no writing handler lacks a capability check. Open `cca watch`, `cca events --follow` and `cca audit --follow` streams are re-checked every 30 s and end (with the reason, exit 1) when the user is deleted, the grant is revoked or narrowed, or the token expires.

---

## v1.79.0-beta {#v1-79-0-beta}

**2026-11-15** — CLI/API Authorization Alignment.

- **CLI/API Authorization Alignment** (M219) — CLI and API share one authorization model: `cca apply`/`diff`/`status`/`token` go only through the API (`--simulate` for local), legacy `/status` removed, `/api/node/join-token` (cluster.admin, audited), credentials never over plain HTTP to another host, `cca run` memory-only, apply checks the capability of every fact it deletes, diff hides unreadable state. Also in this release: M216 (user delete revokes access; `/api/gc` needs cluster.admin), M222 (container bridge drops a stale subnet address after redeploy), HA fixes (cca-server survives an etcd restart, agent unit keeps `Restart=`), M214 adversarial replay in CI, M220 AWS emulator tests, M221 key provider naming, otel 1.47 / x/crypto 0.59. Still open: M216 SSE streams after user delete, M220 CI job, M221 review.

---

## v1.78.0-beta {#v1-78-0-beta}

**2026-11-12** — Job Secret Isolation Fix.

- **Job Secret Isolation Fix** (M210) — Secret delivery refuses job instances and undeclared services: a job named like a service no longer receives that service's secrets (hole since M174). Also ships M215: the keyring watch refreshes once after subscribing, so a root key rotation during a replica's startup is not missed for up to 60 s. Upgrade note: none.

---

## v1.77.0-beta {#v1-77-0-beta}

**2026-11-11** — Keyring Rotation.

- **Keyring Rotation** (M178) — `cca secret rotate` as a fact; leader-elected keyring controller with create-only KEKs, CAS re-wrap in bounded batches, crash-safe resume, grace-period retirement. Depends: M177.

---

## v1.76.0-beta {#v1-76-0-beta}

**2026-11-10** — Root Key, Keyring & Key Migration.

- **Root Key, Keyring & Key Migration** (M177) — Fresh control-plane root key (the old master key was on every worker), keyring in etcd with `root_check`, envelope v2 bound to its store key. Gated `cca secret migrate-keys` re-encrypts every v1 envelope with persisted progress; gated `retire-legacy-key` ends use of the old key. Depends: M174, M176.

---

## v1.75.0-beta {#v1-75-0-beta}

**2026-11-10** — Gate Key Sealing & Delivery.

- **Gate Key Sealing & Delivery** (M176) — Gate TLS private keys sealed under `secrets/route/…` instead of plain facts; `tls { key secret "…" }`; agents fetch them through `POST /api/node/gate-keys` and cache them in tmpfs so TLS survives an agent restart while the API is down. Upgrade note: secret names starting with `route/` are now reserved for gate keys — rename any user secret under `route/` before upgrading. Depends: M174.

---

## v1.74.0-beta {#v1-74-0-beta}

**2026-11-07** — Status Snapshot & Bulk Reads.

- **Status Snapshot & Bulk Reads** (M175) — Blocker for the next milestones (every `cca top`, `cca get`, `cca status` on the deploy cluster stalls). Uncached `GET /api/status` (behind `cca top`, `cca get`, `cca status`) takes 17–21s on the deploy cluster: ~330 sequential store reads per call. Build status from a fixed set of prefix scans indexed into maps, so round-trips do not grow with instances, nodes or services. Failed required scans return an error, not an empty-looking cluster; authorization and visibility unchanged; still eventually consistent (one-revision reads are M180). Benchmark with injected 110ms latency first. Target: well below 1s uncached. Controller read audit is a separate follow-up.

---

## v1.73.0-beta {#v1-73-0-beta}

**2026-11-06** — Secret Delivery to Agents.

- **Secret Delivery to Agents** (M174) — Agents stop decrypting: `POST /api/node/secrets` delivers only the secrets granted to instances placed on the calling node, through a narrow `secret-delivery` store principal, audited. Material lives in tmpfs and is bind-mounted read-only. New `waiting-for-secrets` state before `pulling` (not a failure). Enrollment no longer sends the master key. Legacy secret API only as a deprecated opt-in.

---

## v1.72.0-beta {#v1-72-0-beta}

**2026-11-05** — API Authorization Correctness.

- **API Authorization Correctness** (M173) — Store grants and ABAC policies reach the API authorizer in every API process (AuthController was never wired). `/api/state` and `/api/watch` use a prefix allowlist instead of the bypassable denylist. Authenticators skip tokens from other issuers instead of aborting the chain. The watch limit is enforced atomically.

---

## v1.71.0-beta {#v1-71-0-beta}

**2026-11-05** — Agent Debug API Lockdown.

- **Agent Debug API Lockdown** (M172) — The agent debug API (`/debug/exec`, `/debug/images/pull`) requires an mTLS client certificate from the cluster CA and an admin principal. Ansible binds it to loopback until then.

---

## v1.70.0-beta {#v1-70-0-beta}

**2026-11-05** — Enrollment Identity Hardening.

- **Enrollment Identity Hardening** (M171) — The CA sets the node certificate identity itself instead of copying the CSR subject, so a join token can no longer produce a `ccattler-server` (cluster-admin) certificate. Node certs are client-auth only with no CSR-chosen SANs. Node IDs are validated and reserved names refused. A join token is consumed atomically.

---

## v1.69.0-beta {#v1-69-0-beta}

**2026-11-05** — Gate HTTPS Listener & End-to-End Validation.

- **Gate HTTPS Listener & End-to-End Validation** (M170) — Gate TLS moves from the service VIP to a node `:443` listener on the agent gate proxy: SNI selects the gate cert, Host routes to the service, service ports stay plain HTTP for in-cluster callers, multiple gates per service, works on every data plane. Then validate on the deploy cluster (15 e2e cases). Fixes M169 gaps: TLS-only gates not dispatched on nftables, eBPF ignored TLS. Depends: M169.

---

## v1.68.0-beta {#v1-68-0-beta}

**2026-11-02** — Gate TLS Termination.

- **Gate TLS Termination** (M169) — `tls { mode auto }` or `tls { cert "…" key "…" }` inside `gate` block. Cluster CA issues certs for `mode auto`, auto-renews. Agent embedded proxy serves HTTPS when TLS facts present. `cca get gates` shows TLS status. Depends: M168.

---

## v1.67.0-beta {#v1-67-0-beta}

**2026-11-01** — Cluster DNS.

- **Cluster DNS** (M168) — CoreDNS as CCattler service with `placement { mode per-node }`. Auto-generate `<service>.svc.ccattler.local` records from service/endpoint facts. Headless services: A records per instance. Depends: M160.

---

## v1.66.0-beta {#v1-66-0-beta}

**2026-11-01** — Cluster DNS.

- **Cluster DNS** (M168) — CoreDNS as CCattler service with `placement { mode per-node }`. Auto-generate `<service>.svc.ccattler.local` records from service/endpoint facts. Headless services: A records per instance. Depends: M160.

---

## v1.65.0-beta {#v1-65-0-beta}

**2026-10-30** — Colocate & Separate Placement Hints.

- **Colocate & Separate Placement Hints** (M162) — `placement { colocate "redis" }` / `placement { separate "redis" }`. Soft hints via rankByPreferences scoring. Name services directly — no label selectors or match expressions.

---

## v1.61.0-beta {#v1-61-0-beta}

**2026-10-28** — Container Lifecycle Hardening & Runtime Observability.

- **Container Lifecycle Hardening & Runtime Observability** (M152) — Harden container GC, add runtime observability, and fix proxy routing for external hostnames. **Changes:** (1) Agent cleans stopped orphan containers, not just running ones; `StopAll()` fixed to remove stopped containers and their snapshots. (2) Debug API `/debug/stats` exposes stopped container count and log directory count. (3) `cca get instances --all` shows stopped/failed instances. (4) `cca status` shows per-node container summary (running/stopped/log dirs). (5) Health check container drift detection (Check 10). (6) Proxy route hostname resolution — external hostnames (e.g. airflow.home.arpa) resolved to internal service names via store route facts with 5s cache TTL. (7) Endpoint controller prefers overlay IP over host-mapped address, preventing proxy self-loop on co-located instances. (8) AGE column in `cca get instances` with store-level write rate limiter. (9) Container isolation docs, kubectl-style display, troubleshooting guide. (10) E2E image pull test uses local registry dynamically instead of hardcoded Docker Hub images.

---

## v1.60.1-beta {#v1-60-1-beta}

**2026-10-25** — HA Etcd Cluster Validation.

- **HA Etcd Cluster Validation** (M136) — First end-to-end HA validation on vmherd: 3 ctrl (4GB, etcd + cca-server) + 1 worker (2GB) on 192.168.125.0/24. HA test script validates 9 areas: VM reachability, etcd 3-member quorum, cca-server API on all 3 ctrl, leader election (one active controller), 4-node registration, whoami/whoami-multiport workload convergence, VIP routing from all nodes, control plane failover (stop leader → new leader in 30s), etcd member failure (2/3 quorum holds). Uses existing `ha-deploy.yml`, `etcd-cluster` and `ha-controlplane` Ansible roles — no Go code changes.

---

## v1.60.0-beta {#v1-60-0-beta}

**2026-10-25** — HA Etcd Cluster Validation.

- **HA Etcd Cluster Validation** (M136) — First end-to-end HA validation on vmherd: 3 ctrl (4GB, etcd + cca-server) + 1 worker (2GB) on 192.168.125.0/24. HA test script validates 9 areas: VM reachability, etcd 3-member quorum, cca-server API on all 3 ctrl, leader election, 4-node registration, whoami/whoami-multiport workload convergence, VIP routing from all nodes, control plane failover, etcd member failure recovery. Uses existing HA Ansible roles — no Go code changes.

---

## v1.59.0-beta {#v1-59-0-beta}

**2026-10-25** — Scheduler Rebalancing & Pressure Detection.

- **Scheduler Rebalancing & Pressure Detection** (M135) — Prevent thundering-herd placement on cluster startup via 10s grace period. Reactive rebalancing detects load imbalance and migrates up to 2 instances per cycle from overloaded to underloaded nodes, respecting architecture/zone/label/restrict constraints. Node allocation pressure detection logs WARNING when CPU or memory allocation exceeds 80%. 9 new tests, design doc at `design/scheduler-rebalancing.md`.

---

## v1.58.0-beta {#v1-58-0-beta}

**2026-10-25** — BPF Binary Consolidation.

- **BPF Binary Consolidation** (M134) — Consolidated three separate BPF ELF objects into a single multi-program ELF (`cca_dataplane.o`) embedded in the Go binary via `go:embed`. All 5 BPF programs (socket LB, tc DNAT, tc SNAT) share maps from one `ebpf.Collection` — no more `MapReplacements`. Eliminated `/usr/lib/cca/*.o` install step, Ansible on-node BPF compilation, and separate load methods. `build-ebpf.sh` produces one file; deploy copies only the binary.

---

## v1.57.3-beta {#v1-57-3-beta}

**2026-10-24** — DSL Gate Keyword.

- **DSL Gate Keyword** (M131) — Rename user-facing DSL keyword from `route` to `gate` for external traffic blocks. `gate` is shorter, unambiguous, and avoids collision with cloud/VPC route terminology already used by `CloudRouteController`. Parser accepts only `gate`; formatter emits `gate`; compiler error messages say "gate". Internal fact store keys (`desired/route/`, `derived/route/`) unchanged — the rename is DSL-surface only. Updated: parser, compiler, formatter, linter, all tests, examples, workloads, design docs, kubernetes migration guide, STATUS.md.

---

## v1.57.2-beta {#v1-57-2-beta}

**2026-10-20** — DSL Gate Keyword.

- **DSL Gate Keyword** (M131) — Rename user-facing DSL keyword from `route` to `gate` for external traffic blocks. `gate` is shorter, unambiguous, and avoids collision with cloud/VPC route terminology already used by `CloudRouteController`. Parser accepts only `gate`; formatter emits `gate`; compiler error messages say "gate". Internal fact store keys (`desired/route/`, `derived/route/`) unchanged — the rename is DSL-surface only. Updated: parser, compiler, formatter, linter, all tests, examples, workloads, design docs, kubernetes migration guide, STATUS.md.

---

## v1.57.1-beta {#v1-57-1-beta}

**2026-10-20** — DSL Gate Keyword.

- **DSL Gate Keyword** (M131) — Rename user-facing DSL keyword from `route` to `gate` for external traffic blocks. `gate` is shorter, unambiguous, and avoids collision with cloud/VPC route terminology already used by `CloudRouteController`. Parser accepts only `gate`; formatter emits `gate`; compiler error messages say "gate". Internal fact store keys (`desired/route/`, `derived/route/`) unchanged — the rename is DSL-surface only. Updated: parser, compiler, formatter, linter, all tests, examples, workloads, design docs, kubernetes migration guide, STATUS.md.

---

## v1.57.0-beta {#v1-57-0-beta}

**2026-10-20** — DSL Gate Keyword.

- **DSL Gate Keyword** (M131) — Rename user-facing DSL keyword from `route` to `gate` for external traffic blocks. `gate` is shorter, unambiguous, and avoids collision with cloud/VPC route terminology already used by `CloudRouteController`. Parser accepts only `gate`; formatter emits `gate`; compiler error messages say "gate". Internal fact store keys (`desired/route/`, `derived/route/`) unchanged — the rename is DSL-surface only. Updated: parser, compiler, formatter, linter, all tests, examples, workloads, design docs, kubernetes migration guide, STATUS.md.

---

## v1.56.1-beta {#v1-56-1-beta}

**2026-10-20** — BPF SNAT (nftables elimination).

- **BPF SNAT (nftables elimination)** (M130) — Phase 3 of independent eBPF data plane: replace nftables POSTROUTING masquerade with BPF tc egress SNAT, eliminating the last nftables dependency. New tc BPF program `cca_tc_snat` attached to the physical NIC tc egress via TCX link. For every outbound packet, checks whether the source IP falls in the overlay CIDR range (`cca_config` map stores `overlay_prefix` and `overlay_mask`); if so, rewrites source IP to the node's advertise address (from `cca_config` index 0) and recomputes IP + L4 checksums via `bpf_l3_csum_replace`/`bpf_l4_csum_replace`. Non-overlay-sourced packets pass through unchanged. This covers both DNAT paths: container-to-VIP via tc bridge DNAT (M129 conntrack kfuncs) and host-to-VIP via cgroup socket LB (M128 kernel conntrack). Container-to-container cross-node traffic over VXLAN does NOT need SNAT — VXLAN encapsulation preserves overlay addresses and the tunnel mesh provides symmetric routing, so packets leaving via `cca-vxlan0` are skipped. New `cca_config` BPF array map (8 entries, u32 values: index 0 = node_ip, 2 = overlay_prefix, 3 = overlay_mask) populated by Go control plane from `--advertise-address` and `--cluster-cidr`. Physical interface auto-discovered from advertise address via `detectPhysicalInterfaceForAddress` (same as VXLAN reconciler). Go changes: `EbpfDataPlane` gains `snatCollection`, `snatLink`, `configMap` fields; `loadSNATProgram()` loads `cca_tc_snat.o` with `MapReplacements`, creates `cca_config` map; `attachSNATProgram(physInterface)` attaches to physical NIC egress; `RegisterNode()` extended to discover physical interface and attach SNAT after bridge attachment. On `Cleanup()`, nftables `ip cca` table deleted entirely when `--dataplane ebpf` — `writePostRoutingChain` becomes a no-op. Compiled to separate ELF (`cca_tc_snat.o`). Kernel 6.6+ (TCX). `build-ebpf.sh` and Makefile updated. See `design/research/ebpf-data-plane-v2.md`.

---

## v1.56.0-beta {#v1-56-0-beta}

**2026-10-20** — BPF SNAT (nftables elimination).

- **BPF SNAT (nftables elimination)** (M130) — Phase 3 of independent eBPF data plane: replace nftables POSTROUTING masquerade with BPF tc egress SNAT, eliminating the last nftables dependency. New tc BPF program `cca_tc_snat` attached to the physical NIC tc egress via TCX link. For every outbound packet, checks whether the source IP falls in the overlay CIDR range (`cca_config` map stores `overlay_prefix` and `overlay_mask`); if so, rewrites source IP to the node's advertise address (from `cca_config` index 0) and recomputes IP + L4 checksums via `bpf_l3_csum_replace`/`bpf_l4_csum_replace`. Non-overlay-sourced packets pass through unchanged. This covers both DNAT paths: container-to-VIP via tc bridge DNAT (M129 conntrack kfuncs) and host-to-VIP via cgroup socket LB (M128 kernel conntrack). Container-to-container cross-node traffic over VXLAN does NOT need SNAT — VXLAN encapsulation preserves overlay addresses and the tunnel mesh provides symmetric routing, so packets leaving via `cca-vxlan0` are skipped. New `cca_config` BPF array map (8 entries, u32 values: index 0 = node_ip, 2 = overlay_prefix, 3 = overlay_mask) populated by Go control plane from `--advertise-address` and `--cluster-cidr`. Physical interface auto-discovered from advertise address via `detectPhysicalInterfaceForAddress` (same as VXLAN reconciler). Go changes: `EbpfDataPlane` gains `snatCollection`, `snatLink`, `configMap` fields; `loadSNATProgram()` loads `cca_tc_snat.o` with `MapReplacements`, creates `cca_config` map; `attachSNATProgram(physInterface)` attaches to physical NIC egress; `RegisterNode()` extended to discover physical interface and attach SNAT after bridge attachment. On `Cleanup()`, nftables `ip cca` table deleted entirely when `--dataplane ebpf` — `writePostRoutingChain` becomes a no-op. Compiled to separate ELF (`cca_tc_snat.o`). Kernel 6.6+ (TCX). `build-ebpf.sh` and Makefile updated. See `design/research/ebpf-data-plane-v2.md`.

---

## v1.55.0-beta {#v1-55-0-beta}

**2026-10-19** — tc DNAT for Bridge Traffic.

- **tc DNAT for Bridge Traffic** (M129) — Phase 2 of independent eBPF data plane. tc BPF program `cca_tc_dnat` attached to `cca-net` bridge ingress replaces nftables PREROUTING DNAT for container-to-VIP traffic. Uses conntrack kfuncs (`bpf_skb_ct_alloc`, `bpf_ct_set_nat_info`, `bpf_ct_insert_entry`) to create kernel conntrack DNAT entries — the kernel's nf_nat applies actual packet rewriting and handles return-path reverse NAT automatically. Fast path: `bpf_skb_ct_lookup` for established connections (one hash lookup, no backend selection). Shares `cca_services`/`cca_backends`/`cca_affinity` maps with socket LB via `MapReplacements`. Bridge interface auto-discovered from overlay CIDR. Compiled to separate ELF (`cca_tc_dnat.o`), loaded with cilium/ebpf `link.AttachTCX` (kernel 6.6+). After this phase, nftables is only used for POSTROUTING masquerade (SNAT). See `design/research/tc-dnat-design.md`.

---

## v1.54.0-beta {#v1-54-0-beta}

**2026-10-19** — Independent eBPF Socket LB.

- **Independent eBPF Socket LB** (M128) — Phase 1 of independent eBPF data plane (no Cilium). BPF C programs: `cca_connect4` (cgroup/connect4 for TCP VIP translation), `cca_sendmsg4` (cgroup/sendmsg4 for UDP), `cca_getpeername4` (cgroup/getpeername4 for reverse VIP). Shared BPF maps: `cca_services` hash map ({VIP,port,proto} → service metadata), `cca_backends` hash map ({service_id,slot} → endpoint), `cca_affinity` LRU hash (client IP sticky), `cca_reverse_nat` LRU hash (getpeername reverse). Go `EbpfDataPlane` implements `DataPlaneProvider` via cilium/ebpf library (bpf2go generated bindings). Map reconciliation from `ServiceVIPConfig` facts — same pattern as nftables. `--dataplane ebpf` flag (build tag `ebpf`, kernel 6.1+). nftables PREROUTING+POSTROUTING kept for bridge traffic and SNAT (Phase 2 replaces). `scripts/build-ebpf.sh` compiles C→ELF on Linux. See `design/research/ebpf-data-plane-v2.md`.

---

## v1.53.0-beta {#v1-53-0-beta}

**2026-10-19** — Cilium E2E Integration.

- **Cilium E2E Integration** (M127) — Wire CiliumFactTranslator into agent reconciliation loop: call `WriteEndpointIPIdentity` when containers start, `WriteNodeRegistration` on agent startup. Wire `CiliumPolicyTranslator.ReconcilePolicies` into network controller for identity-based policy. Ansible `cilium` role: install Cilium agent binary (DEB/RPM), configure `--kvstore etcd --kvstore-opt etcd.config=<path>`, kernel BTF/bpf_jit check, systemd unit. E2E test workload: deploy service with `--network-mode cilium --dataplane cilium`, validate cross-node VIP DNAT via Cilium eBPF instead of nftables. Shadow mode: Cilium runs alongside nftables, `cca benchmark dataplane` compares latency/throughput, operator switches when confident. Test on testbed-100.43 bare-metal VMs (kernel 5.15+).

---

## v1.52.0-beta {#v1-52-0-beta}

**2026-10-19** — Cilium eBPF Data Plane.

- **Cilium eBPF Data Plane** (M126) — Replace native VXLAN + nftables + network policy with Cilium's eBPF stack on kernel 5.4+ hosts. Cilium in kvstore mode reads CCattler's etcd directly — no Cilium API server, CCattler remains the single control plane. `CiliumFactTranslator` watches CCattler endpoint/VIP/policy facts, writes Cilium-compatible kvstore keys (`cilium/state/identities/`, `cilium/state/ip/`, `cilium/state/services/`). `CiliumDataPlaneProvider` implements `DataPlaneProvider` — `ReconcileVIPDataPlane` and `ReconcileRouteDataPlane` become no-ops (Cilium handles it), `Cleanup` removes Cilium kvstore keys. VXLAN replacement: Cilium tunnel mode replaces `VXLANReconciler`, manages its own `cilium_vxlan` interface. Network policy replacement: `CiliumPolicyTranslator` maps `DerivedFirewallRule` to Cilium identity-based policy in kvstore. Ansible `cilium` role installs Cilium agent (DEB/RPM), configures kvstore endpoint, kernel BTF check. `--dataplane cilium` agent flag alongside `nftables\

---

## v1.51.0-beta {#v1-51-0-beta}

**2026-10-19** — Multi-Port Cross-Node Regression.

- **Multi-Port Cross-Node Regression** (M124) — End-to-end proof that multi-port services work across nodes, closing external review finding. New `whoami-multiport.cca` test workload exposing ports 80 (HTTP) and 8081 (HTTP alt), each returning the port it was served on. Per-port E2E assertions: curl both ports from every node through VIPs, verify distinct nftables verdict map entries per port. Per-port hostport fact check: verify `observed/instance/{id}/hostport/80` and `observed/instance/{id}/hostport/8081` exist (not just legacy single-port key). Cloud LB hash granularity audit: verify `cloud_loadbalancer.go` stores/retrieves config hashes at per-port granularity (review flagged per-service hash vs per-port config mismatch). Legacy fallback removal: if all multi-port paths work, deprecate the legacy single-port `hostport` key with a TODO for removal.

---

## v1.50.0-beta {#v1-50-0-beta}

**2026-10-19** — Traffic-Level Networking Validation.

- **Traffic-Level Networking Validation** (M123) — Promote E2E networking from rule-existence checks to live traffic proof — CI fails on traffic regression. Harden HTTP-through-VIP (step 5.8) from soft warning to hard CI failure: every exposed HTTP port must return 2xx/3xx from every node. Backend-churn traffic test: `curl` VIP in a loop while scaling service down, verify zero failed requests once remaining backend is healthy. Node-failure traffic test: stop `cca-agent` on one worker, verify VIP traffic continues via backends on surviving nodes within the failure controller's replacement window. Cross-node path assertion: deploy `whoami` on worker-1 only (placement restrict), curl its VIP from worker-2, verify response proves worker-1 container served it. Sticky session validation: deploy a route with `sticky cookie`, send 10 consecutive requests with cookie jar, verify all hit the same backend via `whoami` hostname. DNS-under-churn: scale a service, verify `dig` resolves VIP correctly before and after the scale event.

---

## v1.49.0-beta {#v1-49-0-beta}

**2026-10-18** — VXLAN Overlay Networking.

- **VXLAN Overlay Networking** (M122) — Native VXLAN tunnel mesh for cross-node container connectivity. `--network-mode vxlan` flag on `cca agent`. Agent-managed VXLAN reconciler creates `cca-vxlan0` interface (VNI 42, UDP 4789), programs per-peer routes and FDB entries from node facts in the store. Subnet allocation as `desired/network/subnet/{node-id}` facts written by the server on node registration. Bridge MTU 1450 (VXLAN 50-byte overhead). No external daemon — fully fact-based, idempotent reconciliation. See `design/networking.md`.

---

## v1.48.0-beta {#v1-48-0-beta}

**2026-10-17** — nftables Data Plane.

- **nftables Data Plane** (M121) — Replace iptables linear chain walk with nftables hash set lookups (O(1) per connection). `NftablesDataPlane` implements `DataPlaneProvider` using `google/nftables` pure-Go library. Verdict map dispatches VIP:proto:port to per-service chains, `numgen` round-robin for backend selection, `jhash` for source-IP sticky with kernel-enforced timeouts. PREROUTING + OUTPUT hooks (ingress + host-originated), POSTROUTING masquerade. Atomic nftables transactions (all-or-nothing updates). Add `Protocol` field to `ServiceVIPConfig`. `--dataplane auto\

---

## v1.47.0-beta {#v1-47-0-beta}

**2026-10-17** — DSL Formatter & Linter.

- **DSL Formatter & Linter** (M120) — `cca fmt <file>` parses `.cca` files and re-emits them in canonical format (consistent indentation, block ordering, spacing). `cca lint <file>` validates syntax and semantics without writing to the store (catches errors early, usable in CI). AST→text emitter with configurable indent width, idempotent formatting (fmt∘fmt = fmt), lint checks: undefined service references in routes/groups/network rules, duplicate names, missing required fields, port range validation.

---

## v1.46.0-beta {#v1-46-0-beta}

**2026-10-17** — Service Tags & Cross-Service Queries.

- **Service Tags & Cross-Service Queries** (M119) — `tags` block inside service declarations (key=value pairs stored as `desired/service/{name}/tag/{key}` facts), `cca get services --tag team=payments` filters by tag, `cca logs --tag team=payments` aggregates logs across all matching services, `cca top workloads --tag tier=frontend` scoped resource view. Tags are user metadata for grouping and filtering — not used for scheduling (that's `placement`) or identity (that's `owner`/tenant).

---

## v1.45.0-beta {#v1-45-0-beta}

**2026-10-17** — Route Block & Sticky Sessions.

- **Route Block & Sticky Sessions** (M118) — Top-level `route` DSL block (host matching, service+port target, sticky cookie with name/secure/http-only/same-site), parser→compiler→`route()` facts, endpoint controller resolves route→backend mapping, agent data plane programs iptables/eBPF DNAT with cookie-based session affinity (Set-Cookie on first request, hash cookie→backend on subsequent), cookie name defaults to `__CCA_STICKY_{service}`, stale mapping cleanup on backend failure, source-IP affinity as alternative strategy. Inspired by Traefik IngressRoute / nginx upstream sticky — CCattler equivalent is the `route` block.

---

## v1.44.0-beta {#v1-44-0-beta}

**2026-10-16** — E2E Streamline & CI Fixes.

- **E2E Streamline & CI Fixes** (M117) — Default e2e workload from `airflow,zabbix` to `airflow`-only across `cluster_test.sh`, `e2e.yml`, `deploy-testbed.yml`, and `upgrade-test.yml` — reduces e2e time by skipping 3 extra image pulls and container starts. Fix flaky `TestAgentReconcileDesiredInstanceStartsMissing` (bare assertion after `waitFor` → move into predicate). Fix release workflow: non-overlapping asset globs (`cca-v*-*` vs `cca-cloud-v*-*`) prevent duplicate delete/upload cycles causing GitHub API "Not Found" errors.

---

## v1.43.0-beta {#v1-43-0-beta}

**2026-10-16** — Join Token TLS Chain Fix.

- **Join Token TLS Chain Fix** (M116) — Fix `cca join` CA fingerprint verification failure: server TLS handshake now includes CA certificate in the presented chain (append to `tls.Certificate.Certificate` slice) so fingerprint-based join tokens work. `setup.sh` writes `/etc/ccattler/endpoints` with `https://127.0.0.1:2379` so CLI commands auto-detect etcd TLS instead of falling back to plaintext. Change `cca-agent` systemd unit from `Requires=containerd.service` to `Wants=containerd.service` so the agent starts without containerd installed.

---

## v1.42.0-beta {#v1-42-0-beta}

**2026-10-16** — Code Quality & RHEL Compat.

- **Code Quality & RHEL Compat** (M115) — Enforce 80-line function limit: refactor 8 functions (`executeTokenCommand`, `executeInitCommand`, `runControllerLoop`, `attemptSingleReconciliation`, `failure.Reconcile`, `cloud_routes.Reconcile`, `handleApply`, `handleWatch`) into smaller helpers. Add exemption comments for 2 flat declarative functions (`buildSetupScript`, `readinessCoreAreaDefinitions`). Fix silent CA loading failure in `cca token create` — warn when CA unavailable for join token fingerprinting. Fix RHEL etcd startup: override ExecStart in systemd drop-in to prevent etcd 3.5+ flag/env variable conflict. Remove redundant etcd dir creation from e2e cleanup.

---

## v1.41.0-beta {#v1-41-0-beta}

**2026-10-16** — Deploy Enrollment & E2E Cleanup.

- **Deploy Enrollment & E2E Cleanup** (M114) — Fix `cca token create` to embed CA fingerprint so `cca join` can verify server identity without pre-distributed `--ca-cert` (loads CA from `/etc/ccattler/pki/`). Fix etcd data dir not recreated after cleanup (setup.sh creates `/var/lib/etcd` with `etcd:etcd` 0700). Remove 200+ lines of manual e2e provisioning shims (cert scp, inline service files, endpoint writes) — both paths now delegate to Ansible for `cca init` + `cca join`. Merge deploy-env and e2e cleanup into unified ALREADY_PROVISIONED block.

---

## v1.40.0-beta {#v1-40-0-beta}

**2026-10-16** — Cloud Provider Build-Tag Split.

- **Cloud Provider Build-Tag Split** (M113) — Gate AWS/GCP SDK imports behind `//go:build cloudprovider` tag — default binary drops from 62MB to ~25MB. Factory-registration pattern (`cloud/registry.go`, `security/kms_registry.go`) with `init()` in tagged files. Extract `AWSKMSKeyProvider`/`GCPKMSKeyProvider` into `security/kms_cloud.go`, `AWSSTSAdapter` into `security/cloud_credentials_aws.go`. Refactor `createCloudProvider` and `CreateAgentKeyProvider` to registry lookup. CI builds and tests both slim and cloud-enabled binaries. Release includes `cca` (slim) and `cca-cloud` (full) artifacts.

---

## v1.39.0-beta {#v1-39-0-beta}

**2026-10-16** — Node Bootstrap & Install Flow.

- **Node Bootstrap & Install Flow** (M112) — `cca init` command generates PKI + setup.sh for one-command node bootstrapping (CA, node cert, secret master key, etcd TLS drop-in, systemd units), `cca server` pre-flight checks (cert existence, key permissions 0600, etcd TCP connectivity) with actionable error messages, CLI auto-detects TLS via `/etc/ccattler/ca.pem`, remove plaintext localhost admin listener (port 9771) and `.ccattler/` fallback paths, etcd fail-fast connectivity check, Ansible migration to `cca init` (remove certificates/etcd roles, etcd from distro packages), demo doc updated to `cca init` flow

---

## v1.38.0-beta {#v1-38-0-beta}

**2026-10-16** — Node Bootstrap & Install Flow.

- **Node Bootstrap & Install Flow** (M112) — `cca init` command generates PKI + setup.sh for one-command node bootstrapping (CA, node cert, secret master key, etcd TLS drop-in, systemd units), `cca server` pre-flight checks (cert existence, key permissions 0600, etcd TCP connectivity) with actionable error messages, CLI auto-detects TLS via `/etc/ccattler/ca.pem`, remove plaintext localhost admin listener (port 9771) and `.ccattler/` fallback paths, etcd fail-fast connectivity check, Ansible migration to `cca init` (remove certificates/etcd roles, etcd from distro packages), demo doc updated to `cca init` flow

---

## v1.37.0-beta {#v1-37-0-beta}

**2026-10-15** — VIP Hairpin Fix & Install Hardening.

- **VIP Hairpin Fix & Install Hardening** (M111) — Fix cross-node VIP DNAT (per-port hostport key resolution), fix local VIP hairpin NAT (agent publishes container bridge IP from nerdctl inspect, dataplane uses container IP for local backends), POSIX sh install scripts (dash/bash/zsh), install script CI on Debian/RHEL/macOS, E2E iptables debug dumps + cross-node VIP/DNS checks, test speedup (build tags for loadtest/chaos, t.Parallel for integration, ~8min→~30s)

---

## v1.36.0-beta {#v1-36-0-beta}

**2026-10-15** — Security Hardening (All Open Threats).

- **Security Hardening (All Open Threats)** (M110) — Close all open threat-model items: (1) T1: etcd mTLS deployment — Ansible/Lima templates with `--client-cert-auth`, `https://` endpoints, etcd TLS flags on cca-server/agent; (2) T4: `--ca-cert` required for `cca join`, `--insecure` escape hatch with warnings, audit log enrollment source IP; (3) T8: CSR-based enrollment — node generates keypair locally, sends CSR, server signs and returns cert only, private key never transits network; (4) T7: store enrollment token hashes not plaintext; (5) T3: node cert permissions 0644→0600, redact sensitive config patterns in describe output; (6) E2E test etcdctl calls updated for TLS. Backward-compatible: legacy enrollment still works during rolling upgrade.

---

## v1.35.0-beta {#v1-35-0-beta}

**2026-10-15** — Node Principal Tenant Visibility Fix.

- **Node Principal Tenant Visibility Fix** (M109) — Fix `IsPlatformPrincipal` to recognize `PrincipalKindNode` as infrastructure — node principals (mTLS-authenticated agents/server) were treated as tenantless users by `ScopedScan`, returning empty results from `/api/state`. Latent since M55, exposed when M106 switched E2E tests from etcdctl to API. 4 unit tests, 1 integration test.

---

## v1.34.0-beta {#v1-34-0-beta}

**2026-10-15** — External Review Fixes.

- **External Review Fixes** (M108) — Fix 3 findings from external code review: (1) P1: multi-port service consistency — container runtime, agent, endpoint controller, and cloud LB all assume single port per service; (2) P2: connection URL credential escaping — `buildConnectionURL` uses `net/url` + `url.UserPassword` instead of raw string concat; (3) P2: init container network error swallowing — `ExecInit` returns network setup errors instead of silently skipping

---

## v1.33.0-beta {#v1-33-0-beta}

**2026-10-14** — Connection Block Auto-Grant.

- **Connection Block Auto-Grant** (M104) — Compiler auto-generates `desired/service/{name}/secret/{secret}` grant facts when a service references a connection that uses a secret, eliminating the need for redundant explicit `secret` declarations. Explicit secret mounts take precedence over auto-grants. Low-level connection URL assembly flow documented in `design/runtime-invariant-flows.md`. 3 new compiler tests.

---

## v1.32.0-beta {#v1-32-0-beta}

**2026-10-14** — Airflow Connection Block Fix.

- **Airflow Connection Block Fix** (M103) — Replace `bash -c 'echo ...'` `_CMD` env vars with CCattler connection blocks + `cat /run/connections/...`. Fixes trailing newline in DB URL (`database "airflow\n"`) that prevented Airflow webserver from connecting to PostgreSQL. Both E2E and examples updated.

---

## v1.31.0-beta {#v1-31-0-beta}

**2026-10-14** — Cross-Node VIP Routing Fix.

- **Cross-Node VIP Routing Fix** (M102) — Agent re-publishes host port facts on every steady-state cycle (not just initial start), fixing endpoint controller missing `hostport` for cross-node address resolution. Remote backend resolution no longer falls back to non-routable container-bridge IPs — skips unreachable backends instead of creating broken DNAT rules. E2E validates iptables `CCA_SERVICES` chain has DNAT rules after deployment. Init container `--entrypoint bash` bypass, rsync+build-on-testbed workflow, host-side image caching, `GOTOOLCHAIN=auto`, per-environment `VAGRANT_DOTFILE_PATH`.

---

## v1.30.0-beta {#v1-30-0-beta}

**2026-10-13** — Bearer Auth Chain Fix.

- **Bearer Auth Chain Fix** (M101) — `BearerTokenAuthenticator` now skips non-JWT tokens (hex local-tokens) instead of rejecting them, preventing authenticator chain short-circuit that blocked local-token auth when InternalJWT authenticator was active. Remove redundant secret master key SCP from E2E deploy script — `cca join` enrollment already distributes it.

---

## v1.29.0-beta {#v1-29-0-beta}

**2026-10-13** — User Authentication & `cca login`.

- **User Authentication & `cca login`** (M100) — `UserTokenIssuer` mints ES256 JWTs for human users (wraps WorkloadTokenIssuer signing key), `OIDCDiscoveryClient` fetches and caches external IdP JWKS for external OIDC auth, server authenticator chain: mTLS → ExternalOIDC (--oidc-issuer) → InternalJWT → LocalToken, new server flags (--oidc-issuer, --oidc-client-id, --oidc-claim-team), user management API (POST/GET/DELETE /api/user, POST /api/user/token, GET /api/auth/whoami, GET /api/auth/oidc-config), admin CLI (cca user create/token/list/delete), login CLI (cca login/logout/whoami), credential loading priority ($CCA_TOKEN → ~/.ccattler/credentials.json → local-token), 8-hour default TTL

---

## v1.28.0-beta {#v1-28-0-beta}

**2026-10-13** — JSON API Error Responses.

- **JSON API Error Responses** (M99) — Replace all `http.Error()` (plain text) with `writeJSONError()` across API server (49), agent debug API (15), agent secret API (8), rate limiter (1), server auth (2) — every error response returns `Content-Type: application/json` with `{"error":"message"}`. CLI `checkAPIResponseStatus()` helper validates HTTP status before `json.Decode` at all 10 call sites, preventing `invalid character` decode crashes on auth/rate-limit errors.

---

## v1.27.0-beta {#v1-27-0-beta}

**2026-10-13** — Connection Block & Credential Probe.

- **Connection Block & Credential Probe** (M98) — Top-level `connection` DSL block (driver, user, secret, host, port, database) compiles to JSON facts, service-level `connection` reference mounts assembled URL as secret file, credential probe init step TCP-dials named connection before container start (catches password mismatches vs stale persistent volumes), agent `materializeConnectionFiles` + `assembleConnectionURL` + `buildConnectionURL`, `parseConnectionJSON` for fact-to-struct, Airflow `_CMD` fix (wrap in `bash -c` for `shlex.split` compatibility), design doc, demo recording guide, 13 new parser/compiler tests

---

## v1.26.0-beta {#v1-26-0-beta}

**2026-10-12** — dnsmasq Domain-Scoped Forwarding.

- **dnsmasq Domain-Scoped Forwarding** (M97) — Fix dnsmasq config to use domain-scoped forwarding (`server=/cca.local/...`) instead of unscoped `server=...#15353` — prevents CCattler DNS from racing the gateway on external queries like Docker Hub, fixing image pull DNS failures on deploy. Kill nerdctl process group on timeout via `Setpgid` + `Kill(-pid, SIGKILL)` + `WaitDelay` to fix agent livelock from stuck containerd I/O. Disable IPv6 via sysctl instead of gai.conf (Go DNS resolver ignores gai.conf).

---

## v1.22.0-beta {#v1-22-0-beta}

**2026-10-12** — K8s Comparison & Deploy Fixes.

- **K8s Comparison & Deploy Fixes** (M95) — Kubernetes production tooling comparison page (K9s, Argo CD, KEDA, Karpenter, Istio, Secrets Store CSI, Kyverno, Prometheus, Jaeger mapped to CCattler equivalents), Caddy deploy-only (skip test env), IPv4 preference for image pulls, secret master key path fix, deploy workflow workload selector

---

## v1.21.0-beta {#v1-21-0-beta}

**2026-10-12** — E2E Workload Selection & Caddy Proxy.

- **E2E Workload Selection & Caddy Proxy** (M94) — Manifest-driven workload deployment (`.workload` files), `--workload` flag for `cluster_test.sh` (comma-separated or `all`), `--list-workloads`, `--clear-workloads` for agent-reconciled cleanup, Caddy reverse proxy auto-config on testbed host (192.168.100.43), GitHub workflow dispatch with workload/binary selector

---

## v1.20.0-beta {#v1-20-0-beta}

**2026-10-12** — Rolling Updates & Rollback Docs.

- **Rolling Updates & Rollback Docs** (M93) — Rolling updates guide (`website/guides/rolling-updates.md`), rollback documentation (automatic threshold-3 + manual re-apply), disruption budget interaction, `rolling-update.cca` example, website examples/guides index updated

---

## v1.19.0 {#v1-19-0}

**2026-10-11** — Localhost admin listener, secret bind-mounts, local token auth.

- **Localhost admin listener** (M91) — When the server binds to an external IP with TLS, a plain-HTTP admin listener on `127.0.0.1:<port>` allows local CLI commands (`cca secret`, `cca status`) without mTLS certificates
- **Secret bind-mounts** (M91) — Secrets materialized by the agent are now bind-mounted read-only (`-v`) into containers; previously they were written to the host but invisible inside containers, breaking `POSTGRES_PASSWORD_FILE` and similar patterns
- **Local token authentication** (M91) — File-based bearer token at `/etc/ccattler/local-token` for system-wide CLI access in TLS mode; replaces the old header-based authenticator
- **Secret master key distribution** (M91) — E2E test distributes the encryption key from the controller to worker nodes for multi-node secret decryption
- **Networking docs & eBPF data plane plan** (M91) — Document networking architecture with honest trade-offs (iptables linear scaling, comparison table vs kube-proxy/IPVS/Cilium), plan eBPF `DataPlaneProvider` — BPF hash map VIP→backend lookups (O(1)), XDP/TC attachment, `cilium/ebpf` Go loader, kernel 5.10+ requirement

---

## v1.18.0-beta {#v1-18-0-beta}

**2026-10-11** — Deploy Testbed & Doc Cleanup.

- **Deploy Testbed & Doc Cleanup** (M90) — Replace Java with Airflow across all deploy targets (E2E, Ansible, Lima), rename `.ccattler` → `.cca` in deploy/test files, website docs updated to `.cca` extension, release bookkeeping script (`scripts/release.sh`), e2e Airflow workload

---


## v1.17.0-beta {#v1-17-0-beta}

**2026-10-11** — Template conventions, command directive, Airflow deployment.

- **Template conventions** (M89) — `.ccv` extension for values files, `<name>/values.ccv` auto-loaded as defaults for `<name>.cca` templates, directory convention with same-name subdirectory for environment values, precedence chain: auto-loaded < `--values` < `--set` < `--set-from-env`
- **`command` directive** (M88) — container CMD override as shell string, always passed through `sh -c`, full pipeline from parser → compiler → fact store → agent → container runtime
- **Airflow deployment** (M88) — CeleryExecutor stack example (postgres, redis, webserver, scheduler, worker) with health checks, init steps, secrets, autoscaling, and HTTPS on port 443 with self-signed TLS (`airflow.home.arpa`)
- **Fair allocation** (M87) — arithmetic base+remainder distribution in InstanceController eliminates alphabetical starvation across nodes
- **Event projector gap markers** (M87) — compaction and watch overflow emit resync markers instead of silent data loss
- **DeltaController** (M87) — watch-based controller interface with delta buffer coalescing and overflow fallback to full reconciliation

### What's new since v1.14.1

| Version | Phase | Summary |
|---|---|---|
| v1.17.0 | 89 | Template conventions: `.ccv` values, auto-loading defaults, directory convention |
| v1.16.0 | 87–88 | Command directive, Airflow deployment, fair allocation, DeltaController |
| v1.15.0 | 80–86 | MemoryStore rewrite, per-node index, etcd cleanup, cloud deletion, lint v2 |

---

## v1.14.1-beta {#v1-14-1-beta}

**2026-10-09** — Phases 72–78 complete. Five correctness review passes, durable capacity state machine.

- **Durable capacity request state machine** (M78) — autoscaler uses post-commit pattern with explicit `pending → launching → ready | failed` lifecycle; scheduler emits structured unplaced-demand facts distinguishing `insufficient_capacity` from `unsatisfiable_constraint`
- **Correctness V** (M77) — storage operation retry after provider failure, duplicate pending-operation key collision fix, event projector watch gap on reconnect, cloud controllers converted to post-commit
- **Correctness IV** (M76) — CAS liveness race fix, storage pre-commit side effects eliminated, heartbeat guard, projector reconnect resilience
- **Correctness III** (M75) — VIP deletion atomicity, agent node resurrection race, oversized group hard error, independent heartbeat goroutine
- **Atomic change groups** (M74) — budget truncation respects multi-key atomic operations, stale derived marker poisoning fixed for stateful ordinals
- **Derived failure markers** (M73) — failure-path writes moved to `derived/instance/*`, CAS decoupling eliminates controller/agent shared-key contention (root cause of 50+ node livelock)
- **Correctness II** (M72) — failure controller recovery cap, node failure controller single budget, HA fencing, agent resilience
- **Race condition fix** — `SimulatorRuntime.InjectStartFailure` for concurrent-safe test failure injection

### What's new since v1.8.3

| Version | Phase | Summary |
|---|---|---|
| v1.14.0 | 78 | Durable capacity request state machine, scheduler unplaced-demand signaling |
| v1.13.0 | 77 | Correctness V: storage retry, operation isolation, watch continuity |
| v1.12.0 | 76 | Correctness IV: atomic liveness, storage idempotency, projector resilience |
| v1.11.0 | 75 | Correctness III: VIP atomicity, agent resurrection, heartbeat decoupling |
| v1.10.1 | 74 | Atomic change groups, stateful marker lifecycle, API consistency |
| v1.10.0 | 73 | Derived failure markers, CAS decoupling, node recovery |
| v1.9.9 | 72 | Budget alignment, HA fencing, agent resilience |
| v1.9.7 | 71 | Post-review correctness fixes |
| v1.9.1 | 69 | Node runtime inspection: agent debug API, `cca node-inspect`, `cca exec` |
| v1.9.0 | 68–69 | Scheduler scale (NodeCapacityCache min-heap), agent debug API |

---

## v1.8.3-beta {#v1-8-3-beta}

**2026-10-04** — Phase 67 complete plus CI hardening.

- **Production readiness validation** (M67) — controller failure isolation, HA resilience, chaos recovery metrics, runtime evidence, observability audit trail
- **`cca readiness` CLI** — pre-flight cluster health check
- **DSL enhancements** — triple-quote strings, `from` file inclusion, `equals` syntax
- **CI hardening** — PR security checks, license headers, CodeQL alerts resolved, E2E Vagrant parallel race fix
- **Bugfixes** — container memory double-conversion, lease timeout, agent TLS loading regression

---

## v1.6.0-beta {#v1-6-0-beta}

**2026-10-03** — Phase 67c: chaos benchmark with recovery metrics.

- **Chaos benchmark CLI** — `cca benchmark --json` for structured recovery reporting with P50/P95/P99 convergence times
- **RecoveryReport** — structured metrics (mean/P50/P95/P99/max convergence, recovery success rate) at 100/1K/5K workload scales
- **Node recovery scenario** — new chaos injection type: restart previously killed nodes
- **Autoscaler oscillation test** — validates stabilization windows prevent rapid scale-up/down thrashing

---

## v1.5.0-beta {#v1-5-0-beta}

**2026-10-03** — Phase 67b: HA and control plane resilience tests.

- **9 resilience tests** — etcd unavailable (workloads survive), control plane restart (no data loss), leader election fencing, disaster recovery from snapshot, split-brain healing, endpoint staleness during partition, volume disappearance recovery, slow store latency, rolling control plane upgrade
- **slowStore wrapper** — configurable per-operation latency injection for store operations

---

## v1.4.0-beta {#v1-4-0-beta}

**2026-10-03** — Phase 67a: controller failure isolation tests.

- **5 isolation tests** — scheduler crash, network controller crash, instance controller restart, all controllers restart, concurrent controller recovery
- **Per-controller lifecycle** — independent kill/restart of individual controller groups via separate Runner instances

---

## v1.3.0-beta {#v1-3-0-beta}

**2026-10-03** — Phase 66: stateful workloads.

- **Stateful workloads** — ordinal instance IDs, ordered startup/teardown, per-ordinal persistent volumes, stable DNS names per ordinal
- **Disruption budgets** — `max_unavailable` enforcement during voluntary operations (drain, rolling update)
- **Security audit remediation** — 10 findings from external audit addressed: local token auth, default listen localhost, request body limits, SSE connection caps, secret capability split, cross-tenant tests, GitHub Actions SHA pinning
- **Node drain and disable/enable** — `cca drain` and `cca disable-node`/`enable-node` commands

### What's new since v1.2.0

| Milestone | Phase | Summary |
|---|---|---|
| M64 | 64 | Node drain and disable/enable |
| M65 | 65 | Disruption budgets + security audit remediation |
| M66 | 66 | Stateful workloads: ordinal IDs, ordered startup, per-ordinal volumes |

---

## v1.2.0-beta {#v1-2-0-beta}

**2026-10-02** — Phases 58–63 complete. Full authorization stack, cloud SDK integration, and production hardening.

- **ABAC condition engine** — attribute-based access control with `when` conditions
- **Multi-tenant visibility** — tenant-scoped filtering across all API endpoints
- **Network policy enforcement** — identity-based allow/deny with iptables rule generation
- **Service groups** — co-scheduled process groups sharing network and volumes
- **Vertical autoscaling** — P95 sliding window with asymmetric stabilization
- **Real cloud SDKs** — AWS EC2/ELB/VPC and GCP Compute/LB/Routes integration
- **Secret encryption** — envelope encryption with KMS (AWS KMS, GCP KMS)
- **3-VM E2E tests** — Vagrant/libvirt cluster tests with real container workloads

| Milestone | Phase | Summary |
|---|---|---|
| M56 | 58 | ABAC condition engine |
| M57 | 59 | Multi-tenant visibility filtering |
| M58 | 60 | Network policy enforcement |
| M59 | 61 | Service groups with co-scheduling |
| M60 | 62 | Vertical autoscaling controller |
| M61 | 63 | Cloud SDK wiring (AWS, GCP) + secret encryption |
| M62 | 64 | Production hardening: E2E tests, install scripts |
| M63 | 65 | Placement policy and tenant isolation tests |

---

## v1.1.0-beta {#v1-1-0-beta}

**2026-09-28** — Phases 48–57 complete. Authorization architecture, DSL templating, anti-pattern remediation.

- **Anti-pattern remediation** — dead code removal, magic number extraction, function length enforcement, typed enums
- **Authorization wiring** — capability-based permissions, per-controller least privilege, store prefix RBAC
- **Authentication** — local token auth, mTLS cert auth, OIDC infrastructure
- **DSL templating** — `.ccv` values files with auto-loading, `--set`, `--set-from-env`, `cca render` command
- **CLI acceptance tests** — end-to-end CLI command validation

| Milestone | Phase | Summary |
|---|---|---|
| M48 | 50a | Split god-object main.go into per-command files |
| M49 | 49b | CI fix: skip container tests in short mode |
| M52 | 50b–54 | Anti-pattern remediation, authorization, authentication |
| M55 | 55–57 | Auth DSL, templating engine, CLI acceptance tests |

---

## v1.0.0-beta {#v1-0-0-beta}

**2026-09-25** — Gate F complete. All correctness, security, and performance gates resolved.

### Highlights

- **Synthetic cluster load test** — 5-phase test exercising 50 nodes and 1,000-1,500 workloads: deploy convergence, placement verification, node failure recovery, scale-up, and store verification
- **Controller runner hardening** — exponential backoff with jitter for optimistic concurrency retries, configurable input-key guard limit to reduce transaction conflicts under high contention
- **Performance validated at scale** — 1,000 instances converge in ~24s, node failure recovery in ~90s, scale-up to 1,500 in ~2m40s

### What's new since v0.9.1

| Milestone | Phase | Summary |
|---|---|---|
| M44 | 47 | Synthetic cluster load test (50 nodes, 1K-1.5K workloads) |

---

## v0.9.1

**2026-09-24** — Controller algorithm complexity audit.

- Audited all 17 controllers + runner for O(n^2) or worse patterns
- Removed dead O(n^2) code in InstanceController
- Replaced 11 full fact-store scans with `FactsWithPrefix` binary search across 6 controllers + SDK
- Merged redundant prefix scans in credential broker and cloud controllers
- Runner early-exit on input-key guard loop when etcd 128-op transaction cap reached

---

## v0.9.0

**2026-09-22** — MCP server, container runtime default, auto-logging hook.

- Container runtime as default mode
- MCP server for remote host management with auth, read-only mode, and audit log
- Auto-logging hook for command history

---

## v0.8.0

**2026-09-21** — Store correctness, truth & reconciliation, agent decomposition, security audit.

| Milestone | Phase | Summary |
|---|---|---|
| M39 | 42 | Watch loss-tolerance, compaction resync, 12 conformance tests |
| M40 | 43 | Deterministic plans, write domain enforcement, key ownership matrix |
| M41 | 44 | Agent sub-component extraction, runtime conformance suite, failure matrix tests |
| M42 | 45 | Formal threat model (10 categories), command/secret/etcd audits with fixes |

---

## v0.7.0 — v0.7.1

**2026-09-20** — System design patterns and algorithm improvements.

- Circuit breaker, rate limiter, least-connections LB, bulkhead, tracing, response cache, DLQ, CDC stream
- Min-heap scheduler, binary search extraction, trie prefix scan, topological sort, cycle detection
- CI test workflow, fuzz tests, race detector, benchmarks

---

## v0.6.0 — v0.6.1

**2026-09-19** — Warm-zero scale-to-zero with HTTP activation proxy, project hardening (CI, benchmarks, structured errors).

---

## v0.5.0 — v0.5.5

**2026-09-18** — Correctness passes, cloud controller manager, API horizontal scalability, identity RBAC.

- Transaction snapshot CAS, derived/ prefix, init dual authority
- Cloud provider interface, node lifecycle, load balancers, VPC routes
- Credential broker, agent credential materialization, OIDC infrastructure

---

## v0.4.0

**2026-09-17** — Storage resilience, observability, CLI improvements.

- Storage migration, snapshots, monitoring, resize, replication
- Prometheus /metrics, structured JSON logging, event streaming, Grafana dashboards
- `cca logs`, `cca describe`, `cca diff`, `cca events`, shell completions

---

## v0.3.0

**2026-09-16** — Service networking, placement, multi-host deployment.

- DNS, proxy, VIP data plane with iptables DNAT
- Multi-host demo across physical servers
- Ansible deployment automation with Vagrant test clusters
- Node enrollment (`cca join` with bootstrap tokens)

---

## v0.2.0

**2026-09-15** — Foundation through single-machine runtime.

- Fact store (memory + etcd), domain language parser, reconciliation engine
- Instance, endpoint, failure, scheduler controllers
- Process and container runtime adapters
- mTLS, RBAC + ABAC, per-controller least privilege
- Unified autoscaling engine, multi-tenancy, rolling deployments
