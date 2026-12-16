# CLI Reference

The `cca` command-line tool manages CCattler clusters and workloads.

## Store auto-detection

`cca apply` and `cca diff` always go through the API server (`CCA_API`, the current context, or `/etc/ccattler/server-address`), so authorization, the policy gate and audit apply to every change. They send the files a configuration references (gate `tls cert`, config `from`); a gate's key file goes to the server separately and is stored sealed. If the API server is unreachable, they fail with its address. `--simulate` runs a local in-memory simulation instead.

Commands that connect to the fact store directly (server, agent, token, etc.) resolve the etcd endpoint automatically — no `--store` or `--endpoints` flags needed on joined nodes.

**Resolution order** (first match wins):

1. `--endpoints` flag (explicit override)
2. `CCA_ENDPOINTS` environment variable
3. `/etc/ccattler/endpoints` file (written by `cca join` and Ansible)
4. Falls back to local simulation (memory store)

```bash
# On a control-plane node — the API and the local admin token are found automatically:
cca apply airflow.cca

# On a developer machine:
export CCA_API=192.168.124.10:9770
cca apply airflow.cca

# Local simulation, no cluster:
cca apply --simulate airflow.cca
```

## Configuration management

### `cca apply <file>`

Parse and apply a `.cca` configuration file. Runs in simulated mode — compiles the config into facts, runs the reconciliation loop, prints the resulting state, and exits. Supports template rendering with `--values`, `--set`, and `--set-from-env`. When a template `foo.cca` has a sibling directory `foo/values.ccv`, that file is auto-loaded as the defaults layer.

```bash
cca apply web.cca
cca apply airflow.cca                                       # auto-loads airflow/values.ccv
cca apply --values airflow/values-prod.ccv airflow.cca      # defaults + prod overrides
cca apply --set worker.instances=10 airflow.cca             # defaults + CLI override
cca apply --set-from-env airflow.image=CI_TAG airflow.cca   # defaults + env var override
```

| Flag | Description |
|---|---|
| `--values`, `-f` | Values file (`.ccv`), can be repeated — later files override earlier |
| `--set` | Override a single value: `key=value`, dot paths supported |
| `--set-from-env` | Read value from environment variable: `key=ENV_VAR` |
| `--dry-run` | Print rendered DSL to stdout without applying |
| `--approve-above-limit <count>` | Approve services whose instance count above 600 equals `<count>` (needs `cluster.admin`); see [Instance count limits](#instance-count-limits) |

**Precedence** (lowest to highest): auto-loaded `values.ccv` < `--values` files (in order) < `--set` < `--set-from-env`.

### `cca render <file>`

Render a template with values and print the resulting DSL to stdout. Useful for debugging templates before applying. Same auto-loading behavior: `foo/values.ccv` is loaded automatically for `foo.cca`.

```bash
cca render airflow.cca                                      # auto-loads airflow/values.ccv
cca render --values airflow/values-prod.ccv airflow.cca     # defaults + prod overrides
cca render --set worker.instances=20 airflow.cca            # defaults + CLI override
```

Accepts the same `--values`, `--set`, and `--set-from-env` flags as `cca apply`.

### `cca run [--watch] <file>`

Start real OS processes managed by the reconciler.

```bash
cca run web.cca            # run and exit
cca run --watch web.cca    # run with live status updates
```

### `cca run-container [--watch] <file>`

Start real OCI containers via nerdctl/containerd, managed by the reconciler.

```bash
cca run-container web.cca
cca run-container --watch web.cca
```

## Cluster operations

### `cca server`

Run the control plane (controllers + API server).

```bash
cca server                                    # default: localhost:9770
cca server --listen 0.0.0.0:9770              # bind to all interfaces
cca server --listen 0.0.0.0:9770 --tls        # auto-generate CA + certs
cca server --listen 0.0.0.0:9770 --tls --dns  # enable DNS server
cca server --listen 192.168.1.10:9770 --tls   # external IP with localhost admin listener
```

When `--listen` is set to a specific external IP with TLS enabled, the server
also starts a plain-HTTP admin listener on `127.0.0.1:<port>`. This allows
local CLI commands (`cca secret`, `cca status`, etc.) to reach the API without
mTLS client certificates.

| Flag | Default | Description |
|---|---|---|
| `--listen` | `0.0.0.0:9770` | Address to bind the API server |
| `--tls` | off | Auto-generate ephemeral CA and server certificate |
| `--cert` | | Path to PEM server certificate (external PKI) |
| `--key` | | Path to PEM server private key |
| `--ca` | | Path to PEM CA certificate |
| `--dns` | off | Enable DNS server for `*.cca.local` resolution |
| `--endpoints` | auto-detected | etcd endpoints (override auto-detection) |

### `cca agent`

Run a node agent (observer, reconciler, reporter).

```bash
cca agent --node-id worker-1
cca agent --node-id worker-1 --proxy
cca agent --node-id worker-1 --advertise-address 192.168.1.11
```

| Flag | Default | Description |
|---|---|---|
| `--node-id` | required | Unique identifier for this node |
| `--runtime` | `container` | Runtime adapter: `container` or `process` |
| `--proxy` | off | Enable HTTP reverse proxy on this node |
| `--advertise-address` | | LAN IP for cross-host traffic resolution |
| `--api-server` | `/etc/ccattler/server-address` | Control-plane API (`host:port`) the agent requests instance secrets from over mTLS. Agents hold no secret key. |
| `--cert` | | Path to PEM client certificate |
| `--key` | | Path to PEM client private key |
| `--ca` | | Path to PEM CA certificate |
| `--storage-backend` | none | Volume storage: `local` or `nfs`. Needs `--storage-dir`. Without a backend, instances whose service declares a volume do not start on this node; their status reason names both flags. |
| `--storage-dir` | | Base directory for volumes. Needs `--storage-backend`. |

### `cca init`

Create the PKI and a `setup.sh` that installs the control-plane and agent units on this host.

```bash
cca init --advertise-address 192.168.1.10 --node-id ctrl -o ~/cca-init
cca init --advertise-address 192.168.1.10 --node-id ctrl -o ~/cca-init \
  --storage-backend local --storage-dir /var/lib/cca/volumes
```

| Flag | Default | Description |
|---|---|---|
| `--storage-backend` | none | `local` or `nfs`. The agent unit in `setup.sh` passes it. Needs `--storage-dir`. |
| `--storage-dir` | | Absolute path (letters, digits, `.`, `_`, `-`, `/`). The agent unit passes it. Needs `--storage-backend`. |

Without the storage flags the agent unit has none, and instances whose service declares a volume do not start on this node.

## Node enrollment

### `cca token create`

Generate a join token for node enrollment.

```bash
cca token create --node-id worker-1 --ttl 15m
```

| Flag | Default | Description |
|---|---|---|
| `--node-id` | | Restrict token to a specific node ID |
| `--ttl` | `15m` | Token expiration time |

### `cca token list`

List active (non-expired) join tokens with masked values.

```bash
cca token list
```

### `cca token revoke <token>`

Revoke an active join token.

```bash
cca token revoke cca_abc123...
```

### `cca join <server> <token>`

Enroll a node — contacts the server, presents the token, receives certificates.

```bash
cca join 192.168.1.10:9770 cca_abc123... --node-id worker-1
cca join 192.168.1.10:9770 cca_abc123... --node-id worker-1 --ca-cert ca.pem
```

| Flag | Default | Description |
|---|---|---|
| `--node-id` | required | Node identifier |
| `--ca-cert` | | CA certificate to verify server (recommended for production) |

## Inspection

### `cca status`

Cluster overview — services, instances, nodes, health.

### `cca get services`

List all services with desired and running instance counts.

### `cca get instances`

List all instances with service, node, state, IP, and health.

### `cca get nodes`

List all nodes with capacity, utilization, and state.

### `cca get secrets`

List secrets and their grants (which services can access them).

### `cca secret set <name> <value>`

Store an encrypted secret.

```bash
cca secret set database-password 'hunter2'
cca secret set fernet-key "$(openssl rand -base64 32)"
```

The value is encrypted at rest using AES-256-GCM envelope encryption. The key stays on the control plane (`/etc/ccattler/secret-master.key`); agents never receive it and get only the secrets granted to instances placed on them.

### `cca secret get <name>`

Retrieve a decrypted secret value.

```bash
cca secret get database-password
```

### `cca secret list`

List all stored secret names (values are not shown).

```bash
cca secret list
```

### `cca secret delete <name>`

Remove a secret from the encrypted store.

```bash
cca secret delete database-password
```

### `cca get config`

List config entries (environment variables and config files).

### `cca scale <service> <count>`

Change the desired instance count of a declared service. A name with no service declaration is refused (apply its configuration first).

```bash
cca scale web 10
cca scale web 700                              # asks you to type 700 again (terminal only)
cca scale web 700 --approve-above-limit 700    # scripts and CI
```

#### Instance count limits

| Count | What happens |
|---|---|
| below 500 | accepted |
| 500 to 600 | accepted, `cca` prints a warning |
| above 600 | refused unless a `cluster.admin` approves it by repeating the exact count; the approval is audited |

The same rule applies to `instances` and `scale { horizontal { min max } }` in `cca apply` (with `--approve-above-limit`). Repeating the count catches typos such as `100000` for `100`; a plain "yes" is not accepted.

There is no absolute ceiling, and the limit is **not a capacity promise**. Instances beyond what your nodes can hold stay pending, and every instance adds about 15 facts to etcd: counts in the tens of thousands are untested and can overload etcd and the controllers. Use a tenant `quota { instances }` to cap what a team can run.

### `cca top [nodes|workloads]`

Resource utilization tables.

```bash
cca top              # summary
cca top nodes        # per-node CPU, memory, workload count
cca top workloads    # per-instance CPU and memory
```

### `cca logs <service>`

Stream container stdout/stderr for a service's running instances. Requires a running `cca server`, `cca run`, or `cca run-container` instance. Uses `nerdctl logs` on the node (falls back to `docker logs`).

```bash
cca logs web                       # print recent logs for all running instances of web
cca logs web --follow              # live tail (follows one instance)
cca logs web --instance web-abc123 # specific instance
cca logs web --previous            # the run before the current one (why did it exit?)
cca logs --tag team=payments       # aggregate logs across all services matching the tag
```

| Flag | Description |
|------|-------------|
| `--follow`, `-f` | Live tail (streams one instance continuously) |
| `--instance <id>` | Stream logs from a specific instance |
| `--previous`, `-p` | Show the previous run of the same instance: the output of the container before it last restarted (crash loop, config change). The node keeps one previous run per instance until the instance leaves the node. Not with `--follow`; containerd runtime only |
| `--tag key=value` | Filter services by tag (repeatable) |

When multiple instances match, logs are printed sequentially with `==> service/instance <==` headers. With `--follow`, only the first matching instance is tailed.

### `cca watch [prefix]`

Stream fact store changes in real time.

```bash
cca watch                    # all changes
cca watch observed/instance  # instance state changes only
```

## Metrics

### `cca metric set <service> <metric> <value>`

Inject a simulated metric value (for testing autoscaling).

```bash
cca metric set web cpu 90
cca metric set web requests_per_second 600
```

## Demo commands

```bash
cca demo                # basic: 3 instances reconciled
cca demo-distributed    # 6 instances across 3 simulated nodes
cca demo-network        # VIPs, DNS, load balancing
cca demo-storage        # persistent volumes survive node failures
cca chaos               # random failures — test convergence
cca benchmark [--json]  # chaos benchmark with recovery metrics
```
