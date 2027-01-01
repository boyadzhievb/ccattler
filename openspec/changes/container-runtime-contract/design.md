# Design

## Context

`runtime.Backends()` lists what `cca agent --runtime` accepts: `process`, `container` (nerdctl), `containerd`. `TestRuntimeStopAndMountContract` covers all three, with fakes for the two container runtimes. Real runtimes are used only by
tests that need root and skip without it; no workflow runs `go test` as root. The Deploy Testbed and E2E clusters run containerd only.

What a container must be able to do is stated in `container-network` and `service-traffic` (M384). This change proves it with the real product; it adds no behaviour. Flow: `design/runtime-invariant-flows.md` section 7, "Network IP
Allocation and Endpoint Chain", is checked from outside and not changed.

## Goals / Non-Goals

**Goals:** a fault like M384's fails a push; each required result is there or the job is red; the tests cannot supply what the product lacks without someone having written down why.

**Non-Goals:** comparing data planes (M306); more than one node; speed; replacing the fakes, which give faults that a real runtime cannot be made to give.

## Decisions

### D1. The real level runs on GitHub's machines

New jobs in `test.yml`, one per required runtime, and `runtime-contract` over both (D14). A GitHub machine is a full virtual machine with root and its own kernel, new for each run, so the suite may start an agent that changes firewall rules.

- *Instead: cca-iso or the deploy host.* Rejected: it would run only when someone starts it, and share machines with other work.
- *Instead: a container job.* Rejected: nested containers change the network under test.
- **Checked first (task 1.1), because it is not known yet:** that `br_netfilter`, nftables and containerd work there as on our nodes. If not, the work stops and the place is decided with the user.

### D2. The suite drives the released path: etcd, `cca server`, `cca agent`

It builds `cca`, starts etcd (the version already pinned in `test.yml`), the server and the agent with their normal flags, and applies a `.cca` file with `cca apply` and the server's local admin token.

- *Instead: calling `runtime.Start` from Go.* Rejected: it would leave out the agent's own steps (subnet, egress, endpoints, service rules) and would again be a setup of the test's.
- *Instead: `cca run-container`.* Rejected: it uses the simulated network provider, not the agent's data plane.

### D3. The container is asked from inside

The contract's container runs a small static program of ours. It answers with its instance ID, lists its interfaces, and calls an address it is told to call and returns what it got. The suite talks to it at its IP from the machine.

- The same questions work for both runtimes, without `nerdctl exec` or `nsenter`.
- The program reports what it saw; the judgement (`passed`, or the reason of the failure) is a pure function in the suite with its own tests.
- The image is built and loaded on the machine, tagged with a version, so nothing is pulled. The agent uses a cached image (`decideImagePull`).

### D4. Three contracts at four moments

24 required results. The moments, as in the spec:

| Moment | What is ended | What keeps running | What must follow |
|---|---|---|---|
| `first_start` | nothing | | the instance is running |
| `process_killed` | only the main process in the container, by SIGKILL | the agent | the same agent process starts the instance again: a new container process |
| `agent_restarted` | the agent, by SIGTERM; it stops its containers itself before it ends | | a new agent process starts the instance again: a new container process |
| `agent_killed` | only the agent, by SIGKILL | the container | a new agent process takes the running container over: the **same** container process |

What they show is different each time:

- `process_killed`: the running agent notices an ended container and makes a new one, with a new network under the same address. Only the main process in the container gets SIGKILL, from the machine; not the runtime's helper process (shim), not the agent.
- `agent_restarted`: what every upgrade does. The agent stops its containers, and the next one starts them.
- `agent_killed`: nothing is made anew. The next agent has to take over a container that it did not start, without disturbing it. A container that was replaced here is a failure, although the contracts would hold.

A process ID that cannot be read gives blocked; a wrong one gives failed.

### D5. Data planes

CI uses nftables, which `auto` selects on our nodes. eBPF is covered by the Deploy Testbed check, which runs on eBPF by default. iptables stays with M384's Go tests and M306. M384 had two causes, one of which only eBPF meets; the contract `own_address`
catches that one without eBPF.

### D6. Parameters from one value

One struct holds service name, port, cluster range, service range and node name. The `.cca` text, the flags and the expectations are made from it by functions that take it as their only input. Values: service `contract-echo`, port 8181, ranges that
are neither the product's defaults nor in use on the machine.

### D7. Results and the exit

Every result goes into a JSON report: runtime, version, moment, contract, result, reason, data plane, parameters, kernel, commit. The list of required results is made from `Backends()`, the declarations and the moments, never from the report. A
checker compares both, writes the table into the job summary, and fails the job unless all are passed: exit 1 when a contract failed, 2 when results are only blocked. It runs also when the suite failed or was killed (`if: always()`). The suite has no `t.Skip`; `TestContractSuiteNeverSkips` reads its source for that.

### D8. Deliberate faults

The order is: all contracts pass on this container; make the fault; read it back; check the contracts; check that it is still the same container. So a fault check cannot succeed because the setup failed.

Two faults, in every run and for both runtimes: `lo` down in the container, and hairpin mode off on its bridge port. They are the two causes of M384. They live in one file, the only one that `TestContractSuiteChangesNoNetwork` lets change a network. After a fault the suite
kills the container's process and waits until the product has made a new network or the fault is otherwise gone; if it stays, that is a product finding (D9).

Once, as evidence and not in CI, the suite runs on 7aa9d36b39fd896ab63185e9f21fc43d1e6113f4, the last commit without M384's code. Expected for containerd: `loopback` fails because `lo` is down, `own_address` and `own_service` because of no answer.

### D9. What happens when a runtime fails

It is a real result, not a reason to change the suite. The bug becomes its own milestone, before features, and M385 stays open until the required result passes. There is no list of known gaps for required results: the user required both
runtimes. Nerdctl may well show something, since CCattler with nerdctl has never been checked this way.

### D10. Guard for test setup

`TestFixturesDoNotRepairTheProduct` reads the Go sources of all test files and test-only packages with the Go parser. In each function it looks for string literals and argument lists that set `lo` up or turn hairpin mode on. A hit must be in the inventory: function, reason, and the
test that checks the product's own way. Stale entries fail. Eight files have hits today.

- *Instead: a text search.* Rejected by the user: it cannot tell reading from setting up, nor which function does it.
- **Limit:** it knows these two settings and these ways to write them. A setup through netlink or a shell script is not found. New kinds are added when a fault shows them.

### D11. Skips

- The `test` job writes `go test -json` to a file, prints the usual output, and lists the skips in its summary. Information only: many skips are right, and a fixed list would differ from machine to machine.
- In `runtime-contract` the named tests of M384 run as root with the real bridge plugin. A program reads the output and fails on a skip and on a test that did not run.

### D12. nerdctl is not installed on the testbeds

The Deploy Testbed checks containerd, as today. Nerdctl is required in the CI job. Running a second runtime on a node of a live cluster would share the bridge, the address range and the rules with the first one, and a second cluster costs about another
run. **Confirmed by the user (2027-01-01).**

### D13. Two integrations, one engine

nerdctl works on containerd. The suite compares two ways in which CCattler uses containerd: directly, where it sets up the network itself, and through nerdctl, which does that. Both run on the same containerd version in CI, so a difference is CCattler's or nerdctl's.

### D14. One required check

`runtime-contract` is a job that needs the jobs of both runtimes and runs always; it reads both reports and is the one name to require. The user adds it to the branch protection. That binds pull requests; a direct push to `master` by an administrator is not held back, it only turns red.

### D15. Lima's nerdctl

`deploy/lima/lima-deploy.yml` gets the version that CI proves (2.4.5) and a check of the installed version right after. Its download keeps the same file name for every version, so a second run on an old machine would not fetch the new one: the name gets the version.

## Decisions of the user (2027-01-01, with the approval)

1. The new job is a required check. All 24 results must be there; a missing result, an unsupported environment or a skip never gives green. Infrastructure and contract failures are reported apart.
2. The place is proven first, on a clean GitHub machine, with both integrations and the firewall rules. No silent fallback to fakes, Docker-in-Docker or fewer results.
3. A deliberate fault must make the right contract fail, not the setup. The build before M384 is a one-time check, with its exact SHA and the expected failure.
4. The Lima setup gets a tested, supported nerdctl and a version check. CCattler's minimum is not lowered.
5. The moments say exactly what is killed and what recovery they show.
6. nerdctl is not added to the Deploy Testbed.
7. M385 stays open until both integrations pass every required contract, the faults are noticed and the required job is green. A real nerdctl bug is filed on its own and M385 waits for its fix. The approval is for the implementation only.

## Failure cases

| Case | What happens |
|---|---|
| nerdctl, its plugins or etcd cannot be downloaded, or a checksum differs | The job fails before the suite; the checker reports all results of that runtime as blocked |
| The cluster does not come up, or the instance is not running in time | Results blocked, with the last status and the logs of server and agent attached to the run |
| The suite is killed by the time limit | The checker still runs and names every missing result |
| GitHub's machine has other firewall rules (Docker's) that drop forwarded traffic | Checked in task 1.1; Docker is stopped before the cluster starts if it interferes. This prepares the machine, not the container, and the report says so |
| A contract passes after a deliberate fault | The suite fails: the check is worthless until repaired |
| The same commit passes and fails | A bug of the suite or the product, recorded; not rerun until green |

## Store, writers and limits

The suite writes no fact itself. It applies a configuration through the API and reads the status. It uses its own etcd. No controller or agent output changes, so the change budget and the transaction limit are not touched.

## Risks / Trade-offs

- **About 10 more minutes of CI time per push, in parallel with the other jobs.** → It is a job of its own, so the other results do not wait.
- **GitHub's machine image changes.** → The report names kernel and versions; missing parts give blocked with their name, not a strange failure.
- **The suite asks only what is in it.** M384 would be caught, the next kind of fault may not be. → The rule in `TESTING.md`: each such regression adds a named contract.
- **One node.** Traffic between nodes stays with the testbeds.
- **To make the job required for merging, the user changes the branch protection on GitHub.** Until then a red job does not block a merge.
