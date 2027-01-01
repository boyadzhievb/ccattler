# Proposal

## Why

Milestone M385 (tests, filed 2027-01-01 from the analysis of M384). From 2026-10-26 to 2027-01-01 no container of the containerd runtime could reach itself, and no test said so. The tests could not see it:

- **The contract test of the runtimes uses fakes.** `TestRuntimeStopAndMountContract` runs against every entry of `runtime.Backends()`, but over a fake containerd and a fake `nerdctl` script. No automatic test asks a container made by CCattler whether its network works.
- **The tests with real networks build them by hand** and set `lo` up themselves (eight Go files in `network`, `agent` and `runtime`), so they repaired the fault before they tested.
- **A skipped test looks like a passed one.** The `test` job does not print skips. It needs 47 s for `network` with the race detector; d5560 needs 115 s without it, and no test there has a short mode. So many of these tests are
  probably skipped in CI. That is a conclusion from the times, not seen directly.

CCattler with the nerdctl runtime has never been checked for this at all: M384 looked at a container started by hand with nerdctl, not at one started by CCattler.

## What Changes

- **A contract suite with real containers.** It starts a real etcd, `cca server` and `cca agent` on one machine, applies a configuration and asks the running container itself. It runs for `containerd` and for `container` (nerdctl);
  both are required (user decision 2027-01-01). They are two integrations of CCattler, not two engines: nerdctl works on containerd too, but sets the network up in another way.
- **First contracts:** loopback, the container's own IP, its own service address. Each is checked after the first start, after the container's process was killed, after an orderly agent restart and after an agent was killed.
- **`process` is listed as "not applicable"** for these contracts, with its reason: a process shares the network of its host.
- **Every required result is accounted for:** passed, failed or blocked. Anything but passed fails the job. The result names the runtime and its version, the data plane, the configuration and the commit.
- **The suite proves that it can fail:** in every run it breaks the container's network from outside and expects the right contract to fail for the right reason.
- **A new job `runtime-contract`** in the Test workflow, on GitHub's machines, at every push and pull request. It is a required check.
- **Two guards in the normal tests:** one finds test setup that does the product's work, one keeps the contract suite from doing it.
- **The `test` job lists the tests it skipped**, and the network tests of M384 run in the new job, where a skip is a failure.
- **The testbed check `service-reaches-itself` also runs after a restart** and with a second service, so that no default name can hide a fault.
- **The Lima setup installs a supported nerdctl.** It installs 2.0.3 today, which CCattler refuses (2.4.0 or newer). It gets the version that CI proves, and checks it.
- `design/TESTING.md`, "Contract suites": a regression of this kind adds a named contract.

### Out of scope

- The data planes (M306), storage (M307): routing between nodes, spreading, volumes. DNS, hosts file, limits and stop signals of a container may become further contracts later.
- Fixing what the suite finds. A product bug becomes its own milestone, before features. If one blocks a required result, M385 stays open until it is fixed (design D9).
- Rewriting the eight test files with hand-made networks. They test rules and tunnels on purpose; the guard records why.
- M383 and M382. The product code does not change.

## How others solve it

| System | How a runtime is checked |
|---|---|
| Kubernetes | `cri-tools` has `critest`, one suite that every CRI runtime runs against its real socket; the node e2e tests use the real kubelet. Conformance reports list what ran |
| OCI | `runtime-tools` validates a real container from inside, with a small program in the container |
| Nomad, Docker | Driver and integration tests start real containers as root in CI |

From memory of these projects, not checked again for this proposal. This change follows `critest` (one suite, real runtimes, all through the production path) and the OCI idea of asking from inside the container.

## How it is proven done

- The job `runtime-contract` is green with all 24 required results (2 runtimes, 3 contracts, 4 moments) passed and none blocked.
- The suite, run on the code before M384 (7aa9d36b), fails for containerd on all three contracts, each for its own reason.
- The user has added `runtime-contract` to the required checks.
- The guards and the accounting have tests that show them failing.
- E2E on the push, then one full Deploy Testbed run with the extended `service-reaches-itself` on eBPF.

## Capabilities

### New Capabilities

- `container-runtime-contract`: what every runtime that an agent can be started with must give a container, and that it is proven with real containers.

### Modified Capabilities

None. What a container gets is stated in `container-network` and `service-traffic` (M384) and does not change.

## Impact

- **New:** a test-only package for the suite, a small program for the contract's container, one job in `.github/workflows/test.yml`.
- **Changed tests:** `runtime/egresstest` (a skip can be made a failure), `test/e2e/service_reaches_itself_checks.sh` and its self-test.
- **CI:** one more job of about 10 minutes at every push and pull request. It downloads nerdctl 2.4.5 and its CNI plugins, pinned with checksums.
- **Product code, store, API, CLI, DSL:** nothing.
