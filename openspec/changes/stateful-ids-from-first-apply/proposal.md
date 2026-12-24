# Stateful services get ordinal instance IDs from their first apply

Milestone M313.

## Why
A service declared `stateful` can get a random instance ID (`redis-87f8c99db7`) instead of `redis-0` on its first apply. It then keeps
that ID, so its DNS name and every check or command that expects `redis-0` fail. Seen on the deploy cluster and on cca-iso.

An apply stores its facts one at a time. The instance count is stored before the `stateful` flag. A controller that runs in between
sees "one instance wanted" and nothing about `stateful`, and creates a stateless instance.

## What Changes
- An apply stores what makes a service start (its declaration, its instance counts and its kind) in one transaction, after
  everything else it stores. A controller therefore never sees a new service that wants instances but is not completely described.
- The intent resolver, the second writer of the count, stores a per-node service's count and placement mode together.
- `TestStatefulServiceThreeInstancesOrderedStartup` (M293) stores the count before the flag itself, which may be its intermittent
  failure. That is proved first; if it holds, the test's order is corrected and M293 closes with this change.

## Capabilities
### Modified Capabilities
- `service-scaling`: a newly applied service gets instances only once it is completely stored.

## Compared with others
Kubernetes stores a StatefulSet as one object, so its controller never sees half of it. CCattler stores one fact per field. Storing
the count last gives the same guarantee without a limit on the size of a configuration.

## Out of scope
- An instance that already has a random ID keeps it: replacing it would recreate a database container during an upgrade. The remedy is
  documented: `cca restart {id}` gives `{service}-0` on the same volume (seen on cca-iso).
- Changing an existing service from stateless to stateful, and the other fields of an existing service (M244).
- M339, M351, M353 and M354.

## Impact
`lang/compiler.go` (`WriteCompiledFacts`, used by the API server, the tenant policy gate and local mode) and `controllers/intent.go`. No new store key.
Proven done by the tests in the spec, repeated first applies on cca-iso, and the shared full Deploy Testbed run.
