// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// compileServiceWithName compiles one service whose name is set on the parsed
// declaration, so names the parser cannot read (a space, a dot) reach Compile.
func compileServiceWithName(t *testing.T, serviceName string) ([]Fact, error) {
	t.Helper()
	parsedFile, parseError := Parse("service placeholder {\n  image nginx:1.28\n  instances 1\n}\n")
	if parseError != nil {
		t.Fatalf("parse: %v", parseError)
	}
	parsedFile.Services[0].Name = serviceName
	return Compile(parsedFile)
}

// TestCompileRefusesNestedServiceNames: spec service-naming, "Valid names",
// "Nested name" and "Name that is not a DNS label" (M230 D3'). A refused
// name compiles to no facts; a nested one is refused with the owner hint.
func TestCompileRefusesNestedServiceNames(t *testing.T) {
	for _, validName := range []string{"checkout", "web", "payments-api", "image"} {
		if _, compileError := compileServiceWithName(t, validName); compileError != nil {
			t.Errorf("valid name %q refused: %v", validName, compileError)
		}
	}
	refusedNames := map[string]bool{ // name → the error must suggest owner
		"payments/checkout": true, "web/image": true, "payments/checkout/api": true,
		// the cases of the replaced TestCompileRefusesServiceNamesWithFieldRoots (2026-12-02)
		"frontend/web": true, "payments/cpu": true, "web/instances": true, "payments/checkout/image": true,
		"payments/port": true, "payments/check.out": true, "Payments/checkout": true, "payments/check_out": true,
		"payments/allow/t1": true, "web/uses": true,
		"check.out": false, "Checkout": false, "check_out": false, "check out": false, strings.Repeat("c", 64): false,
	}
	for refusedName, suggestsOwner := range refusedNames {
		compiledFacts, compileError := compileServiceWithName(t, refusedName)
		if compileError == nil || len(compiledFacts) != 0 {
			t.Errorf("name %q compiled to %d facts (error %v), want a refusal and no facts", refusedName, len(compiledFacts), compileError)
			continue
		}
		if !strings.Contains(compileError.Error(), refusedName) {
			t.Errorf("error for %q does not name it: %v", refusedName, compileError)
		}
		if suggestsOwner && !strings.Contains(compileError.Error(), "owner") {
			t.Errorf("error for %q does not suggest owner: %v", refusedName, compileError)
		}
	}
}

// TestCompileWritesOwnerOnlyWhenGiven: spec service-ownership, "Explicit
// owner" and "Omitted owner" (M230 D11). checkout with owner payments gets the
// owner fact payments; web without owner gets none. The service fact compiler
// is also given a stored-style nested name, which must not yield an owner.
func TestCompileWritesOwnerOnlyWhenGiven(t *testing.T) {
	parsedFile, parseError := Parse("service checkout {\n  image nginx:1.28\n  owner payments\n}\nservice web {\n  image nginx:1.28\n}\n")
	if parseError != nil {
		t.Fatal(parseError)
	}
	compiledFacts, compileError := Compile(parsedFile)
	if compileError != nil {
		t.Fatal(compileError)
	}
	ownerFacts := make(map[string]string)
	for _, compiledFact := range compiledFacts {
		if strings.HasSuffix(compiledFact.Key, "/owner") {
			ownerFacts[compiledFact.Key] = compiledFact.Value
		}
	}
	if len(ownerFacts) != 1 || ownerFacts[types.KeyDesiredServiceOwner("checkout")] != "payments" {
		t.Errorf("owner facts %v, want only %s = payments", ownerFacts, types.KeyDesiredServiceOwner("checkout"))
	}
	for _, identityFact := range compileServiceIdentityFacts(ServiceDecl{Name: "payments/db", Image: "nginx:1.28", Instances: 1}) {
		if strings.HasSuffix(identityFact.Key, "/owner") {
			t.Errorf("a service without owner got %s = %q from its name", identityFact.Key, identityFact.Value)
		}
	}
}

// TestCompileRefusesNestedServiceReferences: spec service-naming, "Nested
// references" (M230 D13). A network rule naming a service with "/" can never
// match one, so compile refuses it naming the reference and writes nothing.
// export and uses have no DSL syntax (see tasks.md 7.1).
func TestCompileRefusesNestedServiceReferences(t *testing.T) {
	servicesText := "service checkout {\n  image nginx:1.28\n}\nservice web {\n  image nginx:1.28\n}\n"
	refusedReferenceByRule := map[string]string{
		"allow frontend/web -> checkout port 443": "frontend/web",
		"deny web -> payments/database":           "payments/database",
	}
	for networkRule, refusedReference := range refusedReferenceByRule {
		parsedFile, parseError := Parse(servicesText + "network {\n  " + networkRule + "\n}\n")
		if parseError != nil {
			t.Fatalf("parse of %q: %v", networkRule, parseError)
		}
		compiledFacts, compileError := Compile(parsedFile)
		if compileError == nil || len(compiledFacts) != 0 || !strings.Contains(compileError.Error(), refusedReference) {
			t.Errorf("rule %q: %d facts, error %v; want a refusal naming %s and no facts", networkRule, len(compiledFacts), compileError, refusedReference)
		}
		if !slices.ContainsFunc(Lint(parsedFile), func(diagnostic LintDiagnostic) bool {
			return diagnostic.Severity == "error" && strings.Contains(diagnostic.Message, refusedReference)
		}) {
			t.Errorf("rule %q: cca lint reports no error naming %s", networkRule, refusedReference)
		}
	}
	parsedFile, parseError := Parse(servicesText + "network {\n  allow web -> checkout port 443\n  deny any -> checkout\n}\n")
	if parseError != nil {
		t.Fatal(parseError)
	}
	if _, compileError := Compile(parsedFile); compileError != nil {
		t.Errorf("flat and wildcard references refused: %v", compileError)
	}
}
