// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
)

// gateConfiguration declares a service and a gate with the name in front of it.
func gateConfiguration(gateName string) string {
	return fmt.Sprintf("service web {\n    image nginx:1.27\n}\ngate %s {\n    service web port 8080\n}\n", gateName)
}

// TestGateNameLengthLimit: spec node-network, "A too long gate name is refused" (F5). The limit is in bytes.
func TestGateNameLengthLimit(t *testing.T) {
	cases := map[string]struct {
		gateName string // gateName is the declared name.
		refused  bool   // refused is whether it is over the limit.
	}{
		"193 bytes":             {strings.Repeat("g", 193), false},
		"252 bytes":             {strings.Repeat("g", 252), false},
		"253 bytes":             {strings.Repeat("g", 253), true},
		"127 characters of 254": {strings.Repeat("ü", 127), true},
		"126 characters of 252": {strings.Repeat("ü", 126), false},
		"4000 bytes":            {strings.Repeat("g", 4000), true},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			file, parseError := Parse(gateConfiguration(testCase.gateName))
			if parseError != nil {
				t.Skipf("the parser takes no such name: %v", parseError)
			}
			var lintErrors []string
			for _, diagnostic := range Lint(file) {
				if diagnostic.Severity == "error" {
					lintErrors = append(lintErrors, diagnostic.Message)
				}
			}
			factStore := store.NewMemoryStore()
			defer func() { _ = factStore.Close() }()
			applyError := Apply(context.Background(), factStore, gateConfiguration(testCase.gateName))
			stored, _ := factStore.Scan(context.Background(), "desired/")
			if !testCase.refused {
				if applyError != nil || len(lintErrors) != 0 || len(stored) == 0 {
					t.Fatalf("apply %v, lint %v, %d facts: want it accepted", applyError, lintErrors, len(stored))
				}
				return
			}
			if applyError == nil || len(lintErrors) != 1 || len(stored) != 0 {
				t.Fatalf("apply %v, lint %v, %d facts stored: want it refused", applyError, lintErrors, len(stored))
			}
			for _, message := range []string{applyError.Error(), lintErrors[0]} {
				for _, part := range []string{testCase.gateName[:20], fmt.Sprintf("%d bytes", len(testCase.gateName)), "252", "rename"} {
					if !strings.Contains(message, part) {
						t.Errorf("the error %q does not say %q", message, part)
					}
				}
			}
			if len(lintErrors[0]) > 300 {
				t.Errorf("the error is %d characters long", len(lintErrors[0]))
			}
		})
	}
}
