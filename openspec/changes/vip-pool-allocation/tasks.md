# Tasks

## 1. Tests first
- [ ] 1.1 Write the tests the spec names; record each failing on the old code (or say why it guards old behaviour)

## 2. Implementation
- [ ] 2.1 Pool type and bounded allocation (D1-D3), `determineNextVIPFourthOctet` removed
- [ ] 2.2 `cca server` and `cca init` refuse an unusable `--vip-cidr`
- [ ] 2.3 Reason fact, attribution, status API, `cca get networking` (D4)
- [ ] 2.4 Impossible stored values (D5)
- [ ] 2.5 Check of the fences between two leaders, recorded here
- [ ] 2.6 Graphs, `design/networking.md`, `design/etcd-schema.md`, `website/` (networking, troubleshooting, upgrading)

## 3. Verification
- [ ] 3.1 Lint, unit tests with `-race`, integration package
- [ ] 3.2 Main-session check of code against every requirement
- [ ] 3.3 cca-iso with a small pool: full, release, reuse; existing addresses unchanged
- [ ] 3.4 Independent review (correctness, patterns with data structures, security)
- [ ] 3.5 Full Deploy Testbed run (user)
