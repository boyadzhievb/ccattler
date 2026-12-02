# Design

## Context

See proposal.md (Why). The publish path is in design/graphs/INSTANCE_LIFECYCLE_GRAPH.md (publishInstanceStateToStore,
:313-336) and Flow 35 in design/runtime-invariant-flows.md ("the IP is resolved first and the marker, service, ip
and network/allocation/{id} go into that same guarded transaction"). That flow is altered: a publish with no
resolved IP now deletes `ip`, and one without a network-provider IP deletes `network/allocation`.

## Decisions

### D1: The identity changes always state the IP

`instanceIdentityChanges(instanceInfo, publishedContainerIP, ipFromNetworkProvider)` returns:
- marker and service puts (unchanged);
- `ip`: a put of the resolved IP, else a delete;
- `network/allocation/{id}`: a put when the IP came from the network provider, else a delete.

The existing `dropNoOpChanges` drops deletes of missing keys and unchanged puts, so only real changes are written
(M266). The starting publish (host-port overflow) uses the same function, so it follows the same rule.

Alternative: refuse `running` without an IP. Rejected: the process runtime never reports an IP
(runtime/process.go:185).

### D2: No change on the source

The source keeps `ip` while it marks a moved instance `pending`: `pending` has no endpoint, and the target's
publish now always replaces or removes the IP. Changing the source's cleanup is not needed for the rule.

## Store keys and their writers

| Key | Writers | Fencing |
|---|---|---|
| `observed/instance/{id}/ip` | the placed agent's state publish (put, now also delete) | the publish TXN compares the state revision and `placement/node/{self}/{id}` (M267 R2-1); a source behind fails the compare |
| `network/allocation/{id}` | the placed agent's publish (put, now also delete); the source's cleanup (`deleteUnlessPlacedElsewhere`); the instance GC and `/api/gc` (delete) | the publish's placement guard; the source deletes only when the instance is not placed elsewhere, so it never deletes the target's value |

No production code reads `network/allocation/{id}`.

## Output per cycle

The identity changes stay at most 4 operations (marker, service, `ip`, `network/allocation`), each either a put or
a delete. The publish budget in `preparePublishChangesWithHostPorts` (100 − 2 state/node − facts) is unchanged.

## Failure cases

| Case | What happens |
|---|---|
| Target's allocation fails after a move | publish `running` on the target with no `ip`. The endpoint controller then uses the target node's address and the instance's host ports when it has them, else gives no endpoint (controllers/endpoint.go:131-163); never the source's IP. The next cycle's publish puts the IP once allocation works |
| A store error or lost compare on the publish | nothing committed (as today); the source's IP stays beside the source's `pending`, which has no endpoint |
| Runtime gives an invalid IP | same as no IP: `ip` deleted |
| Process runtime | never had `ip`; the delete is dropped as a no-op |
| A source still in an old cycle | its publish fails the placement compare (unchanged, M267 R2-1) |

## Decisions recorded during apply

- **2026-12-02, main session — test fixtures that inject an IP the agent never resolves.** With D1 the next
  publish deletes such an IP, so fixtures must let the agent resolve its own IP; no requirement or assertion changes.
  `TestAgentReportsHealthy`/`Unhealthy` (agent/agent_test.go) give the agent `staticNetworkProvider{127.0.0.1}`
  instead of writing `ip`; `TestNetworkPartition_EndpointStaleness` (integration/ha_resilience_test.go, option b:
  only this test changes) uses `helperSetupResilienceClusterWithNetworkProvider` with a `SimulatorNetworkProvider`
  and no longer writes `ip` itself.
