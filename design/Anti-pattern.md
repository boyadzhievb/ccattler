# CCattler Anti-Pattern Rules

Enforced from Phase 50. Violations are caught in code review (the `code-reviewer` and `code-quality` agents). CI
linting does not check these rules yet; that is M259.

## No Dead Code

Every exported type, function, and constant must have a production caller. Test-only helpers live in `_test.go` files. Unreferenced code is deleted, not commented out.

**Exception: tagged test-harness packages** (M304 D3, approved by the user 2026-12-10). A `_test.go` file cannot be
imported from another package, so a test harness that several packages need (today `store/etcdtest`, the etcd
harness) may be an importable package without a production caller, only when all four conditions hold:
- every source file in the package carries the `etcd_integration` build constraint (or another test-only tag);
- only test files import the package;
- ordinary production builds exclude it (`go build ./...` and the release builds never compile it);
- the tagged CI job exercises it (`test.yml` `test` job runs `-tags etcd_integration`).

**Exception: untagged test-support packages** (M326, approved by the user 2026-12-17). A test-support package whose
importers must stay in the ordinary `go test ./...` run cannot carry a build tag: the tag would pass to its importers
and drop their tests from that run (`types/volumetest` is imported by `agent/agent_test.go`). It may be untagged only
when all three conditions hold:
- only `_test.go` files import it, and no production Go file does;
- no release executable's dependency graph contains it (`go build ./...` compiling the package alone does not count);
- an automated test in the plain `go test ./...` tier enforces both: `TestNoProductionFileImportsVolumetest` and
  `TestNoReleaseExecutableDependsOnVolumetest` (types/volumetest/volumetest_guard_test.go). The second reads the
  `go build` targets and tags of `.github/workflows/release.yml` and fails when a line cannot be parsed or none is found.

Packages under this exception today: `types/volumetest` and `runtime/egresstest` (M376), both in that guard. A new one is added here and to that guard, or it is tagged.

The patterns review checks each condition for any such package.

## No Magic Numbers

Timeouts, thresholds, intervals, and retry counts must be package-level named constants. Raw numeric literals in logic are forbidden.

```go
// BAD
if elapsed > 30*time.Second {

// GOOD
const nodeLeaseTimeout = 30 * time.Second
if elapsed > nodeLeaseTimeout {
```

## Function Length Limit: 80 Lines

Break long functions into sub-functions with descriptive names. Test functions are exempt.

## No Copy-Paste Duplication

Same pattern appearing 3+ places must become a shared helper. Near-duplicate blocks longer than 10 lines must be refactored.

## Typed Enums Over Raw Strings

Instance states, node states, probe types, rollout phases — all use typed string constants, never raw string literals.

```go
// BAD
if state == "running" {

// GOOD
if state == InstanceStateRunning {
```

## Every Exported Type Must Be Wired

Show where each exported type is instantiated in production. Orphan types that exist "for future use" are deleted.

## Integration Test Assertions Must Be Inside `waitFor`

Never assert async facts bare after a `waitFor` that checked a different fact. Every assertion on asynchronous state belongs inside its own `waitFor` block.

```go
// BAD — fact B may not exist yet when fact A settles
waitFor(func() bool { return store.Get("factA") == "ready" })
assert(store.Get("factB") == "done")

// GOOD
waitFor(func() bool { return store.Get("factB") == "done" })
```

## Fact-Based Architecture Anti-Patterns

These patterns violate CCattler's core architectural rules:

### No Imperative Commands in the Store

Store facts, not commands. `desired(instance, running)` not `start(instance)`. A fact describes what the world should look like. A command describes what to do — and commands are not idempotent.

### No Cross-Component Assumptions

No component may assume another performed an action. React to state only. If the scheduler hasn't placed an instance yet, the agent waits — it doesn't call the scheduler.

### No Mixed Desired/Observed Writes

Controllers that read `desired/` must never write to `desired/` (except rollout controller's documented image rollback). Desired state comes from users and policy; observed state comes from agents; derived state comes from controllers.

### No Lock-and-Hold Concurrency

Use optimistic concurrency via CAS transactions. Never hold a lock across a reconciliation cycle.

### No Non-Deterministic Reconciliation

Controllers must produce the same output for the same input. Sort map keys before processing. Use deterministic tie-breaking in placement decisions.

## References for the patterns review

Every milestone gets a patterns, anti-patterns and data-structures review (CLAUDE.md, Independent Review) against
this document and these references (added 2026-11-23):

- **Anti-patterns:** [Antipatterns to avoid in code](https://www.freecodecamp.org/news/antipatterns-to-avoid-in-code/):
  Spaghetti Code, Golden Hammer, Boat Anchor, Dead Code, Proliferation of Code (middlemen that only forward), God
  Object (fix with single responsibility and interface segregation).
- **Design patterns:** [Design Patterns for Humans](https://github.com/nilbuild/design-patterns-for-humans), the 23
  GoF patterns. Use one where it fits Go (interfaces, function values, composition); never force one. In CCattler:
  store watch = Observer, runtime backends = Strategy/Adapter, package-level mutable state = Singleton (keep it small
  and testable). The Command pattern conflicts with "store facts, not commands".
- **Data structures and algorithms:** [Data-Structures-and-Algorithms](https://github.com/thepranaygupta/Data-Structures-and-Algorithms)
  as a checklist: heaps (use the heap order, not its backing array), hash maps (struct keys over joined strings),
  sorting and selection (Kth largest instead of a full sort when only one element is needed), sliding windows
  (sample by time, not by call), topological sort (deterministic order), prefix search (trie / prefix scan).
  Optimize only with a benchmark (CLAUDE.md, Performance Optimization Principle).
