# Examples

Complete `.cca` configuration files demonstrating different capabilities. Each example can be run directly with the CLI.

## Basic service

The simplest possible deployment — one service, three instances.

```hcl
service web {
    image nginx:1.28
    instances 3
    expose 8080
    resources {
        cpu 500m
        memory 512Mi
    }
}
```

```bash
cca apply examples/basic.cca       # simulated
cca run examples/basic.cca          # real OS processes
cca run-container examples/basic.cca # OCI containers (nerdctl/containerd)
```

## Multiple services

Two services with different resource profiles.

```hcl
service web {
    image nginx:1.28
    instances 4
    expose 8080
    resources {
        cpu 500m
        memory 512Mi
    }
}

service api {
    image myapp:latest
    instances 2
    expose 3000
    resources {
        cpu 250m
        memory 256Mi
    }
}
```

## Health checks

HTTP and TCP probes with configurable intervals.

```hcl
service web {
    image nginx:1.28
    instances 3
    expose 8080
    resources {
        cpu 500m
        memory 512Mi
    }
    health {
        http /health
        every 10s
    }
}

service database {
    image postgres:16
    instances 1
    expose 5432
    resources {
        cpu 1000m
        memory 2048Mi
    }
    health {
        tcp
        every 5s
    }
}
```

## Persistent storage

An exclusive volume has one running container at a time. It stays with an unreachable node, because that node may still
be writing. The demo stops the node itself, so it can confirm that the node is off and show the volume moving.

```hcl
volume pgdata {
    size 50Gi
    persistent true
}

service postgres {
    image postgres:16
    instances 1
    expose 5432
    resources {
        cpu 1000m
        memory 2048Mi
    }
    volume pgdata /var/lib/postgresql/data
}

service web {
    image nginx:1.28
    instances 3
    expose 8080
    resources {
        cpu 500m
        memory 512Mi
    }
}
```

```bash
cca demo-storage   # simulated with node kill + volume migration
```

The demo ends its failover with one line, `Failover complete: volume pgdata moved from node-1 to node-2 ...`, and then keeps
printing status until Ctrl+C. If postgres never runs or the failover does not finish in time, it prints which step
did not happen and exits with a non-zero status.

## Autoscaling with placement

Horizontal scaling, event-driven scaling, scheduled minimums, placement constraints, and rolling updates.

```hcl
service web {
    image nginx:1.28
    instances 3
    expose 8080

    resources {
        cpu 500m
        memory 512Mi
    }

    scale {
        horizontal {
            min 3
            max 30
            target cpu = 60
            target requests_per_second = 500
            event payments.pending = 20
            schedule {
                days weekdays
                start "08:00"
                end "18:00"
                minimum 10
            }
            stabilization {
                scale_up 60s
                scale_down 300s
            }
        }
    }

    placement {
        architecture amd64
        zone spread
    }

    update {
        max_unavailable 1
        max_extra 1
    }
}
```

## Rolling update with automatic rollback

Health-gated rolling deployment with disruption budget. If 3+ new-image instances fail, the rollout controller reverts the desired image automatically.

```hcl
service web {
    image nginx:1.27
    instances 5
    expose 8080

    resources {
        cpu 500m
        memory 512Mi
    }

    health {
        http /
        every 10s
    }

    update {
        max_unavailable 1
        max_extra 1
    }

    disruption {
        min_available 4
    }
}
```

```bash
cca run-container examples/rolling-update.cca

# Change image to nginx:1.28 and re-apply to trigger rollout:
cca apply examples/rolling-update.cca

# Monitor rollout:
cca watch derived/service/web/rollout/
cca get services web --describe
```

## Container deployment with config

Real OCI containers with a mounted configuration file.

```hcl
service web {
    image nginx:1.28
    instances 2
    expose 80
    resources {
        cpu 500m
        memory 512Mi
    }
    config {
        file "/usr/share/nginx/html/index.html" "<h1>Hello from CCattler</h1>"
    }
}
```

```bash
cca run-container examples/web-container.cca
```

## Zabbix monitoring stack

Three-service Zabbix deployment with environment variable configuration and DNS-based service discovery.

```hcl
service postgres {
    image postgres:16
    instances 1
    expose 5432
    resources {
        cpu 500m
        memory 512Mi
    }
    config {
        env POSTGRES_DB "zabbix"
        env POSTGRES_USER "zabbix"
        env POSTGRES_PASSWORD "zabbix_pwd"
    }
}

service zabbix-server {
    image "zabbix/zabbix-server-pgsql:alpine-7.4-latest"
    instances 1
    expose 10051
    resources {
        cpu 500m
        memory 512Mi
    }
    config {
        env DB_SERVER_HOST "postgres"
        env POSTGRES_DB "zabbix"
        env POSTGRES_USER "zabbix"
        env POSTGRES_PASSWORD "zabbix_pwd"
    }
}

service zabbix-web {
    image "zabbix/zabbix-web-nginx-pgsql:alpine-7.4-latest"
    instances 1
    expose 8080
    resources {
        cpu 250m
        memory 256Mi
    }
    config {
        env ZBX_SERVER_HOST "zabbix-server"
        env DB_SERVER_HOST "postgres"
        env POSTGRES_DB "zabbix"
        env POSTGRES_USER "zabbix"
        env POSTGRES_PASSWORD "zabbix_pwd"
        env PHP_TZ "Europe/London"
    }
}
```

```bash
cca run-container examples/zabbix.cca
# Access Zabbix web UI at http://localhost:8080
# Default credentials: Admin / zabbix
```
