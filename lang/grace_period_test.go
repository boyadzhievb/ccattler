// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"strings"
	"testing"
)

// TestCompileRefusesAnInvalidTerminationGracePeriod: a negative or unreadable period is refused, naming the
// service and the value.
func TestCompileRefusesAnInvalidTerminationGracePeriod(t *testing.T) {
	for _, testCase := range []struct {
		value   string // value is what the configuration declares.
		refused bool   // refused is whether the configuration is refused.
	}{
		{value: `"-5s"`, refused: true}, {value: `"-1ns"`, refused: true}, {value: `"soon"`, refused: true},
		{value: "30", refused: true}, {value: "600s"}, {value: `"0s"`},
		{value: "24h"}, {value: `"24h0m1s"`, refused: true}, {value: `"1000h"`, refused: true},
	} {
		t.Run(testCase.value, func(t *testing.T) {
			file, parseError := Parse("service db {\n image postgres\n termination_grace_period " + testCase.value + "\n}\n")
			if parseError != nil {
				t.Fatal(parseError)
			}
			_, compileError := Compile(file)
			if refused := compileError != nil; refused != testCase.refused {
				t.Fatalf("compile error %v, want refused=%v", compileError, testCase.refused)
			}
			value := strings.Trim(testCase.value, `"`)
			if testCase.refused && (!strings.Contains(compileError.Error(), `"db"`) || !strings.Contains(compileError.Error(), value)) {
				t.Errorf("the message names neither the service nor the value: %v", compileError)
			}
		})
	}
}
