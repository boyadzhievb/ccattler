// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// PolicyGate implements the admission pipeline that every change must pass
// through before being committed to the fact store:
//
//	APPLY → syntax validation → schema validation → RBAC/ABAC →
//	quota check → security policy → mutation → commit
type PolicyGate struct {
	factStore      store.StateStore
	registry       *TenantRegistry
	quotaAdmission *QuotaAdmission
	authorizer     security.Authorizer
	auditLog       security.AuditLogger
}

// NewPolicyGate creates a policy gate backed by the given components.
func NewPolicyGate(
	factStore store.StateStore,
	registry *TenantRegistry,
	quotaAdmission *QuotaAdmission,
	authorizer security.Authorizer,
	auditLog security.AuditLogger,
) *PolicyGate {
	return &PolicyGate{
		factStore:      factStore,
		registry:       registry,
		quotaAdmission: quotaAdmission,
		authorizer:     authorizer,
		auditLog:       auditLog,
	}
}

// GateResult contains the outcome of a policy gate evaluation.
type GateResult struct {
	Allowed  bool            // whether the change passed all gates
	Stage    PolicyGateStage // the gate stage that produced this result
	Reason   string          // human-readable explanation
	Facts    []lang.Fact     // compiled facts ready for commit (if allowed)
	File     *lang.File      // parsed configuration, for pruning removed gate settings at commit (if allowed)
	Duration time.Duration   // total pipeline evaluation time
}

// Evaluate runs the full admission pipeline on a DSL input string submitted
// by the given principal. Returns the result and any compiled facts.
// providedFiles holds the client-sent contents of referenced files (nil: none).
func (gate *PolicyGate) Evaluate(ctx context.Context, principal, dslInput string, providedFiles map[string]string) (*GateResult, error) {
	startTime := time.Now()

	// Stage 1: Syntax validation.
	file, err := lang.Parse(dslInput)
	if err != nil {
		gate.logAudit(principal, "apply", "dsl", "DENY", PolicyGateStageSyntax)
		return &GateResult{
			Allowed:  false,
			Stage:    PolicyGateStageSyntax,
			Reason:   fmt.Sprintf("syntax error: %v", err),
			Duration: time.Since(startTime),
		}, nil
	}

	// Stage 2: Schema validation (compile AST to facts). Referenced files
	// (gate tls cert, config "from") are read only from what the client sent;
	// a path it did not send, or any tls key file, is a schema error: the
	// server never reads the client's paths (Flow 28).
	file.ProvidedFiles = lang.NonNilProvidedFiles(providedFiles)
	err = lang.ValidateNoLocalFileReferences(file)
	var facts []lang.Fact
	if err == nil {
		facts, err = lang.Compile(file)
	}
	if err != nil {
		gate.logAudit(principal, "apply", "dsl", "DENY", PolicyGateStageSchema)
		return &GateResult{
			Allowed:  false,
			Stage:    PolicyGateStageSchema,
			Reason:   fmt.Sprintf("schema error: %v", err),
			Duration: time.Since(startTime),
		}, nil
	}

	// Stage 3: Authorization (RBAC/ABAC check on each fact key).
	if denial := gate.evaluateAuthorizationGate(principal, facts, startTime); denial != nil {
		return denial, nil
	}

	// Stage 4: Quota check (for services, check instance quotas).
	if denial := gate.evaluateQuotaGate(ctx, principal, file, facts, startTime); denial != nil {
		return denial, nil
	}

	// Stage 5: Security policy (tenant state check).
	if denial := gate.evaluateSecurityPolicyGate(ctx, principal, file, facts, startTime); denial != nil {
		return denial, nil
	}

	// Stage 6: Mutation (no-op for now — facts pass through unchanged).

	// Stage 7: Commit.
	gate.logAudit(principal, "apply", "dsl", "ALLOW", PolicyGateStageCommit)
	return &GateResult{
		Allowed:  true,
		Stage:    PolicyGateStageCommit,
		Reason:   "all gates passed",
		Facts:    facts,
		File:     file,
		Duration: time.Since(startTime),
	}, nil
}

// evaluateAuthorizationGate checks RBAC/ABAC authorization for each compiled
// fact key. Returns a denial GateResult if any fact is not writable by the
// principal, or nil if all facts pass authorization.
func (gate *PolicyGate) evaluateAuthorizationGate(principal string, facts []lang.Fact, startTime time.Time) *GateResult {
	if gate.authorizer == nil {
		return nil
	}
	for _, fact := range facts {
		if err := gate.authorizer.Authorize(principal, security.PermissionWrite, fact.Key); err != nil {
			gate.logAudit(principal, "apply", fact.Key, "DENY", PolicyGateStageAuthorization)
			return &GateResult{
				Allowed:  false,
				Stage:    PolicyGateStageAuthorization,
				Reason:   fmt.Sprintf("not authorized to write %q: %v", fact.Key, err),
				Facts:    facts,
				Duration: time.Since(startTime),
			}
		}
	}
	return nil
}

// evaluateQuotaGate checks instance quota admission for each service declared
// in the DSL input, against the tenant its configuration names as owner (the
// owner fact the apply writes; none is platform scope, no quota, D11). Returns
// a denial GateResult if a service exceeds its quota or the usage cannot be
// read (fail closed), or nil if all services pass.
func (gate *PolicyGate) evaluateQuotaGate(ctx context.Context, principal string, file *lang.File, facts []lang.Fact, startTime time.Time) *GateResult {
	if gate.quotaAdmission == nil {
		return nil
	}
	for _, serviceDecl := range file.Services {
		if serviceDecl.Instances > 0 {
			result, err := gate.quotaAdmission.CheckInstanceAdmission(ctx, serviceDecl.Owner, serviceDecl.Instances)
			if err != nil {
				result = &AdmissionResult{Allowed: false, Reason: fmt.Sprintf("quota of service %q not checked: %v", serviceDecl.Name, err)}
			}
			if !result.Allowed {
				gate.logAudit(principal, "apply", types.AuditServiceTarget(serviceDecl.Name), "DENY", PolicyGateStageQuota)
				return &GateResult{
					Allowed:  false,
					Stage:    PolicyGateStageQuota,
					Reason:   result.Reason,
					Facts:    facts,
					Duration: time.Since(startTime),
				}
			}
		}
	}
	return nil
}

// evaluateSecurityPolicyGate checks tenant-level security policies. Specifically,
// it rejects changes to services owned by tenants that are being deleted. Returns
// a denial GateResult if any service belongs to a deleting tenant, or nil if all
// services pass.
func (gate *PolicyGate) evaluateSecurityPolicyGate(ctx context.Context, principal string, file *lang.File, facts []lang.Fact, startTime time.Time) *GateResult {
	for _, serviceDecl := range file.Services {
		tenantName := serviceDecl.Owner // declared owner only: no owner is platform scope (D11)
		if tenantName != "" {
			if state, err := gate.getTenantState(ctx, tenantName); err == nil && state == TenantDeleting {
				gate.logAudit(principal, "apply", types.AuditServiceTarget(serviceDecl.Name), "DENY", PolicyGateStageSecurity)
				return &GateResult{
					Allowed:  false,
					Stage:    PolicyGateStageSecurity,
					Reason:   fmt.Sprintf("tenant %q is being deleted", tenantName),
					Facts:    facts,
					Duration: time.Since(startTime),
				}
			}
		}
	}
	return nil
}

// AdmissionCheck inspects the compiled facts of an allowed change right
// before commit; an error refuses the change and nothing is written. The
// API uses it for checks that need the request (the M217 instance limit).
type AdmissionCheck func(facts []lang.Fact) error

// PolicyGateStage names the policy gate stage that produced a GateResult; it
// is also the audit entry's policy.
type PolicyGateStage string

// Policy gate stages, in pipeline order.
const (
	PolicyGateStageSyntax        PolicyGateStage = "syntax"        // the configuration does not parse
	PolicyGateStageSchema        PolicyGateStage = "schema"        // the configuration does not compile
	PolicyGateStageAuthorization PolicyGateStage = "authorization" // the principal may not write a fact
	PolicyGateStageQuota         PolicyGateStage = "quota"         // a tenant's instance quota is exceeded
	PolicyGateStageSecurity      PolicyGateStage = "security"      // the owning tenant is being deleted
	PolicyGateStageAdmission     PolicyGateStage = "admission"     // an AdmissionCheck refused the change
	PolicyGateStageCommit        PolicyGateStage = "commit"        // every stage passed
)

// EvaluateAndCommit runs the pipeline, then every admissionCheck, and commits
// facts to the store if all pass. providedFiles holds the contents of files
// the configuration references, as sent by cca apply; the gate never reads
// the server's disk.
func (gate *PolicyGate) EvaluateAndCommit(ctx context.Context, principal, dslInput string, providedFiles map[string]string, admissionChecks ...AdmissionCheck) (*GateResult, error) {
	result, err := gate.Evaluate(ctx, principal, dslInput, providedFiles)
	if err != nil {
		return nil, err
	}

	if !result.Allowed {
		return result, nil
	}
	for _, admissionCheck := range admissionChecks {
		if checkError := admissionCheck(result.Facts); checkError != nil {
			gate.logAudit(principal, "apply", "dsl", "DENY", PolicyGateStageAdmission)
			return &GateResult{Allowed: false, Stage: PolicyGateStageAdmission, Reason: checkError.Error(), Facts: result.Facts, Duration: result.Duration}, nil
		}
	}

	err = lang.WriteCompiledFacts(ctx, gate.factStore, result.File, result.Facts, gate.removalAuthorizer(principal))
	if errors.Is(err, lang.ErrRemovalNotAuthorized) {
		gate.logAudit(principal, "apply", "dsl", "DENY", PolicyGateStageAuthorization)
		return &GateResult{Allowed: false, Stage: PolicyGateStageAuthorization, Reason: err.Error(), Facts: result.Facts, Duration: result.Duration}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return result, nil
}

// removalAuthorizer checks each fact the commit would delete (a declared
// gate's removed settings) with the same authorizer as writes; nil when the
// gate has no authorizer, like evaluateAuthorizationGate.
func (gate *PolicyGate) removalAuthorizer(principal string) lang.RemovalAuthorizer {
	if gate.authorizer == nil {
		return nil
	}
	return func(factKey string) error {
		return gate.authorizer.Authorize(principal, security.PermissionWrite, factKey)
	}
}

// getTenantState reads the tenant lifecycle state from the store.
func (gate *PolicyGate) getTenantState(ctx context.Context, tenantName string) (TenantState, error) {
	fact, err := gate.factStore.Get(ctx, types.KeyDesiredTenantState(tenantName))
	if err != nil {
		return "", err
	}
	return TenantState(fact.Value), nil
}

// logAudit records a policy gate decision in the audit log.
func (gate *PolicyGate) logAudit(principal, action, target, decision string, stage PolicyGateStage) {
	if gate.auditLog == nil {
		return
	}
	gate.auditLog.Log(security.AuditEntry{
		Principal: principal,
		Action:    action,
		Target:    target,
		Decision:  decision,
		Policy:    string(stage),
	})
}
