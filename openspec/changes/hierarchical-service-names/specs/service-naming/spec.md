# Spec Delta

## Purpose

Defines which service names are valid, how a service fact key is split into its service name and field, what declares a service, and how names stored before the naming rule are reported and protected, so that one fact key always belongs to exactly one service.

## ADDED Requirements

### Requirement: A service name is one DNS label
A service name SHALL be exactly one DNS label: lowercase letters, digits and `-`, starting and ending with a letter
or digit, at most 63 characters. A name with `/` SHALL be refused, and the error SHALL name the service and suggest
a flat name with `owner` instead. A flat name equal to a field root (`image`, `port`) stays valid.

#### Scenario: Valid names
- **WHEN** a configuration declares `checkout`, `web`, `payments-api` and a flat `image`
- **THEN** it compiles and applies
- Test: `types/TestValidateServiceNameIsOneLabel`, `lang/TestCompileRefusesNestedServiceNames`

#### Scenario: Nested name
- **WHEN** a configuration declares `payments/checkout`, `web/image` or `payments/checkout/api`
- **THEN** compile fails naming the service and suggesting `owner`, and no fact is written
- Test: `lang/TestCompileRefusesNestedServiceNames`, `api/TestApplyRefusesServiceNameWithFieldRoot`

#### Scenario: Name that is not a DNS label
- **WHEN** a configuration declares `"check.out"`, `"Checkout"`, `"check_out"`, `"check out"` or a 64-character name
- **THEN** compile fails naming the service, and no fact is written
- Test: `types/TestValidateServiceNameIsOneLabel`, `lang/TestCompileRefusesNestedServiceNames`

### Requirement: Every write path and reference checks the name
Every path that creates or changes a service SHALL apply the same name rule: configuration apply through the API
(policy gate and direct), `cca apply --simulate`, `cca lint`, and the scale API. A service reference that breaks the
rule (network `allow` and `deny` rules, `export`, `uses`) SHALL be refused at compile, since it can never match a
service.

#### Scenario: Lint and simulate
- **WHEN** `cca lint` or `cca apply --simulate` gets a configuration declaring `payments/checkout` or `web/image`
- **THEN** both exit non-zero naming the service
- Test: `cmd/cca/TestLintAndSimulateRefuseServiceNameWithFieldRoot`

#### Scenario: Scale API
- **WHEN** a principal scales a name with `/`
- **THEN** the server answers 400 and writes nothing
- Test: `api/TestScaleRefusesServiceNameWithFieldRoot`

#### Scenario: Nested references
- **WHEN** a configuration holds `allow frontend/web -> checkout port 443`, `deny web -> payments/database`,
  `export platform/dns { allow frontend }` or `uses platform/dns`
- **THEN** compile fails naming the reference, and no fact is written
- Test: `lang/TestCompileRefusesNestedServiceReferences`

### Requirement: One fact key belongs to one service
Every reader SHALL split a service-keyed fact the same way, through one shared function: after the prefix, the first
segment belongs to the name, and the first later field root starts the field (none: the declaration marker). Keys
with a fixed number of segments after the name SHALL be split from the end. So a name with `/` stored by an earlier
release is never read as fields of another service.

#### Scenario: Flat name and nested field
- **WHEN** the keys `desired/service/checkout/image`, `desired/service/checkout/config/env/image`,
  `effective/service/checkout/resources/cpu` and `desired/service/checkout` are split
- **THEN** each belongs to service `checkout`, with fields `image`, `config/env/image`, `resources/cpu` and none
- Test: `types/TestSplitServiceFactKeyRoundTrip`

#### Scenario: A stored nested name is never read as its parent's fields
- **GIVEN** a declared service `payments` and the facts of a stored `payments/checkout` (marker, image, count,
  config, exposed port), written by an earlier release
- **WHEN** the controllers reconcile and the agent and the status API read `payments`
- **THEN** `payments`' spec, config hash, effective count, VIP and every controller change for it are the same as
  on a store without the `payments/checkout` facts
- Test: `controllers/TestStoredNestedServiceLeavesParentUnchanged`, `types/TestServiceFromFactsIgnoresStoredNestedService`, `agent/TestServiceConfigHashIgnoresStoredNestedService`, `controllers/TestServiceKeyReadersAgreeOnOverlappingNames`, `controllers/TestNetworkControllerAssignsVIPToNestedService`

#### Scenario: Endpoint and VIP keys of a stored nested name
- **WHEN** `endpoint/service/payments/checkout/payments-checkout-1/8080` and `network/vip/service/payments/checkout/port` are split
- **THEN** both belong to `payments/checkout` (instance `payments-checkout-1`, port 8080; the VIP port key)
- Test: `types/TestSplitServiceKeyFromEndRoundTrip`

#### Scenario: A new key without a registered root
- **WHEN** a service key constructor is added whose first field segment is not a registered field root
- **THEN** the build's tests fail naming the constructor
- Test: `types/TestEveryServiceKeyConstructorUsesARegisteredRoot`

### Requirement: Only a marker declares a service
A service SHALL count as declared only when its declaration marker `desired/service/{name}` exists with an empty value. Another service's field fact at the same path SHALL NOT declare it.

#### Scenario: A field fact is not a declaration
- **GIVEN** `desired/service/web` (marker) and `desired/service/web/image = "nginx:1.28"`, and an intent for `web/image`
- **WHEN** the controllers reconcile
- **THEN** `web/image` is treated as undeclared, and `web` keeps its image and count
- Test: `controllers/TestIntentResolverMarkerMustBeEmptyValued`

### Requirement: Stored invalid names are reported, not reinterpreted
`cca server` SHALL report at startup every stored service name that breaks the rule, and keep running. When its keys
collide with another service's, the report SHALL name the shared key and the possibly damaged service, and an apply
writing that key SHALL be refused. Nothing SHALL delete, rename, stop or reinterpret a stored service or move its
facts to another service.

#### Scenario: Startup report for a colliding name, either declaration order
- **GIVEN** a store where `web` and `web/image` were written in either order (with whichever value of `desired/service/web/image` that order left)
- **WHEN** `cca server` starts
- **THEN** its log names `web/image`, the key `desired/service/web/image` and the possibly damaged service `web`, and the server continues
- Test: `cmd/cca/TestServerReportsStoredInvalidServiceNames`, `types/TestFindStoredServiceNameCollisions`

#### Scenario: A shared key whose owner cannot be reconstructed
- **GIVEN** a store where `payments` and `payments/image` were written in either order, so
  `desired/service/payments/image` holds either `payments`' image or `payments/image`'s empty marker
- **WHEN** `cca server` starts and the controllers reconcile
- **THEN** the log names `payments/image`, the shared key and `payments`, and says the key's original owner cannot be
  determined; the key keeps its value and is read only as `payments`' image; no fact is moved or rewritten
- Test: `cmd/cca/TestServerReportsStoredInvalidServiceNames`, `controllers/TestStoredAmbiguousNameKeepsSharedKey`

#### Scenario: Startup report for a nested name that collides with nothing
- **GIVEN** a store with `payments` and `payments/checkout`
- **WHEN** `cca server` starts
- **THEN** its log names `payments/checkout` as no longer valid, with no shared key, and the server continues
- Test: `cmd/cca/TestServerReportsStoredInvalidServiceNames`, `types/TestFindStoredServiceNameCollisions`

#### Scenario: Apply over a stored collision
- **GIVEN** a stored invalid service `web/image`
- **WHEN** a configuration declaring `web` with an image is applied
- **THEN** the apply is refused naming `web/image` and the key `desired/service/web/image`, and no fact changes
- Test: `api/TestApplyRefusedOverStoredNameCollision`

#### Scenario: Apply next to a stored nested name
- **GIVEN** a stored `payments/checkout` whose keys collide with nothing
- **WHEN** a configuration declaring `payments` is applied
- **THEN** the apply succeeds, and every `payments/checkout` fact keeps its value
- Test: `api/TestApplyNotRefusedNextToStoredNestedName`

#### Scenario: A stored nested service keeps its counts
- **GIVEN** a stored `payments/checkout` with `intent/user/service/payments/checkout/instances = 3`, next to `payments` with 2
- **WHEN** the controllers reconcile
- **THEN** `effective/service/payments/checkout/instances` is 3 and `payments` keeps 2; neither is stopped
- Test: `controllers/TestIntentResolverHierarchicalServiceCounts`
