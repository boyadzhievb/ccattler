## ADDED Requirements

### Requirement: Exec and logs follow the instance's owner
A caller without the capability at cluster scope SHALL reach an instance's exec (`workload.exec`) or logs
(`workload.read`) only when the instance is a service instance of a service owned by a team where the caller holds
that capability at exactly `team/<owner>`. Every other case SHALL get one and the same 403, and a failed lookup a
503, before anything reaches the agent. A caller with the capability at cluster scope SHALL be served as before.

#### Scenario: A team member debugs its own instance
- **GIVEN** service `checkout` (owner `payments`) with instance `checkout-a1` placed on `worker-1`, and a user with `workload.read` and `workload.exec` at `team/payments`
- **WHEN** the user sends exec, logs, logs with `follow=true` and logs with `previous=true` for `checkout-a1` to `worker-1`'s debug proxy
- **THEN** each request reaches the agent with instance `checkout-a1` and the agent's answer comes back
- Test: `api/TestTeamMemberExecsAndReadsLogsOfOwnInstance`

#### Scenario: Instances the team does not own are refused alike
- **GIVEN** the same user; instance `web-b2` of `web` (owner `frontend`); `plat-c3` of a platform-owned service; a job instance whose job is named `checkout`; an instance with no `observed/instance/{id}/service` fact; and an ID nothing knows
- **WHEN** the user sends exec and logs for each of them
- **THEN** every answer is 403 with the same body, which does not say whether the instance exists, and the agent receives no request
- Test: `api/TestTeamMemberRefusedForInstancesItsTeamDoesNotOwn`

#### Scenario: Only an exact team grant counts
- **GIVEN** `checkout-a1` of `checkout` (owner `payments`), and users who hold `workload.exec` only at `team/payments/sub`, only at `node/worker-1`, or not at all while being members of team `payments`
- **WHEN** each sends exec for `checkout-a1`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestOnlyAnExactTeamGrantAllowsInstanceDebug`

#### Scenario: A failed lookup is refused
- **GIVEN** a payments member, and a store whose read of `checkout-a1`'s service mapping, or of `checkout`'s owner fact, fails with an error other than not found
- **WHEN** the member sends exec and logs for `checkout-a1`
- **THEN** each answer is 503 and the agent receives no request
- Test: `api/TestInstanceDebugLookupFailureIsRefused`

#### Scenario: Cluster scope is unchanged
- **GIVEN** a user with `workload.read` and `workload.exec` at cluster scope, a platform-owned instance, an instance with no service mapping, and a store whose mapping reads fail
- **WHEN** the user sends exec and logs for each instance
- **THEN** each request reaches the agent as before
- Test: `api/TestClusterScopeInstanceDebugIsUnchanged`

#### Scenario: Node-level endpoints refuse team scope
- **GIVEN** a user with `node.read`, `node.manage`, `workload.read` and `workload.exec`, all at `team/payments`
- **WHEN** the user calls `containers`, `images`, `stats` and `images/pull` on `worker-1`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestNodeDebugEndpointsRefuseTeamScope`

#### Scenario: A team member debugs its own instance on a real cluster
- **GIVEN** the deploy cluster with services `adv-tdx-pay` (owner `payments`) and `adv-tdx-front` (owner `frontend`), each with one running instance whose container name the admin has only discovered, a user with `workload.read` and `workload.exec` at `team/payments`, and a user with only `workload.exec` there
- **WHEN** the first user runs `cca logs adv-tdx-pay`, `cca exec` with `echo ok` in the payments container, and `cca exec` with `echo ok` in the frontend container, and the second user runs `cca exec` with `echo ok` in the payments container, each with its own credentials
- **THEN** the logs and the first exec exit 0 and the exec prints `ok`; the frontend exec and the second user's exec exit 1 and print no `ok`
- Test: replay case `team-member-debugs-own-instance`

### Requirement: The instance checked is the instance the agent receives
For one exec or logs request, the agent SHALL act only on the instance the proxy authorized. An exec body SHALL
reach the agent as the request that was checked, with one `instance_id`. A logs request SHALL carry exactly one
`instance` parameter, otherwise 400. An invalid instance ID SHALL return 400 for every caller that holds the
capability at cluster scope or at a team scope, before any lookup.

#### Scenario: Duplicate and case-variant exec keys
- **GIVEN** a payments member, `checkout-a1` (owner `payments`) and `web-b2` (owner `frontend`)
- **WHEN** the member sends exec bodies naming both instances, as two `instance_id` keys in either order, and as `instance_id` with `INSTANCE_ID` in either order
- **THEN** each request is either refused, or reaches the agent with exactly one `instance_id`, `checkout-a1`; `web-b2` never reaches the agent
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: A repeated logs parameter
- **GIVEN** a payments member
- **WHEN** the member requests logs with `instance=checkout-a1&instance=web-b2`
- **THEN** the answer is 400 and the agent receives no request
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: An invalid instance ID
- **GIVEN** a payments member and a cluster-scope user
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 400 and the agent receives no request
- Test: `api/TestProxyForwardsTheInstanceItChecked`

#### Scenario: An invalid instance ID is refused before any lookup
- **GIVEN** a payments member and a cluster-scope user, and a store whose every instance mapping and service owner read fails
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 400, not 503, and the agent receives no request
- Test: `api/TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup`

#### Scenario: An invalid instance ID from a caller without the capability
- **GIVEN** a user with no grant, and a user with only `node.read` at cluster scope
- **WHEN** each sends exec and logs with an empty ID, `../x`, `a/b` and `-x`
- **THEN** each answer is 403 and the agent receives no request
- Test: `api/TestInvalidInstanceIDIsCheckedAfterAuthorizationAndBeforeLookup`

### Requirement: A log stream ends when access to its instance ends
An open logs stream with `follow=true` SHALL be re-authorized at the interval of the other API streams. It SHALL
end when any of these happens: the caller's credential is refused; the caller may no longer read the instance's
logs, or now reads them through another scope; the credential's deadline passes; or a credential without expiry
reaches the stream lifetime. The end SHALL leave a `stream.close` audit entry, and `cca logs` SHALL then exit
non-zero.

#### Scenario: Grant revoked during a follow
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** the member's `workload.read` at `team/payments` is revoked
- **THEN** within one re-authorization interval the stream ends without any further log bytes or SSE frame, and the audit log holds a `stream.close` deny entry for the member
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: The owner moves during a follow
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** `checkout`'s owner fact changes to `frontend`
- **THEN** within one re-authorization interval the stream ends, with a `stream.close` deny entry
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: Unchanged access keeps the stream open
- **GIVEN** a payments member following `checkout-a1`'s logs
- **WHEN** several re-authorization intervals pass with no change to grants or owners
- **THEN** the stream stays open and keeps delivering the agent's log lines
- Test: `api/TestLogStreamEndsWhenInstanceAccessEnds`

#### Scenario: The CLI reports a cut stream
- **GIVEN** `cca logs -f` reading a log stream
- **WHEN** the server cuts the stream, and in a second run the stream ends cleanly
- **THEN** the first run prints "log stream ended unexpectedly; reconnect" and exits 1; the second exits 0
- Test: `cmd/cca/TestLogsReportsAStreamCutByTheServer`

## MODIFIED Requirements

### Requirement: No read route crosses the tenant boundary
Every registered API route, and each endpoint of the agent debug proxy, SHALL be classified for a team reader: it
either refuses a principal without a cluster-scope grant, or returns only data of services the reader's tenant owns.
No response body or stream event for a `team/{tenant}` reader SHALL contain another tenant's or a platform service's
names. A route or debug endpoint added later SHALL fail the test until it is classified.

#### Scenario: A canary matrix over every route
- **GIVEN** tenants `payments` and `frontend` and platform-owned services, each with unique canary names on services, instances, jobs, secrets, volumes, gates, events and nodes' images, and a reader with `workload.read` at `team/payments`
- **WHEN** the reader calls every registered route and every debug endpoint, for every canary instance (opening each stream briefly while the fixtures change)
- **THEN** no answer contains a `frontend` or platform canary; each cluster-only route and endpoint answers 401 or 403; the logs endpoint answers for `payments` instances only; a route or debug endpoint missing from the classification fails the test
- Test: `api/TestTeamReaderCanaryMatrixOverEveryRoute`
