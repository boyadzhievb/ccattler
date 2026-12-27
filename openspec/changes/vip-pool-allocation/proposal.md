# Service addresses stay inside the configured pool (M213)

## Why

The network controller gives a service the highest used fourth number plus one. It never reuses an address and has no
upper bound: from the 256th allocation on it stores `10.200.0.256`, which no machine accepts. It also reads only the
first three numbers of `--vip-cidr`, so the pool `10.0.0.32/28` hands out `10.0.0.1`, and an invalid `--vip-cidr` is
replaced by the default pool with a warning. With M372 an address that cannot be programmed holds every init step on
every node (review finding F2 of M372), so this comes first.

## What Changes

- Addresses are allocated only from the usable IPv4 addresses of `--vip-cidr`, whatever its size.
- Addresses no service holds are used again.
- When none is free, the service gets no address, and that is stated in the store, in `cca get networking` and in the log.
- An address a service already has is kept. Only a stored value that is not an IPv4 address at all is replaced, with a
  warning in the log: no machine could ever use it.
- **BREAKING:** `cca server` and `cca init` refuse a `--vip-cidr` that is not an IPv4 pool with at least one usable
  address, instead of falling back to the default pool.

Kubernetes does the same: a bounded allocator over the service range, an explicit "range is full" error, addresses
reused after the service is deleted, and a refusal to start on an invalid range.

**Out of scope:** instance addresses (`--cluster-cidr`, M358/M360), which this controller neither reads nor writes;
a check that the two ranges do not overlap; a waiting time before a released address is used again (design D3);
skipping invalid addresses in the agent (rejected by the user, 2026-12-27).

## Capabilities

### New Capabilities
- `service-addresses`: how a service gets, keeps and releases its virtual address, and what happens when none is free.

### Modified Capabilities

None.

## Impact

`controllers/network.go`, `types/` (one key), `api/status.go`, `cca get networking`, tenant attribution, flag checks in
`cca server` and `cca init`. Proven by the tests named in the spec, a run on the cca-iso cluster with a small pool, and
the full Deploy Testbed run.
