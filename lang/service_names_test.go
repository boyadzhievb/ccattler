// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"fmt"
	"strings"
	"testing"
)

// compileServiceNamed parses and compiles one service with the given name and
// returns the compile error; a parse error fails the test.
func compileServiceNamed(t *testing.T, serviceName string) error {
	t.Helper()
	parsedFile, parseError := Parse(fmt.Sprintf("service %s {\n  image nginx:1.28\n  instances 1\n}\n", serviceName))
	if parseError != nil {
		t.Fatalf("parse of service %s: %v", serviceName, parseError)
	}
	_, compileError := Compile(parsedFile)
	return compileError
}

// TestCompileRefusesServiceNamesWithFieldRoots: spec service-naming, "Valid
// hierarchical names", "Name with a reserved segment" and "Name segment that
// is not a DNS label" (M230). The error must name the service and the
// offending segment. A service declaration takes bare identifiers only, so a
// segment with a space is covered by types/TestValidateServiceNameFieldRoots.
func TestCompileRefusesServiceNamesWithFieldRoots(t *testing.T) {
	for _, validName := range []string{"web", "payments/checkout", "frontend/web", "payments/checkout/api", "payments/cpu", "image"} {
		if compileError := compileServiceNamed(t, validName); compileError != nil {
			t.Errorf("valid name %q refused: %v", validName, compileError)
		}
	}
	offendingSegmentByRefusedName := map[string]string{
		"web/image": "image", "web/instances": "instances", "payments/checkout/image": "image", "payments/port": "port",
		"payments/check.out": "check.out", "Payments/checkout": "Payments", "payments/check_out": "check_out",
		"payments/allow/t1": "allow", "web/uses": "uses",
	}
	for refusedName, offendingSegment := range offendingSegmentByRefusedName {
		compileError := compileServiceNamed(t, refusedName)
		if compileError == nil {
			t.Errorf("name %s (segment %q) compiled", refusedName, offendingSegment)
			continue
		}
		if errorText := compileError.Error(); !strings.Contains(errorText, refusedName) || !strings.Contains(errorText, offendingSegment) {
			t.Errorf("error for %s does not name it and %q: %v", refusedName, offendingSegment, compileError)
		}
	}
}
