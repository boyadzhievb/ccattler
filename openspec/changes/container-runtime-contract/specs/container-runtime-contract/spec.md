# Spec Delta

## Purpose
States what every runtime an agent can be started with must give the containers it makes, and requires that this is proven with real containers made by the product, so that a runtime cannot lack something that the tests supply themselves.

## ADDED Requirements

### Requirement: Every selectable runtime has a result for every contract
The suite SHALL take the runtimes from the list that `cca agent --runtime` accepts. Each pair of runtime and contract SHALL be either required or declared not applicable with a reason. `containerd` and `container` (nerdctl) are
required for every contract. `process` is not applicable for the network contracts, because a process shares the network of its host.

#### Scenario: Both container runtimes are covered
- **WHEN** the job `runtime-contract` has run
- **THEN** its report has a result for `containerd` and for `container` for each contract at each moment, and `process` is listed as not applicable with its reason
- Test: `TestRuntimeContract/containerd`, `TestRuntimeContract/container`; CI job `runtime-contract`

#### Scenario: A runtime is added
- **GIVEN** the agent accepts a runtime for which the suite declares nothing
- **WHEN** the normal tests run
- **THEN** they fail and name that runtime
- Test: `TestRuntimeContractCoversEveryBackend` (sub-case `runtime without declaration`)

#### Scenario: A declaration is out of date
- **GIVEN** a declaration for a runtime that the agent does not accept, or one without a reason where it says not applicable
- **WHEN** the normal tests run
- **THEN** they fail and name it
- Test: `TestRuntimeContractCoversEveryBackend` (sub-cases `declaration without runtime`, `no reason`)

### Requirement: The contracts are checked on containers that the product made
The container under test SHALL be started by `cca agent` from an applied configuration, with a real store and a real `cca server`. The suite SHALL NOT change the network of the container or of the machine before or while it checks
a contract. What it breaks on purpose is covered by its own requirement.

#### Scenario: Production creation
- **WHEN** the suite has applied its configuration
- **THEN** the instance is `running` in the cluster's status, and every observation comes from that instance
- Test: `TestRuntimeContract/<runtime>/first_start`

#### Scenario: The suite would repair something
- **GIVEN** code in the suite, outside the deliberate faults, that runs a program or a system call that changes a network
- **WHEN** the normal tests run
- **THEN** they fail and name the place
- Test: `TestContractSuiteChangesNoNetwork`

### Requirement: A container reaches itself with every required runtime
At each moment (`first_start`, `process_killed`, `agent_restarted`, `agent_killed`, defined in the next requirement) the container SHALL, seen from inside, have its loopback interface up, get an answer from itself
at `127.0.0.1` and at its own IP, and get an answer from itself at its own service address on every one of ten calls.

#### Scenario: Loopback
- **WHEN** the container looks at its interfaces and connects to `127.0.0.1`
- **THEN** `lo` is there and up, and the answer carries the container's own instance ID
- Test: `TestRuntimeContract/<runtime>/<moment>/loopback`

#### Scenario: Own IP
- **WHEN** the container connects to the IP that the cluster's status gives for its instance
- **THEN** the answer carries its own instance ID
- Test: `TestRuntimeContract/<runtime>/<moment>/own_address`

#### Scenario: Own service address
- **GIVEN** a service with this one instance
- **WHEN** the container connects to the service address ten times
- **THEN** each call is answered with its own instance ID
- Test: `TestRuntimeContract/<runtime>/<moment>/own_service`

#### Scenario: On the test cluster with eBPF
- **WHEN** a full Deploy Testbed run checks `whoami` and a second service, and then `whoami` again after one of its containers was killed
- **THEN** each time the instance reaches every instance of its service, itself included, and itself at `127.0.0.1` and its own IP
- Check: `deploy-run:service-reaches-itself`

### Requirement: Each moment says what is ended and what must follow
Before the contracts of a moment are checked, the suite SHALL prove from process IDs that exactly the named process was ended and that what must follow has happened. The instance SHALL keep its ID, node and IP address at every moment.

| Moment | What is ended | What keeps running | What must follow |
|---|---|---|---|
| `first_start` | nothing | | the instance is running |
| `process_killed` | only the main process in the container, by SIGKILL | the agent | the same agent process starts the instance again: a new container process |
| `agent_restarted` | the agent, by SIGTERM; it stops its containers itself before it ends | | a new agent process starts the instance again: a new container process |
| `agent_killed` | only the agent, by SIGKILL | the container | a new agent process takes the running container over: the **same** container process |

#### Scenario: The container's process is killed
- **WHEN** the container's main process gets SIGKILL
- **THEN** the instance runs again with a new container process, the agent process is the same, and the contracts hold
- Test: `TestRuntimeContract/<runtime>/process_killed`

#### Scenario: The agent is restarted in an orderly way
- **WHEN** the agent gets SIGTERM, ends, and is started again
- **THEN** the container of before had ended before the agent did, a new one runs, and the contracts hold
- Test: `TestRuntimeContract/<runtime>/agent_restarted`

#### Scenario: Only the agent is killed
- **WHEN** the agent gets SIGKILL and is started again
- **THEN** the container's process is the same as before, and the contracts hold
- Test: `TestRuntimeContract/<runtime>/agent_killed`

#### Scenario: The wrong thing happened
- **WHEN** a process that must be new is the old one, or one that must stay is another one
- **THEN** the results of that moment are failed, with that reason, and never passed
- Test: `TestContractReport` (sub-case `wrong process after the moment`)

### Requirement: A check has one source for its parameters
The service name, port, address ranges and instance count of the suite SHALL be set in one place. The configuration, the flags of the server and the agent, and the expectations SHALL all come from it. None of its values SHALL be a
default of the product.

#### Scenario: Another set of values
- **GIVEN** two sets of values that differ in every field
- **WHEN** the configuration, the flags and the expectations are made from each
- **THEN** no value of the one set appears in what was made from the other
- Test: `TestContractParametersHaveOneSource`

#### Scenario: A product default
- **WHEN** a value of the suite equals the product's default for it
- **THEN** the normal tests fail and name the value
- Test: `TestContractParametersAreNotDefaults`

#### Scenario: The testbed check with another service
- **GIVEN** the check is run for a service other than `whoami`
- **WHEN** it makes its calls
- **THEN** it uses the address, the port and the instances of that service only
- Test: `test/e2e/service_reaches_itself_checks_selftest.sh`, through `TestE2EServiceReachesItselfJudgementReadsTheEvidence`

### Requirement: The suite shows that it can fail
For each required runtime the suite SHALL break the network of a running container on purpose and SHALL pass only if exactly the expected contracts fail for the expected reason. All contracts SHALL have passed on that same container
right before, and the suite SHALL have read back that the fault is there. Afterwards the container SHALL be replaced by the
product, not repaired by the suite.

#### Scenario: Loopback is down
- **WHEN** the suite sets `lo` down in the container
- **THEN** `loopback` fails because the interface is down, and `own_address` fails because there is no answer
- Test: `TestRuntimeContract/<runtime>/fault_loopback_down`

#### Scenario: The bridge does not return the container's traffic
- **GIVEN** the nftables data plane
- **WHEN** the suite turns hairpin mode off on the container's bridge port
- **THEN** `own_service` fails because calls had no answer, and the other two contracts pass
- Test: `TestRuntimeContract/<runtime>/fault_no_hairpin`

#### Scenario: The fault could not be made
- **WHEN** the contracts did not pass before the fault, or the fault cannot be read back, or the container was replaced meanwhile
- **THEN** the fault check is blocked and the job is red; it never counts as a noticed fault
- Test: `TestContractReport` (sub-case `fault not made`)

#### Scenario: A fault has no effect
- **WHEN** the contracts still pass after a fault, or others fail than expected
- **THEN** the suite fails and names the fault and the contract
- Test: `TestContractReport` (sub-case `fault not noticed`)

### Requirement: Every required result is accounted for
Each required result SHALL be passed, failed or blocked. `failed` means that the product did not keep a contract; `blocked` means that the infrastructure did not let the suite find out. The job SHALL fail unless all are passed, and its
summary SHALL say first which of the two it was. A missing prerequisite SHALL give blocked and name what is missing; no test of the suite SHALL skip. The suite SHALL NOT fall back to a fake, to Docker, or to fewer runtimes, moments or contracts. The report SHALL name the
runtime and its version, the data plane, the parameters, the kernel and the commit.

#### Scenario: A prerequisite is missing
- **GIVEN** a machine without nerdctl, or without `bridge-nf-call-iptables` = 1
- **WHEN** the suite runs
- **THEN** the results that need it are blocked, the report names it, and the job fails
- Test: `TestContractReport` (sub-case `prerequisite missing`)

#### Scenario: A result is missing
- **WHEN** a required result is not in the report, for example because the suite ended early
- **THEN** the job fails and names the runtime, the moment and the contract
- Test: `TestContractReport` (sub-case `result missing`)

#### Scenario: Infrastructure and contract failures are told apart
- **WHEN** a run has only blocked results, only failed ones, or both
- **THEN** the summary's first line says `infrastructure failure`, `contract failure`, or both with their numbers, and the checker ends with 2 for only blocked results and 1 when a contract failed
- Test: `TestContractReport` (sub-case `verdict`)

#### Scenario: One required check for both runtimes
- **WHEN** one of the two runtime jobs fails, is cancelled or does not run
- **THEN** the job `runtime-contract` is red
- Test: `TestContractJobNeedsEveryRuntime` (reads the workflow); CI job `runtime-contract`

#### Scenario: The report is readable
- **WHEN** the job has ended, green or red
- **THEN** its summary shows a table of all results with the details named above
- Test: `TestContractReport` (sub-case `table`); CI job `runtime-contract`

### Requirement: Test setup that does the product's work is known and justified
A test or test helper that sets up by hand what CCattler sets up for its containers (loopback up, hairpin mode) SHALL be in an inventory with its reason and with the test that checks the product's own way. The inventory SHALL match
the code in both directions.

#### Scenario: A new fixture sets loopback up
- **GIVEN** a test function that sets `lo` up, as one command line or as separate arguments, and is not in the inventory
- **WHEN** the normal tests run
- **THEN** they fail and name the function and what it sets up
- Test: `TestFixturesDoNotRepairTheProduct` (sub-cases `command line`, `separate arguments`)

#### Scenario: An entry is out of date
- **GIVEN** an entry whose function no longer does this, or whose named test does not exist
- **WHEN** the normal tests run
- **THEN** they fail and name the entry
- Test: `TestFixturesDoNotRepairTheProduct` (sub-case `stale entry`)

#### Scenario: Reading is not setting up
- **GIVEN** a test that only reads the state of `lo`
- **WHEN** the normal tests run
- **THEN** it needs no entry
- Test: `TestFixturesDoNotRepairTheProduct` (sub-case `reads only`)

### Requirement: Skipped tests are visible
The `test` job SHALL list in its summary every test it skipped, with the reason. The tests named by the requirements "A container can reach itself" and "An instance gets an answer from its own service address" SHALL also run in the
job `runtime-contract`, where a skip is a failure.

#### Scenario: A skipped test in the normal job
- **WHEN** the `test` job skips a test
- **THEN** its summary names the package, the test and the reason, and the job's result does not change
- Test: `TestSkipListReadsTheTestOutput`; CI job `test`

#### Scenario: A required test skips
- **GIVEN** the job `runtime-contract`
- **WHEN** one of the named tests skips or does not run
- **THEN** the job fails and names the test
- Test: `TestSkipListReadsTheTestOutput` (sub-case `required test skipped`)

### Requirement: Every nerdctl that the project installs is supported
Each place in the project that installs nerdctl SHALL install a version that CCattler accepts, and the same one that the job `runtime-contract` proves. The Lima setup SHALL check the installed version and stop with a clear message when it
is too old.

#### Scenario: A place installs another version
- **WHEN** the version in the Lima setup or in the workflow is below CCattler's minimum, or the two differ
- **THEN** the normal tests fail and name the file and both versions
- Test: `TestInstalledNerdctlIsSupported`

#### Scenario: An old nerdctl is already there
- **GIVEN** a Lima machine on which an earlier run of the setup installed 2.0.3
- **WHEN** the setup runs again
- **THEN** the new version is installed, and the version check after it passes
- Check: the setup's tasks run twice on a test VM by hand, first with the old version (recorded in tasks.md)
